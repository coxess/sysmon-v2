package network

import (
	"context"
	"testing"
	"time"

	"android-sysmon/internal/event"
	"android-sysmon/internal/shellsource"
)

// fakeSource replays canned Readings in order; once the script is
// exhausted it keeps returning the final reading. No rish, no /proc,
// no network: fully hermetic.
type fakeSource struct {
	readings []shellsource.Reading
	i        int
}

func (f *fakeSource) Snapshot(ctx context.Context) shellsource.Reading {
	if f.i < len(f.readings) {
		r := f.readings[f.i]
		f.i++
		return r
	}
	return f.readings[len(f.readings)-1]
}

// base is a fixed wall-clock anchor so rates are exact.
var base = time.Date(2026, 11, 11, 8, 0, 0, 0, time.UTC)

func reading(ok bool, at time.Time, iface string, rx, tx uint64) shellsource.Reading {
	return shellsource.Reading{At: at, OK: ok, Err: errFor(ok), Iface: iface, Rx: rx, Tx: tx}
}

func errFor(ok bool) string {
	if ok {
		return ""
	}
	return "interface wlan0 line not found in rish output"
}

func mustNoEvents(t *testing.T, events []event.Event, err error) {
	t.Helper()
	if err != nil {
		t.Fatalf("Collect returned unexpected error: %v", err)
	}
	if len(events) != 0 {
		t.Fatalf("Collect returned %d events, want 0", len(events))
	}
}

// TestNameAndInterval checks the collector metadata contract.
func TestNameAndInterval(t *testing.T) {
	c := New(&fakeSource{}, 10*time.Second)
	if c.Name() != "network" {
		t.Errorf("Name() = %q, want %q", c.Name(), "network")
	}
	if c.Interval() != 10*time.Second {
		t.Errorf("Interval() = %v, want %v", c.Interval(), 10*time.Second)
	}

	// Non-positive intervals fall back to the TDD §10 default (10s).
	for _, in := range []time.Duration{0, -1 * time.Second} {
		if got := New(&fakeSource{}, in).Interval(); got != defaultInterval {
			t.Errorf("New(interval=%v).Interval() = %v, want %v", in, got, defaultInterval)
		}
	}
}

// TestFirstReadingIsBaselineOnly covers the first-tick rule: the very
// first accepted reading establishes the baseline and emits nothing.
func TestFirstReadingIsBaselineOnly(t *testing.T) {
	src := &fakeSource{readings: []shellsource.Reading{
		reading(true, base, "wlan0", 1000, 500),
	}}
	c := New(src, 10*time.Second)

	events, err := c.Collect(context.Background())
	mustNoEvents(t, events, err)
}

// TestNormalDeltaEmitsStats covers a normal second tick: rates are the
// byte deltas divided by the At delta, and the absolute counters are
// carried unchanged.
func TestNormalDeltaEmitsStats(t *testing.T) {
	src := &fakeSource{readings: []shellsource.Reading{
		reading(true, base, "wlan0", 1000, 500),
		reading(true, base.Add(10*time.Second), "wlan0", 6000, 1500),
	}}
	c := New(src, 10*time.Second)
	ctx := context.Background()

	if events, err := c.Collect(ctx); err != nil || len(events) != 0 {
		t.Fatalf("first Collect = (%v, %v), want 0 events", events, err)
	}
	events, err := c.Collect(ctx)
	if err != nil {
		t.Fatalf("Collect returned unexpected error: %v", err)
	}
	if len(events) != 1 {
		t.Fatalf("second Collect returned %d events, want 1", len(events))
	}

	ev := events[0]
	if ev.ID == "" || ev.Timestamp.IsZero() {
		t.Error("event ID/Timestamp not populated by event.New")
	}
	if ev.Type != event.TypeNetworkStats {
		t.Errorf("Type = %q, want %q", ev.Type, event.TypeNetworkStats)
	}
	if ev.Severity != event.SeverityInfo {
		t.Errorf("Severity = %q, want %q", ev.Severity, event.SeverityInfo)
	}
	if ev.Source != "network" {
		t.Errorf("Source = %q, want %q", ev.Source, "network")
	}

	want := map[string]any{
		"iface":    "wlan0",
		"rx_rate":  500.0, // (6000-1000) / 10s
		"tx_rate":  100.0, // (1500-500) / 10s
		"rx_bytes": uint64(6000),
		"tx_bytes": uint64(1500),
	}
	for k, w := range want {
		if got, ok := ev.Data[k]; !ok {
			t.Errorf("Data missing key %q", k)
		} else if got != w {
			t.Errorf("Data[%q] = %v (%T), want %v (%T)", k, got, got, w, w)
		}
	}
}

// TestCounterResetSkipsTick covers backwards counters: the reset tick
// emits nothing and re-baselines, and the following tick emits rates
// computed against the new baseline.
func TestCounterResetSkipsTick(t *testing.T) {
	src := &fakeSource{readings: []shellsource.Reading{
		reading(true, base, "wlan0", 1000, 500),                      // baseline
		reading(true, base.Add(10*time.Second), "wlan0", 6000, 1500), // emit
		reading(true, base.Add(20*time.Second), "wlan0", 5000, 1400), // backwards: skip+reset
		reading(true, base.Add(30*time.Second), "wlan0", 9000, 3000), // emit vs new baseline
	}}
	c := New(src, 10*time.Second)
	ctx := context.Background()

	if events, err := c.Collect(ctx); err != nil || len(events) != 0 {
		t.Fatalf("tick 1 = (%v, %v), want 0 events", events, err)
	}
	if events, err := c.Collect(ctx); err != nil || len(events) != 1 {
		t.Fatalf("tick 2 = (%v, %v), want 1 event", events, err)
	}

	// Tick 3: counters went backwards — must be skipped.
	events, err := c.Collect(ctx)
	if err != nil {
		t.Fatalf("tick 3 returned unexpected error: %v", err)
	}
	if len(events) != 0 {
		t.Fatalf("tick 3 (counter reset) returned %d events, want 0", len(events))
	}

	// Tick 4: rates resume against the reset baseline (5000, 1400).
	events, err = c.Collect(ctx)
	if err != nil {
		t.Fatalf("tick 4 returned unexpected error: %v", err)
	}
	if len(events) != 1 {
		t.Fatalf("tick 4 returned %d events, want 1", len(events))
	}
	if got := events[0].Data["rx_rate"]; got != 400.0 { // (9000-5000)/10
		t.Errorf("rx_rate = %v, want 400.0", got)
	}
	if got := events[0].Data["tx_rate"]; got != 160.0 { // (3000-1400)/10
		t.Errorf("tx_rate = %v, want 160.0", got)
	}
}

// TestUnavailableReadingSkipsTick covers OK=false: the tick is skipped
// without an error and the baseline is kept, so the next emitted rate
// spans the unavailable gap instead of being faked.
func TestUnavailableReadingSkipsTick(t *testing.T) {
	src := &fakeSource{readings: []shellsource.Reading{
		reading(true, base, "wlan0", 1000, 500),                 // baseline
		reading(false, base.Add(10*time.Second), "wlan0", 0, 0), // unavailable
		reading(true, base.Add(20*time.Second), "wlan0", 3000, 1500),
	}}
	c := New(src, 10*time.Second)
	ctx := context.Background()

	if events, err := c.Collect(ctx); err != nil || len(events) != 0 {
		t.Fatalf("tick 1 = (%v, %v), want 0 events", events, err)
	}
	events, err := c.Collect(ctx)
	if err != nil {
		t.Fatalf("tick 2 (unavailable) returned unexpected error: %v", err)
	}
	if len(events) != 0 {
		t.Fatalf("tick 2 (unavailable) returned %d events, want 0", len(events))
	}

	events, err = c.Collect(ctx)
	if err != nil {
		t.Fatalf("tick 3 returned unexpected error: %v", err)
	}
	if len(events) != 1 {
		t.Fatalf("tick 3 returned %d events, want 1", len(events))
	}
	if got := events[0].Data["rx_rate"]; got != 100.0 { // (3000-1000)/20
		t.Errorf("rx_rate = %v, want 100.0 (delta must span the skipped tick)", got)
	}
	if got := events[0].Data["tx_rate"]; got != 50.0 { // (1500-500)/20
		t.Errorf("tx_rate = %v, want 50.0 (delta must span the skipped tick)", got)
	}
}

// TestInterfaceChangeRebaselines covers an interface name change: the
// first reading on the new interface is not comparable with the old
// counters, so it only re-baselines.
func TestInterfaceChangeRebaselines(t *testing.T) {
	src := &fakeSource{readings: []shellsource.Reading{
		reading(true, base, "wlan0", 1000, 500),
		reading(true, base.Add(10*time.Second), "wlan1", 6000, 1500), // iface change: skip
		reading(true, base.Add(20*time.Second), "wlan1", 9000, 3000), // emit vs wlan1 baseline
	}}
	c := New(src, 10*time.Second)
	ctx := context.Background()

	if events, err := c.Collect(ctx); err != nil || len(events) != 0 {
		t.Fatalf("tick 1 = (%v, %v), want 0 events", events, err)
	}
	events, err := c.Collect(ctx)
	if err != nil {
		t.Fatalf("tick 2 (iface change) returned unexpected error: %v", err)
	}
	if len(events) != 0 {
		t.Fatalf("tick 2 (iface change) returned %d events, want 0", len(events))
	}

	events, err = c.Collect(ctx)
	if err != nil {
		t.Fatalf("tick 3 returned unexpected error: %v", err)
	}
	if len(events) != 1 {
		t.Fatalf("tick 3 returned %d events, want 1", len(events))
	}
	if got := events[0].Data["iface"]; got != "wlan1" {
		t.Errorf("iface = %v, want wlan1", got)
	}
	if got := events[0].Data["rx_rate"]; got != 300.0 { // (9000-6000)/10
		t.Errorf("rx_rate = %v, want 300.0", got)
	}
}

// TestNonAdvancingClockSkipsRate covers the division-by-zero guard:
// two accepted readings with the same At produce no event.
func TestNonAdvancingClockSkipsRate(t *testing.T) {
	src := &fakeSource{readings: []shellsource.Reading{
		reading(true, base, "wlan0", 1000, 500),
		reading(true, base, "wlan0", 2000, 1000),                     // same At: skip
		reading(true, base.Add(10*time.Second), "wlan0", 4000, 2000), // emit vs previous
	}}
	c := New(src, 10*time.Second)
	ctx := context.Background()

	if events, err := c.Collect(ctx); err != nil || len(events) != 0 {
		t.Fatalf("tick 1 = (%v, %v), want 0 events", events, err)
	}
	events, err := c.Collect(ctx)
	if err != nil {
		t.Fatalf("tick 2 (same At) returned unexpected error: %v", err)
	}
	if len(events) != 0 {
		t.Fatalf("tick 2 (same At) returned %d events, want 0", len(events))
	}
	if events, err = c.Collect(ctx); err != nil || len(events) != 1 {
		t.Fatalf("tick 3 = (%v, %v), want 1 event", events, err)
	}
}

// TestContextCanceled returns the context error instead of sampling.
func TestContextCanceled(t *testing.T) {
	src := &fakeSource{readings: []shellsource.Reading{
		reading(true, base, "wlan0", 1000, 500),
	}}
	c := New(src, 10*time.Second)

	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := c.Collect(ctx); err == nil {
		t.Fatal("Collect with canceled context returned nil error, want ctx.Err()")
	}
}
