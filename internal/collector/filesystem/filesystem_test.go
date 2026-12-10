package filesystem_test

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"android-sysmon/internal/collector"
	"android-sysmon/internal/collector/filesystem"
	"android-sysmon/internal/event"
)

// Compile-time assertion: *filesystem.Collector satisfies the frozen
// M1 Collector contract.
var _ collector.Collector = (*filesystem.Collector)(nil)

// baselineEntry mirrors the on-disk baseline schema:
// path -> {sha256, size, mtime_unix}.
type baselineEntry struct {
	SHA256    string `json:"sha256"`
	Size      int64  `json:"size"`
	MtimeUnix int64  `json:"mtime_unix"`
}

// Fixed modification times: tests never depend on wall-clock mtime
// granularity.
var (
	t0 = time.Unix(1_700_000_000, 0).UTC()
	t1 = time.Unix(1_700_000_100, 0).UTC()
	t2 = time.Unix(1_700_000_200, 0).UTC()
)

func sha256hex(s string) string {
	sum := sha256.Sum256([]byte(s))
	return hex.EncodeToString(sum[:])
}

// harness bundles the collector with its private dataDir and the
// concrete type needed for UpdateBaseline.
type harness struct {
	c        collector.Collector
	concrete *filesystem.Collector
	dataDir  string
}

func newHarness(t *testing.T, dirs ...string) *harness {
	t.Helper()
	h := &harness{dataDir: t.TempDir()}
	h.c = filesystem.New(dirs, h.dataDir, 50*time.Millisecond)
	concrete, ok := h.c.(*filesystem.Collector)
	if !ok {
		t.Fatalf("New returned %T, want *filesystem.Collector", h.c)
	}
	h.concrete = concrete
	return h
}

func collect(t *testing.T, c collector.Collector) []event.Event {
	t.Helper()
	events, err := c.Collect(context.Background())
	if err != nil {
		t.Fatalf("Collect: %v", err)
	}
	return events
}

func writeFileAt(t *testing.T, path, content string, mod time.Time) {
	t.Helper()
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatalf("write %s: %v", path, err)
	}
	if err := os.Chtimes(path, mod, mod); err != nil {
		t.Fatalf("chtimes %s: %v", path, err)
	}
}

func readBaselineFile(t *testing.T, dataDir string) map[string]baselineEntry {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join(dataDir, "filesystem_baseline.json"))
	if err != nil {
		t.Fatalf("read baseline: %v", err)
	}
	var b map[string]baselineEntry
	if err := json.Unmarshal(raw, &b); err != nil {
		t.Fatalf("parse baseline: %v", err)
	}
	return b
}

func dataStr(t *testing.T, ev event.Event, key string) string {
	t.Helper()
	v, ok := ev.Data[key].(string)
	if !ok {
		t.Fatalf("event data %q = %T, want string", key, ev.Data[key])
	}
	return v
}

func dataInt(t *testing.T, ev event.Event, key string) int64 {
	t.Helper()
	v, ok := ev.Data[key].(int64)
	if !ok {
		t.Fatalf("event data %q = %T, want int64", key, ev.Data[key])
	}
	return v
}

func dataBool(t *testing.T, ev event.Event, key string) bool {
	t.Helper()
	v, ok := ev.Data[key].(bool)
	if !ok {
		t.Fatalf("event data %q = %T, want bool", key, ev.Data[key])
	}
	return v
}

func TestCollectorContract(t *testing.T) {
	watch := t.TempDir()
	h := newHarness(t, watch)
	if got := h.c.Name(); got != "filesystem" {
		t.Errorf("Name() = %q, want %q", got, "filesystem")
	}
	if got := h.c.Interval(); got != 50*time.Millisecond {
		t.Errorf("Interval() = %v, want 50ms", got)
	}
	if got := filesystem.New(nil, t.TempDir(), 0).Interval(); got <= 0 {
		t.Errorf("Interval() with zero interval = %v, want positive default", got)
	}
}

func TestFirstRunBuildsBaselineSilently(t *testing.T) {
	watch := t.TempDir()
	writeFileAt(t, filepath.Join(watch, "a.txt"), "alpha", t0)
	if err := os.MkdirAll(filepath.Join(watch, "sub"), 0o700); err != nil {
		t.Fatal(err)
	}
	writeFileAt(t, filepath.Join(watch, "sub", "nested.txt"), "nested", t0)

	h := newHarness(t, watch)
	if events := collect(t, h.c); len(events) != 0 {
		t.Fatalf("first Collect emitted %d events, want 0: %+v", len(events), events)
	}

	b := readBaselineFile(t, h.dataDir)
	if len(b) != 2 {
		t.Fatalf("baseline has %d entries, want 2: %+v", len(b), b)
	}
	a, ok := b[filepath.Join(watch, "a.txt")]
	if !ok {
		t.Fatalf("baseline missing a.txt: %+v", b)
	}
	if a.SHA256 != sha256hex("alpha") || a.Size != int64(len("alpha")) || a.MtimeUnix != t0.Unix() {
		t.Errorf("baseline entry for a.txt = %+v", a)
	}
}

func TestCreatedEvent(t *testing.T) {
	watch := t.TempDir()
	h := newHarness(t, watch)
	collect(t, h.c) // silent initial baseline

	path := filepath.Join(watch, "new.txt")
	writeFileAt(t, path, "gamma", t1)
	events := collect(t, h.c)
	if len(events) != 1 {
		t.Fatalf("got %d events, want 1: %+v", len(events), events)
	}
	ev := events[0]
	if ev.Type != event.TypeFileCreated {
		t.Errorf("Type = %q, want %q", ev.Type, event.TypeFileCreated)
	}
	if ev.Severity != event.SeverityLow {
		t.Errorf("Severity = %q, want %q", ev.Severity, event.SeverityLow)
	}
	if ev.Source != "filesystem" {
		t.Errorf("Source = %q, want %q", ev.Source, "filesystem")
	}
	if ev.ID == "" || ev.Timestamp.IsZero() {
		t.Errorf("event identity incomplete: id=%q ts=%v", ev.ID, ev.Timestamp)
	}
	if got := dataStr(t, ev, "path"); got != path {
		t.Errorf("path = %q, want %q", got, path)
	}
	if got := dataStr(t, ev, "sha256"); got != sha256hex("gamma") {
		t.Errorf("sha256 = %q, want %q", got, sha256hex("gamma"))
	}
	if got := dataInt(t, ev, "size"); got != int64(len("gamma")) {
		t.Errorf("size = %d, want %d", got, len("gamma"))
	}
	if got := dataInt(t, ev, "mtime_unix"); got != t1.Unix() {
		t.Errorf("mtime_unix = %d, want %d", got, t1.Unix())
	}
	if dataBool(t, ev, "baseline_match") {
		t.Errorf("baseline_match = true, want false for a file absent from the baseline")
	}
	if dataBool(t, ev, "hash_skipped") {
		t.Errorf("hash_skipped = true, want false for a small file")
	}
}

func TestModifiedEventAndStableBaseline(t *testing.T) {
	watch := t.TempDir()
	path := filepath.Join(watch, "a.txt")
	writeFileAt(t, path, "v1", t0)
	h := newHarness(t, watch)
	collect(t, h.c)

	writeFileAt(t, path, "v2", t1)
	events := collect(t, h.c)
	if len(events) != 1 {
		t.Fatalf("got %d events, want 1: %+v", len(events), events)
	}
	ev := events[0]
	if ev.Type != event.TypeFileModified {
		t.Errorf("Type = %q, want %q", ev.Type, event.TypeFileModified)
	}
	if ev.Severity != event.SeverityLow || ev.Source != "filesystem" {
		t.Errorf("Severity/Source = %q/%q, want LOW/filesystem", ev.Severity, ev.Source)
	}
	if got := dataStr(t, ev, "sha256"); got != sha256hex("v2") {
		t.Errorf("sha256 = %q, want %q", got, sha256hex("v2"))
	}
	if dataBool(t, ev, "baseline_match") {
		t.Errorf("baseline_match = true, want false (baseline never auto-updates)")
	}

	// The baseline file must still hold the original fingerprint.
	b := readBaselineFile(t, h.dataDir)
	if b[path].SHA256 != sha256hex("v1") {
		t.Errorf("baseline auto-updated on change: %+v", b[path])
	}

	// No re-emission on the next tick even though the baseline is stale.
	if events := collect(t, h.c); len(events) != 0 {
		t.Fatalf("next tick emitted %d events, want 0: %+v", len(events), events)
	}
}

func TestDeletedFileIsSilentAndBaselineUntouched(t *testing.T) {
	watch := t.TempDir()
	path := filepath.Join(watch, "gone.txt")
	writeFileAt(t, path, "bye", t0)
	h := newHarness(t, watch)
	collect(t, h.c)

	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	if events := collect(t, h.c); len(events) != 0 {
		t.Fatalf("deletion emitted %d events, want 0 (no deletion type in TDD §4.2): %+v",
			len(events), events)
	}
	if _, ok := readBaselineFile(t, h.dataDir)[path]; !ok {
		t.Errorf("baseline dropped the deleted path; only UpdateBaseline may change it")
	}

	// Recreating the file is a creation again, measured against the
	// stale baseline entry.
	writeFileAt(t, path, "back", t2)
	events := collect(t, h.c)
	if len(events) != 1 || events[0].Type != event.TypeFileCreated {
		t.Fatalf("recreation events = %+v, want 1 file.created", events)
	}
	if dataBool(t, events[0], "baseline_match") {
		t.Errorf("baseline_match = true, want false for recreated content")
	}
}

func TestBaselineMatchAfterTamperRebaselineAndRestore(t *testing.T) {
	watch := t.TempDir()
	path := filepath.Join(watch, "a.txt")
	writeFileAt(t, path, "v1", t0)
	h := newHarness(t, watch)
	collect(t, h.c)

	// Tamper: content and mtime change -> modified, baseline_match=false.
	writeFileAt(t, path, "v2", t1)
	events := collect(t, h.c)
	if len(events) != 1 || events[0].Type != event.TypeFileModified ||
		dataBool(t, events[0], "baseline_match") {
		t.Fatalf("tamper events = %+v, want one modified with baseline_match=false", events)
	}

	// Admin re-baselines at the tampered state.
	if err := h.concrete.UpdateBaseline(); err != nil {
		t.Fatalf("UpdateBaseline: %v", err)
	}
	if events := collect(t, h.c); len(events) != 0 {
		t.Fatalf("UpdateBaseline must not emit events, got %+v", events)
	}
	b := readBaselineFile(t, h.dataDir)
	if b[path].SHA256 != sha256hex("v2") {
		t.Errorf("baseline after UpdateBaseline = %+v, want v2 fingerprint", b[path])
	}

	// Restoring the pre-tamper content diverges from the new baseline.
	writeFileAt(t, path, "v1", t0)
	events = collect(t, h.c)
	if len(events) != 1 || events[0].Type != event.TypeFileModified ||
		dataBool(t, events[0], "baseline_match") {
		t.Fatalf("restore events = %+v, want one modified with baseline_match=false", events)
	}

	// Returning to the baselined state matches again.
	writeFileAt(t, path, "v2", t1)
	events = collect(t, h.c)
	if len(events) != 1 || events[0].Type != event.TypeFileModified ||
		!dataBool(t, events[0], "baseline_match") {
		t.Fatalf("rebaseline-match events = %+v, want one modified with baseline_match=true", events)
	}
}

func TestUpdateBaselineReflectsCurrentState(t *testing.T) {
	watch := t.TempDir()
	a := filepath.Join(watch, "a.txt")
	writeFileAt(t, a, "v1", t0)
	h := newHarness(t, watch)
	collect(t, h.c)

	writeFileAt(t, a, "v2", t1)
	writeFileAt(t, filepath.Join(watch, "b.txt"), "bee", t1)
	if events := collect(t, h.c); len(events) != 2 {
		t.Fatalf("got %d events, want modified+created: %+v", len(events), events)
	}

	if err := h.concrete.UpdateBaseline(); err != nil {
		t.Fatalf("UpdateBaseline: %v", err)
	}
	b := readBaselineFile(t, h.dataDir)
	if len(b) != 2 {
		t.Fatalf("baseline has %d entries, want 2: %+v", len(b), b)
	}
	if b[a].SHA256 != sha256hex("v2") {
		t.Errorf("baseline entry for a.txt = %+v, want v2 fingerprint", b[a])
	}

	// No transitions afterwards.
	if events := collect(t, h.c); len(events) != 0 {
		t.Fatalf("post-rebaseline tick emitted %+v, want 0 events", events)
	}

	// A further change is measured against the new baseline.
	writeFileAt(t, a, "v3", t2)
	events := collect(t, h.c)
	if len(events) != 1 || dataBool(t, events[0], "baseline_match") {
		t.Fatalf("events = %+v, want one modified with baseline_match=false", events)
	}
}

func TestHashSkippedForLargeFiles(t *testing.T) {
	watch := t.TempDir()
	path := filepath.Join(watch, "big.bin")
	if err := os.WriteFile(path, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Truncate(path, 51<<20); err != nil { // > 50 MB cap
		t.Fatal(err)
	}
	if err := os.Chtimes(path, t0, t0); err != nil {
		t.Fatal(err)
	}

	h := newHarness(t, watch)
	if events := collect(t, h.c); len(events) != 0 {
		t.Fatalf("first Collect emitted %+v, want 0 events", events)
	}

	b := readBaselineFile(t, h.dataDir)
	entry, ok := b[path]
	if !ok {
		t.Fatalf("oversized file missing from baseline: %+v", b)
	}
	if entry.SHA256 != "" {
		t.Errorf("baseline sha256 for oversized file = %q, want empty", entry.SHA256)
	}
	if entry.Size != 51<<20 {
		t.Errorf("baseline size = %d, want %d", entry.Size, 51<<20)
	}

	// Growing the file changes size only: modified, still unhashed.
	if err := os.Truncate(path, (51<<20)+5); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(path, t1, t1); err != nil {
		t.Fatal(err)
	}
	events := collect(t, h.c)
	if len(events) != 1 {
		t.Fatalf("got %d events, want 1: %+v", len(events), events)
	}
	ev := events[0]
	if ev.Type != event.TypeFileModified {
		t.Errorf("Type = %q, want %q", ev.Type, event.TypeFileModified)
	}
	if !dataBool(t, ev, "hash_skipped") {
		t.Errorf("hash_skipped = false, want true for a >50MB file")
	}
	if got := dataStr(t, ev, "sha256"); got != "" {
		t.Errorf("sha256 = %q, want empty for a >50MB file", got)
	}
	if got := dataInt(t, ev, "size"); got != (51<<20)+5 {
		t.Errorf("size = %d, want %d", got, (51<<20)+5)
	}
	if dataBool(t, ev, "baseline_match") {
		t.Errorf("baseline_match = true, want false after growth")
	}
}

func TestUnreadableFileSkippedSilently(t *testing.T) {
	watch := t.TempDir()
	locked := filepath.Join(watch, "locked.txt")
	writeFileAt(t, locked, "secret", t0)
	if err := os.Chmod(locked, 0o000); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.Chmod(locked, 0o600) })

	h := newHarness(t, watch)
	collect(t, h.c) // must not fail

	if _, ok := readBaselineFile(t, h.dataDir)[locked]; ok {
		t.Errorf("unreadable file was recorded in the baseline")
	}
	if events := collect(t, h.c); len(events) != 0 {
		t.Fatalf("unreadable file emitted %+v, want silence", events)
	}
}

func TestCorruptBaselineIsAnError(t *testing.T) {
	watch := t.TempDir()
	h := newHarness(t, watch)
	if err := os.WriteFile(filepath.Join(h.dataDir, "filesystem_baseline.json"),
		[]byte("{not json"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := h.c.Collect(context.Background()); err == nil {
		t.Fatalf("Collect with a corrupt baseline succeeded, want error")
	}
}

func TestContextCancellation(t *testing.T) {
	watch := t.TempDir()
	writeFileAt(t, filepath.Join(watch, "a.txt"), "x", t0)
	h := newHarness(t, watch)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := h.c.Collect(ctx); !errors.Is(err, context.Canceled) {
		t.Fatalf("Collect with cancelled ctx: err = %v, want context.Canceled", err)
	}
}

func TestMultipleRootsAndOverlapDedup(t *testing.T) {
	root := t.TempDir()
	nested := filepath.Join(root, "nested")
	if err := os.MkdirAll(nested, 0o700); err != nil {
		t.Fatal(err)
	}
	writeFileAt(t, filepath.Join(nested, "f.txt"), "once", t0)
	other := t.TempDir()
	writeFileAt(t, filepath.Join(other, "g.txt"), "two", t0)

	// Overlapping roots (root contains nested) must not double-report.
	h := newHarness(t, root, nested, other)
	if events := collect(t, h.c); len(events) != 0 {
		t.Fatalf("first Collect emitted %+v, want 0 events", events)
	}

	writeFileAt(t, filepath.Join(nested, "f.txt"), "changed", t1)
	events := collect(t, h.c)
	if len(events) != 1 {
		t.Fatalf("overlapping roots produced %d events, want 1: %+v", len(events), events)
	}
	if got := dataStr(t, events[0], "path"); got != filepath.Join(nested, "f.txt") {
		t.Errorf("path = %q, want %q", got, filepath.Join(nested, "f.txt"))
	}
}

func TestNoPathsIsANoOpCollector(t *testing.T) {
	h := newHarness(t)
	if events := collect(t, h.c); len(events) != 0 {
		t.Fatalf("empty collector emitted %+v", events)
	}
	if err := h.concrete.UpdateBaseline(); err != nil {
		t.Fatalf("UpdateBaseline on empty collector: %v", err)
	}
}
