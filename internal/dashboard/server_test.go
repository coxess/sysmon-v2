// server_test.go — hermetic route-integration tests for the
// Milestone 11 registration: the embedded dashboard must be served at
// exactly GET / while every previously frozen route behavior of
// internal/api stays intact (unknown routes 404 JSON, /api/v1/* still
// 401 without a token, /health not shadowed).
//
// Lives in the external dashboard_test package so it may import
// internal/api (which itself imports dashboard) without an import
// cycle. Everything runs on loopback with a t.TempDir() SQLite store;
// no device state is touched.
package dashboard_test

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"android-sysmon/internal/api"
	"android-sysmon/internal/storage"
)

const testToken = "dash-test-token"

// startServer boots the real API server (with the dashboard
// registration) on a free loopback port and returns its base URL.
func startServer(t *testing.T) string {
	t.Helper()

	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	// Grab a free port: bind, read it, close. The server then rebinds
	// it immediately; a race here is theoretically possible but
	// vanishingly unlikely on loopback.
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("reserve port: %v", err)
	}
	port := l.Addr().(*net.TCPAddr).Port
	if err := l.Close(); err != nil {
		t.Fatalf("close reserve listener: %v", err)
	}

	store, err := storage.New(filepath.Join(t.TempDir(), "dash-route-test.db"), logger)
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	t.Cleanup(func() { _ = store.Close() })

	srv := api.New(api.Config{Host: "127.0.0.1", Port: port, Token: testToken}, store, logger)
	errCh := make(chan error, 1)
	go func() { errCh <- srv.ListenAndServe() }()
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		_ = srv.Shutdown(ctx)
	})

	base := fmt.Sprintf("http://127.0.0.1:%d", port)
	// Wait for liveness before asserting anything.
	deadline := time.Now().Add(5 * time.Second)
	for {
		if err := probe(base + "/health"); err == nil {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("server did not come up: %v", probe(base+"/health"))
		}
		time.Sleep(50 * time.Millisecond)
	}
	return base
}

func probe(url string) error {
	client := &http.Client{Timeout: time.Second}
	res, err := client.Get(url)
	if err != nil {
		return err
	}
	defer res.Body.Close()
	_, _ = io.Copy(io.Discard, res.Body)
	return nil
}

func get(t *testing.T, base, path string) *http.Response {
	t.Helper()
	res, err := http.Get(base + path)
	if err != nil {
		t.Fatalf("GET %s: %v", path, err)
	}
	t.Cleanup(func() { res.Body.Close() })
	return res
}

func body(t *testing.T, res *http.Response) string {
	t.Helper()
	raw, err := io.ReadAll(res.Body)
	if err != nil {
		t.Fatalf("read body: %v", err)
	}
	return string(raw)
}

func TestDashboardServedAtRoot(t *testing.T) {
	base := startServer(t)
	res := get(t, base, "/")
	if res.StatusCode != http.StatusOK {
		t.Fatalf("GET /: expected 200, got %d", res.StatusCode)
	}
	if ct := res.Header.Get("Content-Type"); !strings.Contains(ct, "text/html") {
		t.Fatalf("GET /: expected text/html, got %q", ct)
	}
	if b := body(t, res); !strings.Contains(b, "Android Sysmon") {
		t.Fatal("GET /: dashboard marker 'Android Sysmon' missing")
	}
}

func TestUnknownRouteStill404JSON(t *testing.T) {
	base := startServer(t)
	for _, path := range []string{"/nonexistent", "/dashboard", "/index.html"} {
		res := get(t, base, path)
		if res.StatusCode != http.StatusNotFound {
			t.Fatalf("GET %s: expected 404, got %d", path, res.StatusCode)
		}
		var env struct {
			Success bool `json:"success"`
			Error   struct {
				Code string `json:"code"`
			} `json:"error"`
		}
		if err := json.Unmarshal([]byte(body(t, res)), &env); err != nil {
			t.Fatalf("GET %s: body is not the JSON error envelope: %v", path, err)
		}
		if env.Success || env.Error.Code != "RESOURCE_NOT_FOUND" {
			t.Fatalf("GET %s: unexpected envelope: %+v", path, env)
		}
	}
}

func TestMetricsStillRequiresToken(t *testing.T) {
	base := startServer(t)
	res := get(t, base, "/api/v1/metrics")
	if res.StatusCode != http.StatusUnauthorized {
		t.Fatalf("GET /api/v1/metrics without token: expected 401, got %d", res.StatusCode)
	}
	var env map[string]any
	if err := json.Unmarshal([]byte(body(t, res)), &env); err != nil {
		t.Fatalf("401 body is not JSON: %v", err)
	}
	if env["success"] != false {
		t.Fatalf("401 envelope success must be false: %v", env)
	}
}

func TestHealthNotShadowedByDashboard(t *testing.T) {
	base := startServer(t)
	res := get(t, base, "/health")
	if res.StatusCode != http.StatusOK {
		t.Fatalf("GET /health: expected 200, got %d", res.StatusCode)
	}
	var env struct {
		Success bool `json:"success"`
		Data    struct {
			Status string `json:"status"`
		} `json:"data"`
	}
	if err := json.Unmarshal([]byte(body(t, res)), &env); err != nil {
		t.Fatalf("/health body is not JSON: %v", err)
	}
	if !env.Success || env.Data.Status == "" {
		t.Fatalf("/health envelope broken: %+v", env)
	}
}

func TestPostRootStill404(t *testing.T) {
	// The dashboard registration is GET-only ("GET /{$}"); POST / keeps
	// falling through to the JSON 404 envelope, as before M11.
	base := startServer(t)
	res, err := http.Post(base+"/", "text/plain", strings.NewReader("x"))
	if err != nil {
		t.Fatalf("POST /: %v", err)
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusNotFound {
		t.Fatalf("POST /: expected 404, got %d", res.StatusCode)
	}
}
