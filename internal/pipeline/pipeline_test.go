package pipeline

import (
	"context"
	"log/slog"
	"testing"
	"time"

	"android-sysmon/internal/event"
)

func testLogger() *slog.Logger {
	// Quiet logger: tests assert behavior, not log output.
	return slog.New(slog.NewTextHandler(discard{}, nil))
}

type discard struct{}

func (discard) Write(p []byte) (int, error) { return len(p), nil }

func TestSubmitNormalizesEvent(t *testing.T) {
	p := New(4, testLogger())
	ev := event.Event{Type: event.TypeHostMetrics, Severity: event.SeverityInfo, Source: "host"}

	if dropped := p.Submit(ev); dropped {
		t.Fatal("valid event reported as dropped")
	}
	if p.Dropped() != 0 {
		t.Errorf("Dropped = %d, want 0", p.Dropped())
	}

	ctx, cancel := context.WithCancel(context.Background())
	var got event.Event
	done := make(chan struct{})
	go func() {
		defer close(done)
		p.Run(ctx, func(e event.Event) { got = e; cancel() })
	}()
	<-done

	if got.ID == "" {
		t.Error("Submit did not fill empty ID")
	}
	if got.Timestamp.IsZero() {
		t.Error("Submit did not fill zero timestamp")
	}
	if now := time.Now(); got.Timestamp.After(now) {
		t.Errorf("timestamp %v in the future", got.Timestamp)
	}
}

func TestSubmitPreservesExistingFields(t *testing.T) {
	p := New(4, testLogger())
	ts := time.Date(2026, 11, 11, 8, 0, 0, 0, time.UTC)
	ev := event.Event{
		ID:        "fixed-id",
		Timestamp: ts,
		Type:      event.TypeProcessAnomaly,
		Severity:  event.SeverityMedium,
	}

	if dropped := p.Submit(ev); dropped {
		t.Fatal("valid event reported as dropped")
	}

	ctx, cancel := context.WithCancel(context.Background())
	var got event.Event
	done := make(chan struct{})
	go func() {
		defer close(done)
		p.Run(ctx, func(e event.Event) { got = e; cancel() })
	}()
	<-done

	if got.ID != "fixed-id" {
		t.Errorf("ID = %q, want preserved %q", got.ID, "fixed-id")
	}
	if !got.Timestamp.Equal(ts) {
		t.Errorf("Timestamp = %v, want preserved %v", got.Timestamp, ts)
	}
}

func TestSubmitRejectsEmptyTypeOrSeverity(t *testing.T) {
	p := New(4, testLogger())

	if dropped := p.Submit(event.Event{Severity: event.SeverityInfo}); !dropped {
		t.Error("event with empty Type must be dropped")
	}
	if dropped := p.Submit(event.Event{Type: event.TypeHostMetrics}); !dropped {
		t.Error("event with empty Severity must be dropped")
	}
	if got := p.Dropped(); got != 2 {
		t.Errorf("Dropped = %d, want 2", got)
	}
}

func TestSubmitDropsWhenQueueFull(t *testing.T) {
	p := New(1, testLogger())
	mk := func(i int) event.Event {
		return event.New(event.TypeHostMetrics, event.SeverityInfo, "host", map[string]any{"n": i})
	}

	if p.Submit(mk(1)) {
		t.Fatal("first submit into empty queue must not drop")
	}
	for i := 2; i <= 10; i++ {
		if !p.Submit(mk(i)) {
			t.Fatalf("submit %d into full queue must drop", i)
		}
	}
	if got := p.Dropped(); got != 9 {
		t.Errorf("Dropped = %d, want 9", got)
	}
}

func TestRunDeliversAllBufferedEvents(t *testing.T) {
	p := New(8, testLogger())
	const n = 5
	for i := 0; i < n; i++ {
		if p.Submit(event.New(event.TypeNetworkStats, event.SeverityInfo, "network", nil)) {
			t.Fatal("unexpected drop")
		}
	}

	ctx, cancel := context.WithCancel(context.Background())
	received := make(chan event.Event, n)
	done := make(chan struct{})
	go func() {
		defer close(done)
		p.Run(ctx, func(e event.Event) { received <- e })
	}()
	cancel() // ctx done → Run delivers buffered events, then drains and exits
	<-done

	close(received)
	count := 0
	for range received {
		count++
	}
	if count != n {
		t.Errorf("Run delivered %d events, want %d", count, n)
	}
}

func TestRunStopsOnCancel(t *testing.T) {
	p := New(8, testLogger())
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		defer close(done)
		p.Run(ctx, func(event.Event) {})
	}()
	cancel()
	select {
	case <-done:
		// ok
	case <-time.After(2 * time.Second):
		t.Fatal("Run did not return after ctx cancellation")
	}
}

func TestNewDefaultCapacity(t *testing.T) {
	p := New(0, nil)
	if cap(p.ch) != defaultQueueSize {
		t.Errorf("cap = %d, want %d", cap(p.ch), defaultQueueSize)
	}
}
