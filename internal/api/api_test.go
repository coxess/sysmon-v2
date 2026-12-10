// api_test.go — hermetic unit tests for the REST API (Milestone 8).
// Every test runs against httptest recorders and a real storage.Store
// on a t.TempDir() SQLite database; no network services and no device
// state are touched.
package api

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"testing"
	"time"

	"android-sysmon/internal/event"
	"android-sysmon/internal/storage"
)

const testToken = "test-token-123"

// newTestServer wires a Server with a fresh temporary store and a
// logger that captures output (for the token-hygiene assertions).
func newTestServer(t *testing.T) (*Server, *storage.Store, *bytes.Buffer) {
	t.Helper()
	loggerBuf := &bytes.Buffer{}
	logger := slog.New(slog.NewTextHandler(loggerBuf, nil))
	store, err := storage.New(filepath.Join(t.TempDir(), "api-test.db"), logger)
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	t.Cleanup(func() { _ = store.Close() })
	srv := New(Config{Host: "127.0.0.1", Port: 0, Token: testToken}, store, logger)
	return srv, store, loggerBuf
}

// do runs a request through the full handler pipeline (logging
// middleware included) and returns the recorder.
func do(t *testing.T, srv *Server, method, path, authHeader string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(method, path, nil)
	if authHeader != "" {
		req.Header.Set("Authorization", authHeader)
	}
	rec := httptest.NewRecorder()
	srv.http.Handler.ServeHTTP(rec, req)
	return rec
}

// get is do() with GET and the correct bearer token by default.
func get(t *testing.T, srv *Server, path string) *httptest.ResponseRecorder {
	t.Helper()
	return do(t, srv, http.MethodGet, path, "Bearer "+testToken)
}

// decodeBody parses a response body into the generic envelope shape.
func decodeBody(t *testing.T, rec *httptest.ResponseRecorder) map[string]any {
	t.Helper()
	var body map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("decode response %d: %v\nbody: %s", rec.Code, err, rec.Body.String())
	}
	return body
}

// data asserts success and returns the decoded data payload.
func data(t *testing.T, rec *httptest.ResponseRecorder) any {
	t.Helper()
	body := decodeBody(t, rec)
	if body["success"] != true {
		t.Fatalf("expected success=true, got %v (body %s)", body["success"], rec.Body.String())
	}
	d, ok := body["data"]
	if !ok {
		t.Fatalf("missing data key (body %s)", rec.Body.String())
	}
	return d
}

// dataList asserts the data payload is a non-nil JSON array.
func dataList(t *testing.T, rec *httptest.ResponseRecorder) []any {
	t.Helper()
	d := data(t, rec)
	list, ok := d.([]any)
	if !ok {
		t.Fatalf("expected data array (never null), got %T: %v", d, d)
	}
	return list
}

// dataListN asserts the data payload is an array of exactly n items.
func dataListN(t *testing.T, rec *httptest.ResponseRecorder, n int) []any {
	t.Helper()
	list := dataList(t, rec)
	if len(list) != n {
		t.Fatalf("expected %d data items, got %d: %s", n, len(list), rec.Body.String())
	}
	return list
}

// metaOf asserts the envelope carries meta and returns it.
func metaOf(t *testing.T, rec *httptest.ResponseRecorder) map[string]any {
	t.Helper()
	body := decodeBody(t, rec)
	m, ok := body["meta"].(map[string]any)
	if !ok {
		t.Fatalf("missing meta object (body %s)", rec.Body.String())
	}
	return m
}

// assertErrorEnvelope checks status + error.code on a failure response.
func assertErrorEnvelope(t *testing.T, rec *httptest.ResponseRecorder, status int, code string) {
	t.Helper()
	if rec.Code != status {
		t.Fatalf("expected HTTP %d, got %d (body %s)", status, rec.Code, rec.Body.String())
	}
	if ct := rec.Header().Get("Content-Type"); !strings.HasPrefix(ct, "application/json") {
		t.Fatalf("expected application/json, got %q", ct)
	}
	body := decodeBody(t, rec)
	if body["success"] != false {
		t.Fatalf("expected success=false, got %v", body["success"])
	}
	errObj, ok := body["error"].(map[string]any)
	if !ok {
		t.Fatalf("missing error object (body %s)", rec.Body.String())
	}
	if errObj["code"] != code {
		t.Fatalf("expected error code %s, got %v", code, errObj["code"])
	}
	if msg, ok := errObj["message"].(string); !ok || msg == "" {
		t.Fatalf("expected non-empty error message, got %v", errObj["message"])
	}
	if _, ok := body["meta"].(map[string]any); !ok {
		t.Fatalf("missing meta object on error envelope (body %s)", rec.Body.String())
	}
}

// makeEvent builds a fully-populated event with a fixed ID.
func makeEvent(id, typ, severity string, ts time.Time, data map[string]any) event.Event {
	return event.Event{
		ID:        id,
		Timestamp: ts,
		Type:      typ,
		Severity:  severity,
		Source:    "test",
		HostID:    "android-server",
		Data:      data,
	}
}

// mustInsertEvents seeds events, failing the test on storage errors.
func mustInsertEvents(t *testing.T, store *storage.Store, events []event.Event) {
	t.Helper()
	if err := store.InsertEvents(context.Background(), events); err != nil {
		t.Fatalf("seed events: %v", err)
	}
}

// baseTime is a fixed test instant (all seeds offset from it).
var baseTime = time.Date(2026, 11, 11, 10, 0, 0, 0, time.UTC)

// seedEvents returns n events of one type/severity at minute offsets,
// with zero-padded IDs evt-00, evt-01, ... so ascending storage order
// is observable.
func seedEvents(n int, typ, severity string, dataFor func(i int) map[string]any) []event.Event {
	events := make([]event.Event, 0, n)
	for i := 0; i < n; i++ {
		ts := baseTime.Add(time.Duration(i) * time.Minute)
		events = append(events, makeEvent(
			fmt.Sprintf("evt-%02d", i),
			typ, severity, ts, dataFor(i)))
	}
	return events
}

// --- Health -----------------------------------------------------------------

func TestHealthNoAuth(t *testing.T) {
	srv, _, _ := newTestServer(t)
	rec := do(t, srv, http.MethodGet, "/health", "") // deliberately no token
	d, ok := data(t, rec).(map[string]any)
	if !ok {
		t.Fatalf("health data must be an object")
	}
	if d["status"] != "running" {
		t.Fatalf("expected status running, got %v", d["status"])
	}
	if d["version"] != Version {
		t.Fatalf("expected version %s, got %v", Version, d["version"])
	}
	if up, ok := d["uptime_seconds"].(float64); !ok || up < 0 {
		t.Fatalf("expected non-negative uptime_seconds, got %v", d["uptime_seconds"])
	}
}

// --- Authentication -----------------------------------------------------------

func TestAuthMissingToken(t *testing.T) {
	srv, _, _ := newTestServer(t)
	for _, path := range []string{
		"/api/v1/system", "/api/v1/metrics", "/api/v1/processes",
		"/api/v1/events", "/api/v1/alerts", "/api/v1/network",
	} {
		rec := do(t, srv, http.MethodGet, path, "")
		assertErrorEnvelope(t, rec, http.StatusUnauthorized, codeUnauthorized)
	}
}

func TestPprofRequiresToken(t *testing.T) {
	t.Setenv("SYSMON_PPROF", "1")
	srv, _, _ := newTestServer(t)
	rec := do(t, srv, http.MethodGet, "/debug/pprof/goroutine", "")
	assertErrorEnvelope(t, rec, http.StatusUnauthorized, codeUnauthorized)
	if rec := get(t, srv, "/debug/pprof/goroutine"); rec.Code != http.StatusOK {
		t.Fatalf("with token: expected 200, got %d", rec.Code)
	}
}

func TestAuthWrongAndMalformedToken(t *testing.T) {
	srv, _, _ := newTestServer(t)
	cases := []string{
		"Bearer wrong-token",             // wrong value
		"Bearer ",                        // empty credential
		"Basic " + testToken,             // wrong scheme
		testToken,                        // missing scheme
		"Bearer " + testToken + " extra", // trailing junk
	}
	for _, auth := range cases {
		rec := do(t, srv, http.MethodGet, "/api/v1/events", auth)
		assertErrorEnvelope(t, rec, http.StatusUnauthorized, codeUnauthorized)
	}
}

func TestAuthCorrectTokenAccepted(t *testing.T) {
	srv, _, _ := newTestServer(t)
	for _, path := range []string{
		"/api/v1/system", "/api/v1/metrics", "/api/v1/processes",
		"/api/v1/events", "/api/v1/alerts", "/api/v1/network",
	} {
		rec := get(t, srv, path)
		if rec.Code != http.StatusOK {
			t.Fatalf("%s: expected 200, got %d (body %s)", path, rec.Code, rec.Body.String())
		}
	}
}

func TestAuthEmptyConfiguredTokenDeniesEverything(t *testing.T) {
	store, err := storage.New(filepath.Join(t.TempDir(), "no-token.db"), slog.Default())
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	t.Cleanup(func() { _ = store.Close() })
	srv := New(Config{Token: ""}, store, slog.Default())
	// Even a request presenting an empty credential must be denied:
	// the API never serves data without a configured token.
	rec := do(t, srv, http.MethodGet, "/api/v1/events", "Bearer ")
	assertErrorEnvelope(t, rec, http.StatusUnauthorized, codeUnauthorized)
	rec = do(t, srv, http.MethodGet, "/api/v1/events", "")
	assertErrorEnvelope(t, rec, http.StatusUnauthorized, codeUnauthorized)
}

func TestTokenNeverLogged(t *testing.T) {
	srv, _, loggerBuf := newTestServer(t)
	leaked := testToken + "-LEAKED-VALUE"
	do(t, srv, http.MethodGet, "/api/v1/events", "Bearer "+leaked)
	do(t, srv, http.MethodGet, "/api/v1/events", "Bearer "+testToken)
	if out := loggerBuf.String(); strings.Contains(out, leaked) || strings.Contains(out, testToken) {
		t.Fatalf("token leaked into logs: %s", out)
	}
	if !strings.Contains(loggerBuf.String(), "unauthorized request") {
		t.Fatalf("expected unauthorized request to be logged, got: %s", loggerBuf.String())
	}
}

// --- Routing ------------------------------------------------------------------

func TestUnknownRoute404(t *testing.T) {
	srv, _, _ := newTestServer(t)
	// Note: "/" is not in this list since Milestone 11 — GET / now
	// serves the embedded dashboard and is covered by the route
	// integration tests in internal/dashboard.
	for _, path := range []string{"/nope", "/api/v2/events", "/api/v1/unknown"} {
		rec := get(t, srv, path)
		assertErrorEnvelope(t, rec, http.StatusNotFound, codeNotFound)
	}
}

func TestMethodGuards(t *testing.T) {
	srv, _, _ := newTestServer(t)
	for _, c := range []struct{ method, path string }{
		{http.MethodPost, "/health"},
		{http.MethodDelete, "/health"},
		{http.MethodPost, "/api/v1/events"},
		{http.MethodPut, "/api/v1/alerts"},
		{http.MethodDelete, "/api/v1/metrics"},
	} {
		rec := do(t, srv, c.method, c.path, "Bearer "+testToken)
		assertErrorEnvelope(t, rec, http.StatusMethodNotAllowed, codeMethodNotAllowed)
		if allow := rec.Header().Get("Allow"); allow != http.MethodGet {
			t.Fatalf("%s %s: expected Allow: GET, got %q", c.method, c.path, allow)
		}
	}
}

// --- Events -------------------------------------------------------------------

func TestEventsListOrderAndItemShape(t *testing.T) {
	srv, store, _ := newTestServer(t)
	events := seedEvents(3, event.TypeFileIntegrityChanged, event.SeverityHigh,
		func(i int) map[string]any {
			return map[string]any{"path": fmt.Sprintf("/home/file%d", i), "n": i}
		})
	mustInsertEvents(t, store, events)

	rec := get(t, srv, "/api/v1/events")
	items := dataListN(t, rec, 3)
	first, ok := items[0].(map[string]any)
	if !ok {
		t.Fatalf("event item must be an object")
	}
	for _, key := range []string{"id", "timestamp", "event_type", "severity", "source", "host_id", "data"} {
		if _, present := first[key]; !present {
			t.Fatalf("event item missing key %q (item %v)", key, first)
		}
	}
	if first["event_type"] != event.TypeFileIntegrityChanged || first["severity"] != event.SeverityHigh {
		t.Fatalf("unexpected first item: %v", first)
	}
	// The events endpoint serves newest-first (DESC by timestamp) as of
	// the M12 API performance change.
	if first["id"] != events[len(events)-1].ID {
		t.Fatalf("expected descending order (first id %v, want %v)", first["id"], events[len(events)-1].ID)
	}
	// DESC ordering: evt-02 (newest) comes first; its Data passes
	// through with float64 numbers.
	d, ok := first["data"].(map[string]any)
	if !ok || d["n"] != float64(2) {
		t.Fatalf("data map must pass through with float64 numbers, got %v", first["data"])
	}

	m := metaOf(t, rec)
	if m["total"] != float64(3) || m["limit"] != float64(defaultLimit) || m["offset"] != float64(0) {
		t.Fatalf("unexpected pagination meta: %v", m)
	}
	if m["has_more"] != false {
		t.Fatalf("expected has_more=false, got %v", m["has_more"])
	}
}

func TestEventsPagination(t *testing.T) {
	srv, store, _ := newTestServer(t)
	mustInsertEvents(t, store, seedEvents(5, event.TypeFileCreated, event.SeverityInfo,
		func(i int) map[string]any { return map[string]any{"i": i} }))

	// First page.
	rec := get(t, srv, "/api/v1/events?limit=2&offset=0")
	items := dataListN(t, rec, 2)
	m := metaOf(t, rec)
	if m["has_more"] != true || m["total"] != float64(5) {
		t.Fatalf("page 1 meta: %v", m)
	}
	// DESC ordering: page 1 holds the two NEWEST events.
	if items[0].(map[string]any)["id"] != "evt-04" {
		t.Fatalf("deterministic order violated: %v", items[0])
	}

	// Second page.
	rec = get(t, srv, "/api/v1/events?limit=2&offset=2")
	items = dataListN(t, rec, 2)
	if items[0].(map[string]any)["id"] != "evt-02" {
		t.Fatalf("offset window wrong: %v", items[0])
	}

	// Last page: one item, no more.
	rec = get(t, srv, "/api/v1/events?limit=2&offset=4")
	items = dataListN(t, rec, 1)
	if metaOf(t, rec)["has_more"] != false {
		t.Fatalf("last page must have has_more=false")
	}

	// Offset beyond total: empty array, never null.
	rec = get(t, srv, "/api/v1/events?limit=2&offset=99")
	items = dataListN(t, rec, 0)
	if items == nil {
		t.Fatalf("empty page must serialize as [], not null")
	}

	// Limit above the maximum is clamped to 200 (§6.1).
	rec = get(t, srv, "/api/v1/events?limit=9999")
	if m := metaOf(t, rec); m["limit"] != float64(maximumLimit) {
		t.Fatalf("expected clamp to %d, got %v", maximumLimit, m["limit"])
	}

	// Explicit limit=0 yields an empty page, never the whole set.
	rec = get(t, srv, "/api/v1/events?limit=0")
	items = dataListN(t, rec, 0)
	if items == nil {
		t.Fatalf("limit=0 page must serialize as [], not null")
	}
	if m := metaOf(t, rec); m["total"] != float64(5) {
		t.Fatalf("limit=0 meta must still report total: %v", m)
	}
}

func TestEventsFilters(t *testing.T) {
	srv, store, _ := newTestServer(t)
	events := []event.Event{
		makeEvent("e-low", event.TypeFileCreated, event.SeverityLow,
			baseTime, map[string]any{"i": 1}),
		makeEvent("e-high", event.TypeFileIntegrityChanged, event.SeverityHigh,
			baseTime.Add(time.Minute), map[string]any{"i": 2}),
		makeEvent("e-med", event.TypeProcessAnomaly, event.SeverityMedium,
			baseTime.Add(2*time.Minute), map[string]any{"i": 3}),
	}
	mustInsertEvents(t, store, events)

	// With DESC ordering the first row is the newest matching event.
	cases := []struct {
		query  string
		wantID string
	}{
		{"severity=HIGH", "e-high"}, // single match
		{"type=file.integrity.changed", "e-high"},
		{"type=file.created&severity=LOW", "e-low"},
		{"severity=HIGH&severity=MEDIUM", "e-med"}, // newest of the two
	}
	for _, c := range cases {
		rec := get(t, srv, "/api/v1/events?"+c.query)
		items := dataList(t, rec)
		if len(items) == 0 || items[0].(map[string]any)["id"] != c.wantID {
			t.Fatalf("query %q: expected first id %s, got %s", c.query, c.wantID, rec.Body.String())
		}
	}

	// Repeated severity yields both matches.
	rec := get(t, srv, "/api/v1/events?severity=HIGH&severity=MEDIUM")
	if got := len(dataList(t, rec)); got != 2 {
		t.Fatalf("expected 2 events for repeated severity, got %d", got)
	}

	// Time window is inclusive on both bounds (§6.2 "From and To are
	// inclusive" in the storage contract).
	from := baseTime.Format(time.RFC3339)
	to := baseTime.Add(time.Minute).Format(time.RFC3339)
	rec = get(t, srv, "/api/v1/events?from="+from+"&to="+to)
	if got := len(dataListN(t, rec, 2)); got != 2 {
		t.Fatalf("expected inclusive window of 2, got %d", got)
	}

	// Empty result set is an empty array.
	rec = get(t, srv, "/api/v1/events?severity="+"NOSUCH")
	if items := dataListN(t, rec, 0); items == nil {
		t.Fatalf("empty result must be []")
	}
}

func TestEventsValidation(t *testing.T) {
	srv, _, _ := newTestServer(t)
	cases := []struct {
		query string
		note  string
	}{
		{"limit=-1", "negative limit"},
		{"offset=-3", "negative offset"},
		{"limit=abc", "non-integer limit"},
		{"offset=xyz", "non-integer offset"},
		{"from=not-a-time", "invalid from"},
		{"to=2026-13-99", "invalid to"},
		{"from=2026-11-11T10:00:00Z&to=2026-11-11T09:00:00Z", "from after to"},
	}
	for _, c := range cases {
		rec := get(t, srv, "/api/v1/events?"+c.query)
		assertErrorEnvelope(t, rec, http.StatusBadRequest, codeInvalidRequest)
	}
	// Bad time validation applies per parameter with a static message
	// (no echo of the raw value).
	rec := get(t, srv, "/api/v1/events?from=not-a-time")
	if strings.Contains(rec.Body.String(), "not-a-time") {
		t.Fatalf("error message must not echo the raw query value: %s", rec.Body.String())
	}
}

// --- Alerts -------------------------------------------------------------------

func seedAlerts(t *testing.T, store *storage.Store) {
	t.Helper()
	alerts := []storage.Alert{
		{ID: "a-1", Timestamp: baseTime, Type: "file.integrity.changed", Severity: "HIGH",
			Status: "OPEN", Message: "monitored file changed",
			Evidence: map[string]any{"path": "/home/config.yaml"}},
		{ID: "a-2", Timestamp: baseTime.Add(time.Minute), Type: "process.anomaly", Severity: "MEDIUM",
			Status: "ACKNOWLEDGED", Message: "unknown process", Evidence: nil},
	}
	for _, a := range alerts {
		if err := store.InsertAlert(context.Background(), a); err != nil {
			t.Fatalf("seed alert: %v", err)
		}
	}
}

func TestAlertsListFilterAndShape(t *testing.T) {
	srv, store, _ := newTestServer(t)
	seedAlerts(t, store)

	rec := get(t, srv, "/api/v1/alerts")
	items := dataListN(t, rec, 2)
	first := items[0].(map[string]any)
	if first["id"] != "a-1" {
		t.Fatalf("ascending order violated: %v", first)
	}
	for _, key := range []string{"id", "timestamp", "event_type", "severity", "status", "message", "evidence"} {
		if _, present := first[key]; !present {
			t.Fatalf("alert item missing key %q (item %v)", key, first)
		}
	}
	if first["evidence"].(map[string]any)["path"] != "/home/config.yaml" {
		t.Fatalf("evidence must pass through: %v", first["evidence"])
	}

	// Severity filter.
	rec = get(t, srv, "/api/v1/alerts?severity=MEDIUM")
	items = dataListN(t, rec, 1)
	if items[0].(map[string]any)["id"] != "a-2" {
		t.Fatalf("severity filter failed: %s", rec.Body.String())
	}

	// Status filter.
	rec = get(t, srv, "/api/v1/alerts?status=OPEN")
	items = dataListN(t, rec, 1)
	if items[0].(map[string]any)["id"] != "a-1" {
		t.Fatalf("status filter failed: %s", rec.Body.String())
	}

	// No match: empty array.
	rec = get(t, srv, "/api/v1/alerts?status=CLOSED")
	if items := dataListN(t, rec, 0); items == nil {
		t.Fatalf("empty alert list must be []")
	}

	// Pagination.
	rec = get(t, srv, "/api/v1/alerts?limit=1&offset=1")
	items = dataListN(t, rec, 1)
	if m := metaOf(t, rec); m["total"] != float64(2) || m["has_more"] != false {
		t.Fatalf("alert pagination meta: %v", m)
	}
}

// --- Metrics ------------------------------------------------------------------

func TestMetricsReturnsLatestSample(t *testing.T) {
	srv, store, _ := newTestServer(t)
	mustInsertEvents(t, store, []event.Event{
		makeEvent("m-1", event.TypeHostMetrics, event.SeverityInfo,
			baseTime, map[string]any{"cpu_pct": 10.0, "uptime_s": int64(100)}),
		// A non-metrics event interleaved must not affect the result.
		makeEvent("p-1", event.TypeProcessStarted, event.SeverityInfo,
			baseTime.Add(time.Second), map[string]any{"pid": 42}),
		makeEvent("m-2", event.TypeHostMetrics, event.SeverityInfo,
			baseTime.Add(2*time.Second), map[string]any{"cpu_pct": 42.5, "uptime_s": int64(777)}),
	})

	rec := get(t, srv, "/api/v1/metrics")
	d, ok := data(t, rec).(map[string]any)
	if !ok {
		t.Fatalf("metrics data must be an object")
	}
	if d["cpu_pct"] != 42.5 || d["uptime_s"] != float64(777) {
		t.Fatalf("expected the newest sample, got %v", d)
	}
	if ts, ok := d["timestamp"].(string); !ok || !strings.HasSuffix(ts, "Z") {
		t.Fatalf("expected UTC ISO 8601 timestamp, got %v", d["timestamp"])
	}
	// Single-resource endpoint: meta carries only the timestamp.
	m := metaOf(t, rec)
	if _, paginated := m["total"]; paginated {
		t.Fatalf("metrics meta must not carry pagination fields: %v", m)
	}
}

func TestMetricsEmptyDBYieldsNullData(t *testing.T) {
	srv, _, _ := newTestServer(t)
	rec := get(t, srv, "/api/v1/metrics")
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d", rec.Code)
	}
	if d := data(t, rec); d != nil {
		t.Fatalf("expected data null with no samples, got %v", d)
	}
}

// --- Processes ----------------------------------------------------------------

func TestProcessesFromStartedEvents(t *testing.T) {
	srv, store, _ := newTestServer(t)
	mustInsertEvents(t, store, []event.Event{
		makeEvent("pr-1", event.TypeProcessStarted, event.SeverityInfo,
			baseTime, map[string]any{"pid": 3, "name": "sshd", "state": "sleeping", "cmd": "sshd"}),
		makeEvent("pr-2", event.TypeProcessStarted, event.SeverityInfo,
			baseTime.Add(time.Second), map[string]any{"pid": 1, "name": "sh", "state": "running", "cmd": "sh"}),
	})

	// DESC ordering: the newest started process comes first.
	rec := get(t, srv, "/api/v1/processes")
	items := dataListN(t, rec, 2)
	first := items[0].(map[string]any)
	if first["pid"] != float64(1) || first["name"] != "sh" || first["state"] != "running" {
		t.Fatalf("process data must pass through: %v", first)
	}
	if st, ok := first["start_time"].(string); !ok || !strings.HasSuffix(st, "Z") {
		t.Fatalf("expected start_time as UTC ISO 8601, got %v", first["start_time"])
	}

	// sort=pid reorders deterministically.
	rec = get(t, srv, "/api/v1/processes?sort=pid")
	items = dataListN(t, rec, 2)
	if items[0].(map[string]any)["pid"] != float64(1) {
		t.Fatalf("sort=pid must order by pid: %s", rec.Body.String())
	}

	// Pagination meta.
	rec = get(t, srv, "/api/v1/processes?limit=1")
	if m := metaOf(t, rec); m["total"] != float64(2) || m["has_more"] != true {
		t.Fatalf("process pagination meta: %v", m)
	}

	// Unsupported sort value is a 400.
	rec = get(t, srv, "/api/v1/processes?sort=bogus")
	assertErrorEnvelope(t, rec, http.StatusBadRequest, codeInvalidRequest)
}

// --- Network ------------------------------------------------------------------

func TestNetworkLatestInterfaceStats(t *testing.T) {
	srv, store, _ := newTestServer(t)
	mustInsertEvents(t, store, []event.Event{
		makeEvent("n-1", event.TypeNetworkStats, event.SeverityInfo,
			baseTime, map[string]any{
				"iface": "wlan0", "rx_bytes": 1024000, "tx_bytes": 512000,
				"rx_rate": 2048.0, "tx_rate": 1024.0,
			}),
		makeEvent("n-2", event.TypeNetworkStats, event.SeverityInfo,
			baseTime.Add(time.Second), map[string]any{
				"iface": "rmnet0", "rx_bytes": 5, "tx_bytes": 7,
				"rx_rate": 1.0, "tx_rate": 2.0,
			}),
	})

	rec := get(t, srv, "/api/v1/network")
	items := dataListN(t, rec, 1)
	iface := items[0].(map[string]any)
	if iface["interface"] != "rmnet0" {
		t.Fatalf("expected the latest sample's interface, got %v", iface)
	}
	for _, key := range []string{"rx_bytes", "tx_bytes", "rx_bytes_per_second", "tx_bytes_per_second", "available", "timestamp"} {
		if _, present := iface[key]; !present {
			t.Fatalf("network item missing key %q: %v", key, iface)
		}
	}
	if iface["available"] != true {
		t.Fatalf("a stored sample is an available interface: %v", iface)
	}
}

func TestNetworkEmptyDBYieldsEmptyArray(t *testing.T) {
	srv, _, _ := newTestServer(t)
	rec := get(t, srv, "/api/v1/network")
	if items := dataListN(t, rec, 0); items == nil {
		t.Fatalf("network data must be [] not null")
	}
}

// --- System -------------------------------------------------------------------

func TestSystemEndpoint(t *testing.T) {
	srv, _, _ := newTestServer(t)
	rec := get(t, srv, "/api/v1/system")
	d, ok := data(t, rec).(map[string]any)
	if !ok {
		t.Fatalf("system data must be an object")
	}
	if d["platform"] != runtime.GOOS {
		t.Fatalf("expected platform %s, got %v", runtime.GOOS, d["platform"])
	}
	if d["architecture"] != runtime.GOARCH {
		t.Fatalf("expected architecture %s, got %v", runtime.GOARCH, d["architecture"])
	}
	if d["agent_version"] != Version {
		t.Fatalf("expected agent_version %s, got %v", Version, d["agent_version"])
	}
	if d["root_access"] != false {
		t.Fatalf("expected root_access false for a non-root test uid, got %v", d["root_access"])
	}
	if h, ok := d["hostname"].(string); !ok || h == "" {
		t.Fatalf("expected a non-empty hostname, got %v", d["hostname"])
	}
	// uptime_seconds comes from /proc/uptime when readable; only
	// assert consistency when present.
	if up, present := d["uptime_seconds"]; present {
		if up.(float64) < 0 {
			t.Fatalf("uptime_seconds must be non-negative, got %v", up)
		}
	}
}

// --- Server lifecycle ---------------------------------------------------------

func TestListenAndServeAndShutdown(t *testing.T) {
	srv, _, _ := newTestServer(t)
	srv.cfg.Port = freePort(t)
	srv.http.Addr = net.JoinHostPort(srv.cfg.Host, strconv.Itoa(srv.cfg.Port))

	errCh := make(chan error, 1)
	go func() { errCh <- srv.ListenAndServe() }()

	// Poll the unauthenticated health endpoint over real loopback HTTP.
	// Connections are not kept alive so Shutdown has nothing to wait
	// for and the test stays deterministic.
	client := &http.Client{Transport: &http.Transport{DisableKeepAlives: true}}
	base := "http://" + srv.http.Addr
	deadline := time.Now().Add(5 * time.Second)
	var lastErr error
	for time.Now().Before(deadline) {
		resp, err := client.Get(base + "/health")
		if err == nil {
			if resp.StatusCode != http.StatusOK {
				t.Fatalf("health over real HTTP: got %d", resp.StatusCode)
			}
			_ = resp.Body.Close()
			lastErr = nil
			break
		}
		lastErr = err
		time.Sleep(25 * time.Millisecond)
	}
	if lastErr != nil {
		t.Fatalf("server never became reachable: %v", lastErr)
	}

	// Authenticated endpoint over the real socket.
	req, _ := http.NewRequest(http.MethodGet, base+"/api/v1/system", nil)
	req.Header.Set("Authorization", "Bearer "+testToken)
	resp, err := client.Do(req)
	if err != nil {
		t.Fatalf("system over real HTTP: %v", err)
	}
	_, _ = io.Copy(io.Discard, resp.Body)
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("expected 200 with token, got %d", resp.StatusCode)
	}

	// Graceful shutdown: ListenAndServe returns nil afterwards.
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := srv.Shutdown(ctx); err != nil {
		t.Fatalf("shutdown: %v", err)
	}
	select {
	case err := <-errCh:
		if err != nil {
			t.Fatalf("ListenAndServe after shutdown returned %v, want nil", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatalf("ListenAndServe did not return after Shutdown")
	}
}

// freePort reserves an ephemeral port and releases it for the test
// server to bind.
func freePort(t *testing.T) int {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("reserve port: %v", err)
	}
	port := ln.Addr().(*net.TCPAddr).Port
	_ = ln.Close()
	return port
}

// Silence the unused-import guard for io (used via logger buffers in
// some configurations).
var _ io.Writer = (*bytes.Buffer)(nil)
