// Package shellsource implements the shared Shizuku shell (rish) source
// defined in TDD §5.6.
//
// Some cross-UID telemetry (/proc/stat, /proc/net/dev, /proc/loadavg) is
// not readable by the Termux UID because of SELinux/hidepid restrictions
// and must be read through Shizuku shell (rish). Shizuku executes
// commands serially, so parallel per-collector invocations are
// forbidden: Source performs ONE combined invocation per tick and
// fans the parsed result out to the host, process and network
// collectors via an invocation slot plus a min-age cache.
//
// The rish command string is fixed and read-only; no external input is
// forwarded to the shell (TDD §9). Failures are reported as telemetry
// unavailable (Reading.OK=false), never as zero values.
package shellsource

import (
	"bytes"
	"context"
	"fmt"
	"os/exec"
	"strconv"
	"strings"
	"sync"
	"time"
)

// minCacheAge is how long a completed snapshot stays fresh. It is a
// package-level var so tests can shorten it. The value matches the
// practical rish sampling floor of ~2s from TDD §5.6: any caller
// arriving within this window of the last snapshot shares that result
// instead of queueing a new serial Shizuku invocation.
var minCacheAge = 2 * time.Second

// Reading is one parsed snapshot of the combined rish telemetry.
// A single Reading is shared by all consumers of a tick; section
// parsing is all-or-nothing so consumers never see partial zero
// values masquerading as real telemetry (Honest Visibility, TDD §5.6).
type Reading struct {
	At     time.Time
	OK     bool
	Err    string
	Idle   uint64  // /proc/stat cpu idle + iowait ticks
	Total  uint64  // /proc/stat cpu total ticks (sum of all fields)
	Iface  string  // requested interface name
	Rx     uint64  // /proc/net/dev rx bytes for Iface
	Tx     uint64  // /proc/net/dev tx bytes for Iface
	Load1  float64 // /proc/loadavg 1-minute load
	Load5  float64 // /proc/loadavg 5-minute load
	Load15 float64 // /proc/loadavg 15-minute load
	Btime  int64   // /proc/stat btime (boot epoch seconds)
}

// Source runs the fixed rish command through the wrapper binary
// (~/bin_rish_env, which execs ~/rish with the Android environment).
// It is safe for concurrent use.
type Source struct {
	rishPath string
	iface    string
	timeout  time.Duration

	// slot is a capacity-1 channel used as a context-aware semaphore:
	// it both deduplicates concurrent callers and serializes
	// invocations, and waiters can give up on ctx cancellation.
	slot chan struct{}

	muSync   sync.Mutex // guards last/lastAt/hasCache
	last     Reading
	lastAt   time.Time
	hasCache bool

	// runFn produces the raw combined output; overridable in tests.
	runFn func(ctx context.Context) (string, error)
}

// NewSource creates a Source. rishPath must point at the wrapper
// (~/bin_rish_env) — never at the rish binary directly: the wrapper
// sets up the Android environment and RISH_APPLICATION_ID. iface is the
// network interface sampled from /proc/net/dev (default wlan0 when
// empty). timeout bounds each invocation (default 12s).
func NewSource(rishPath, iface string, timeout time.Duration) *Source {
	if rishPath == "" {
		rishPath = "~/bin_rish_env"
	}
	if iface == "" {
		iface = "wlan0"
	}
	if timeout <= 0 {
		timeout = 12 * time.Second
	}
	return &Source{
		rishPath: rishPath,
		iface:    iface,
		timeout:  timeout,
		slot:     make(chan struct{}, 1),
	}
}

// command is the FIXED, read-only rish command. The only variable part
// is the interface name taken from local (trusted) configuration; it is
// validated below so no external input can reach the shell (TDD §9).
func (s *Source) command() (string, error) {
	if !validIface(s.iface) {
		return "", fmt.Errorf("invalid interface name %q", s.iface)
	}
	return fmt.Sprintf("head -1 /proc/stat; grep -w %s /proc/net/dev; cat /proc/loadavg; grep btime /proc/stat", s.iface), nil
}

func validIface(iface string) bool {
	if iface == "" || len(iface) > 15 { // IFNAMSIZ-1
		return false
	}
	for _, r := range iface {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9':
		case r == '.' || r == '-' || r == '_' || r == '@' || r == ':':
		default:
			return false
		}
	}
	return true
}

// Snapshot returns one telemetry reading. Concurrent callers share a
// single rish invocation: the first caller runs it, the others receive
// the cached result. A caller arriving within minCacheAge of the last
// completed snapshot also reuses it. It never panics and never blocks
// longer than one invocation timeout; on any failure the returned
// Reading has OK=false and Err set.
func (s *Source) Snapshot(ctx context.Context) Reading {
	// Acquire the invocation slot, or give up promptly if the caller's
	// context is done (e.g. agent shutdown while another rish call is
	// in flight).
	select {
	case s.slot <- struct{}{}:
		defer func() { <-s.slot }()
	case <-ctx.Done():
		return Reading{At: time.Now(), Iface: s.iface, OK: false, Err: "snapshot canceled waiting for rish slot: " + ctx.Err().Error()}
	}

	// Serve from cache when fresh enough: this is what lets host and
	// network collectors share one Shizuku invocation per tick.
	s.muSync.Lock()
	cached, cachedAt, has := s.last, s.lastAt, s.hasCache
	s.muSync.Unlock()
	if has && time.Since(cachedAt) < minCacheAge {
		return cached
	}

	at := time.Now()
	reading := s.runAndParse(ctx, at)

	s.muSync.Lock()
	s.last, s.lastAt, s.hasCache = reading, at, true
	s.muSync.Unlock()
	return reading
}

func (s *Source) runAndParse(ctx context.Context, at time.Time) Reading {
	reading := Reading{At: at, Iface: s.iface}

	if _, err := s.command(); err != nil {
		reading.Err = err.Error()
		return reading
	}

	run := s.runFn
	if run == nil {
		run = s.execRish
	}
	ctx, cancel := context.WithTimeout(ctx, s.timeout)
	defer cancel()
	out, runErr := run(ctx)

	// A context deadline means the invocation exceeded its hard budget:
	// skip parsing entirely and report unavailable.
	if ctx.Err() != nil {
		reading.Err = fmt.Sprintf("rish invocation failed after %s: %v", s.timeout, ctx.Err())
		return reading
	}

	// The wrapper/rish exit code is unreliable over a PTY (it usually
	// dies with EIO/255 even on success), so parse whatever combined
	// output was captured; a complete parse is trusted over the exit
	// code. A failed run with incomplete output reports both causes.
	reading = parseOutput(out, s.iface, at)
	if reading.OK {
		return reading
	}
	if runErr != nil {
		reading.Err = fmt.Sprintf("rish exit error: %v; %s", runErr, reading.Err)
	}
	return reading
}

// waitDelay bounds how long Wait may block on I/O pipes after the
// process is killed on timeout: the wrapper may leave grandchildren
// (e.g. a shell child of rish) holding the stdout pipe, and without
// this bound cmd.Run would block until those grandchildren exit —
// far beyond the per-invocation timeout.
const waitDelay = 200 * time.Millisecond

// execRish runs the wrapper and returns the combined stdout+stderr as
// one stream (the Shizuku shell merges part of the output into stderr,
// so both are captured together and parsed as a single stream).
func (s *Source) execRish(ctx context.Context) (string, error) {
	cmdStr, err := s.command()
	if err != nil {
		return "", err
	}
	// The fixed command is passed shell-style to the wrapper as two
	// arguments ("-c" + command), matching the proven rish invocation
	// (rish -c <cmd>). The command is fixed at build time apart from
	// the validated interface name; no external input is forwarded.
	var buf bytes.Buffer
	cmd := exec.CommandContext(ctx, s.rishPath, "-c", cmdStr)
	cmd.Stdout = &buf
	cmd.Stderr = &buf // same writer: exec merges into one pipe, one stream
	cmd.WaitDelay = waitDelay
	runErr := cmd.Run()
	return buf.String(), runErr
}

// parseOutput parses the combined rish output stream by line shape,
// independent of ordering:
//
//   - line starting "cpu "       → idle = fields[3]+fields[4], total = sum(fields[1:])
//   - line containing "<iface>:" → rx = fields[0], tx = fields[8] after the colon
//   - loadavg line               → first 3 floats
//   - line "btime N"             → btime
//
// It returns OK=false with a descriptive Err when any section is
// missing or unparsable. Zero values are never treated as success
// markers; section presence is tracked explicitly.
func parseOutput(raw, iface string, at time.Time) Reading {
	r := Reading{At: at, Iface: iface}

	var problems []string
	var sawCPU, sawIface, sawLoad, sawBtime bool
	for _, line := range strings.Split(raw, "\n") {
		line = strings.TrimRight(line, "\r")
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}

		fields := strings.Fields(line)

		switch {
		case fields[0] == "cpu" && len(fields) >= 5:
			if sawCPU {
				continue // keep the first aggregate cpu line
			}
			idle, err1 := strconv.ParseUint(fields[3], 10, 64)
			iowait, err2 := strconv.ParseUint(fields[4], 10, 64)
			if err1 != nil || err2 != nil {
				problems = append(problems, "cpu line unparsable: "+line)
				continue
			}
			var total uint64
			bad := false
			for _, f := range fields[1:] {
				v, err := strconv.ParseUint(f, 10, 64)
				if err != nil {
					problems = append(problems, "cpu field unparsable: "+f)
					bad = true
					break
				}
				total += v
			}
			if bad {
				continue
			}
			r.Idle, r.Total = idle+iowait, total
			sawCPU = true

		case fields[0] == "btime" && len(fields) >= 2:
			v, err := strconv.ParseInt(fields[1], 10, 64)
			if err != nil {
				problems = append(problems, "btime value unparsable: "+line)
				continue
			}
			r.Btime = v
			sawBtime = true

		case !sawIface && ifaceLineValue(line, iface, &r):
			sawIface = true

		case !sawLoad && len(fields) >= 3 && isLoadavg(fields):
			r.Load1, _ = strconv.ParseFloat(fields[0], 64)
			r.Load5, _ = strconv.ParseFloat(fields[1], 64)
			r.Load15, _ = strconv.ParseFloat(fields[2], 64)
			sawLoad = true
		}
	}

	if !sawCPU {
		problems = append(problems, "cpu line not found in rish output")
	}
	if !sawIface {
		problems = append(problems, fmt.Sprintf("interface %s line not found in rish output", iface))
	}
	if !sawLoad {
		problems = append(problems, "loadavg line not found in rish output")
	}
	if !sawBtime {
		problems = append(problems, "btime line not found in rish output")
	}

	if len(problems) > 0 {
		return Reading{At: at, Iface: iface, OK: false, Err: strings.Join(problems, "; ")}
	}
	r.OK = true
	return r
}

// ifaceLineValue parses a /proc/net/dev line for iface, storing rx/tx
// into r and returning true on success. A line looks like
// "  wlan0: 12345 6789 ... 98765 43210 ..." with rx bytes as the first
// field after the colon and tx bytes as field 8.
func ifaceLineValue(line, iface string, r *Reading) bool {
	idx := strings.Index(line, iface+":")
	if idx < 0 {
		return false
	}
	after := line[idx+len(iface)+1:]
	fields := strings.Fields(after)
	if len(fields) < 9 {
		return false
	}
	rx, err1 := strconv.ParseUint(fields[0], 10, 64)
	tx, err2 := strconv.ParseUint(fields[8], 10, 64)
	if err1 != nil || err2 != nil {
		return false
	}
	r.Rx, r.Tx = rx, tx
	return true
}

// isLoadavg reports whether the first three fields are floats — the
// loadavg line shape "0.52 0.58 0.60 2/1234 5678".
func isLoadavg(fields []string) bool {
	for _, f := range fields[:3] {
		if _, err := strconv.ParseFloat(f, 64); err != nil {
			return false
		}
	}
	return true
}
