// handlers.go implements the endpoint handlers (API_REFERENCE.md §5)
// on top of the frozen storage contract. All storage reads go through
// storage.Store; storage failures map to 500 DATABASE_ERROR without
// leaking internal detail to the client.
//
// Pagination strategy: storage lists ascending with no counting
// primitive in the frozen contract, so handlers fetch the filtered
// result set once (no LIMIT) and slice [offset : offset+limit] in
// memory. This yields an exact total, deterministic ordering
// (timestamp ASC, id ASC — storage's order) and one storage round
// trip per request at MVP data volumes (retention-bounded).
package api

import (
	"net/http"
	"os"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"time"

	"android-sysmon/internal/event"
	"android-sysmon/internal/storage"
)

// Event types the API sources its snapshots from.
const (
	typeHostMetrics  = event.TypeHostMetrics    // "host.metrics"
	typeProcessStart = event.TypeProcessStarted // "process.started"
	typeNetworkStats = event.TypeNetworkStats   // "network.interface.stats"
)

// Pagination bounds (API_REFERENCE.md §6.1).
const (
	defaultLimit = 50
	maximumLimit = 200
)

// handleHealth answers liveness without authentication (§5.1).
func (s *Server) handleHealth(w http.ResponseWriter, r *http.Request) {
	writeSuccess(w, map[string]any{
		"status":         "running",
		"version":        Version,
		"uptime_seconds": int64(time.Since(s.startedAt).Seconds()),
	}, nowMeta())
}

// handleSystem answers device and runtime information (§5.2). Fields
// that cannot be obtained are omitted, never fabricated (§5.2: "null
// or omitted").
func (s *Server) handleSystem(w http.ResponseWriter, r *http.Request) {
	data := map[string]any{
		"platform":      runtime.GOOS,
		"architecture":  runtime.GOARCH,
		"agent_version": Version,
		"root_access":   os.Geteuid() == 0,
	}
	if h, err := os.Hostname(); err == nil && h != "" {
		data["hostname"] = h
	}
	// Runtime detection: Termux exposes itself through its
	// environment; anything else is left out rather than guessed.
	if os.Getenv("TERMUX_VERSION") != "" || os.Getenv("TERMUX_PREFIX") != "" {
		data["runtime"] = "termux"
	}
	// Android release from the fixed, world-readable system file; a
	// failed read simply omits the field.
	if v := readAndroidVersion("/system/build.prop"); v != "" {
		data["android_version"] = v
	}
	// Device uptime: /proc/uptime is readable directly without root;
	// the latest host.metrics uptime_s is the fallback source.
	if up, ok := procUptimeSeconds("/proc/uptime"); ok {
		data["uptime_seconds"] = up
	} else if up, ok := s.latestMetricsUptime(r); ok {
		data["uptime_seconds"] = up
	}

	writeSuccess(w, data, nowMeta())
}

// handleMetrics answers the latest host.metrics telemetry (§5.3). The
// event's Data map passes through as the JSON object alongside the
// event timestamp; absent telemetry yields data: null.
func (s *Server) handleMetrics(w http.ResponseWriter, r *http.Request) {
	events, err := s.store.ListEvents(r.Context(), storage.Filter{
		Types:     []string{typeHostMetrics},
		Limit:     1,
		OrderDesc: true,
	})
	if err != nil {
		s.writeAPIError(w, s.storageError(err))
		return
	}
	if len(events) == 0 {
		writeSuccess(w, nil, nowMeta())
		return
	}
	// OrderDesc: the newest sample is the first element.
	latest := events[0]
	data := make(map[string]any, len(latest.Data)+1)
	for k, v := range latest.Data {
		data[k] = v
	}
	data["timestamp"] = latest.Timestamp.UTC().Format(time.RFC3339)
	writeSuccess(w, data, nowMeta())
}

// latestMetricsUptime extracts uptime_s from the newest host.metrics
// event as the fallback uptime source for /api/v1/system.
func (s *Server) latestMetricsUptime(r *http.Request) (int64, bool) {
	events, err := s.store.ListEvents(r.Context(), storage.Filter{
		Types:     []string{typeHostMetrics},
		Limit:     1,
		OrderDesc: true,
	})
	if err != nil || len(events) == 0 {
		return 0, false
	}
	up, ok := asInt(events[0].Data["uptime_s"])
	return up, ok
}

// handleProcesses answers recent process.started events as the
// documented process inventory approximation (§5.4). Data maps pass
// through; start_time carries the event timestamp. Supported sort
// values: "timestamp" (storage order, default) and "pid".
func (s *Server) handleProcesses(w http.ResponseWriter, r *http.Request) {
	page, apiErr := parsePage(r)
	if apiErr != nil {
		s.writeAPIError(w, apiErr)
		return
	}
	sortKey := strings.ToLower(r.URL.Query().Get("sort"))
	if sortKey != "" && sortKey != "timestamp" && sortKey != "pid" {
		s.writeAPIError(w, invalidRequest("Parameter 'sort' must be 'timestamp' or 'pid'"))
		return
	}

	// Default and sort=timestamp are served straight from SQL with
	// exact COUNT (newest-first, matching the events endpoint). The
	// legacy sort=pid path keeps the in-memory sort but is
	// documented as expensive on large tables.
	pageLimit, pageOffset := page.limit, page.offset
	filter := storage.Filter{
		Types:     []string{typeProcessStart},
		Limit:     pageLimit,
		Offset:    pageOffset,
		OrderDesc: true,
	}
	total64, err := s.store.CountEvents(r.Context(), filter)
	if err != nil {
		s.writeAPIError(w, s.storageError(err))
		return
	}
	events, err := s.store.ListEvents(r.Context(), filter)
	if err != nil {
		s.writeAPIError(w, s.storageError(err))
		return
	}

	items := make([]map[string]any, 0, len(events))
	for _, ev := range events {
		item := make(map[string]any, len(ev.Data)+1)
		for k, v := range ev.Data {
			item[k] = v
		}
		item["start_time"] = ev.Timestamp.UTC().Format(time.RFC3339)
		items = append(items, item)
	}
	if sortKey == "pid" {
		sort.SliceStable(items, func(i, j int) bool {
			pi, _ := asInt(items[i]["pid"])
			pj, _ := asInt(items[j]["pid"])
			return pi < pj
		})
	}

	// SQL already applied LIMIT/OFFSET; do not slice again.
	writeSuccess(w, ensureArray(items),
		paginationMeta(page.limit, page.offset, int(total64)))
}

// handleEvents answers the event history with type/severity filters
// and a from/to time window (§5.5, §6).
func (s *Server) handleEvents(w http.ResponseWriter, r *http.Request) {
	page, apiErr := parsePage(r)
	if apiErr != nil {
		s.writeAPIError(w, apiErr)
		return
	}
	from, to, apiErr := parseTimeWindow(r)
	if apiErr != nil {
		s.writeAPIError(w, apiErr)
		return
	}

	filter := storage.Filter{
		Types:      parseListParam(r, "type"),
		Severities: parseListParam(r, "severity"),
		From:       from,
		To:         to,
		Limit:      page.limit,
		Offset:     page.offset,
		// Newest-first serves the dashboard and matches pagination
		// semantics; the (event_type, timestamp) index covers DESC.
		OrderDesc: true,
	}
	total, err := s.store.CountEvents(r.Context(), filter)
	if err != nil {
		s.writeAPIError(w, s.storageError(err))
		return
	}
	// Limit 0 means an explicitly empty page at the API layer; the
	// storage contract treats 0 as unbounded, so short-circuit here.
	var events []event.Event
	if page.limit > 0 {
		events, err = s.store.ListEvents(r.Context(), filter)
		if err != nil {
			s.writeAPIError(w, s.storageError(err))
			return
		}
	}
	// SQL already applied LIMIT/OFFSET; do not slice again.
	writeSuccess(w, ensureArray(eventsToItems(events)),
		paginationMeta(page.limit, page.offset, int(total)))
}

// handleAlerts answers security alerts with severity/status filters
// (§5.6). The MVP exposes read-only alert access.
func (s *Server) handleAlerts(w http.ResponseWriter, r *http.Request) {
	page, apiErr := parsePage(r)
	if apiErr != nil {
		s.writeAPIError(w, apiErr)
		return
	}

	filter := storage.AlertFilter{
		Severities: parseListParam(r, "severity"),
		Statuses:   parseListParam(r, "status"),
		Limit:      page.limit,
		Offset:     page.offset,
	}
	total, err := s.store.CountAlerts(r.Context(), filter)
	if err != nil {
		s.writeAPIError(w, s.storageError(err))
		return
	}
	alerts, err := s.store.ListAlerts(r.Context(), filter)
	if err != nil {
		s.writeAPIError(w, s.storageError(err))
		return
	}

	// SQL already applied LIMIT/OFFSET; do not slice again.
	writeSuccess(w, ensureArray(alertsToItems(alerts)),
		paginationMeta(page.limit, page.offset, int(total)))
}

// handleNetwork answers the latest network.interface.stats event
// mapped to the interface object of §5.7; no sample yields an empty
// array, never null.
func (s *Server) handleNetwork(w http.ResponseWriter, r *http.Request) {
	events, err := s.store.ListEvents(r.Context(), storage.Filter{
		Types:     []string{typeNetworkStats},
		Limit:     1,
		OrderDesc: true,
	})
	if err != nil {
		s.writeAPIError(w, s.storageError(err))
		return
	}

	items := []map[string]any{}
	if len(events) > 0 {
		// OrderDesc: the newest reading is first. Each event carries
		// exactly one interface's counters.
		latest := events[0]
		item := map[string]any{"available": true}
		for key, out := range map[string]string{
			"iface":    "interface",
			"rx_bytes": "rx_bytes",
			"tx_bytes": "tx_bytes",
			"rx_rate":  "rx_bytes_per_second",
			"tx_rate":  "tx_bytes_per_second",
		} {
			if v, ok := latest.Data[key]; ok {
				item[out] = v
			}
		}
		item["timestamp"] = latest.Timestamp.UTC().Format(time.RFC3339)
		items = append(items, item)
	}
	writeSuccess(w, items, nowMeta())
}

// eventItem mirrors event.Event's JSON tags, which already match the
// §5.5 response shape (id, timestamp, event_type, severity, source,
// host_id, data).

// ensureArray guarantees an empty page serializes as [] and never as
// null. Used by SQL-paged endpoints (the storage layer already applied
// LIMIT/OFFSET, so page.slice must not slice again).
func ensureArray[T any](items []T) []T {
	if items == nil {
		return []T{}
	}
	return items
}

type eventItem = event.Event

// eventsToItems normalizes timestamps to UTC for output.
func eventsToItems(events []event.Event) []eventItem {
	items := make([]eventItem, 0, len(events))
	for _, ev := range events {
		ev.Timestamp = ev.Timestamp.UTC()
		items = append(items, ev)
	}
	return items
}

// alertItem is the alert projection. The storage schema has no
// event_id/title columns, so the response carries the stored fields
// (message, evidence) instead of the §5.6 illustrative names.
type alertItem struct {
	ID        string         `json:"id"`
	Timestamp string         `json:"timestamp"`
	Type      string         `json:"event_type"`
	Severity  string         `json:"severity"`
	Status    string         `json:"status"`
	Message   string         `json:"message"`
	Evidence  map[string]any `json:"evidence"`
}

// alertsToItems projects storage alerts to response items in UTC.
func alertsToItems(alerts []storage.Alert) []alertItem {
	items := make([]alertItem, 0, len(alerts))
	for _, a := range alerts {
		items = append(items, alertItem{
			ID:        a.ID,
			Timestamp: a.Timestamp.UTC().Format(time.RFC3339),
			Type:      a.Type,
			Severity:  a.Severity,
			Status:    a.Status,
			Message:   a.Message,
			Evidence:  a.Evidence,
		})
	}
	return items
}

// storageError logs a storage failure with detail and returns the
// client-facing DATABASE_ERROR (the detail never reaches the wire).
func (s *Server) storageError(err error) *apiError {
	s.logger.Error("api: storage error", "err", err)
	return newAPIError(http.StatusInternalServerError, codeDatabaseError, "Database error")
}

// asInt converts JSON-semantics numbers (float64) or Go ints to int64.
func asInt(v any) (int64, bool) {
	switch n := v.(type) {
	case float64:
		return int64(n), true
	case int:
		return int64(n), true
	case int64:
		return n, true
	default:
		return 0, false
	}
}

// readAndroidVersion extracts ro.build.version.release from a build
// properties file (fixed path, read-only, no shell involved).
func readAndroidVersion(path string) string {
	raw, err := os.ReadFile(path)
	if err != nil {
		return ""
	}
	for _, line := range strings.Split(string(raw), "\n") {
		if key, val, ok := strings.Cut(line, "="); ok &&
			strings.TrimSpace(key) == "ro.build.version.release" {
			return strings.TrimSpace(val)
		}
	}
	return ""
}

// procUptimeSeconds reads the device uptime from /proc/uptime
// (world-readable; no root needed).
func procUptimeSeconds(path string) (int64, bool) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return 0, false
	}
	// Format: "<uptime_seconds> <idle_seconds>".
	up, _, _ := strings.Cut(strings.TrimSpace(string(raw)), " ")
	seconds, err := strconv.ParseFloat(up, 64)
	if err != nil || seconds < 0 {
		return 0, false
	}
	return int64(seconds), true
}
