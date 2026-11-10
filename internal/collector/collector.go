// Package collector defines the interface implemented by every
// telemetry data source (IMPLEMENTATION_PLAN M1, TDD §4.3 step 1).
package collector

import (
	"context"
	"time"

	"android-sysmon/internal/event"
)

// Collector is a periodic telemetry source. The agent runs each
// Collector on its own goroutine at Interval(); a failing collector is
// logged and keeps running without affecting the others.
//
// Implementations must honor ctx cancellation and return promptly:
// Collect is called synchronously on the collector goroutine, so a
// blocked Collect delays that collector's next sample and delays agent
// shutdown. Errors must be returned as values, never by panicking.
type Collector interface {
	// Name identifies the collector in logs and event Source fields
	// (e.g. "host", "process", "network").
	Name() string
	// Interval is the sampling period. Must be positive.
	Interval() time.Duration
	// Collect gathers one sample of events.
	Collect(ctx context.Context) ([]event.Event, error)
}
