// Package host implements the host metrics collector (TDD §5.1,
// IMPLEMENTATION_PLAN Milestone 2). Every tick it emits exactly one
// host.metrics event (Severity INFO, Source "host") combining:
//
//   - CPU utilization, computed from the cumulative /proc/stat tick
//     delta between two consecutive successful rish readings;
//   - uptime and load averages, taken from the shared rish reading;
//   - memory usage, read directly from /proc/meminfo (world-readable
//     for the Termux UID: MemTotal, MemAvailable);
//   - disk usage, read directly via statfs on /data.
//
// Honest Visibility (TDD §9): a metric that cannot be measured is
// OMITTED from the event Data map — absence marks unavailability and
// no value is ever fabricated (never a zero for a failed read).
// Likewise a partially failing tick still emits the event with the
// keys that could be measured; only when every source of a tick
// fails does Collect return an error, which the agent logs while the
// collector keeps running.
package host

import (
	"context"
	"errors"
	"fmt"
	"math"
	"os"
	"strconv"
	"strings"
	"syscall"
	"time"

	"android-sysmon/internal/collector"
	"android-sysmon/internal/event"
	"android-sysmon/internal/shellsource"
)

// ReadingSource is the slice of the shared Shizuku shell source the
// host collector consumes (TDD §5.6). *shellsource.Source satisfies
// it; tests substitute fakes so unit tests never invoke live rish.
type ReadingSource interface {
	Snapshot(ctx context.Context) shellsource.Reading
}

// Compile-time guarantee that the real shared source plugs in.
var _ ReadingSource = (*shellsource.Source)(nil)

const (
	// Name is the collector identity and the event Source field
	// (TDD §4.2).
	Name = "host"
	// DefaultInterval is the host sampling target (TDD §10: 5s).
	DefaultInterval = 5 * time.Second
	// meminfoPath is world-readable on Android, including for the
	// Termux UID.
	meminfoPath = "/proc/meminfo"
	// diskPath is the accessible data volume reported by statfs.
	diskPath = "/data"
	// gibBytes converts bytes to GiB, matching the MiB convention
	// used for memory (1024-based units throughout).
	gibBytes = 1024.0 * 1024.0 * 1024.0
)

// Collector samples host metrics once per interval. Collect is called
// serially on one agent goroutine (collector.Collector contract), so
// the delta reference state needs no lock; the shared ReadingSource
// it consumes is itself safe for concurrent use.
type Collector struct {
	src      ReadingSource
	interval time.Duration

	// prev/hasPrev hold the last successful rish reading so CPU
	// utilization can be computed from consecutive counter deltas.
	prev    shellsource.Reading
	hasPrev bool

	// Injectable dependencies for hermetic unit tests; New wires
	// the real implementations.
	readMeminfo func() ([]byte, error)
	statfs      func() (syscall.Statfs_t, error)
	now         func() time.Time
}

// Compile-time assertion: *Collector implements collector.Collector.
var _ collector.Collector = (*Collector)(nil)

// New creates the host collector sampling src every interval. A
// non-positive interval falls back to DefaultInterval (5s, TDD §10).
func New(src ReadingSource, interval time.Duration) collector.Collector {
	if interval <= 0 {
		interval = DefaultInterval
	}
	return &Collector{
		src:      src,
		interval: interval,
		readMeminfo: func() ([]byte, error) {
			return os.ReadFile(meminfoPath)
		},
		statfs: defaultStatfs,
		now:    time.Now,
	}
}

// defaultStatfs stats diskPath. statfs needs no elevated privileges,
// so it works from the Termux UID.
func defaultStatfs() (syscall.Statfs_t, error) {
	var st syscall.Statfs_t
	if err := syscall.Statfs(diskPath, &st); err != nil {
		return syscall.Statfs_t{}, err
	}
	return st, nil
}

// Name implements collector.Collector.
func (c *Collector) Name() string { return Name }

// Interval implements collector.Collector.
func (c *Collector) Interval() time.Duration { return c.interval }

// Collect implements collector.Collector: it gathers one host sample
// and returns exactly one host.metrics event. A canceled context
// aborts the tick; a source that fails merely omits its keys (Honest
// Visibility) unless nothing at all could be measured.
func (c *Collector) Collect(ctx context.Context) ([]event.Event, error) {
	if err := ctx.Err(); err != nil {
		return nil, fmt.Errorf("host collector: not sampling, context done: %w", err)
	}

	data := make(map[string]any, 10)
	var errs []error

	// rish-derived metrics: CPU (delta against the previous tick),
	// uptime and load averages.
	reading := c.src.Snapshot(ctx)
	if reading.OK {
		c.collectCPU(reading, data)
		data["uptime_s"] = c.now().Unix() - reading.Btime
		data["load1"] = reading.Load1
		data["load5"] = reading.Load5
		data["load15"] = reading.Load15
	} else {
		// rish failed this tick: the previous reading is NOT
		// replaced, so the next successful tick still spans a
		// valid counter delta.
		errs = append(errs, fmt.Errorf("rish telemetry unavailable: %s", reading.Err))
	}

	// Memory metrics, read directly (no rish involvement).
	if raw, err := c.readMeminfo(); err != nil {
		errs = append(errs, fmt.Errorf("read %s: %w", meminfoPath, err))
	} else if totalKB, availKB, perr := parseMeminfo(raw); perr != nil {
		errs = append(errs, fmt.Errorf("parse %s: %w", meminfoPath, perr))
	} else if availKB > totalKB {
		errs = append(errs, fmt.Errorf("parse %s: MemAvailable %d exceeds MemTotal %d",
			meminfoPath, availKB, totalKB))
	} else {
		usedKB := totalKB - availKB
		data["mem_total_mb"] = round2(float64(totalKB) / 1024.0)
		data["mem_used_mb"] = round2(float64(usedKB) / 1024.0)
		data["mem_pct"] = round2(float64(usedKB) / float64(totalKB) * 100.0)
	}

	// Disk metrics for the accessible data volume.
	st, err := c.statfs()
	switch {
	case err != nil:
		errs = append(errs, fmt.Errorf("statfs %s: %w", diskPath, err))
	case st.Blocks == 0:
		errs = append(errs, fmt.Errorf("statfs %s: zero block count", diskPath))
	case st.Bsize <= 0:
		errs = append(errs, fmt.Errorf("statfs %s: invalid block size %d", diskPath, st.Bsize))
	default:
		used := st.Blocks - st.Bfree
		data["disk_used_pct"] = round2(float64(used) / float64(st.Blocks) * 100.0)
		data["disk_total_gb"] = round2(float64(st.Blocks) * float64(st.Bsize) / gibBytes)
	}

	// Every source failed: report the tick explicitly as failed
	// instead of emitting an empty event. The agent logs the error
	// and this collector keeps running (RISK-005).
	if len(data) == 0 {
		if len(errs) == 0 {
			errs = append(errs, errors.New("host collector: no metric could be sampled"))
		}
		return nil, errors.Join(errs...)
	}

	return []event.Event{
		event.New(event.TypeHostMetrics, event.SeverityInfo, Name, data),
	}, nil
}

// collectCPU computes utilization from the cumulative /proc/stat tick
// delta between the previous successful reading and this one (TDD
// §5.1: busy ticks = Δ(Total-Idle) over ΔTotal). The first successful
// reading is a warm-up that only primes the reference counters, and a
// zero total delta (identical readings, e.g. a shared-source cache
// hit) is skipped instead of divided by zero; in both cases cpu_pct
// is omitted from Data rather than reported as a fake value.
func (c *Collector) collectCPU(r shellsource.Reading, data map[string]any) {
	prev, had := c.prev, c.hasPrev
	c.prev, c.hasPrev = r, true // this OK reading becomes the new reference
	if !had {
		return // warm-up tick: no consecutive pair yet
	}
	if r.Total < prev.Total || r.Idle < prev.Idle {
		// Counters moved backwards (kernel restart or rish
		// reporting from a different boot): the delta is
		// meaningless, so skip and re-baseline on this reading.
		return
	}
	totalDelta := r.Total - prev.Total
	if totalDelta == 0 {
		return // no ticks elapsed between the two samples
	}
	idleDelta := r.Idle - prev.Idle
	if idleDelta > totalDelta {
		return // defensive: nonsensical counters, skip this tick
	}
	busy := totalDelta - idleDelta
	data["cpu_pct"] = round2(float64(busy) / float64(totalDelta) * 100.0)
}

// parseMeminfo extracts MemTotal and MemAvailable (in kB) from the
// content of /proc/meminfo. Both fields must be present — a missing
// field is an error so callers omit the metric instead of reporting a
// fabricated zero. Every other line is ignored.
func parseMeminfo(raw []byte) (totalKB, availKB uint64, err error) {
	var sawTotal, sawAvail bool
	for _, line := range strings.Split(string(raw), "\n") {
		name, value, ok := parseMeminfoLine(line)
		if !ok {
			continue
		}
		switch name {
		case "MemTotal":
			totalKB, sawTotal = value, true
		case "MemAvailable":
			availKB, sawAvail = value, true
		}
	}
	switch {
	case !sawTotal:
		return 0, 0, errors.New("MemTotal not found")
	case !sawAvail:
		return 0, 0, errors.New("MemAvailable not found")
	}
	return totalKB, availKB, nil
}

// parseMeminfoLine parses one "Key:  value kB" line, returning the
// key without its colon and the numeric value; the trailing unit is
// ignored (Android always reports kB).
func parseMeminfoLine(line string) (name string, value uint64, ok bool) {
	fields := strings.Fields(line)
	if len(fields) < 2 {
		return "", 0, false
	}
	v, err := strconv.ParseUint(fields[1], 10, 64)
	if err != nil {
		return "", 0, false
	}
	return strings.TrimSuffix(fields[0], ":"), v, true
}

// round2 keeps reported floats stable and compact in stored events.
func round2(v float64) float64 {
	return math.Round(v*100) / 100
}
