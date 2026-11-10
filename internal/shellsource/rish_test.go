package shellsource

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// realistic combined output: pty noise, \r line endings, banner line,
// and the four sections in command order. The /proc/net/dev line keeps
// the real 16-field shape (rx bytes first after colon, tx bytes field 8).
const goodFixture = "Entering shell...\r\n" +
	"cpu  123456 0 65432 9900000 12345 0 987 0 0 0\r\n" +
	"  wlan0: 123456789 11 12 13 14 15 16 17 987654321 21 22 23 24 25 26 27\r\n" +
	"0.52 0.58 0.60 3/1234 5678\r\n" +
	"btime 1731300000\r\n"

// total = 123456+0+65432+9900000+12345+0+987+0+0+0
const wantTotal = uint64(10102220)
const wantIdle = uint64(9965432) // fields[3]+fields[4] = 65432+9900000

func TestParseOutputGoodFixture(t *testing.T) {
	at := time.Now()
	r := parseOutput(goodFixture, "wlan0", at)

	if !r.OK {
		t.Fatalf("parseOutput(fixture) not OK: %s", r.Err)
	}
	if r.Err != "" {
		t.Errorf("unexpected Err on success: %q", r.Err)
	}
	if r.Idle != wantIdle {
		t.Errorf("Idle = %d, want %d", r.Idle, wantIdle)
	}
	if r.Total != wantTotal {
		t.Errorf("Total = %d, want %d", r.Total, wantTotal)
	}
	if r.Rx != 123456789 {
		t.Errorf("Rx = %d, want 123456789", r.Rx)
	}
	if r.Tx != 987654321 {
		t.Errorf("Tx = %d, want 987654321", r.Tx)
	}
	if r.Load1 != 0.52 || r.Load5 != 0.58 || r.Load15 != 0.60 {
		t.Errorf("loads = %v %v %v, want 0.52 0.58 0.60", r.Load1, r.Load5, r.Load15)
	}
	if r.Btime != 1731300000 {
		t.Errorf("Btime = %d, want 1731300000", r.Btime)
	}
	if r.Iface != "wlan0" {
		t.Errorf("Iface = %q, want wlan0", r.Iface)
	}
	if !r.At.Equal(at) {
		t.Errorf("At = %v, want %v", r.At, at)
	}
}

// The Shizuku shell may merge some output into stderr; order and
// separation must not matter. stderr-only sections, shuffled order.
const shuffledFixture = "0.10 0.20 0.30 1/100 200\n" +
	"btime 1700000000\n" +
	"some rish warning written to stderr\n" +
	"cpu  10 20 30 40 50 60 70 80 90 100\n" +
	"  wlan0: 1 2 3 4 5 6 7 8 9 10 11 12 13 14 15 16\n"

func TestParseOutputShuffledAndMerged(t *testing.T) {
	r := parseOutput(shuffledFixture, "wlan0", time.Now())
	if !r.OK {
		t.Fatalf("not OK: %s", r.Err)
	}
	if r.Idle != 70 || r.Total != 550 { // idle fields[3]+fields[4]=30+40; total 10..100 sum
		t.Errorf("cpu parse wrong: idle=%d total=%d", r.Idle, r.Total)
	}
	if r.Rx != 1 || r.Tx != 9 {
		t.Errorf("net parse wrong: rx=%d tx=%d", r.Rx, r.Tx)
	}
	if r.Load1 != 0.10 || r.Load15 != 0.30 {
		t.Errorf("load parse wrong: %+v", r)
	}
	if r.Btime != 1700000000 {
		t.Errorf("btime = %d", r.Btime)
	}
}

func TestParseOutputFailures(t *testing.T) {
	cases := []struct {
		name    string
		raw     string
		wantSub string // substring expected in Err
	}{
		{"empty", "", "cpu line not found"},
		{"missing iface", "cpu  1 2 3 4 5 6 7 8 9 10\n0.1 0.2 0.3 1/1 1\nbtime 100\n", "interface wlan0 line not found"},
		{"missing btime", "cpu  1 2 3 4 5 6 7 8 9 10\n  wlan0: 1 2 3 4 5 6 7 8 9 10 1 1 1 1 1 1\n0.1 0.2 0.3 1/1 1\n", "btime"},
		{"missing loadavg", "cpu  1 2 3 4 5 6 7 8 9 10\n  wlan0: 1 2 3 4 5 6 7 8 9 10 1 1 1 1 1 1\nbtime 100\n", "loadavg"},
		{"garbage", "android shell nonsense\nnothing here\n", "cpu"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			r := parseOutput(tc.raw, "wlan0", time.Now())
			if r.OK {
				t.Fatalf("expected failure, got OK: %+v", r)
			}
			if r.Err == "" {
				t.Fatal("failure must set Err")
			}
			if !strings.Contains(r.Err, tc.wantSub) {
				t.Errorf("Err %q does not mention %q", r.Err, tc.wantSub)
			}
		})
	}
}

// A loadavg of exactly zero is legitimate on an idle device and must
// not be treated as a missing section.
func TestParseOutputZeroLoadavgIsValid(t *testing.T) {
	raw := "cpu  1 2 3 4 5 6 7 8 9 10\n" +
		"  wlan0: 1 2 3 4 5 6 7 8 9 10 1 1 1 1 1 1\n" +
		"0.00 0.00 0.00 1/1 1\n" +
		"btime 100\n"
	r := parseOutput(raw, "wlan0", time.Now())
	if !r.OK {
		t.Fatalf("zero loadavg rejected: %s", r.Err)
	}
	if r.Load1 != 0 || r.Load15 != 0 {
		t.Errorf("loads = %v %v %v", r.Load1, r.Load5, r.Load15)
	}
}

func stubSource(t *testing.T, run func(ctx context.Context) (string, error)) *Source {
	t.Helper()
	s := NewSource("/nonexistent/bin_rish_env", "wlan0", time.Second)
	s.runFn = run
	return s
}

func TestSnapshotDeduplicatesConcurrentCallers(t *testing.T) {
	// The full dedup mechanism is mutex (in-flight sharing) + min-age
	// cache (post-completion sharing); keep the real 2s min age.
	var calls atomic.Int64
	start := time.Now()
	s := stubSource(t, func(ctx context.Context) (string, error) {
		calls.Add(1)
		time.Sleep(100 * time.Millisecond) // simulate the ~1.7s rish cost
		return goodFixture, nil
	})

	var wg sync.WaitGroup
	results := make([]Reading, 6)
	for i := 0; i < 6; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			results[i] = s.Snapshot(context.Background())
		}(i)
	}
	wg.Wait()

	if got := calls.Load(); got != 1 {
		t.Fatalf("rish invoked %d times, want 1 (concurrent callers must share)", got)
	}
	for i, r := range results {
		if !r.OK {
			t.Errorf("caller %d got failed reading: %s", i, r.Err)
		}
		if r.Total != wantTotal {
			t.Errorf("caller %d got Total=%d", i, r.Total)
		}
	}
	if elapsed := time.Since(start); elapsed > 5*time.Second {
		t.Errorf("snapshots took %s, dedup failed", elapsed)
	}
}

func TestSnapshotMinAgeCache(t *testing.T) {
	origAge := minCacheAge
	minCacheAge = 150 * time.Millisecond
	defer func() { minCacheAge = origAge }()

	var calls atomic.Int64
	s := stubSource(t, func(ctx context.Context) (string, error) {
		calls.Add(1)
		return goodFixture, nil
	})

	r1 := s.Snapshot(context.Background())
	r2 := s.Snapshot(context.Background()) // within min age → cached
	if !r1.OK || !r2.OK || r1.Total != r2.Total || !r1.At.Equal(r2.At) {
		t.Errorf("cached reading differs: %+v vs %+v", r1, r2)
	}
	if got := calls.Load(); got != 1 {
		t.Fatalf("calls = %d, want 1 within min age", got)
	}

	time.Sleep(200 * time.Millisecond) // past min age → new invocation
	s.Snapshot(context.Background())
	if got := calls.Load(); got != 2 {
		t.Errorf("calls = %d, want 2 after cache expiry", got)
	}
}

func TestSnapshotRunFailureBecomesUnavailable(t *testing.T) {
	s := stubSource(t, func(ctx context.Context) (string, error) {
		return "", errors.New("wrapper crashed")
	})
	r := s.Snapshot(context.Background())
	if r.OK {
		t.Fatal("expected OK=false on run failure")
	}
	if !strings.Contains(r.Err, "wrapper crashed") {
		t.Errorf("Err = %q, want mention of wrapper failure", r.Err)
	}
	if r.Iface != "wlan0" {
		t.Errorf("Iface = %q, want wlan0 even on failure", r.Iface)
	}
}

func TestSnapshotRunErrorWithGoodOutputStillParses(t *testing.T) {
	// rish PTY exit codes are unreliable (EIO/255); a complete parse is
	// trusted over the exit code.
	s := stubSource(t, func(ctx context.Context) (string, error) {
		return goodFixture, errors.New("exit status 255")
	})
	r := s.Snapshot(context.Background())
	if !r.OK {
		t.Fatalf("expected OK on complete parse despite exit error: %s", r.Err)
	}
}

func TestSnapshotRespectsCallerContextWhileWaiting(t *testing.T) {
	s := NewSource("x", "wlan0", time.Second)
	s.runFn = func(ctx context.Context) (string, error) {
		return goodFixture, nil
	}
	// Hold the invocation slot: a caller with a dead context must give
	// up instead of waiting for the in-flight call.
	s.slot <- struct{}{}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	r := s.Snapshot(ctx)
	<-s.slot

	if r.OK {
		t.Fatal("expected failure on canceled context")
	}
	if !strings.Contains(r.Err, "canceled") {
		t.Errorf("Err = %q, want mention of cancellation", r.Err)
	}
}

func TestSnapshotNeverRunsRishWithInvalidIface(t *testing.T) {
	var called atomic.Bool
	s := NewSource("x", "wlan0; rm -rf /", time.Second)
	s.runFn = func(ctx context.Context) (string, error) {
		called.Store(true)
		return goodFixture, nil
	}
	r := s.Snapshot(context.Background())
	if r.OK {
		t.Fatal("expected failure for invalid interface name")
	}
	if !strings.Contains(r.Err, "invalid interface") {
		t.Errorf("Err = %q", r.Err)
	}
	if called.Load() {
		t.Error("runFn must not be invoked with an invalid interface name")
	}
}

// The default runner must enforce the per-invocation timeout with a
// real subprocess (no live rish involved: a stub script stands in for
// the wrapper).
func TestExecRishEnforcesTimeout(t *testing.T) {
	dir := t.TempDir()
	script := filepath.Join(dir, "slow_wrapper.sh")
	body := "#!/system/bin/sh\nsleep 30\n"
	if err := os.WriteFile(script, []byte(body), 0o755); err != nil {
		t.Skipf("cannot create stub script: %v", err)
	}
	if _, err := os.Stat("/system/bin/sh"); err != nil {
		t.Skip("/system/bin/sh unavailable")
	}

	s := NewSource(script, "wlan0", 300*time.Millisecond)
	start := time.Now()
	r := s.Snapshot(context.Background())
	elapsed := time.Since(start)

	if r.OK {
		t.Fatal("expected OK=false on timeout")
	}
	if !strings.Contains(r.Err, "after 300ms") {
		t.Errorf("Err = %q, want timeout mention", r.Err)
	}
	if elapsed > 3*time.Second {
		t.Errorf("Snapshot blocked %s, must not exceed the 300ms timeout", elapsed)
	}
}

// The real runner must forward the fixed command to rish in the
// proven shell-style form: -c <command>. The stub records argv into
// its output for inspection.
func TestExecRishPassesShellStyleArgs(t *testing.T) {
	dir := t.TempDir()
	script := filepath.Join(dir, "echo_args.sh")
	body := "#!/system/bin/sh\nprintf '%s|%s\\n' \"$1\" \"$2\"\n"
	if err := os.WriteFile(script, []byte(body), 0o755); err != nil {
		t.Skipf("cannot create stub script: %v", err)
	}
	if _, err := os.Stat("/system/bin/sh"); err != nil {
		t.Skip("/system/bin/sh unavailable")
	}

	s := NewSource(script, "wlan0", 5*time.Second)
	out, err := s.execRish(context.Background())
	if err != nil {
		t.Fatalf("execRish: %v", err)
	}
	want := "-c|head -1 /proc/stat; grep -w wlan0 /proc/net/dev; cat /proc/loadavg; grep btime /proc/stat"
	if strings.TrimSpace(out) != want {
		t.Errorf("argv = %q, want %q (rish -c <fixed command>)", out, want)
	}
}

func TestNewSourceDefaults(t *testing.T) {
	s := NewSource("", "", 0)
	if s.iface != "wlan0" {
		t.Errorf("default iface = %q, want wlan0", s.iface)
	}
	if s.timeout != 12*time.Second {
		t.Errorf("default timeout = %v, want 12s", s.timeout)
	}
	if s.rishPath != "~/bin_rish_env" {
		t.Errorf("default rishPath = %q", s.rishPath)
	}
	if _, err := s.command(); err != nil {
		t.Errorf("command() with defaults failed: %v", err)
	}
}

// TestLiveRishSanityCheck runs the REAL wrapper once to validate the
// parser against actual device output (TDD §5.6). It is skipped unless
// SYSMON_LIVE_RISH_CHECK=1 is set — unit tests must never call live
// rish.
func TestLiveRishSanityCheck(t *testing.T) {
	if os.Getenv("SYSMON_LIVE_RISH_CHECK") != "1" {
		t.Skip("set SYSMON_LIVE_RISH_CHECK=1 to run the live rish sanity check")
	}
	home, err := os.UserHomeDir()
	if err != nil {
		t.Skipf("no home dir: %v", err)
	}
	s := NewSource(filepath.Join(home, "bin_rish_env"), "wlan0", 12*time.Second)
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	r := s.Snapshot(ctx)
	if !r.OK {
		t.Fatalf("live rish reading failed: %s", r.Err)
	}
	t.Logf("live reading: idle=%d total=%d rx=%d tx=%d load=%.2f/%.2f/%.2f btime=%d",
		r.Idle, r.Total, r.Rx, r.Tx, r.Load1, r.Load5, r.Load15, r.Btime)

	if r.Total == 0 || r.Total < r.Idle {
		t.Errorf("cpu counters implausible: idle=%d total=%d", r.Idle, r.Total)
	}
	if r.Btime < 1_500_000_000 {
		t.Errorf("btime implausible: %d", r.Btime)
	}
	if r.Load1 < 0 || r.Rx == 0 || r.Tx == 0 {
		t.Errorf("network/load implausible: rx=%d tx=%d load1=%v", r.Rx, r.Tx, r.Load1)
	}
}

// Compile-time guard for the documented invocation: a Source must be
// usable through its exported surface only.
var _ = fmt.Sprintf
var _ = exec.Command
