package process

import (
	"context"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"android-sysmon/internal/collector"
	"android-sysmon/internal/event"
)

// statLine builds a /proc/<pid>/stat line with the given comm, state
// and starttime (field 22), padded with filler fields up to field 30.
func statLine(pid int, comm, state string, starttime uint64) string {
	fields := make([]string, 28) // fields 3..30 after the ')'
	for i := range fields {
		fields[i] = "0"
	}
	fields[0] = state                                            // field 3: state
	fields[starttimeField-3] = strconv.FormatUint(starttime, 10) // field 22: starttime
	return strconv.Itoa(pid) + " (" + comm + ") " + strings.Join(fields, " ")
}

// writeProcEntry creates a fake /proc/<pid> directory containing stat
// and (optionally) cmdline. A nil cmdline skips the file entirely.
func writeProcEntry(t *testing.T, root string, pid int, comm, state string, starttime uint64, cmdline *string) {
	t.Helper()
	dir := filepath.Join(root, strconv.Itoa(pid))
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatalf("mkdir %s: %v", dir, err)
	}
	if err := os.WriteFile(filepath.Join(dir, "stat"), []byte(statLine(pid, comm, state, starttime)), 0o644); err != nil {
		t.Fatalf("write stat: %v", err)
	}
	if cmdline != nil {
		if err := os.WriteFile(filepath.Join(dir, "cmdline"), []byte(*cmdline), 0o644); err != nil {
			t.Fatalf("write cmdline: %v", err)
		}
	}
}

// nulArgs renders an argv list the way the kernel writes cmdline:
// arguments separated by NUL bytes with a trailing NUL.
func nulArgs(args ...string) string {
	return strings.Join(args, "\x00") + "\x00"
}

// startedByPID returns the started event whose Data pid matches.
func startedByPID(t *testing.T, events []event.Event, pid int) event.Event {
	t.Helper()
	for _, ev := range events {
		if ev.Type == event.TypeProcessStarted && ev.Data["pid"] == pid {
			return ev
		}
	}
	t.Fatalf("no started event for pid %d in %d events", pid, len(events))
	return event.Event{}
}

// stoppedByPID returns the stopped event whose Data pid matches.
func stoppedByPID(t *testing.T, events []event.Event, pid int) event.Event {
	t.Helper()
	for _, ev := range events {
		if ev.Type == event.TypeProcessStopped && ev.Data["pid"] == pid {
			return ev
		}
	}
	t.Fatalf("no stopped event for pid %d in %d events", pid, len(events))
	return event.Event{}
}

func TestNewDefaults(t *testing.T) {
	c := New(5 * time.Second)
	if c.Name() != "process" {
		t.Errorf("Name() = %q, want %q", c.Name(), "process")
	}
	if c.Interval() != 5*time.Second {
		t.Errorf("Interval() = %v, want 5s", c.Interval())
	}
	// Non-positive interval falls back to the TDD §10 default.
	if got := New(0).Interval(); got != defaultInterval {
		t.Errorf("New(0).Interval() = %v, want %v", got, defaultInterval)
	}
	if _, ok := c.(collector.Collector); !ok {
		t.Error("New does not satisfy collector.Collector")
	}
}

func TestFirstCollectEmitsStartedEvents(t *testing.T) {
	root := t.TempDir()
	sleep := "sleep 60"
	kernel := "" // kernel threads have an empty cmdline
	writeProcEntry(t, root, 10, "init", "S", 100, &sleep)
	writeProcEntry(t, root, 20, "kworker/0:1", "I", 5, &kernel)

	c := NewWithRoot(root, time.Second)
	events, err := c.Collect(context.Background())
	if err != nil {
		t.Fatalf("Collect: %v", err)
	}
	if len(events) != 2 {
		t.Fatalf("got %d events, want 2", len(events))
	}

	ev := startedByPID(t, events, 10)
	if ev.Type != event.TypeProcessStarted || ev.Severity != event.SeverityInfo || ev.Source != "process" {
		t.Errorf("event header = (%q, %q, %q), want (process.started, INFO, process)",
			ev.Type, ev.Severity, ev.Source)
	}
	if ev.Data["name"] != "init" || ev.Data["state"] != "S" ||
		ev.Data["starttime_ticks"] != uint64(100) || ev.Data["cmd"] != "sleep 60" {
		t.Errorf("pid 10 data = %v", ev.Data)
	}

	ev = startedByPID(t, events, 20)
	if ev.Data["name"] != "kworker/0:1" || ev.Data["cmd"] != "" {
		t.Errorf("pid 20 data = %v (kernel thread must have empty cmd)", ev.Data)
	}

	// Second identical tick: inventory is stable, no events.
	events, err = c.Collect(context.Background())
	if err != nil {
		t.Fatalf("second Collect: %v", err)
	}
	if len(events) != 0 {
		t.Errorf("second Collect emitted %d events, want 0", len(events))
	}
}

func TestSuppressedNamesNeverEmit(t *testing.T) {
	root := t.TempDir()
	sleep := "sleep 60"
	// "rish" is on the suppression list, "init" is not.
	writeProcEntry(t, root, 10, "rish", "S", 100, &sleep)
	writeProcEntry(t, root, 20, "init", "S", 200, &sleep)

	c := NewWithRoot(root, time.Second, "rish", "bin_rish_env", "")
	events, err := c.Collect(context.Background())
	if err != nil {
		t.Fatalf("Collect: %v", err)
	}
	if len(events) != 1 {
		t.Fatalf("got %d events, want 1 (only init)", len(events))
	}
	if ev := startedByPID(t, events, 20); ev.Type != event.TypeProcessStarted {
		t.Errorf("emitted event for pid 20 = %q, want process.started", ev.Type)
	}
	for _, ev := range events {
		if ev.Data["name"] == "rish" {
			t.Errorf("suppressed name rish was emitted")
		}
	}

	// Vanishing suppressed process must not emit process.stopped either.
	if err := os.RemoveAll(filepath.Join(root, "10")); err != nil {
		t.Fatalf("remove rish: %v", err)
	}
	events, err = c.Collect(context.Background())
	if err != nil {
		t.Fatalf("second Collect: %v", err)
	}
	if len(events) != 0 {
		t.Fatalf("got %d events after rish vanished, want 0", len(events))
	}

	// Suppressed names stay tracked in inventory: they never emit even
	// when they later disappear.
	if err := os.RemoveAll(filepath.Join(root, "20")); err != nil {
		t.Fatalf("remove init: %v", err)
	}
	events, err = c.Collect(context.Background())
	if err != nil {
		t.Fatalf("third Collect: %v", err)
	}
	if len(events) != 1 {
		t.Fatalf("got %d events after init vanished, want 1 stopped", len(events))
	}
	if events[0].Type != event.TypeProcessStopped || events[0].Data["name"] != "init" {
		t.Errorf("event = (%q, %v), want (process.stopped, init)",
			events[0].Type, events[0].Data["name"])
	}
}

func TestParseStatCommWithSpacesAndParens(t *testing.T) {
	// comm may contain spaces and parentheses; the name spans from
	// the first '(' to the LAST ')' so parens inside comm survive.
	line := "4096 (my (test) proc) R 1 2 3 0 4 0 0 0 0 0 0 0 0 0 0 0 0 0 7777 0 0"
	key, info, ok := parseStat(line)
	if !ok {
		t.Fatalf("parseStat rejected %q", line)
	}
	if key.pid != 4096 || key.starttimeTick != 7777 {
		t.Errorf("key = %+v, want pid 4096 starttime 7777", key)
	}
	if info.name != "my (test) proc" {
		t.Errorf("name = %q, want %q", info.name, "my (test) proc")
	}
	if info.state != "R" {
		t.Errorf("state = %q, want R", info.state)
	}
}

func TestParseStatMalformedLinesSkipped(t *testing.T) {
	cases := map[string]string{
		"no parens":       "1234 S 1 2 3",
		"unterminated":    "1234 (comm S 1 2 3",
		"empty comm":      "1234 () S 1 2 3",
		"non-numeric pid": "abc (comm) S 1 2 3",
		"too few fields":  "1234 (comm) S 1 2 3",
		"bad starttime":   "1234 (comm) S 1 2 3 4 5 6 7 8 9 10 11 12 13 14 15 16 17 18 notanumber",
		"negative pid":    "-5 (comm) S 1 2 3",
	}
	for name, line := range cases {
		if _, _, ok := parseStat(line); ok {
			t.Errorf("%s: parseStat accepted %q", name, line)
		}
	}
}

func TestPidReuseEmitsStoppedAndStarted(t *testing.T) {
	root := t.TempDir()
	writeProcEntry(t, root, 42, "worker", "S", 100, nil)

	c := NewWithRoot(root, time.Second)
	if _, err := c.Collect(context.Background()); err != nil {
		t.Fatalf("first Collect: %v", err)
	}

	// Same PID comes back with a different starttime: PID reuse.
	newCmd := "sh -c injected"
	writeProcEntry(t, root, 42, "worker", "R", 999, &newCmd)
	events, err := c.Collect(context.Background())
	if err != nil {
		t.Fatalf("second Collect: %v", err)
	}
	if len(events) != 2 {
		t.Fatalf("got %d events, want 2 (stopped old + started new)", len(events))
	}

	stopped := stoppedByPID(t, events, 42)
	if stopped.Data["starttime_ticks"] != uint64(100) || stopped.Data["state"] != "S" {
		t.Errorf("stopped event = %v, want old identity (starttime 100, state S)", stopped.Data)
	}
	started := startedByPID(t, events, 42)
	if started.Data["starttime_ticks"] != uint64(999) || started.Data["cmd"] != newCmd {
		t.Errorf("started event = %v, want new identity (starttime 999)", started.Data)
	}
}

func TestVanishedPidEmitsStopped(t *testing.T) {
	root := t.TempDir()
	cmdline := "tail -f /dev/null"
	writeProcEntry(t, root, 7, "tail", "S", 321, &cmdline)

	c := NewWithRoot(root, time.Second)
	if _, err := c.Collect(context.Background()); err != nil {
		t.Fatalf("first Collect: %v", err)
	}

	if err := os.RemoveAll(filepath.Join(root, "7")); err != nil {
		t.Fatalf("remove pid dir: %v", err)
	}
	events, err := c.Collect(context.Background())
	if err != nil {
		t.Fatalf("second Collect: %v", err)
	}
	if len(events) != 1 {
		t.Fatalf("got %d events, want 1", len(events))
	}
	ev := events[0]
	if ev.Type != event.TypeProcessStopped {
		t.Errorf("type = %q, want %q", ev.Type, event.TypeProcessStopped)
	}
	if ev.Data["pid"] != 7 || ev.Data["name"] != "tail" ||
		ev.Data["starttime_ticks"] != uint64(321) || ev.Data["cmd"] != cmdline {
		t.Errorf("stopped event data = %v", ev.Data)
	}
}

func TestUnreadableAndForeignEntriesSkippedSilently(t *testing.T) {
	root := t.TempDir()
	good := "sleep 1"
	writeProcEntry(t, root, 100, "good", "S", 1, &good)

	// PID dir without a stat file (e.g. permission to list but not
	// to read, or the process exited mid-scan).
	broken := filepath.Join(root, "200")
	if err := os.MkdirAll(broken, 0o755); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	// Stat file present but malformed.
	if err := os.MkdirAll(filepath.Join(root, "300"), 0o755); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	if err := os.WriteFile(filepath.Join(root, "300", "stat"), []byte("garbage"), 0o644); err != nil {
		t.Fatalf("write: %v", err)
	}
	// Non-numeric procfs metadata entries are ignored.
	for _, name := range []string{"stat", "self", "uptime", "loadavg"} {
		if err := os.MkdirAll(filepath.Join(root, name), 0o755); err != nil {
			t.Fatalf("mkdir %s: %v", name, err)
		}
	}

	c := NewWithRoot(root, time.Second)
	events, err := c.Collect(context.Background())
	if err != nil {
		t.Fatalf("Collect: %v", err)
	}
	if len(events) != 1 || events[0].Data["pid"] != 100 {
		t.Fatalf("events = %v, want exactly the readable pid 100", events)
	}

	// The unreadable entries were never inventoried: the next tick
	// must not emit stopped events for them.
	events, err = c.Collect(context.Background())
	if err != nil {
		t.Fatalf("second Collect: %v", err)
	}
	if len(events) != 0 {
		t.Errorf("second Collect emitted %v, want none", events)
	}
}

func TestCmdlineTruncatedAndArgsJoined(t *testing.T) {
	root := t.TempDir()
	long := strings.Repeat("a", 150) + " " + strings.Repeat("b", 150)
	writeProcEntry(t, root, 55, "verbose", "S", 8, &long)

	c := NewWithRoot(root, time.Second)
	events, err := c.Collect(context.Background())
	if err != nil {
		t.Fatalf("Collect: %v", err)
	}
	if len(events) != 1 {
		t.Fatalf("got %d events, want 1", len(events))
	}
	cmd, _ := events[0].Data["cmd"].(string)
	if got := len([]rune(cmd)); got != maxCmdLen {
		t.Errorf("cmd length = %d, want %d", got, maxCmdLen)
	}
	if !strings.HasPrefix(cmd, strings.Repeat("a", 150)+" ") {
		t.Errorf("cmd = %q, want prefix of space-joined args", cmd)
	}

	// Multiple argv entries are joined with spaces.
	root2 := t.TempDir()
	writeProcEntry(t, root2, 56, "multi", "S", 9, nil)
	args := nulArgs("git", "status", "--short")
	if err := os.WriteFile(filepath.Join(root2, "56", "cmdline"), []byte(args), 0o644); err != nil {
		t.Fatalf("write cmdline: %v", err)
	}
	c2 := NewWithRoot(root2, time.Second)
	events, err = c2.Collect(context.Background())
	if err != nil {
		t.Fatalf("Collect: %v", err)
	}
	if got := events[0].Data["cmd"]; got != "git status --short" {
		t.Errorf("cmd = %q, want %q", got, "git status --short")
	}
}

func TestCollectCanceledContext(t *testing.T) {
	root := t.TempDir()
	writeProcEntry(t, root, 1, "init", "S", 1, nil)

	c := NewWithRoot(root, time.Second)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := c.Collect(ctx); err == nil {
		t.Error("Collect with canceled context returned nil error, want ctx.Err()")
	}
}

func TestMissingProcRootReturnsError(t *testing.T) {
	c := NewWithRoot(filepath.Join(t.TempDir(), "does-not-exist"), time.Second)
	if _, err := c.Collect(context.Background()); err == nil {
		t.Error("Collect on missing proc root returned nil error, want error")
	}
}
