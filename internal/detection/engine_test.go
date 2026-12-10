// Unit tests for the detection engine. All tests are hermetic: the
// alert sink is a fake, no database, network or filesystem watcher is
// involved (rules-file tests use t.TempDir()).
package detection

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"android-sysmon/internal/event"
	"android-sysmon/internal/storage"
)

// fakeSink records alerts and can inject insert errors.
type fakeSink struct {
	mu     sync.Mutex
	alerts []storage.Alert
	err    error
}

func (f *fakeSink) InsertAlert(_ context.Context, a storage.Alert) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.err != nil {
		return f.err
	}
	f.alerts = append(f.alerts, a)
	return nil
}

func (f *fakeSink) count() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.alerts)
}

func (f *fakeSink) all() []storage.Alert {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]storage.Alert(nil), f.alerts...)
}

// metricsEvent builds a host.metrics event like the JSON round-trip
// through the pipeline would deliver it (numbers as float64).
func metricsEvent(data map[string]any) event.Event {
	return event.Event{
		ID:        event.NewID(),
		Timestamp: time.Now(),
		Type:      event.TypeHostMetrics,
		Severity:  event.SeverityInfo,
		Source:    "host",
		HostID:    "device-1",
		Data:      data,
	}
}

// fileEvent builds a file.modified event.
func fileEvent(data map[string]any) event.Event {
	return event.Event{
		ID:        event.NewID(),
		Timestamp: time.Now(),
		Type:      event.TypeFileModified,
		Severity:  event.SeverityLow,
		Source:    "filesystem",
		HostID:    "device-1",
		Data:      data,
	}
}

// processEvent builds a process.started event.
func processEvent(data map[string]any) event.Event {
	return event.Event{
		ID:        event.NewID(),
		Timestamp: time.Now(),
		Type:      event.TypeProcessStarted,
		Severity:  event.SeverityInfo,
		Source:    "process",
		HostID:    "device-1",
		Data:      data,
	}
}

// resourceRules returns an enabled CPU rule with the given parameters
// (memory stays enabled but is never fed by these tests unless noted).
func resourceRules(threshold, critical float64, streak, cooldown int) *Rules {
	r := DefaultRules()
	r.Resource.CPU = ResourceRule{
		Enabled:      true,
		ThresholdPct: threshold,
		CriticalPct:  critical,
		Streak:       streak,
		Cooldown:     cooldown,
	}
	return r
}

func TestFileIntegrityViolationEmitsEventAndAlert(t *testing.T) {
	sink := &fakeSink{}
	e := New(DefaultRules(), sink, nil)

	ev := fileEvent(map[string]any{
		"path":           "/data/data/com.termux/files/home/config",
		"sha256":         "deadbeef",
		"size":           float64(1024),
		"mtime_unix":     float64(1699000000),
		"baseline_match": false,
	})
	derived := e.Evaluate(context.Background(), ev)

	if len(derived) != 1 {
		t.Fatalf("expected 1 derived event, got %d", len(derived))
	}
	d := derived[0]
	if d.Type != event.TypeFileIntegrityChanged {
		t.Errorf("derived type = %q, want %q", d.Type, event.TypeFileIntegrityChanged)
	}
	if d.Severity != event.SeverityHigh {
		t.Errorf("derived severity = %q, want HIGH", d.Severity)
	}
	if d.Source != "detection" {
		t.Errorf("derived source = %q, want detection", d.Source)
	}
	if d.HostID != ev.HostID {
		t.Errorf("derived host_id = %q, want %q", d.HostID, ev.HostID)
	}
	if d.ID == "" || d.ID == ev.ID {
		t.Errorf("derived event must have its own fresh ID, got %q", d.ID)
	}
	if d.Data["path"] != ev.Data["path"] || d.Data["sha256"] != ev.Data["sha256"] || d.Data["size"] != ev.Data["size"] {
		t.Errorf("derived data = %v, want path/sha256/size passed through", d.Data)
	}

	if got := sink.count(); got != 1 {
		t.Fatalf("expected 1 alert, got %d", got)
	}
	a := sink.all()[0]
	if a.Type != event.TypeFileIntegrityChanged || a.Severity != event.SeverityHigh {
		t.Errorf("alert type/severity = %s/%s, want file.integrity.changed/HIGH", a.Type, a.Severity)
	}
	if a.Status != "open" {
		t.Errorf("alert status = %q, want open", a.Status)
	}
	if !a.Timestamp.Equal(ev.Timestamp) {
		t.Errorf("alert timestamp = %v, want event timestamp %v", a.Timestamp, ev.Timestamp)
	}
	if a.ID == "" {
		t.Error("alert ID must not be empty")
	}
	if a.Evidence["event_id"] != ev.ID {
		t.Errorf("alert evidence event_id = %v, want %v", a.Evidence["event_id"], ev.ID)
	}
	if a.Evidence["path"] != ev.Data["path"] || a.Evidence["sha256"] != ev.Data["sha256"] {
		t.Errorf("alert evidence = %v, want path and sha256", a.Evidence)
	}
	if a.Message == "" {
		t.Error("alert message must not be empty")
	}
}

func TestFileIntegrityBaselineMatchIsSilent(t *testing.T) {
	sink := &fakeSink{}
	e := New(DefaultRules(), sink, nil)

	cases := []map[string]any{
		{"baseline_match": true, "path": "/f", "sha256": "aa", "size": float64(1)},
		// baseline_match absent: no comparison happened (e.g. hash
		// skipped), so no violation can be claimed.
		{"path": "/f", "sha256": "aa"},
		// Wrong type for baseline_match must not trip the rule.
		{"baseline_match": "false", "path": "/f"},
	}
	for i, data := range cases {
		if got := e.Evaluate(context.Background(), fileEvent(data)); len(got) != 0 {
			t.Errorf("case %d: expected no derived events, got %d", i, len(got))
		}
	}
	if sink.count() != 0 {
		t.Errorf("expected no alerts, got %d", sink.count())
	}
}

func TestFileIntegrityDisabledRuleIsSilent(t *testing.T) {
	sink := &fakeSink{}
	rules := DefaultRules()
	rules.FileIntegrity.Enabled = false
	e := New(rules, sink, nil)

	ev := fileEvent(map[string]any{"baseline_match": false, "path": "/f"})
	if got := e.Evaluate(context.Background(), ev); len(got) != 0 {
		t.Errorf("expected no derived events, got %d", len(got))
	}
	if sink.count() != 0 {
		t.Errorf("expected no alerts, got %d", sink.count())
	}
}

func TestProcessAllowlistPass(t *testing.T) {
	sink := &fakeSink{}
	rules := DefaultRules()
	rules.Process.Allowlist = []string{"bash", "go"}
	e := New(rules, sink, nil)

	ev := processEvent(map[string]any{"name": "bash", "pid": float64(4242)})
	if got := e.Evaluate(context.Background(), ev); len(got) != 0 {
		t.Errorf("allowlisted process must be silent, got %d derived events", len(got))
	}
	if sink.count() != 0 {
		t.Errorf("expected no alerts, got %d", sink.count())
	}
}

func TestProcessAllowlistViolation(t *testing.T) {
	sink := &fakeSink{}
	rules := DefaultRules()
	rules.Process.Allowlist = []string{"bash", "go"}
	e := New(rules, sink, nil)

	ev := processEvent(map[string]any{"name": "cryptominer", "pid": float64(7)})
	derived := e.Evaluate(context.Background(), ev)

	if len(derived) != 1 {
		t.Fatalf("expected 1 derived event, got %d", len(derived))
	}
	d := derived[0]
	if d.Type != event.TypeProcessAnomaly || d.Severity != event.SeverityMedium {
		t.Errorf("derived = %s/%s, want process.anomaly/MEDIUM", d.Type, d.Severity)
	}
	if d.Source != "detection" || d.HostID != ev.HostID {
		t.Errorf("derived source/host_id = %s/%s, want detection/device-1", d.Source, d.HostID)
	}
	if d.Data["name"] != "cryptominer" || d.Data["pid"] != float64(7) {
		t.Errorf("derived data = %v, want name and pid", d.Data)
	}

	if got := sink.count(); got != 1 {
		t.Fatalf("expected 1 alert, got %d", got)
	}
	a := sink.all()[0]
	if a.Type != event.TypeProcessAnomaly || a.Severity != event.SeverityMedium || a.Status != "open" {
		t.Errorf("alert = %s/%s/%s, want process.anomaly/MEDIUM/open", a.Type, a.Severity, a.Status)
	}
	if a.Evidence["name"] != "cryptominer" || a.Evidence["pid"] != float64(7) {
		t.Errorf("alert evidence = %v, want name and pid", a.Evidence)
	}
}

func TestProcessEmptyAllowlistReportsEverything(t *testing.T) {
	sink := &fakeSink{}
	e := New(DefaultRules(), sink, nil) // default allowlist is empty

	ev := processEvent(map[string]any{"name": "bash"})
	if got := e.Evaluate(context.Background(), ev); len(got) != 1 {
		t.Fatalf("empty allowlist must report every process, got %d events", len(got))
	}
	if sink.count() != 1 {
		t.Errorf("expected 1 alert, got %d", sink.count())
	}
}

func TestProcessNilOrMissingNameIsSafe(t *testing.T) {
	sink := &fakeSink{}
	e := New(DefaultRules(), sink, nil)

	cases := []map[string]any{
		nil,
		{"pid": float64(1)}, // no name
		{"name": ""},        // empty name
		{"name": 42},        // wrong type
	}
	for i, data := range cases {
		ev := processEvent(data)
		ev.Data = data // Data may be nil
		if got := e.Evaluate(context.Background(), ev); len(got) != 0 {
			t.Errorf("case %d: expected no derived events, got %d", i, len(got))
		}
	}
	if sink.count() != 0 {
		t.Errorf("expected no alerts, got %d", sink.count())
	}
}

// feedMetrics evaluates a sequence of cpu_pct values and returns the
// number of alerts after each tick.
func feedMetrics(t *testing.T, e *Engine, sink *fakeSink, values []float64) []int {
	t.Helper()
	counts := make([]int, len(values))
	for i, v := range values {
		e.Evaluate(context.Background(), metricsEvent(map[string]any{"cpu_pct": v}))
		counts[i] = sink.count()
	}
	return counts
}

func TestResourceStreakCooldownAndRecovery(t *testing.T) {
	sink := &fakeSink{}
	// Threshold 90, critical 95, streak 3, cooldown 2.
	e := New(resourceRules(90, 95, 3, 2), sink, nil)

	values := []float64{
		50, // recovery, no state
		91, // streak 1
		91, // streak 2
		91, // streak 3 -> alert 1 (MEDIUM, below critical)
		91, // streak 4, cooldown 1
		91, // streak 5, cooldown 2
		91, // streak 6, cooldown expired -> alert 2
		50, // recovery: streak reset
		91, // streak 1
		91, // streak 2
		91, // streak 3 -> alert 3 (fresh incident)
		96, // streak 4, cooldown 1
		96, // streak 5, cooldown 2
		96, // streak 6 -> alert 4 (HIGH, at critical)
	}
	counts := feedMetrics(t, e, sink, values)

	want := []int{0, 0, 0, 1, 1, 1, 2, 2, 2, 2, 3, 3, 3, 4}
	for i := range want {
		if counts[i] != want[i] {
			t.Fatalf("after tick %d (value %.0f): alerts = %d, want %d (full: %v)",
				i+1, values[i], counts[i], want[i], counts)
		}
	}

	alerts := sink.all()
	for i, sev := range []string{event.SeverityMedium, event.SeverityMedium, event.SeverityMedium, event.SeverityHigh} {
		if alerts[i].Severity != sev {
			t.Errorf("alert %d severity = %s, want %s", i+1, alerts[i].Severity, sev)
		}
		if alerts[i].Type != "resource.anomaly" || alerts[i].Status != "open" {
			t.Errorf("alert %d = %s/%s, want resource.anomaly/open", i+1, alerts[i].Type, alerts[i].Status)
		}
	}
	if got := alerts[0].Evidence["streak"]; got != 3 {
		t.Errorf("alert 1 streak = %v, want 3", got)
	}
	if got := alerts[3].Evidence["value_pct"]; got != float64(96) {
		t.Errorf("alert 4 value_pct = %v, want 96 (float64 after JSON round-trip)", got)
	}
}

func TestResourceStrictlyAboveThreshold(t *testing.T) {
	sink := &fakeSink{}
	// A value exactly at the threshold is NOT a breach ("cpu_pct >
	// threshold"), so no alert ever fires at 90 with threshold 90.
	e := New(resourceRules(90, 95, 3, 10), sink, nil)
	counts := feedMetrics(t, e, sink, []float64{90, 90, 90, 90, 90})
	if counts[len(counts)-1] != 0 {
		t.Errorf("value equal to threshold must not alert, got %d alerts", counts[len(counts)-1])
	}
}

func TestResourceRulesAreIndependent(t *testing.T) {
	sink := &fakeSink{}
	rules := DefaultRules()
	rules.Resource.CPU = ResourceRule{Enabled: true, ThresholdPct: 90, CriticalPct: 95, Streak: 3, Cooldown: 10}
	rules.Resource.Mem = ResourceRule{Enabled: true, ThresholdPct: 90, CriticalPct: 95, Streak: 3, Cooldown: 10}
	e := New(rules, sink, nil)

	ctx := context.Background()
	for i := 0; i < 3; i++ {
		// CPU breaches, memory stays low.
		e.Evaluate(ctx, metricsEvent(map[string]any{"cpu_pct": 91.0, "mem_pct": 40.0}))
	}
	// Then memory breaches on its own streak.
	for i := 0; i < 3; i++ {
		e.Evaluate(ctx, metricsEvent(map[string]any{"cpu_pct": 50.0, "mem_pct": 91.0}))
	}

	if got := sink.count(); got != 2 {
		t.Fatalf("expected one cpu alert and one mem alert, got %d", got)
	}
	alerts := sink.all()
	if alerts[0].Evidence["resource"] != "cpu" {
		t.Errorf("first alert resource = %v, want cpu", alerts[0].Evidence["resource"])
	}
	if alerts[1].Evidence["resource"] != "memory" {
		t.Errorf("second alert resource = %v, want memory", alerts[1].Evidence["resource"])
	}
}

func TestResourceMissingMetricDoesNotAdvanceOrResetStreak(t *testing.T) {
	sink := &fakeSink{}
	e := New(resourceRules(90, 95, 3, 10), sink, nil)

	ctx := context.Background()
	// Two breaching ticks, then ticks without a readable cpu_pct
	// (nil data, missing key, wrong type), then the third breach.
	e.Evaluate(ctx, metricsEvent(map[string]any{"cpu_pct": 91.0}))
	e.Evaluate(ctx, metricsEvent(map[string]any{"cpu_pct": 91.0}))
	e.Evaluate(ctx, metricsEvent(nil))
	e.Evaluate(ctx, metricsEvent(map[string]any{"mem_pct": 99.0}))
	e.Evaluate(ctx, metricsEvent(map[string]any{"cpu_pct": "hot"}))
	e.Evaluate(ctx, metricsEvent(map[string]any{"cpu_pct": 92.0}))

	if got := sink.count(); got != 1 {
		t.Fatalf("missing ticks must be transparent to the streak, got %d alerts", got)
	}
	if got := sink.all()[0].Evidence["streak"]; got != 3 {
		t.Errorf("streak evidence = %v, want 3", got)
	}
}

func TestResourceDisabledRuleIsSilent(t *testing.T) {
	sink := &fakeSink{}
	rules := DefaultRules()
	rules.Resource.CPU.Enabled = false
	rules.Resource.Mem.Enabled = false
	e := New(rules, sink, nil)

	counts := feedMetrics(t, e, sink, []float64{99, 99, 99, 99, 99})
	if counts[len(counts)-1] != 0 {
		t.Errorf("disabled rules must not alert, got %d", counts[len(counts)-1])
	}
}

func TestResourceProducesNoDerivedEvents(t *testing.T) {
	sink := &fakeSink{}
	e := New(resourceRules(90, 95, 3, 10), sink, nil)
	got := e.Evaluate(context.Background(), metricsEvent(map[string]any{"cpu_pct": 99.0}))
	if len(got) != 0 {
		t.Errorf("resource breaches produce alerts only, got %d derived events", len(got))
	}
}

func TestUnknownEventTypeIsIgnored(t *testing.T) {
	sink := &fakeSink{}
	e := New(DefaultRules(), sink, nil)

	ev := event.Event{
		ID: event.NewID(), Timestamp: time.Now(),
		Type: event.TypeNetworkStats, Severity: event.SeverityInfo,
		Source: "network", HostID: "device-1",
		Data: map[string]any{"cpu_pct": 99.0},
	}
	if got := e.Evaluate(context.Background(), ev); len(got) != 0 {
		t.Errorf("unknown/other types must be ignored, got %d events", len(got))
	}
	if sink.count() != 0 {
		t.Errorf("expected no alerts, got %d", sink.count())
	}
}

func TestSinkErrorDoesNotBreakEvaluation(t *testing.T) {
	sink := &fakeSink{err: errors.New("db closed")}
	e := New(DefaultRules(), sink, nil)

	ev := fileEvent(map[string]any{"baseline_match": false, "path": "/f", "sha256": "aa", "size": float64(2)})
	if got := e.Evaluate(context.Background(), ev); len(got) != 1 {
		t.Fatalf("evaluation must still return the derived event, got %d", len(got))
	}
}

func TestNilSinkAndNilRulesAreSafe(t *testing.T) {
	e := New(nil, nil, nil) // defaults, alerts logged and dropped

	ctx := context.Background()
	if got := e.Evaluate(ctx, fileEvent(map[string]any{"baseline_match": false, "path": "/f"})); len(got) != 1 {
		t.Errorf("expected the derived integrity event, got %d", len(got))
	}
	if got := e.Evaluate(ctx, processEvent(map[string]any{"name": "x"})); len(got) != 1 {
		t.Errorf("empty default allowlist reports processes, got %d", len(got))
	}
	if got := e.Evaluate(ctx, metricsEvent(map[string]any{"cpu_pct": 99.0})); len(got) != 0 {
		t.Errorf("resource breach with nil sink must not emit events, got %d", len(got))
	}
}

func TestEngineIsConcurrencySafe(t *testing.T) {
	sink := &fakeSink{}
	e := New(DefaultRules(), sink, nil)

	var wg sync.WaitGroup
	ctx := context.Background()
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for j := 0; j < 50; j++ {
				e.Evaluate(ctx, metricsEvent(map[string]any{"cpu_pct": float64(80 + j%30)}))
				e.Evaluate(ctx, processEvent(map[string]any{"name": "bash"}))
			}
		}()
	}
	wg.Wait()
}

func TestEvaluateZeroValueEventIsSafe(t *testing.T) {
	sink := &fakeSink{}
	e := New(DefaultRules(), sink, nil)
	if got := e.Evaluate(context.Background(), event.Event{}); len(got) != 0 {
		t.Errorf("zero-value event must be ignored, got %d events", len(got))
	}
}
