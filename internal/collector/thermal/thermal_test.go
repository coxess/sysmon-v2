package thermal

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"android-sysmon/internal/collector"
	"android-sysmon/internal/event"
)

// writeZone creates one thermal_zone* directory under root with the
// given type and temp (millidegrees) files. A nil temp or nil ztype
// skips that file; unreadable zones are exercised via os.Chmod 0o000.
func writeZone(t *testing.T, root, dir, ztype string, temp *string) string {
	t.Helper()
	path := filepath.Join(root, dir)
	if err := os.MkdirAll(path, 0o755); err != nil {
		t.Fatalf("mkdir %s: %v", path, err)
	}
	if ztype != "" {
		if err := os.WriteFile(filepath.Join(path, "type"), []byte(ztype), 0o644); err != nil {
			t.Fatalf("write type: %v", err)
		}
	}
	if temp != nil {
		if err := os.WriteFile(filepath.Join(path, "temp"), []byte(*temp), 0o644); err != nil {
			t.Fatalf("write temp: %v", err)
		}
	}
	return path
}

func strPtr(s string) *string { return &s }

// collectOne runs one tick and demands exactly one event.
func collectOne(t *testing.T, c collector.Collector) event.Event {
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

func TestNewDefaults(t *testing.T) {
	c := New("", 0)
	if c.Name() != Name {
		t.Errorf("Name() = %q, want %q", c.Name(), Name)
	}
	if c.Interval() != DefaultInterval {
		t.Errorf("New(\"\",0).Interval() = %v, want %v (M12: 15s)", c.Interval(), DefaultInterval)
	}
	if _, ok := c.(collector.Collector); !ok {
		t.Error("New does not satisfy collector.Collector")
	}
	// The empty root selects the real sysfs tree.
	c2 := New("", time.Second).(*thermalCollector)
	if c2.root != DefaultRoot {
		t.Errorf("default root = %q, want %q", c2.root, DefaultRoot)
	}
}

func TestCollectReadsZones(t *testing.T) {
	root := t.TempDir()
	writeZone(t, root, "thermal_zone0", "cpu_thermal", strPtr("42500"))
	writeZone(t, root, "thermal_zone1", "battery", strPtr("31000"))

	ev := collectOne(t, New(root, 15*time.Second))

	if ev.Type != event.TypeThermalMetrics {
		t.Errorf("Type = %q, want %q", ev.Type, event.TypeThermalMetrics)
	}
	if ev.Severity != event.SeverityInfo {
		t.Errorf("Severity = %q, want %q", ev.Severity, event.SeverityInfo)
	}
	if ev.Source != Name {
		t.Errorf("Source = %q, want %q", ev.Source, Name)
	}

	zones, ok := ev.Data["zones"].([]map[string]any)
	if !ok {
		t.Fatalf("Data[zones] has wrong shape: %T (%v)", ev.Data["zones"], ev.Data["zones"])
	}
	if len(zones) != 2 {
		t.Fatalf("zones = %d entries, want 2 (%v)", len(zones), ev.Data["zones"])
	}
	// Sorted by directory name: thermal_zone0 first.
	if zones[0]["name"] != "cpu_thermal" || zones[0]["temp_c"] != 42.5 {
		t.Errorf("zones[0] = %v, want {cpu_thermal 42.5}", zones[0])
	}
	if zones[1]["name"] != "battery" || zones[1]["temp_c"] != 31.0 {
		t.Errorf("zones[1] = %v, want {battery 31.0}", zones[1])
	}
	if got := ev.Data["hottest_c"]; got != 42.5 {
		t.Errorf("hottest_c = %v, want 42.5", got)
	}
}

func TestCollectEmptyRootEmitsHonestEmptyEvent(t *testing.T) {
	// No zones at all: the event must still be emitted with an empty
	// zones array and NO hottest_c key (Honest Visibility: an empty
	// result is honest, a fabricated zero is not).
	ev := collectOne(t, New(t.TempDir(), 15*time.Second))

	if ev.Type != event.TypeThermalMetrics {
		t.Errorf("Type = %q, want %q", ev.Type, event.TypeThermalMetrics)
	}
	zones, ok := ev.Data["zones"].([]map[string]any)
	if !ok {
		t.Fatalf("Data[zones] has wrong shape: %T", ev.Data["zones"])
	}
	if len(zones) != 0 {
		t.Errorf("zones = %v, want empty", zones)
	}
	if _, ok := ev.Data["hottest_c"]; ok {
		t.Errorf("hottest_c must be omitted when no zone is readable")
	}
}

func TestCollectMissingRootEmitsHonestEmptyEvent(t *testing.T) {
	missing := filepath.Join(t.TempDir(), "does-not-exist")
	ev := collectOne(t, New(missing, 15*time.Second))
	zones := ev.Data["zones"].([]map[string]any)
	if len(zones) != 0 {
		t.Errorf("missing root must yield empty zones, got %v", zones)
	}
	if _, ok := ev.Data["hottest_c"]; ok {
		t.Error("hottest_c must be omitted when the root is unreadable")
	}
}

func TestCollectSkipsUnreadableZones(t *testing.T) {
	root := t.TempDir()
	writeZone(t, root, "thermal_zone0", "good_zone", strPtr("40000"))
	bad := writeZone(t, root, "thermal_zone1", "restricted", strPtr("55000"))
	// Simulate a kernel-protected zone (Android hides many zones from
	// unprivileged UIDs): strip read permission from temp.
	if err := os.Chmod(filepath.Join(bad, "temp"), 0o000); err != nil {
		t.Fatalf("chmod temp: %v", err)
	}
	t.Cleanup(func() { _ = os.Chmod(filepath.Join(bad, "temp"), 0o644) })

	ev := collectOne(t, New(root, 15*time.Second))
	zones := ev.Data["zones"].([]map[string]any)
	if len(zones) != 1 {
		t.Fatalf("zones = %d entries, want 1 readable (%v)", len(zones), ev.Data["zones"])
	}
	if zones[0]["name"] != "good_zone" {
		t.Errorf("zones[0] = %v, want good_zone", zones[0])
	}
}

func TestCollectSkipsMalformedZones(t *testing.T) {
	root := t.TempDir()
	// Non-numeric temp.
	writeZone(t, root, "thermal_zone0", "garbage_temp", strPtr("not-a-number"))
	// Missing type file.
	writeZone(t, root, "thermal_zone1", "", strPtr("40000"))
	// Empty type file.
	writeZone(t, root, "thermal_zone2", "   ", nil)
	// Missing temp file.
	writeZone(t, root, "thermal_zone3", "no_temp_file", nil)
	// One valid zone proves the scan still works.
	writeZone(t, root, "thermal_zone4", "valid", strPtr("39500"))

	ev := collectOne(t, New(root, 15*time.Second))
	zones := ev.Data["zones"].([]map[string]any)
	if len(zones) != 1 {
		t.Fatalf("zones = %d entries, want 1 (%v)", len(zones), ev.Data["zones"])
	}
	if zones[0]["name"] != "valid" {
		t.Errorf("zones[0] = %v, want valid", zones[0])
	}
}

func TestCollectReadsSymlinkedZones(t *testing.T) {
	// Android exposes thermal_zone* entries as SYMLINKS into the
	// device tree; the dirent IsDir bit is false for them. This
	// regression test reproduces the real sysfs shape.
	real := t.TempDir()
	target := filepath.Join(real, "target0")
	if err := os.MkdirAll(target, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(target, "type"), []byte("pmi632-tz\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(target, "temp"), []byte("37000\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	root := t.TempDir()
	if err := os.Symlink(target, filepath.Join(root, "thermal_zone0")); err != nil {
		t.Skipf("symlink unavailable: %v", err)
	}

	ev := collectOne(t, New(root, 15*time.Second))
	zones := ev.Data["zones"].([]map[string]any)
	if len(zones) != 1 || zones[0]["name"] != "pmi632-tz" || zones[0]["temp_c"] != 37.0 {
		t.Errorf("symlinked zone not read: %v", zones)
	}
	if got := ev.Data["hottest_c"]; got != 37.0 {
		t.Errorf("hottest_c = %v, want 37.0", got)
	}
}

func TestCollectIgnoresNonZoneEntries(t *testing.T) {
	root := t.TempDir()
	writeZone(t, root, "thermal_zone0", "real", strPtr("40000"))
	// cooling_device dirs and stray files must not be picked up.
	if err := os.MkdirAll(filepath.Join(root, "cooling_device0"), 0o755); err != nil {
		t.Fatal(err)
	}
	bogus := filepath.Join(root, "thermal_zoneX")
	if err := os.MkdirAll(bogus, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(bogus, "type"), []byte("bogus"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "not_a_zone"), []byte("junk"), 0o644); err != nil {
		t.Fatal(err)
	}

	ev := collectOne(t, New(root, 15*time.Second))
	zones := ev.Data["zones"].([]map[string]any)
	if len(zones) != 1 || zones[0]["name"] != "real" {
		t.Errorf("zones = %v, want exactly the real zone", zones)
	}
}

func TestCollectHonorsContextCancellation(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := New(t.TempDir(), 15*time.Second).Collect(ctx); err == nil {
		t.Error("canceled context must abort the tick with an error")
	}
}

func TestNegativeAndFractionalTemps(t *testing.T) {
	root := t.TempDir()
	writeZone(t, root, "thermal_zone0", "cold_zone", strPtr("-12500"))
	writeZone(t, root, "thermal_zone1", "precise", strPtr("37555"))

	ev := collectOne(t, New(root, 15*time.Second))
	zones := ev.Data["zones"].([]map[string]any)
	if zones[0]["temp_c"] != -12.5 {
		t.Errorf("zones[0] = %v, want -12.5", zones[0])
	}
	if zones[1]["temp_c"] != 37.555 {
		t.Errorf("zones[1] = %v, want 37.555", zones[1])
	}
	if got := ev.Data["hottest_c"]; got != 37.555 {
		t.Errorf("hottest_c = %v, want 37.555 (max ignores negatives)", got)
	}
}
