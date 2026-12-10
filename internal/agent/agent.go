// Package agent implements the lifecycle manager that runs collectors
// on their own interval goroutines and feeds the event pipeline
// (IMPLEMENTATION_PLAN M1). Design rules:
//
//   - A failing collector is logged and keeps running; it never takes
//     down other collectors or the agent (graceful degradation, TDD
//     §1.2 rule 5, RISK-005).
//   - Shutdown is context-driven: on ctx cancellation collectors stop,
//     intake stops, and the pipeline is drained before Run returns.
package agent

import (
	"context"
	"fmt"
	"log/slog"
	"runtime/debug"
	"sync"
	"time"

	"android-sysmon/internal/collector"
	"android-sysmon/internal/event"
	"android-sysmon/internal/pipeline"
)

// minInterval is the shortest collector period honored; it protects
// time.NewTicker from a non-positive interval and keeps the serial
// rish source above its practical sampling floor. It is a var so tests
// can shorten it.
var minInterval = time.Second

// Agent manages collector goroutines and the event pipeline.
type Agent struct {
	logger     *slog.Logger
	pipe       *pipeline.Pipeline
	collectors []collector.Collector

	mu      sync.Mutex
	started bool
}

// New creates an Agent that submits events to pipe.
func New(logger *slog.Logger, pipe *pipeline.Pipeline) *Agent {
	if logger == nil {
		logger = slog.Default()
	}
	return &Agent{
		logger: logger,
		pipe:   pipe,
	}
}

// Register adds a collector. Registration must happen before Run;
// collectors registered afterwards are rejected with a warning.
func (a *Agent) Register(c collector.Collector) {
	if c == nil {
		a.logger.Warn("ignored nil collector registration")
		return
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.started {
		a.logger.Warn("ignored collector registration after start", "collector", c.Name())
		return
	}
	a.collectors = append(a.collectors, c)
	a.logger.Info("collector registered", "collector", c.Name(), "interval", c.Interval().String())
}

// Run starts the pipeline and every registered collector and blocks
// until ctx is cancelled. Each collector runs on its own goroutine at
// its own Interval. On shutdown it waits for in-flight Collect calls
// to return, stops intake, drains the pipeline (every buffered event
// is delivered to sink), and logs the dropped-event total.
func (a *Agent) Run(ctx context.Context, sink func(event.Event)) error {
	a.mu.Lock()
	if a.started {
		a.mu.Unlock()
		return fmt.Errorf("agent already started")
	}
	a.started = true
	collectors := make([]collector.Collector, len(a.collectors))
	copy(collectors, a.collectors)
	a.mu.Unlock()

	// The pipeline runs on its own context so that Run can stop intake
	// and drain it only AFTER all collectors have finished.
	pipeCtx, stopPipeline := context.WithCancel(context.Background())
	pipeDone := make(chan struct{})
	go func() {
		defer close(pipeDone)
		a.pipe.Run(pipeCtx, sink)
	}()

	a.logger.Info("agent starting", "collectors", len(collectors))

	var wg sync.WaitGroup
	for _, c := range collectors {
		wg.Add(1)
		go a.runCollector(ctx, &wg, c)
	}

	// Wait for ctx cancellation or... nothing else: collectors run
	// until the process is asked to stop.
	<-ctx.Done()
	a.logger.Info("agent shutting down")

	// Stop collectors and wait for in-flight Collect calls: after this
	// point no new events can be submitted (intake stopped).
	wg.Wait()

	// Drain the pipeline: canceling pipeCtx makes pipeline.Run deliver
	// every buffered event to the sink and return.
	stopPipeline()
	<-pipeDone

	a.logger.Info("agent stopped", "dropped_events", a.pipe.Dropped())
	return nil
}

// runCollector drives one collector on its own ticker. Collection
// failures are logged and skipped; a panic is recovered so one broken
// collector cannot take down the others.
func (a *Agent) runCollector(ctx context.Context, wg *sync.WaitGroup, c collector.Collector) {
	defer wg.Done()

	interval := c.Interval()
	if interval < minInterval {
		a.logger.Warn("collector interval below minimum, clamping", "collector", c.Name(),
			"configured", interval.String(), "effective", minInterval.String())
		interval = minInterval
	}

	ticker := time.NewTicker(interval)
	defer ticker.Stop()

	for {
		a.collectOnce(ctx, c)
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

// collectOnce performs one collection cycle, isolating all failures.
func (a *Agent) collectOnce(ctx context.Context, c collector.Collector) {
	defer func() {
		if r := recover(); r != nil {
			a.logger.Error("collector panicked and keeps running", "collector", c.Name(),
				"panic", fmt.Sprint(r), "stack", string(debug.Stack()))
		}
	}()

	events, err := c.Collect(ctx)
	if err != nil {
		a.logger.Warn("collector failed and keeps running", "collector", c.Name(), "error", err)
		return
	}
	for _, ev := range events {
		if a.pipe.Submit(ev) {
			continue // dropped: invalid or queue full, already counted
		}
		a.logger.Debug("event submitted", "event_type", ev.Type, "collector", c.Name())
	}
}
