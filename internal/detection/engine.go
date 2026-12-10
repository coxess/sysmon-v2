// Package detection implements the rule-based detection engine from
// Implementation Plan Milestone 7: file integrity changes, process
// allowlist violations and sustained resource breaches. Evaluate
// returns derived events for the integration layer to persist and
// pushes alerts through the AlertSink (persisted into SQLite by
// *storage.Store). The engine only reports — it never terminates
// processes, deletes files or otherwise acts on the system (TDD §9).
package detection

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"sync"

	"android-sysmon/internal/event"
	"android-sysmon/internal/storage"
)

// AlertSink persists alerts. *storage.Store satisfies it; tests use a
// fake. Declared locally so the detection package never depends on
// storage internals beyond the Alert value type.
type AlertSink interface {
	InsertAlert(ctx context.Context, a storage.Alert) error
}

const (
	// sourceValue is the Source stamped on every derived event.
	sourceValue = "detection"

	// alertTypeResourceAnomaly is the alert type for sustained
	// resource breaches. The frozen event vocabulary has no matching
	// event constant, so it lives here.
	alertTypeResourceAnomaly = "resource.anomaly"

	// alertStatusOpen is the initial workflow status of every alert.
	alertStatusOpen = "open"
)

// resourceState is the per-rule breach streak and alert suppression
// counter for one resource rule.
type resourceState struct {
	streak          int
	ticksSinceAlert int
}

// Engine evaluates events against the configured rules. Evaluate is
// normally called from a single consumer goroutine, but state is
// guarded by a mutex so concurrent use stays safe.
type Engine struct {
	mu     sync.Mutex
	rules  Rules
	sink   AlertSink
	logger *slog.Logger

	cpu resourceState
	mem resourceState
}

// New builds an Engine. A nil rules pointer, a nil sink or a nil
// logger is accepted: nil rules become the defaults, a nil sink means
// alerts are logged and dropped, and a nil logger falls back to
// slog.Default().
func New(rules *Rules, sink AlertSink, logger *slog.Logger) *Engine {
	if rules == nil {
		rules = DefaultRules()
	}
	r := *rules
	r.Sanitize()
	if logger == nil {
		logger = slog.Default()
	}
	return &Engine{
		rules:  r,
		sink:   sink,
		logger: logger,

		cpu: resourceState{ticksSinceAlert: r.Resource.CPU.Cooldown},
		mem: resourceState{ticksSinceAlert: r.Resource.Mem.Cooldown},
	}
}

// Evaluate applies the rules to one event. It returns the derived
// events produced by the evaluation (the integration layer persists
// them); alerts are pushed to the sink inside Evaluate. Unknown event
// types and non-matching rules yield no events and no alerts.
func (e *Engine) Evaluate(ctx context.Context, ev event.Event) []event.Event {
	e.mu.Lock()
	defer e.mu.Unlock()

	switch ev.Type {
	case event.TypeFileModified:
		return e.evaluateFileIntegrity(ctx, ev)
	case event.TypeProcessStarted:
		return e.evaluateProcessAnomaly(ctx, ev)
	case event.TypeHostMetrics:
		e.evaluateResourceAnomaly(ctx, ev)
		return nil
	default:
		return nil
	}
}

// evaluateFileIntegrity handles TypeFileModified: a modification whose
// hash no longer matches the baseline raises a HIGH integrity event
// and a HIGH alert.
func (e *Engine) evaluateFileIntegrity(ctx context.Context, ev event.Event) []event.Event {
	if !e.rules.FileIntegrity.Enabled {
		return nil
	}
	matched, ok := dataBool(ev.Data, "baseline_match")
	if !ok || matched {
		// No baseline comparison happened, or the baseline is intact.
		return nil
	}

	// Pass the collected facts through to the derived event verbatim.
	data := map[string]any{}
	evidence := map[string]any{"event_id": ev.ID}
	for _, key := range []string{"path", "sha256", "size"} {
		if v, ok := ev.Data[key]; ok {
			data[key] = v
			evidence[key] = v
		}
	}

	path, _ := dataString(ev.Data, "path")
	sha256, _ := dataString(ev.Data, "sha256")
	message := "file integrity changed: " + path
	if sha256 != "" {
		message += " (sha256 " + sha256 + ")"
	}

	derived := event.New(event.TypeFileIntegrityChanged, event.SeverityHigh, sourceValue, data)
	derived.HostID = ev.HostID

	e.emitAlert(ctx, storage.Alert{
		ID:        event.NewID(),
		Timestamp: ev.Timestamp,
		Type:      event.TypeFileIntegrityChanged,
		Severity:  event.SeverityHigh,
		Status:    alertStatusOpen,
		Message:   message,
		Evidence:  evidence,
	})
	return []event.Event{derived}
}

// evaluateProcessAnomaly handles TypeProcessStarted: a process whose
// name is not in the allowlist raises a MEDIUM anomaly event and a
// MEDIUM alert. An empty allowlist reports every started process.
func (e *Engine) evaluateProcessAnomaly(ctx context.Context, ev event.Event) []event.Event {
	if !e.rules.Process.Enabled {
		return nil
	}
	name, ok := dataString(ev.Data, "name")
	if !ok || name == "" {
		// Nothing to match on; do not guess.
		return nil
	}
	if e.allowlisted(name) {
		return nil
	}

	data := map[string]any{"name": name}
	evidence := map[string]any{"event_id": ev.ID, "name": name}
	if pid, ok := ev.Data["pid"]; ok {
		data["pid"] = pid
		evidence["pid"] = pid
	}

	derived := event.New(event.TypeProcessAnomaly, event.SeverityMedium, sourceValue, data)
	derived.HostID = ev.HostID

	e.emitAlert(ctx, storage.Alert{
		ID:        event.NewID(),
		Timestamp: ev.Timestamp,
		Type:      event.TypeProcessAnomaly,
		Severity:  event.SeverityMedium,
		Status:    alertStatusOpen,
		Message:   fmt.Sprintf("process started outside allowlist: %s", name),
		Evidence:  evidence,
	})
	return []event.Event{derived}
}

// evaluateResourceAnomaly handles TypeHostMetrics. CPU and memory are
// independent rules with independent streak and cooldown state.
// Resource breaches produce alerts only — no derived events.
func (e *Engine) evaluateResourceAnomaly(ctx context.Context, ev event.Event) {
	if value, ok := dataFloat(ev.Data, "cpu_pct"); ok && e.rules.Resource.CPU.Enabled {
		e.updateResource(ctx, ev, &e.cpu, "cpu", value, e.rules.Resource.CPU)
	}
	if value, ok := dataFloat(ev.Data, "mem_pct"); ok && e.rules.Resource.Mem.Enabled {
		e.updateResource(ctx, ev, &e.mem, "memory", value, e.rules.Resource.Mem)
	}
}

// updateResource advances one resource rule's state by one metrics
// tick. A value above the threshold extends the streak and fires an
// alert once the streak requirement is met and the cooldown has
// expired; a value at or below the threshold is a recovery and resets
// the streak. Ticks without a readable value never reach this
// function, so missing data neither advances nor resets the streak.
func (e *Engine) updateResource(ctx context.Context, ev event.Event, st *resourceState,
	label string, value float64, rule ResourceRule) {

	if value > rule.ThresholdPct {
		st.streak++
		if st.streak < rule.Streak || st.ticksSinceAlert < rule.Cooldown {
			st.ticksSinceAlert++
			return
		}
		st.ticksSinceAlert = 0

		severity := event.SeverityMedium
		if value >= rule.CriticalPct {
			severity = event.SeverityHigh
		}
		e.emitAlert(ctx, storage.Alert{
			ID:        event.NewID(),
			Timestamp: ev.Timestamp,
			Type:      alertTypeResourceAnomaly,
			Severity:  severity,
			Status:    alertStatusOpen,
			Message: fmt.Sprintf("%s usage %.1f%% above %.0f%% threshold for %d consecutive ticks",
				label, value, rule.ThresholdPct, st.streak),
			Evidence: map[string]any{
				"event_id":      ev.ID,
				"resource":      label,
				"value_pct":     value,
				"threshold_pct": rule.ThresholdPct,
				"critical_pct":  rule.CriticalPct,
				"streak":        st.streak,
			},
		})
		return
	}

	// Recovery: back at or below the threshold, so the next breach is
	// a fresh incident and may alert as soon as its streak completes.
	st.streak = 0
	st.ticksSinceAlert = rule.Cooldown
}

// allowlisted reports whether name matches an allowlist entry exactly.
func (e *Engine) allowlisted(name string) bool {
	for _, allowed := range e.rules.Process.Allowlist {
		if name == allowed {
			return true
		}
	}
	return false
}

// emitAlert hands the alert to the sink. Sink failures are logged and
// never fail the evaluation: detection keeps working even when
// persistence is temporarily broken.
func (e *Engine) emitAlert(ctx context.Context, a storage.Alert) {
	if e.sink == nil {
		e.logger.Warn("detection: no alert sink configured, alert dropped",
			"alert_id", a.ID, "alert_type", a.Type)
		return
	}
	if err := e.sink.InsertAlert(ctx, a); err != nil {
		e.logger.Error("detection: alert persistence failed",
			"alert_id", a.ID, "alert_type", a.Type, "err", err)
	}
}

// dataBool reads a bool from Data. Missing keys and non-bool values
// report ok=false (JSON round-trips keep bools as bool, but defensive
// parsing keeps the engine safe on malformed events).
func dataBool(data map[string]any, key string) (bool, bool) {
	if data == nil {
		return false, false
	}
	v, ok := data[key].(bool)
	return v, ok
}

// dataString reads a string from Data. Missing keys and non-string
// values report ok=false.
func dataString(data map[string]any, key string) (string, bool) {
	if data == nil {
		return "", false
	}
	v, ok := data[key].(string)
	return v, ok
}

// dataFloat reads a numeric value from Data as float64. JSON
// round-trips decode every number as float64, but collectors running
// in-process may emit other numeric types; all are accepted.
func dataFloat(data map[string]any, key string) (float64, bool) {
	if data == nil {
		return 0, false
	}
	switch v := data[key].(type) {
	case float64:
		return v, true
	case float32:
		return float64(v), true
	case int:
		return float64(v), true
	case int8:
		return float64(v), true
	case int16:
		return float64(v), true
	case int32:
		return float64(v), true
	case int64:
		return float64(v), true
	case uint:
		return float64(v), true
	case uint8:
		return float64(v), true
	case uint16:
		return float64(v), true
	case uint32:
		return float64(v), true
	case uint64:
		return float64(v), true
	case json.Number:
		f, err := v.Float64()
		return f, err == nil
	default:
		return 0, false
	}
}
