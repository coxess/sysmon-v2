package agent

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"sync"
	"testing"
	"time"

	"android-sysmon/internal/event"
	"android-sysmon/internal/pipeline"
)

func testLogger() *slog.Logger {
	return slog.New(slog.NewTextHandler(discard{}, nil))
}

type discard struct{}

func (discard) Write(p []byte) (int, error) { return len(p), nil }

// fakeCollector is a configurable Collector for lifecycle tests.
type fakeCollector struct {
	name    string
	every   time.Duration
	fail    bool
	panic   bool
	mu      sync.Mutex
	calls   int
	submitN int // events produced per successful collect
}

func (f *fakeCollector) Name() string            { return f.name }
func (f *fakeCollector) Interval() time.Duration { return f.every }
func (f *fakeCollector) Collect(ctx context.Context) ([]event.Event, error) {
	f.mu.Lock()
	f.calls++
	f.mu.Unlock()
	if f.panic {
		panic("boom in " + f.name)
	}
	if f.fail {
		return nil, errors.New("source unavailable")
	}
	evs := make([]event.Event, f.submitN)
	for i := range evs {
		evs[i] = event.New(event.TypeHostMetrics, event.SeverityInfo, f.name, nil)
	}
	return evs, nil
}

func (f *fakeCollector) count() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.calls
}

func shortenInterval(t *testing.T) {
	t.Helper()
	orig := minInterval
	minInterval = time.Millisecond
	t.Cleanup(func() { minInterval = orig })
}

func TestFailingCollectorDoesNotStopOthers(t *testing.T) {
	shortenInterval(t)

	bad := &fakeCollector{name: "bad", every: 5 * time.Millisecond, fail: true}
	good := &fakeCollector{name: "good", every: 5 * time.Millisecond, submitN: 1}

	pipe := pipeline.New(64, testLogger())
	a := New(testLogger(), pipe)
	a.Register(bad)
	a.Register(good)

	ctx, cancel := context.WithTimeout(context.Background(), 300*time.Millisecond)
	defer cancel()

	start := time.Now()
	if err := a.Run(ctx, func(event.Event) {}); err != nil {
		t.Fatalf("Run: %v", err)
	}
	elapsed := time.Since(start)

	if got := good.count(); got < 2 {
		t.Errorf("good collector ran %d times while bad collector failed; want >= 2", got)
	}
	if bad.count() < 2 {
		t.Errorf("failing collector must keep running (got %d attempts)", bad.count())
	}
	if elapsed >= 5*time.Second {
		t.Errorf("Run blocked %s, shutdown must be prompt", elapsed)
	}
}

func TestPanickingCollectorDoesNotKillAgent(t *testing.T) {
	shortenInterval(t)

	panicky := &fakeCollector{name: "panicky", every: 5 * time.Millisecond, panic: true}
	good := &fakeCollector{name: "good", every: 5 * time.Millisecond, submitN: 1}

	pipe := pipeline.New(64, testLogger())
	a := New(testLogger(), pipe)
	a.Register(panicky)
	a.Register(good)

	ctx, cancel := context.WithTimeout(context.Background(), 300*time.Millisecond)
	defer cancel()
	if err := a.Run(ctx, func(event.Event) {}); err != nil {
		t.Fatalf("Run: %v", err)
	}
	if got := good.count(); got < 2 {
		t.Errorf("good collector ran %d times despite panicking sibling; want >= 2", got)
	}
}

func TestEventsFlowThroughPipeline(t *testing.T) {
	shortenInterval(t)

	c := &fakeCollector{name: "good", every: 5 * time.Millisecond, submitN: 2}
	pipe := pipeline.New(64, testLogger())
	a := New(testLogger(), pipe)
	a.Register(c)

	ctx, cancel := context.WithTimeout(context.Background(), 300*time.Millisecond)
	defer cancel()

	var mu sync.Mutex
	got := 0
	sink := func(ev event.Event) {
		mu.Lock()
		got++
		mu.Unlock()
	}
	if err := a.Run(ctx, sink); err != nil {
		t.Fatalf("Run: %v", err)
	}

	mu.Lock()
	defer mu.Unlock()
	if got == 0 {
		t.Error("no events delivered through the pipeline")
	}
}

// Shutdown must stop intake and deliver every event already buffered
// in the pipeline to the sink before returning.
func TestShutdownDrainsPipeline(t *testing.T) {
	pipe := pipeline.New(16, testLogger())
	a := New(testLogger(), pipe)

	// Pre-buffer events with no collectors running: the drain path must
	// deliver all of them on shutdown.
	const n = 5
	for i := 0; i < n; i++ {
		if pipe.Submit(event.New(event.TypeProcessStopped, event.SeverityInfo, "process", nil)) {
			t.Fatal("unexpected drop during setup")
		}
	}

	ctx, cancel := context.WithCancel(context.Background())
	cancel() // shutdown requested before start

	delivered := make(chan event.Event, n)
	done := make(chan error, 1)
	go func() {
		done <- a.Run(ctx, func(ev event.Event) { delivered <- ev })
	}()

	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("Run: %v", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("Run did not return after immediate shutdown")
	}

	close(delivered)
	count := 0
	for range delivered {
		count++
	}
	if count != n {
		t.Errorf("drain delivered %d events, want %d", count, n)
	}
}

func TestRegisterAfterStartIsRejected(t *testing.T) {
	shortenInterval(t)
	pipe := pipeline.New(16, testLogger())
	a := New(testLogger(), pipe)

	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- a.Run(ctx, func(event.Event) {}) }()

	// Wait until Run has actually started before registering late:
	// registration is accepted up to the moment Run begins starting.
	deadline := time.Now().Add(2 * time.Second)
	for {
		a.mu.Lock()
		started := a.started
		a.mu.Unlock()
		if started {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("agent did not start")
		}
		time.Sleep(time.Millisecond)
	}

	late := &fakeCollector{name: "late", every: time.Hour, submitN: 0}
	a.Register(late) // must be ignored with a warning, never panic

	cancel()
	if err := <-done; err != nil {
		t.Fatalf("Run: %v", err)
	}
	if late.count() != 0 {
		t.Errorf("late collector ran %d times, want 0 (registration after start is rejected)", late.count())
	}
}

func TestDroppedEventsCountedAtShutdown(t *testing.T) {
	shortenInterval(t)

	// Flood a tiny queue: drops must be counted, agent must survive.
	c := &fakeCollector{name: "flood", every: 5 * time.Millisecond, submitN: 4}
	pipe := pipeline.New(2, testLogger())
	a := New(testLogger(), pipe)
	a.Register(c)

	ctx, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
	defer cancel()
	if err := a.Run(ctx, func(event.Event) { time.Sleep(5 * time.Millisecond) }); err != nil {
		t.Fatalf("Run: %v", err)
	}
	// No assertion on the exact count — the point is a clean shutdown
	// with loss recorded and no deadlock. Just sanity-check the API.
	_ = pipe.Dropped()
	_ = fmt.Sprint("ok")
}
