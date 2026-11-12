package android

import (
	"context"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	"android-sysmon/internal/collector"
	"android-sysmon/internal/event"
)

// okPayload is a `termux-battery-status` payload in the exact shape
// observed on the target device (Android 12 / Termux:API).
const okPayload = `{
  "present": true,
  "technology": "Li-poly",
  "health": "GOOD",
  "plugged": "PLUGGED_AC",
  "status": "CHARGING",
  "temperature": 32.5,
  "voltage": 4205,
  "current": -325000,
  "percentage": 90,
  "level": 90,
  "scale": 100
}`

// runnerStub replays queued results and records every call, keeping
// every test hermetic (no real Termux:API invocation).
type runnerStub struct {
	mu      sync.Mutex
	queue   []runnerResult
	calls   []string
	ctxSeen []context.Context
}

type runnerResult struct {
	raw []byte
	err error
}

func (r *runnerStub) run(ctx context.Context, args []string) ([]byte, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.calls = append(r.calls, strings.Join(args, " "))
	r.ctxSeen = append(r.ctxSeen, ctx)
	if len(r.queue) == 0 {
		return nil, errors.New("fake queue empty")
	}
	res := r.queue[0]
	if len(r.queue) > 1 {
		r.queue = r.queue[1:]
	}
	return res.raw, res.err
}

func (r *runnerStub) callCount() int {
	r.mu.Lock()
	defer r.mu.Unlock()
	return len(r.calls)
}

func newRunnerStub(results ...runnerResult) *runnerStub {
	return &runnerStub{queue: results}
}

// collectOne runs one tick and demands exactly one event.
func collectOne(t *testing.T, c collector.Collector) event.Event {
	t.Helper()
	evs, err := c.Collect(context.Background())
	if err != nil {
		t.Fatalf("Collect returned error: %v", err)
	}
	if len(evs) != 1 {
		t.Fatalf("Collect returned %d events, want exactly 1", len(evs))
	}
	return evs[0]
}

func TestNewDefaults(t *testing.T) {
	c := New("", 0)
	if c.Name() != Name {
		t.Errorf("Name() = %q, want %q", c.Name(), Name)
	}
	if c.Interval() != DefaultInterval {
		t.Errorf("New(\"\",0).Interval() = %v, want %v (TDD §5.5: 60s)", c.Interval(), DefaultInterval)
	}
	if _, ok := c.(collector.Collector); !ok {
		t.Error("New does not satisfy collector.Collector")
	}
	if got := New("custom-battery-cmd", 30*time.Second).Interval(); got != 30*time.Second {
		t.Errorf("explicit interval not honored: %v", got)
	}
}

func TestNewWithRunnerDefaults(t *testing.T) {
	stub := newRunnerStub(runnerResult{raw: []byte(okPayload)})
	c := NewWithRunner(stub.run, 0)
	if c.Interval() != DefaultInterval {
		t.Errorf("Interval() = %v, want %v", c.Interval(), DefaultInterval)
	}
}

func TestCollectEmitsBatteryEvent(t *testing.T) {
	stub := newRunnerStub(runnerResult{raw: []byte(okPayload)})
	ev := collectOne(t, NewWithRunner(stub.run, time.Minute))

	if ev.Type != event.TypeAndroidBattery {
		t.Errorf("Type = %q, want %q", ev.Type, event.TypeAndroidBattery)
	}
	if ev.Severity != event.SeverityInfo {
		t.Errorf("Severity = %q, want %q", ev.Severity, event.SeverityInfo)
	}
	if ev.Source != Name {
		t.Errorf("Source = %q, want %q", ev.Source, Name)
	}
	if ev.ID == "" || ev.Timestamp.IsZero() {
		t.Error("event identity/timestamp missing")
	}

	want := map[string]any{
		"percentage":    90.0,
		"status":        "CHARGING",
		"plugged":       "PLUGGED_AC",
		"health":        "GOOD",
		"temperature_c": 32.5,
		"voltage_mv":    int64(4205),
		"current_ua":    -325000.0,
		"present":       true,
	}
	for k, w := range want {
		if got, ok := ev.Data[k]; !ok {
			t.Errorf("Data missing %q (Data: %v)", k, ev.Data)
		} else if got != w {
			t.Errorf("Data[%q] = %v (%T), want %v (%T)", k, got, got, w, w)
		}
	}
	// technology/level/scale are command extras, not contract keys.
	for _, k := range []string{"technology", "level", "scale", "charge_counter"} {
		if _, ok := ev.Data[k]; ok {
			t.Errorf("Data must NOT contain extra key %q", k)
		}
	}
	if stub.callCount() != 1 {
		t.Errorf("runner called %d times, want 1", stub.callCount())
	}
}

func TestCollectCommandFailureSkipsEmission(t *testing.T) {
	stub := newRunnerStub(runnerResult{err: errors.New("termux-api: no result")})
	evs, err := NewWithRunner(stub.run, time.Minute).Collect(context.Background())
	if err != nil {
		t.Errorf("failure tick must not surface as error, got %v", err)
	}
	if len(evs) != 0 {
		t.Errorf("failure tick must emit no event, got %d", len(evs))
	}
}

func TestCollectUnparseableOutputSkipsEmission(t *testing.T) {
	stub := newRunnerStub(runnerResult{raw: []byte("<html>gateway timeout</html>")})
	evs, err := NewWithRunner(stub.run, time.Minute).Collect(context.Background())
	if err != nil {
		t.Errorf("unparseable tick must not surface as error, got %v", err)
	}
	if len(evs) != 0 {
		t.Errorf("unparseable tick must emit no event, got %d", len(evs))
	}
}

func TestCollectEmptyOutputSkipsEmission(t *testing.T) {
	stub := newRunnerStub(runnerResult{raw: nil})
	evs, err := NewWithRunner(stub.run, time.Minute).Collect(context.Background())
	if err != nil || len(evs) != 0 {
		t.Errorf("empty output must skip emission, got events=%d err=%v", len(evs), err)
	}
}

func TestCollectHonorsContextCancellation(t *testing.T) {
	stub := newRunnerStub(runnerResult{raw: []byte(okPayload)})
	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	c := NewWithRunner(stub.run, time.Minute)
	if _, err := c.Collect(ctx); err == nil {
		t.Error("canceled context must abort the tick with an error")
	}
	if stub.callCount() != 0 {
		t.Error("runner must not be invoked after cancellation")
	}
}

func TestPartialFieldsAreOmittedNotFaked(t *testing.T) {
	// status/plugged/health/current absent or unusable; temperature
	// and voltage are zero: those keys must be omitted, never zero-
	// faked; percentage/present still render.
	raw := `{"percentage": "77", "present": false}`
	stub := newRunnerStub(runnerResult{raw: []byte(raw)})
	ev := collectOne(t, NewWithRunner(stub.run, time.Minute))

	if got := ev.Data["percentage"]; got != 77.0 {
		t.Errorf("percentage string form not parsed: %v (%T)", got, got)
	}
	if got := ev.Data["present"]; got != false {
		t.Errorf("present = %v, want false", got)
	}
	for _, k := range []string{"status", "plugged", "health", "temperature_c", "voltage_mv", "current_ua"} {
		if _, ok := ev.Data[k]; ok {
			t.Errorf("Data must omit missing key %q (Data: %v)", k, ev.Data)
		}
	}
}

func TestPluggedNumericFormAccepted(t *testing.T) {
	raw := `{"percentage": 50, "plugged": 1, "status": "CHARGING", "present": true}`
	stub := newRunnerStub(runnerResult{raw: []byte(raw)})
	ev := collectOne(t, NewWithRunner(stub.run, time.Minute))
	if got, ok := ev.Data["plugged"].(string); !ok || got != "1" {
		t.Errorf("plugged = %v (%T), want string \"1\"", ev.Data["plugged"], ev.Data["plugged"])
	}
}
