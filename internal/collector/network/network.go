// Package network implements the network interface statistics
// collector (IMPLEMENTATION_PLAN Milestone 4, TDD §5.3).
//
// It samples RX/TX byte counters for the interface configured on the
// shared Shizuku shell source (rish, TDD §5.6) and emits
// network.interface.stats events carrying the absolute counters plus
// byte-per-second rates computed from the delta between consecutive
// accepted readings (SRS FR-NET-002, FR-NET-003).
//
// Honest Visibility (TDD §9, SRS FR-NET-005): when the shared source
// reports OK=false the tick is skipped without an event and without an
// error — unavailable telemetry is never faked as zero. The first
// accepted reading only establishes the rate baseline; counters that
// move backwards (device reboot or interface replacement) discard the
// baseline instead of producing a bogus negative rate.
package network

import (
	"context"
	"fmt"
	"time"

	"android-sysmon/internal/collector"
	"android-sysmon/internal/event"
	"android-sysmon/internal/shellsource"
)

const (
	// sourceName is the Event.Source value for network events
	// (TDD §4.2).
	sourceName = "network"

	// defaultInterval is the network sampling period when the caller
	// passes a non-positive interval (TDD §10: 10 seconds).
	defaultInterval = 10 * time.Second
)

// ReadingSource supplies one telemetry Reading per tick. The shared
// *shellsource.Source satisfies it; tests inject a fake.
type ReadingSource interface {
	Snapshot(ctx context.Context) shellsource.Reading
}

// Compile-time guarantees: the shared source satisfies ReadingSource
// and the collector satisfies collector.Collector.
var (
	_ ReadingSource       = (*shellsource.Source)(nil)
	_ collector.Collector = (*netCollector)(nil)
)

// baseline is the last accepted reading, kept to compute deltas.
type baseline struct {
	iface string
	at    time.Time
	rx    uint64
	tx    uint64
}

// netCollector implements collector.Collector for network telemetry.
// Collect is called synchronically on one goroutine (collector
// contract), so the baseline needs no extra synchronization.
type netCollector struct {
	src      ReadingSource
	interval time.Duration

	prev *baseline
}

// New returns a network collector sampling src every interval. A
// non-positive interval falls back to the TDD §10 default of 10
// seconds. The shared *shellsource.Source satisfies ReadingSource.
func New(src ReadingSource, interval time.Duration) collector.Collector {
	if interval <= 0 {
		interval = defaultInterval
	}
	return &netCollector{src: src, interval: interval}
}

// Name implements collector.Collector.
func (c *netCollector) Name() string { return sourceName }

// Interval implements collector.Collector.
func (c *netCollector) Interval() time.Duration { return c.interval }

// Collect implements collector.Collector. Ticks that cannot produce a
// meaningful rate are skipped silently (no event, no error): the
// reading is unavailable, it is the first observation, the interface
// changed, a counter moved backwards, or the clock did not advance
// between accepted readings. The agent logs collector results, so a
// skipped tick is never lost without trace.
func (c *netCollector) Collect(ctx context.Context) ([]event.Event, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if c.src == nil {
		return nil, fmt.Errorf("network: nil reading source")
	}

	r := c.src.Snapshot(ctx)
	if !r.OK {
		// Telemetry unavailable: skip the tick entirely and keep the
		// existing baseline, so the next rate spans the gap once the
		// source recovers (Honest Visibility, TDD §9).
		return nil, nil
	}

	cur := baseline{iface: r.Iface, at: r.At, rx: r.Rx, tx: r.Tx}
	prev := c.prev
	c.prev = &cur

	switch {
	case prev == nil:
		// First accepted reading: baseline only, no event.
		return nil, nil
	case r.Iface != prev.iface:
		// Interface changed: the new counters belong to a different
		// device and are not comparable with the previous reading.
		return nil, nil
	case r.Rx < prev.rx || r.Tx < prev.tx:
		// Counters went backwards (reboot or interface reset):
		// re-baseline and skip one tick instead of emitting a bogus
		// negative rate.
		return nil, nil
	}

	deltaSec := r.At.Sub(prev.at).Seconds()
	if deltaSec <= 0 {
		// The clock did not advance between accepted readings: no
		// meaningful rate is computable.
		return nil, nil
	}

	return []event.Event{event.New(event.TypeNetworkStats, event.SeverityInfo, sourceName, map[string]any{
		"iface":    r.Iface,
		"rx_rate":  float64(r.Rx-prev.rx) / deltaSec,
		"tx_rate":  float64(r.Tx-prev.tx) / deltaSec,
		"rx_bytes": r.Rx,
		"tx_bytes": r.Tx,
	})}, nil
}
