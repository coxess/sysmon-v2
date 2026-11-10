// Package pipeline implements the bounded event pipeline from TDD §4.3:
// collectors produce raw events, the pipeline normalizes and validates
// them, and delivers them to a sink. The queue has a fixed capacity;
// when it is full, events are dropped and the loss is counted so the
// system reports telemetry loss instead of growing without bound
// (RISK-008).
package pipeline

import (
	"context"
	"log/slog"
	"sync/atomic"
	"time"

	"android-sysmon/internal/event"
)

// defaultQueueSize is used when New is called with a non-positive
// capacity.
const defaultQueueSize = 256

// Pipeline is a bounded, non-blocking event queue. It is safe for
// concurrent use: any number of producers may Submit while Run
// consumes.
type Pipeline struct {
	ch      chan event.Event
	logger  *slog.Logger
	dropped atomic.Uint64
}

// New creates a Pipeline with a bounded queue of capacity n.
func New(n int, logger *slog.Logger) *Pipeline {
	if n <= 0 {
		n = defaultQueueSize
	}
	if logger == nil {
		logger = slog.Default()
	}
	return &Pipeline{
		ch:     make(chan event.Event, n),
		logger: logger,
	}
}

// Submit normalizes and validates ev, then enqueues it without
// blocking. It reports whether the event was dropped: drops happen
// when the event is invalid or the queue is full. Every drop is
// counted and observable via Dropped.
func (p *Pipeline) Submit(ev event.Event) (dropped bool) {
	// Normalize: never let an event carry a zero timestamp and always
	// give it an identity.
	if ev.Timestamp.IsZero() {
		ev.Timestamp = time.Now()
	}
	if ev.ID == "" {
		ev.ID = event.NewID()
	}

	// Validate: events without a type or severity are rejected.
	if ev.Type == "" || ev.Severity == "" {
		p.dropped.Add(1)
		p.logger.Warn("event rejected", "reason", "missing type or severity",
			"event_type", ev.Type, "severity", ev.Severity, "source", ev.Source)
		return true
	}

	select {
	case p.ch <- ev:
		return false
	default:
		p.dropped.Add(1)
		p.logger.Warn("event dropped: queue full", "event_type", ev.Type,
			"source", ev.Source, "dropped_total", p.Dropped())
		return true
	}
}

// Dropped returns the total number of events dropped so far (invalid
// events plus queue-full drops).
func (p *Pipeline) Dropped() uint64 {
	return p.dropped.Load()
}

// Run consumes events until ctx is done, delivering each to sink. On
// ctx cancellation it stops intake from new events naturally (the
// channel still holds buffered events), drains every event already
// buffered, delivers them to sink, and returns. Run must be called
// exactly once, from its own goroutine or the main goroutine.
func (p *Pipeline) Run(ctx context.Context, sink func(event.Event)) {
	if sink == nil {
		sink = func(event.Event) {}
	}
	for {
		select {
		case ev := <-p.ch:
			sink(ev)
		case <-ctx.Done():
			// Graceful shutdown: drain whatever producers already
			// enqueued before stopping.
			for {
				select {
				case ev := <-p.ch:
					sink(ev)
				default:
					return
				}
			}
		}
	}
}
