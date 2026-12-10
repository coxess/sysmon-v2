// Package api implements the authenticated REST API of Android Sysmon
// (docs/API_REFERENCE.md, docs/TDD.md §8, IMPLEMENTATION_PLAN
// Milestone 8). It serves monitoring data sourced exclusively from the
// frozen storage contract (internal/storage) and never executes
// commands, reads arbitrary files or exposes the token.
//
// Security posture (API_REFERENCE.md §8):
//
//   - Binds to 127.0.0.1 by default; remote access is expected to be
//     fronted by a private network (Tailscale), no TLS is terminated
//     here.
//   - Every /api/v1/* endpoint requires "Authorization: Bearer <token>";
//     /health is the only unauthenticated endpoint (liveness only).
//   - The token is compared in constant time and never logged.
//   - The HTTP server carries read/write/idle timeouts and request
//     bodies are size-limited.
//
// Data sourcing approximations (documented MVP limitations):
//
//   - metrics  = latest host.metrics event (storage lists ascending,
//     so the last element is the newest one).
//   - processes = recent process.started events; there is no live
//     process inventory over the API in the MVP.
//   - network  = latest network.interface.stats event (one interface).
//   - system   = runtime identity plus /proc/uptime, with the latest
//     host.metrics uptime_s as fallback.
package api

import (
	"context"
	"crypto/subtle"
	"errors"
	"log/slog"
	"net"
	"net/http"
	netpprof "net/http/pprof"
	"os"
	"strconv"
	"strings"
	"time"

	"android-sysmon/internal/dashboard"
	"android-sysmon/internal/storage"
)

// Version is the agent version reported by /health and
// /api/v1/system (API_REFERENCE.md §5.1/§5.2).
const Version = "0.1.0"

// Config configures the API server. Host defaults to 127.0.0.1 and
// Port to 8765 when zero. An empty Token leaves every /api/v1/*
// endpoint unauthorized (401): the API must never serve monitoring
// data without a configured token.
type Config struct {
	Host  string
	Port  int
	Token string
}

const (
	defaultHost = "127.0.0.1"
	defaultPort = 8765

	// maxRequestBodyBytes bounds request size (API_REFERENCE.md §8.7).
	// The MVP API is read-only GET, so this is generous headroom.
	maxRequestBodyBytes = 1 << 20
)

// Server is the REST API server. It is backed by an http.Server with
// timeouts; routes are registered once at construction.
type Server struct {
	cfg       Config
	store     *storage.Store
	logger    *slog.Logger
	http      *http.Server
	startedAt time.Time
}

// New builds the API server around the given store. A nil logger
// falls back to slog.Default().
func New(cfg Config, store *storage.Store, logger *slog.Logger) *Server {
	if logger == nil {
		logger = slog.Default()
	}
	if cfg.Host == "" {
		cfg.Host = defaultHost
	}
	if cfg.Port <= 0 {
		cfg.Port = defaultPort
	}

	s := &Server{
		cfg:       cfg,
		store:     store,
		logger:    logger,
		startedAt: time.Now(),
	}

	mux := http.NewServeMux()
	// Liveness endpoint: intentionally unauthenticated
	// (API_REFERENCE.md §2.3, §5.1).
	mux.HandleFunc("GET /health", s.handleHealth)
	mux.HandleFunc("/health", s.methodNotAllowed(http.MethodGet))

	// Authenticated monitoring endpoints. Each path also registers a
	// method-less fallback so non-GET requests receive the standard
	// error envelope (405) instead of the mux's plain-text response.
	authed := map[string]http.HandlerFunc{
		"/api/v1/system":    s.handleSystem,
		"/api/v1/metrics":   s.handleMetrics,
		"/api/v1/processes": s.handleProcesses,
		"/api/v1/events":    s.handleEvents,
		"/api/v1/alerts":    s.handleAlerts,
		"/api/v1/network":   s.handleNetwork,
	}
	for path, h := range authed {
		mux.HandleFunc("GET "+path, s.auth(h))
		mux.HandleFunc(path, s.methodNotAllowed(http.MethodGet))
	}

	// Embedded dashboard (Milestone 11, API_REFERENCE.md §5.0). The
	// "{$}" pattern matches exactly the root path with GET only, so
	// every other route — including unknown ones — keeps falling
	// through to the JSON 404 envelope below and the auth middleware
	// on /api/v1/* is untouched. Unauthenticated by design: the page
	// itself carries no data; the browser supplies the Bearer token on
	// its /api/v1/* fetches (kept in localStorage).
	mux.Handle("GET /{$}", dashboard.Handler())

	// Unknown routes answer with the standard error envelope.
	mux.HandleFunc("/", s.notFound)

	// Optional CPU profiling for the /debug/pprof endpoints, gated on
	// SYSMON_PPROF=1 and bound to the same listener as the API. Never
	// enabled by default (the listener may be LAN-wide).
	if os.Getenv("SYSMON_PPROF") == "1" {
		// Behind the same Bearer auth as the API: profiles expose memory and the command line.
		mux.HandleFunc("/debug/pprof/", s.auth(func(w http.ResponseWriter, r *http.Request) {
			if os.Getenv("SYSMON_PPROF") != "1" {
				http.NotFound(w, r)
				return
			}
			name := strings.TrimPrefix(r.URL.Path, "/debug/pprof/")
			if name == "profile" {
				netpprof.Profile(w, r)
				return
			}
			netpprof.Handler(name).ServeHTTP(w, r)
		}))
	}

	s.http = &http.Server{
		Addr:    net.JoinHostPort(cfg.Host, strconv.Itoa(cfg.Port)),
		Handler: s.withLogging(mux),
		// Timeouts are mandatory (API_REFERENCE.md §8.8).
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       10 * time.Second,
		WriteTimeout:      15 * time.Second,
		IdleTimeout:       60 * time.Second,
	}
	return s
}

// ListenAndServe runs the HTTP server until Shutdown is called. A
// graceful shutdown makes it return nil; any other error is returned
// as-is.
func (s *Server) ListenAndServe() error {
	err := s.http.ListenAndServe()
	if errors.Is(err, http.ErrServerClosed) {
		return nil
	}
	return err
}

// Shutdown gracefully drains in-flight requests and closes the
// listener. It is safe to call while ListenAndServe is blocked.
func (s *Server) Shutdown(ctx context.Context) error {
	return s.http.Shutdown(ctx)
}

// auth enforces "Authorization: Bearer <token>" with a constant-time
// comparison. Missing, malformed, mismatched tokens — or a server
// configured with no token at all — yield 401 with the standard error
// envelope. The presented credential is never logged.
func (s *Server) auth(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if !s.authorized(r.Header.Get("Authorization")) {
			s.logger.Info("api: unauthorized request", "path", r.URL.Path)
			writeError(w, http.StatusUnauthorized, codeUnauthorized, "Authentication required")
			return
		}
		next(w, r)
	}
}

// authorized reports whether the Authorization header carries the
// configured bearer token. The comparison runs in constant time to
// avoid timing oracles.
func (s *Server) authorized(header string) bool {
	if s.cfg.Token == "" {
		// No token configured: refuse everything rather than
		// silently leaving the API open.
		return false
	}
	scheme, rest, found := strings.Cut(header, " ")
	if !found || !strings.EqualFold(scheme, "Bearer") {
		return false
	}
	rest = strings.TrimSpace(rest)
	if rest == "" {
		return false
	}
	return subtle.ConstantTimeCompare([]byte(rest), []byte(s.cfg.Token)) == 1
}

// statusRecorder captures the response status for request logging.
type statusRecorder struct {
	http.ResponseWriter
	status      int // 0 until the header is written
	wroteHeader bool
}

func (r *statusRecorder) WriteHeader(code int) {
	if !r.wroteHeader {
		r.status = code
		r.wroteHeader = true
	}
	r.ResponseWriter.WriteHeader(code)
}

// withLogging logs each request (method, path, status, duration) and
// recovers handler panics into the standard 500 envelope. It never
// logs headers, so the Authorization value cannot leak into logs.
func (s *Server) withLogging(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		start := time.Now()
		rec := &statusRecorder{ResponseWriter: w}
		// Request size limit (API_REFERENCE.md §8.7).
		r.Body = http.MaxBytesReader(rec, r.Body, maxRequestBodyBytes)

		defer func() {
			if p := recover(); p != nil {
				s.logger.Error("api: handler panic", "path", r.URL.Path, "panic", p)
				if !rec.wroteHeader {
					writeError(rec, http.StatusInternalServerError, codeInternal, "Internal server error")
				}
			}
			s.logger.Info("api: request",
				"method", r.Method,
				"path", r.URL.Path,
				"status", rec.status,
				"duration_ms", time.Since(start).Milliseconds())
		}()
		next.ServeHTTP(rec, r)
	})
}

// methodNotAllowed answers with a 405 envelope and the Allow header.
func (s *Server) methodNotAllowed(allow string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Allow", allow)
		writeError(w, http.StatusMethodNotAllowed, codeMethodNotAllowed,
			"Method not allowed")
	}
}

// notFound answers unknown routes with a 404 envelope.
func (s *Server) notFound(w http.ResponseWriter, r *http.Request) {
	writeError(w, http.StatusNotFound, codeNotFound, "Resource not found")
}
