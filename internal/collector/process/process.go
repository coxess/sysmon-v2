// Package process implements the process monitoring collector
// (IMPLEMENTATION_PLAN Milestone 3, TDD §5.2). It enumerates the PIDs
// visible to the agent's UID under a /proc root, parses each
// /proc/<pid>/stat and /proc/<pid>/cmdline, and diffs the current
// sample against an in-memory inventory to emit process.started /
// process.stopped events.
//
// Process identity is the pair (pid, starttime_ticks): when the kernel
// hands a PID to a new process, starttime differs, so PID reuse never
// misidentifies a process (SRS FR-PROC-005).
//
// Android constraint: without root the Termux UID sees only a subset
// of /proc. Entries that cannot be read are skipped silently; this is
// expected behavior, not an error (SRS FR-PROC-006 acceptance).
package process

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"android-sysmon/internal/collector"
	"android-sysmon/internal/event"
)

const (
	// sourceName is the Event.Source value for process events
	// (TDD §4.2).
	sourceName = "process"

	// defaultProcRoot is the proc filesystem root used by New.
	defaultProcRoot = "/proc"

	// defaultInterval is the process sampling period when the caller
	// passes a non-positive interval (TDD §10: 5 seconds).
	defaultInterval = 5 * time.Second

	// maxCmdLen caps the rendered command line. Long argv values are
	// truncated so a single event stays small.
	maxCmdLen = 200

	// starttimeField is the 1-based position of starttime (clock
	// ticks since boot) in /proc/<pid>/stat (proc(5)).
	starttimeField = 22
)

// Collector-constructor guard: New and NewWithRoot must return
// something satisfying collector.Collector.
var _ collector.Collector = (*procCollector)(nil)

// procKey identifies a process across ticks. PID reuse produces a
// different key because starttime changes.
type procKey struct {
	pid           int
	starttimeTick uint64
}

// procInfo is the last observed snapshot of one process identity.
type procInfo struct {
	name  string
	state string
	cmd   string
}

// sample is one successfully parsed process from the current tick.
type sample struct {
	key  procKey
	info procInfo
}

// procCollector implements collector.Collector for process telemetry.
type procCollector struct {
	procRoot string
	interval time.Duration

	// suppressedNames lists exact process names whose lifecycle events
	// are never emitted. These are the agent's own monitoring
	// toolchain (the rish call chain, runit supervision, pollers):
	// without the filter they dominate the events table (measured:
	// ~98% of process rows on the vivo production device) while
	// carrying no security signal — unknown names still emit.
	suppressedNames map[string]bool

	mu        sync.Mutex
	inventory map[procKey]procInfo
}

// New returns a process collector sampling the real /proc every
// interval. A non-positive interval falls back to the TDD §10 default
// of 5 seconds. suppress names filter lifecycle events by exact name.
func New(interval time.Duration) collector.Collector {
	return NewWithRoot(defaultProcRoot, interval)
}

// NewWithRoot returns a process collector rooted at procRoot. Tests
// inject a fake /proc tree so no real process namespace is touched.
// suppress is the exact-name suppression list (nil or empty = filter
// nothing).
func NewWithRoot(procRoot string, interval time.Duration, suppress ...string) collector.Collector {
	if interval <= 0 {
		interval = defaultInterval
	}
	names := make(map[string]bool, len(suppress))
	for _, n := range suppress {
		if n != "" {
			names[n] = true
		}
	}
	return &procCollector{
		procRoot:        procRoot,
		interval:        interval,
		suppressedNames: names,
		inventory:       make(map[procKey]procInfo),
	}
}

// Name implements collector.Collector.
func (c *procCollector) Name() string { return sourceName }

// Interval implements collector.Collector.
func (c *procCollector) Interval() time.Duration { return c.interval }

// Collect implements collector.Collector. Each call takes one sample,
// diffs it against the inventory carried between calls, and emits
// process.started for new identities and process.stopped for vanished
// ones. Unreadable entries are skipped silently; only a failure to
// enumerate the proc root itself is returned as an error.
func (c *procCollector) Collect(ctx context.Context) ([]event.Event, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}

	samples, err := c.scan(ctx)
	if err != nil {
		return nil, fmt.Errorf("process: %w", err)
	}

	c.mu.Lock()
	defer c.mu.Unlock()

	events := make([]event.Event, 0)
	for _, s := range samples {
		if _, known := c.inventory[s.key]; !known {
			if c.suppressedNames[s.info.name] {
				continue
			}
			events = append(events, c.processEvent(event.TypeProcessStarted, s.key, s.info))
		}
	}

	seen := make(map[procKey]procInfo, len(samples))
	for _, s := range samples {
		seen[s.key] = s.info
	}
	for key, info := range c.inventory {
		if _, alive := seen[key]; !alive {
			if c.suppressedNames[info.name] {
				continue
			}
			events = append(events, c.processEvent(event.TypeProcessStopped, key, info))
		}
	}
	c.inventory = seen

	return events, nil
}

// scan reads every PID directory under the proc root and returns the
// successfully parsed samples in ascending PID order (deterministic
// event ordering). Entries that vanish mid-scan, are unreadable, or
// have malformed stat files are skipped silently.
func (c *procCollector) scan(ctx context.Context) ([]sample, error) {
	pids, err := listPIDs(c.procRoot)
	if err != nil {
		return nil, err
	}

	samples := make([]sample, 0, len(pids))
	for _, pid := range pids {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		if key, info, ok := readProcess(c.procRoot, pid); ok {
			samples = append(samples, sample{key: key, info: info})
		}
	}
	return samples, nil
}

// processEvent builds one process lifecycle event (TDD §4.2: source
// "process", severity INFO) carrying pid, name, starttime_ticks, state
// and cmd in Data.
func (c *procCollector) processEvent(typ string, key procKey, info procInfo) event.Event {
	return event.New(typ, event.SeverityInfo, sourceName, map[string]any{
		"pid":             key.pid,
		"name":            info.name,
		"starttime_ticks": key.starttimeTick,
		"state":           info.state,
		"cmd":             info.cmd,
	})
}

// listPIDs returns the numeric PID directory names under procRoot,
// sorted ascending. Non-numeric entries (procfs metadata such as
// /proc/stat, /proc/self) are ignored.
func listPIDs(procRoot string) ([]int, error) {
	entries, err := os.ReadDir(procRoot)
	if err != nil {
		return nil, fmt.Errorf("list %s: %w", procRoot, err)
	}
	pids := make([]int, 0, len(entries))
	for _, e := range entries {
		if !e.IsDir() {
			continue
		}
		pid, err := strconv.Atoi(e.Name())
		if err != nil || pid <= 0 {
			continue
		}
		pids = append(pids, pid)
	}
	sort.Ints(pids)
	return pids, nil
}

// readProcess parses one PID directory. It returns ok=false for
// anything that cannot be read or parsed: on Android the Termux UID
// sees only a subset of /proc, and processes may exit mid-scan. The
// cmdline file is optional; a missing or unreadable one leaves cmd
// empty (kernel threads have none).
func readProcess(procRoot string, pid int) (procKey, procInfo, bool) {
	dir := filepath.Join(procRoot, strconv.Itoa(pid))

	rawStat, err := os.ReadFile(filepath.Join(dir, "stat"))
	if err != nil {
		return procKey{}, procInfo{}, false
	}
	key, info, ok := parseStat(string(rawStat))
	if !ok {
		return procKey{}, procInfo{}, false
	}
	info.cmd = readCmdline(dir)
	return key, info, true
}

// parseStat parses one /proc/<pid>/stat line:
//
//	pid (comm) state ppid pgrp session tty_nr tpgid flags minflt
//	cminflt majflt cmajflt utime stime cutime cstime priority nice
//	num_threads itrealvalue starttime ...
//
// The comm value may itself contain spaces and parentheses, so the
// name is taken between the FIRST '(' and the LAST ')'; everything
// after the LAST ')' is whitespace-separated fields whose positions
// match proc(5) field numbers (state = field 3, starttime = field 22).
// Field 22 therefore sits at index 19 of the fields after the closing
// parenthesis, i.e. 19 fields after state.
func parseStat(line string) (procKey, procInfo, bool) {
	open := strings.Index(line, "(")
	closing := strings.LastIndex(line, ")")
	if open < 0 || closing <= open {
		return procKey{}, procInfo{}, false
	}

	pid, err := strconv.Atoi(strings.TrimSpace(line[:open]))
	if err != nil || pid <= 0 {
		return procKey{}, procInfo{}, false
	}

	name := line[open+1 : closing]
	if name == "" {
		return procKey{}, procInfo{}, false
	}

	fields := strings.Fields(line[closing+1:])
	// Need field 22 overall: after ')' the first field is state
	// (field 3), so starttime (field 22) is index 22-3 = 19.
	if len(fields) < starttimeField-2 {
		return procKey{}, procInfo{}, false
	}
	state := fields[0]
	startTick, err := strconv.ParseUint(fields[starttimeField-3], 10, 64)
	if err != nil {
		return procKey{}, procInfo{}, false
	}

	return procKey{pid: pid, starttimeTick: startTick},
		procInfo{name: name, state: state}, true
}

// readCmdline reads /proc/<pid>/cmdline, a NUL-separated argv list
// (empty for kernel threads), and renders it as a single string with
// arguments joined by spaces, truncated to maxCmdLen characters.
// Read errors are not failures: cmd is simply empty.
func readCmdline(dir string) string {
	raw, err := os.ReadFile(filepath.Join(dir, "cmdline"))
	if err != nil || len(raw) == 0 {
		return ""
	}
	parts := strings.Split(string(raw), "\x00")
	args := parts[:0]
	for _, p := range parts {
		if p != "" {
			args = append(args, p)
		}
	}
	return truncateRunes(strings.Join(args, " "), maxCmdLen)
}

// truncateRunes limits s to max characters (runes, not bytes) so
// multibyte names are not cut mid-sequence.
func truncateRunes(s string, max int) string {
	runes := []rune(s)
	if len(runes) <= max {
		return s
	}
	return string(runes[:max])
}
