package host

import (
	"context"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"android-sysmon/internal/collector"
	"android-sysmon/internal/event"
	"android-sysmon/internal/shellsource"
)

// fixtureTime is the injected clock: 60s after fixtureBoot.
var fixtureTime = time.Unix(1731300060, 0)

const fixtureBoot = int64(1731300000)

// fakeSource replays queued readings (the last one repeats) and never
// invokes rish, keeping every test hermetic.
type fakeSource struct {
	mu    sync.Mutex
	queue []shellsource.Reading
	calls int
}

func (f *fakeSource) Snapshot(ctx context.Context) shellsource.Reading {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls++
	if len(f.queue) == 0 {
		return shellsource.Reading{At: time.Now(), OK: false, Err: "fake queue empty"}
	}
	r := f.queue[0]
	if len(f.queue) > 1 {
		f.queue = f.queue[1:]
	}
	return r
}

// failReading is a rish reading reporting telemetry unavailable.
var failReading = shellsource.Reading{At: time.Now(), OK: false, Err: "cpu line not found in rish output"}

// okReading builds a successful rish reading with CPU counters, boot
// time and load averages.
func okReading(total, idle uint64) shellsource.Reading {
	return shellsource.Reading{
		At: time.Now(), OK: true,
		Idle: idle, Total: total,
		Load1: 0.52, Load5: 0.58, Load15: 0.60,
		Btime: fixtureBoot,
	}
}

const meminfoFixture = "MemTotal:        7824876 kB\n" +
	"MemFree:          512000 kB\n" +
	"MemAvailable:    3141592 kB\n" +
	"Buffers:          100000 kB\n" +
	"Cached:          1900000 kB\n" +
	"SwapCached:            0 kB\n"

// meminfoWithoutAvail simulates an ancient kernel lacking MemAvailable.
const meminfoWithoutAvail = "MemTotal:        7824876 kB\n" +
	"MemFree:          512000 kB\n" +
	"Buffers:          100000 kB\n"

// availExceedsTotal exercises the semantic guard against underflow.
const meminfoAvailExceedsTotal = "MemTotal:        1000 kB\n" +
	"MemAvailable:    2000 kB\n"

// statfsFixture injects a fixed /data statfs result: 40 GiB volume,
// 30 GiB used (75%).
func statfsFixture() func() (syscall.Statfs_t, error) {
	st := syscall.Statfs_t{Blocks: 10240000, Bfree: 2560000, Bavail: 3072000, Bsize: 4096}
	return func() (syscall.Statfs_t, error) { return st, nil }
}

func meminfoFixtureReader() (func() ([]byte, error), error) {
	return func() ([]byte, error) { return []byte(meminfoFixture), nil }, nil
}

// newTestCollector builds a collector with hermetic substitutes for
// every environment dependency (meminfo, statfs, clock).
func newTestCollector(src ReadingSource) *Collector {
	memReader, _ := meminfoFixtureReader()
	c := New(src, DefaultInterval).(*Collector)
	c.readMeminfo = memReader
	c.statfs = statfsFixture()
	c.now = func() time.Time { return fixtureTime }
	return c
}

// collectOne runs one tick and demands exactly one event.
func collectOne(t *testing.T, c *Collector) event.Event {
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

// wantKeys asserts a set of keys is present/absent in Data.
func wantKeys(t *testing.T, data map[string]any, present, absent []string) {
	t.Helper()
	for _, k := range present {
		if _, ok := data[k]; !ok {
			t.Errorf("Data missing expected key %q (Data: %v)", k, data)
		}
	}
	for _, k := range absent {
		if v, ok := data[k]; ok {
			t.Errorf("Data must NOT contain key %q, got %v (Data: %v)", k, v, data)
		}
	}
}

// TestInterfaceShape pins the constructor contract: New returns a
// collector.Collector named "host" honoring the requested interval,
// with a non-positive interval falling back to the 5s target (TDD §10).
func TestInterfaceShape(t *testing.T) {
	var _ collector.Collector = New(nil, time.Second) // compiles as the interface
	var _ ReadingSource = (*shellsource.Source)(nil)  // real source plugs in

	src := &fakeSource{}
	if got := New(src, 0).Interval(); got != DefaultInterval {
		t.Errorf("New(src, 0).Interval() = %v, want %v", got, DefaultInterval)
	}
	if got := New(src, -1).Interval(); got != DefaultInterval {
		t.Errorf("New(src, -1).Interval() = %v, want %v", got, DefaultInterval)
	}
	if got := New(src, 7*time.Second).Interval(); got != 7*time.Second {
		t.Errorf("New(src, 7s).Interval() = %v, want 7s", got)
	}
	if got := New(src, time.Second).Name(); got != "host" {
		t.Errorf("Name() = %q, want %q", got, "host")
	}
}

// TestEventEnvelope checks the universal schema fields (TDD §4.1/§4.2):
// one host.metrics event per tick, Severity INFO, Source "host",
// fresh ID and timestamp.
func TestEventEnvelope(t *testing.T) {
	c := newTestCollector(&fakeSource{queue: []shellsource.Reading{okReading(1000, 800)}})
	ev := collectOne(t, c)

	if ev.Type != event.TypeHostMetrics {
		t.Errorf("Type = %q, want %q", ev.Type, event.TypeHostMetrics)
	}
	if ev.Severity != event.SeverityInfo {
		t.Errorf("Severity = %q, want %q", ev.Severity, event.SeverityInfo)
	}
	if ev.Source != "host" {
		t.Errorf("Source = %q, want %q", ev.Source, "host")
	}
	if len(ev.ID) != 32 {
		t.Errorf("ID = %q, want 32 hex chars", ev.ID)
	}
	if ev.Timestamp.IsZero() {
		t.Error("Timestamp must not be zero")
	}
	if ev.Data == nil {
		t.Fatal("Data must not be nil")
	}
}

// TestWarmUpFirstTickOmitsCPUOnly verifies the first successful
// reading only primes the CPU delta reference: the tick still emits
// uptime and load (available from that reading) plus memory/disk.
func TestWarmUpFirstTickOmitsCPUOnly(t *testing.T) {
	c := newTestCollector(&fakeSource{queue: []shellsource.Reading{okReading(1000, 800)}})
	data := collectOne(t, c).Data

	wantKeys(t, data,
		[]string{"uptime_s", "load1", "load5", "load15",
			"mem_total_mb", "mem_used_mb", "mem_pct",
			"disk_used_pct", "disk_total_gb"},
		[]string{"cpu_pct"})

	if got := data["uptime_s"].(int64); got != 60 {
		t.Errorf("uptime_s = %d, want 60 (now-boot)", got)
	}
	if got := data["load1"].(float64); got != 0.52 {
		t.Errorf("load1 = %v, want 0.52", got)
	}
}

// TestCPUUtilizationSecondTick verifies the FR-HOST-002 delta
// computation: busy ticks Δ(Total-Idle) over ΔTotal = 50%.
func TestCPUUtilizationSecondTick(t *testing.T) {
	src := &fakeSource{queue: []shellsource.Reading{
		okReading(1000, 800),
		okReading(1100, 850),
	}}
	c := newTestCollector(src)

	first := collectOne(t, c).Data
	if _, ok := first["cpu_pct"]; ok {
		t.Errorf("first tick must omit cpu_pct, got %v", first["cpu_pct"])
	}

	second := collectOne(t, c).Data
	got, ok := second["cpu_pct"].(float64)
	if !ok {
		t.Fatalf("second tick missing cpu_pct (Data: %v)", second)
	}
	if got != 50.0 {
		t.Errorf("cpu_pct = %v, want 50.0", got)
	}
}

// TestZeroTotalDeltaSkipsCPU verifies that identical consecutive
// counters (shared-cache hit) skip cpu_pct instead of dividing by
// zero, while the rest of the event is still emitted.
func TestZeroTotalDeltaSkipsCPU(t *testing.T) {
	src := &fakeSource{queue: []shellsource.Reading{
		okReading(1000, 800),
		okReading(1000, 800),
	}}
	c := newTestCollector(src)

	collectOne(t, c)
	second := collectOne(t, c).Data
	wantKeys(t, second,
		[]string{"mem_total_mb", "disk_used_pct"},
		[]string{"cpu_pct"})
}

// TestFailedReadingDoesNotResetReference verifies that a failed rish
// tick neither emits rish-derived keys nor corrupts the CPU reference:
// the next successful tick computes its delta against the last OK
// reading (1000,800)→(1300,900) = 66.67%.
func TestFailedReadingDoesNotResetReference(t *testing.T) {
	src := &fakeSource{queue: []shellsource.Reading{
		okReading(1000, 800),
		failReading,
		okReading(1300, 900),
	}}
	c := newTestCollector(src)

	collectOne(t, c) // warm-up

	failed := collectOne(t, c).Data
	wantKeys(t, failed,
		[]string{"mem_total_mb", "mem_pct", "disk_used_pct", "disk_total_gb"},
		[]string{"cpu_pct", "uptime_s", "load1", "load5", "load15"})

	third := collectOne(t, c).Data
	got, ok := third["cpu_pct"].(float64)
	if !ok {
		t.Fatalf("third tick missing cpu_pct (Data: %v)", third)
	}
	if got != 66.67 {
		t.Errorf("cpu_pct = %v, want 66.67", got)
	}
}

// TestReadingNotOKOmitsRishKeys pins Honest Visibility for rish
// telemetry: absence, never zeros, while directly-readable memory and
// disk metrics are still reported.
func TestReadingNotOKOmitsRishKeysKeepsMemDisk(t *testing.T) {
	c := newTestCollector(&fakeSource{queue: []shellsource.Reading{failReading}})
	data := collectOne(t, c).Data

	wantKeys(t, data,
		[]string{"mem_total_mb", "mem_used_mb", "mem_pct", "disk_used_pct", "disk_total_gb"},
		[]string{"cpu_pct", "uptime_s", "load1", "load5", "load15"})
}

// TestMemoryMetrics verifies the FR-HOST-003 values derived from the
// fixture meminfo: total 7641.48 MB, used 4573.52 MB, 59.85%.
func TestMemoryMetrics(t *testing.T) {
	c := newTestCollector(&fakeSource{queue: []shellsource.Reading{failReading}})
	data := collectOne(t, c).Data

	if got := data["mem_total_mb"].(float64); got != 7641.48 {
		t.Errorf("mem_total_mb = %v, want 7641.48", got)
	}
	if got := data["mem_used_mb"].(float64); got != 4573.52 {
		t.Errorf("mem_used_mb = %v, want 4573.52", got)
	}
	if got := data["mem_pct"].(float64); got != 59.85 {
		t.Errorf("mem_pct = %v, want 59.85", got)
	}
}

// TestMeminfoFailureOmitsMemKeys verifies a failing meminfo read does
// not stop the tick: rish and disk metrics are still emitted.
func TestMeminfoFailureOmitsMemKeys(t *testing.T) {
	src := &fakeSource{queue: []shellsource.Reading{
		okReading(1000, 800), okReading(1100, 850), // warm-up, then delta tick
	}}
	c := newTestCollector(src)
	c.readMeminfo = func() ([]byte, error) { return nil, syscall.EACCES }

	collectOne(t, c) // warm-up
	data := collectOne(t, c).Data
	wantKeys(t, data,
		[]string{"cpu_pct", "uptime_s", "load1", "disk_used_pct", "disk_total_gb"},
		[]string{"mem_total_mb", "mem_used_mb", "mem_pct"})
}

// TestMeminfoMissingMemAvailable verifies a kernel without MemAvailable
// reports memory as unavailable instead of fabricating a value.
func TestMeminfoMissingMemAvailable(t *testing.T) {
	c := newTestCollector(&fakeSource{queue: []shellsource.Reading{failReading}})
	c.readMeminfo = func() ([]byte, error) { return []byte(meminfoWithoutAvail), nil }

	data := collectOne(t, c).Data
	wantKeys(t, data,
		[]string{"disk_used_pct", "disk_total_gb"},
		[]string{"mem_total_mb", "mem_used_mb", "mem_pct"})
}

// TestMeminfoAvailExceedsTotal verifies the underflow guard: such a
// fixture is a parse failure, memory keys are omitted.
func TestMeminfoAvailExceedsTotal(t *testing.T) {
	c := newTestCollector(&fakeSource{queue: []shellsource.Reading{failReading}})
	c.readMeminfo = func() ([]byte, error) { return []byte(meminfoAvailExceedsTotal), nil }

	data := collectOne(t, c).Data
	wantKeys(t, data,
		[]string{"disk_used_pct", "disk_total_gb"},
		[]string{"mem_total_mb", "mem_used_mb", "mem_pct"})
}

// TestDiskMetrics verifies FR-HOST-004 values: 75% used of a 39.06 GB
// volume per the fixture statfs.
func TestDiskMetrics(t *testing.T) {
	c := newTestCollector(&fakeSource{queue: []shellsource.Reading{failReading}})
	data := collectOne(t, c).Data

	if got := data["disk_used_pct"].(float64); got != 75.0 {
		t.Errorf("disk_used_pct = %v, want 75.0", got)
	}
	if got := data["disk_total_gb"].(float64); got != 39.06 {
		t.Errorf("disk_total_gb = %v, want 39.06", got)
	}
}

// TestDiskFailureOmitsDiskKeys verifies a failing statfs does not stop
// the tick and never reports disk zeros.
func TestDiskFailureOmitsDiskKeys(t *testing.T) {
	src := &fakeSource{queue: []shellsource.Reading{
		okReading(1000, 800), okReading(1100, 850), // warm-up, then delta tick
	}}
	c := newTestCollector(src)
	c.statfs = func() (syscall.Statfs_t, error) { return syscall.Statfs_t{}, syscall.ENOENT }

	collectOne(t, c) // warm-up
	data := collectOne(t, c).Data
	wantKeys(t, data,
		[]string{"cpu_pct", "uptime_s", "mem_total_mb", "mem_pct"},
		[]string{"disk_used_pct", "disk_total_gb"})
}

// TestAllSourcesFailReturnsError pins graceful degradation: when
// nothing at all can be measured, Collect reports an error (no empty
// event) so the agent logs the failure and the collector keeps running.
func TestAllSourcesFailReturnsError(t *testing.T) {
	c := newTestCollector(&fakeSource{queue: []shellsource.Reading{failReading}})
	c.readMeminfo = func() ([]byte, error) { return nil, syscall.EACCES }
	c.statfs = func() (syscall.Statfs_t, error) { return syscall.Statfs_t{}, syscall.ENOENT }

	evs, err := c.Collect(context.Background())
	if err == nil {
		t.Fatal("Collect must return an error when no metric could be sampled")
	}
	if !strings.Contains(err.Error(), "rish telemetry unavailable") {
		t.Errorf("error should mention rish unavailability, got: %v", err)
	}
	if len(evs) != 0 {
		t.Errorf("Collect returned %d events on total failure, want 0", len(evs))
	}
}

// TestCanceledContext verifies Collect honors context cancellation and
// returns promptly (collector.Collector contract).
func TestCanceledContext(t *testing.T) {
	c := newTestCollector(&fakeSource{})
	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	evs, err := c.Collect(ctx)
	if err == nil {
		t.Fatal("Collect must fail on a canceled context")
	}
	if len(evs) != 0 {
		t.Errorf("Collect returned %d events on canceled context, want 0", len(evs))
	}
}

// TestParseMeminfo covers the pure parser: correct extraction, junk
// tolerance, and missing-field errors.
func TestParseMeminfo(t *testing.T) {
	total, avail, err := parseMeminfo([]byte(meminfoFixture))
	if err != nil {
		t.Fatalf("parseMeminfo(fixture): %v", err)
	}
	if total != 7824876 || avail != 3141592 {
		t.Errorf("parseMeminfo(fixture) = %d, %d; want 7824876, 3141592", total, avail)
	}

	if _, _, err := parseMeminfo([]byte(" rubbish \n HOSTNAME x\n")); err == nil {
		t.Error("parseMeminfo(junk) must fail when required fields are absent")
	}
}
