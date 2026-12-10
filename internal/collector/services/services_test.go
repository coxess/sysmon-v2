package services

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"android-sysmon/internal/collector"
	"android-sysmon/internal/event"
)

// writeService creates a runit service tree under root: root/name/
// supervise/{pid,ok}. Empty pidFile or okFile content skips that file;
// pid "0" exercises the non-positive guard.
func writeService(t *testing.T, root, name, pidFile, okFile string) string {
	t.Helper()
	supervise := filepath.Join(root, name, superviseDir)
	if err := os.MkdirAll(supervise, 0o755); err != nil {
		t.Fatalf("mkdir %s: %v", supervise, err)
	}
	if pidFile != "" {
		if err := os.WriteFile(filepath.Join(supervise, "pid"), []byte(pidFile), 0o644); err != nil {
			t.Fatalf("write pid: %v", err)
		}
	}
	if okFile != "" {
		if err := os.WriteFile(filepath.Join(supervise, "ok"), []byte(okFile), 0o644); err != nil {
			t.Fatalf("write ok: %v", err)
		}
	}
	return supervise
}

// servicesOf extracts the services array from a service.status event.
func servicesOf(t *testing.T, ev event.Event) []map[string]any {
	t.Helper()
	arr, ok := ev.Data["services"].([]map[string]any)
	if !ok {
		t.Fatalf("Data[services] has wrong shape: %T (%v)", ev.Data["services"], ev.Data["services"])
	}
	return arr
}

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
	c := New("/tmp/sv", nil, 0)
	if c.Name() != Name {
		t.Errorf("Name() = %q, want %q", c.Name(), Name)
	}
	if c.Interval() != DefaultInterval {
		t.Errorf("New(...,0).Interval() = %v, want %v (M12: 15s)", c.Interval(), DefaultInterval)
	}
	if _, ok := c.(collector.Collector); !ok {
		t.Error("New does not satisfy collector.Collector")
	}
	if got := New("/tmp/sv", nil, 30*time.Second).Interval(); got != 30*time.Second {
		t.Errorf("explicit interval not honored: %v", got)
	}
}

func TestCollectServiceUp(t *testing.T) {
	root := t.TempDir()
	writeService(t, root, "sshd", "11114\n", "\x00")

	ev := collectOne(t, New(root, []string{"sshd"}, 15*time.Second))

	if ev.Type != event.TypeServiceStatus {
		t.Errorf("Type = %q, want %q", ev.Type, event.TypeServiceStatus)
	}
	if ev.Severity != event.SeverityInfo {
		t.Errorf("Severity = %q, want %q", ev.Severity, event.SeverityInfo)
	}
	if ev.Source != Name {
		t.Errorf("Source = %q, want %q", ev.Source, Name)
	}

	svcs := servicesOf(t, ev)
	if len(svcs) != 1 {
		t.Fatalf("services = %d entries, want 1", len(svcs))
	}
	s := svcs[0]
	if s["name"] != "sshd" || s["up"] != true {
		t.Errorf("service = %v, want {sshd up:true}", s)
	}
	if got, ok := s["pid"].(int); !ok || got != 11114 {
		t.Errorf("pid = %v (%T), want int 11114", s["pid"], s["pid"])
	}
	if _, ok := s["status_reason"]; ok {
		t.Errorf("up service must not carry status_reason: %v", s)
	}
}

func TestCollectServiceDownNoOkMarker(t *testing.T) {
	root := t.TempDir()
	// pid present but ok file lacks the NUL marker: down.
	writeService(t, root, "nginx", "11915\n", "x")

	ev := collectOne(t, New(root, []string{"nginx"}, 15*time.Second))
	s := servicesOf(t, ev)[0]
	if s["up"] != false {
		t.Errorf("service = %v, want up:false without NUL in ok", s)
	}
	if _, ok := s["pid"]; ok {
		t.Errorf("down service must omit pid: %v", s)
	}
}

func TestCollectServiceDownEmptyOkFile(t *testing.T) {
	// A regular file that exists but is empty contains no NUL marker:
	// down (distinct from the FIFO case, where an empty READ is the
	// healthy steady state).
	root := t.TempDir()
	writeService(t, root, "mysqld", "11107\n", "")

	ev := collectOne(t, New(root, []string{"mysqld"}, 15*time.Second))
	s := servicesOf(t, ev)[0]
	if s["up"] != false {
		t.Errorf("service = %v, want up:false for empty regular ok file", s)
	}
}

func TestCollectServiceDownNoPidFile(t *testing.T) {
	root := t.TempDir()
	writeService(t, root, "php-fpm", "", "\x00")

	ev := collectOne(t, New(root, []string{"php-fpm"}, 15*time.Second))
	s := servicesOf(t, ev)[0]
	if s["up"] != false {
		t.Errorf("service = %v, want up:false without pid file", s)
	}
}

func TestCollectServiceDownNonPositivePid(t *testing.T) {
	root := t.TempDir()
	writeService(t, root, "svc", "0\n", "\x00")
	writeService(t, root, "svc-neg", "-5\n", "\x00")
	writeService(t, root, "svc-junk", "not-a-pid\n", "\x00")

	ev := collectOne(t, New(root, []string{"svc", "svc-neg", "svc-junk"}, 15*time.Second))
	for _, s := range servicesOf(t, ev) {
		if s["up"] != false {
			t.Errorf("service %v must be down (non-positive/invalid pid)", s["name"])
		}
		if _, ok := s["pid"]; ok {
			t.Errorf("down service %v must omit pid", s["name"])
		}
	}
}

func TestCollectNotFoundService(t *testing.T) {
	root := t.TempDir() // nothing on disk

	ev := collectOne(t, New(root, []string{"cloudflared"}, 15*time.Second))
	s := servicesOf(t, ev)[0]
	if s["name"] != "cloudflared" || s["up"] != false {
		t.Errorf("service = %v, want {cloudflared up:false}", s)
	}
	if s["status_reason"] != statusReasonNotFound {
		t.Errorf("status_reason = %v, want %q", s["status_reason"], statusReasonNotFound)
	}
}

func TestCollectMissingSuperviseDir(t *testing.T) {
	root := t.TempDir()
	if err := os.MkdirAll(filepath.Join(root, "half-svc"), 0o755); err != nil {
		t.Fatal(err)
	}

	ev := collectOne(t, New(root, []string{"half-svc"}, 15*time.Second))
	s := servicesOf(t, ev)[0]
	if s["up"] != false || s["status_reason"] != statusReasonNotFound {
		t.Errorf("service = %v, want down + not-found when supervise/ is absent", s)
	}
}

func TestCollectIndividualFailureNeverFailsTick(t *testing.T) {
	root := t.TempDir()
	writeService(t, root, "healthy", "42\n", "\x00")
	// Broken service: supervise/pid is unreadable (0o000).
	broken := writeService(t, root, "broken", "43\n", "\x00")
	if err := os.Chmod(filepath.Join(broken, "pid"), 0o000); err != nil {
		t.Fatalf("chmod pid: %v", err)
	}
	t.Cleanup(func() { _ = os.Chmod(filepath.Join(broken, "pid"), 0o644) })

	evs, err := New(root, []string{"healthy", "broken"}, 15*time.Second).
		Collect(context.Background())
	if err != nil {
		t.Fatalf("one broken service must not fail the tick: %v", err)
	}
	if len(evs) != 1 {
		t.Fatalf("got %d events, want 1", len(evs))
	}
	svcs := servicesOf(t, evs[0])
	if len(svcs) != 2 {
		t.Fatalf("services = %d entries, want 2", len(svcs))
	}
	// Order follows the configured names: healthy first.
	if svcs[0]["up"] != true || svcs[0]["name"] != "healthy" {
		t.Errorf("healthy = %v, want up", svcs[0])
	}
	if svcs[1]["up"] != false || svcs[1]["name"] != "broken" {
		t.Errorf("broken = %v, want down", svcs[1])
	}
}

func TestCollectHonorsContextCancellation(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := New(t.TempDir(), []string{"x"}, 15*time.Second).Collect(ctx); err == nil {
		t.Error("canceled context must abort the tick with an error")
	}
}

func TestCollectEmptyNamesYieldsEmptyArray(t *testing.T) {
	ev := collectOne(t, New(t.TempDir(), nil, 15*time.Second))
	svcs := servicesOf(t, ev)
	if len(svcs) != 0 {
		t.Errorf("no configured names must yield an empty array, got %v", svcs)
	}
}

func TestCollectIgnoresBlankNames(t *testing.T) {
	root := t.TempDir()
	writeService(t, root, "sshd", "7\n", "\x00")

	ev := collectOne(t, New(root, []string{"", "   ", "sshd"}, 15*time.Second))
	svcs := servicesOf(t, ev)
	if len(svcs) != 1 || svcs[0]["name"] != "sshd" {
		t.Errorf("blank configured names must be ignored, got %v", svcs)
	}
}

func TestCollectRejectsNameTraversal(t *testing.T) {
	// A malicious config name must not escape svdir ("../other/svc").
	root := t.TempDir()
	evil := filepath.Join(root, "outside", "svc", superviseDir)
	if err := os.MkdirAll(evil, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(evil, "pid"), []byte("9\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(evil, "ok"), []byte("\x00"), 0o644); err != nil {
		t.Fatal(err)
	}

	ev := collectOne(t, New(filepath.Join(root, "svdir"), []string{"../outside/svc"}, 15*time.Second))
	s := servicesOf(t, ev)[0]
	if s["up"] != false {
		t.Errorf("traversal name must not resolve outside svdir: %v", s)
	}
}

func TestCollectReadsRealRunitFifoOkFile(t *testing.T) {
	// The target device exposes supervise/ok as a FIFO (verified on
	// Android 12 / Termux). The collector must read it non-blocking:
	// an empty FIFO read is the healthy steady state (no pending
	// writer) and counts as the ok marker being present.
	root := t.TempDir()
	supervise := writeService(t, root, "fifo-svc", "8609\n", "")
	okPath := filepath.Join(supervise, "ok") // not written: created as FIFO
	if err := mkfifo(okPath); err != nil {
		t.Skipf("cannot create FIFO on this platform: %v", err)
	}
	t.Cleanup(func() { _ = os.Remove(okPath) })

	ev := collectOne(t, New(root, []string{"fifo-svc"}, 15*time.Second))
	s := servicesOf(t, ev)[0]
	if s["up"] != true || s["pid"] != 8609 {
		t.Errorf("healthy FIFO service = %v, want up with pid 8609", s)
	}
}
