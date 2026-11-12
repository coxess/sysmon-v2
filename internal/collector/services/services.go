// Package services implements the runit services status collector
// (IMPLEMENTATION_PLAN Milestone 12). For every configured service name
// it reads the supervision state from the runit service directory and
// emits exactly one service.status event (Severity INFO, Source
// "services") carrying one entry per configured name.
//
// A service is up when <svdir>/<name>/supervise/pid exists, contains a
// positive integer pid, and <svdir>/<name>/supervise/ok contains the
// runit ok marker NUL byte (runit convention). A name not present on
// disk is reported as up:false with status_reason "not-found" instead
// of being silently dropped (Honest Visibility: a configured service
// that vanished stays visible).
//
// Device note (target: Android 12 / Termux): runit exposes
// supervise/ok as a FIFO, so the ok marker is read with a non-blocking
// open (O_RDONLY|O_NONBLOCK) — a blocking read would stall the
// collector goroutine forever. Regular-file supervise/ok layouts (as
// produced by hermetic test fixtures) read through the same path.
//
// Honest Visibility (TDD §9): individual read failures never fail the
// whole tick; the affected service is reported down (up:false) and the
// event is still emitted.
package services

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"

	"android-sysmon/internal/collector"
	"android-sysmon/internal/event"
)

const (
	// Name is the collector identity and the event Source field.
	Name = "services"
	// DefaultInterval is the services sampling period (M12 contract:
	// 15 seconds).
	DefaultInterval = 15 * time.Second
	// superviseDir is the runit supervision subdirectory name.
	superviseDir = "supervise"
	// okMarker is the runit convention marking a functioning
	// supervisor: supervise/ok contains at least one NUL byte.
	okMarker = "\x00"
	// statusReasonNotFound marks a configured name absent on disk.
	statusReasonNotFound = "not-found"
	// readLimit bounds how many bytes are read from supervise/ok; the
	// marker is the first NUL byte, so a tiny window suffices.
	readLimit = 64
)

// svc is one configured service's observed status.
type svc struct {
	name string
	up   bool
	pid  int
}

// servicesCollector implements collector.Collector for runit services.
type servicesCollector struct {
	svdir    string
	names    []string
	interval time.Duration
}

// Compile-time assertion: *servicesCollector implements collector.Collector.
var _ collector.Collector = (*servicesCollector)(nil)

// New creates a services collector checking the configured runit
// service names under svdir every interval. A non-positive interval
// falls back to DefaultInterval (15s).
func New(svdir string, names []string, interval time.Duration) collector.Collector {
	return &servicesCollector{
		svdir:    svdir,
		names:    append([]string(nil), names...),
		interval: normalize(interval),
	}
}

// normalize clamps a non-positive interval to the M12 default.
func normalize(d time.Duration) time.Duration {
	if d <= 0 {
		return DefaultInterval
	}
	return d
}

// Name implements collector.Collector.
func (c *servicesCollector) Name() string { return Name }

// Interval implements collector.Collector.
func (c *servicesCollector) Interval() time.Duration { return c.interval }

// Collect implements collector.Collector: it checks every configured
// service and emits exactly one service.status event. Failures on
// individual services are absorbed into that service's entry (up:false)
// — never into a Collect error, so one unreadable service dir cannot
// hide the status of the others.
func (c *servicesCollector) Collect(ctx context.Context) ([]event.Event, error) {
	if err := ctx.Err(); err != nil {
		return nil, fmt.Errorf("services collector: not sampling, context done: %w", err)
	}

	services := make([]map[string]any, 0, len(c.names))
	for _, name := range c.names {
		if strings.TrimSpace(name) == "" {
			continue // config contract: empty entries are ignored
		}
		services = append(services, c.status(name))
	}

	data := map[string]any{"services": services}
	return []event.Event{
		event.New(event.TypeServiceStatus, event.SeverityInfo, Name, data),
	}, nil
}

// status observes one service. The reported shape is always a map with
// name and up; pid is present only when up, and status_reason is added
// when the configured name is absent from disk.
func (c *servicesCollector) status(name string) map[string]any {
	entry := map[string]any{"name": name}

	// runit service names never contain path separators; a name that
	// would escape svdir is not a service on disk — report not-found
	// instead of reading supervise/ from an arbitrary location.
	if !validName(name) {
		entry["up"] = false
		entry["status_reason"] = statusReasonNotFound
		return entry
	}

	supervise := filepath.Join(c.svdir, name, superviseDir)

	if !dirExists(supervise) {
		entry["up"] = false
		entry["status_reason"] = statusReasonNotFound
		return entry
	}

	pid, ok := readPID(supervise)
	if !ok {
		entry["up"] = false
		return entry
	}
	if !okMarkerPresent(supervise) {
		entry["up"] = false
		return entry
	}

	entry["up"] = true
	entry["pid"] = pid
	return entry
}

// validName reports whether name can address a service below svdir.
// Runit service names are plain directory names; anything containing a
// path separator (or the . / .. specials) must not resolve elsewhere.
func validName(name string) bool {
	return name != "." && name != ".." && !strings.ContainsAny(name, `/\`)
}

// dirExists reports whether path exists and is a directory (or a
// symlink to one; runit service dirs may be symlinks).
func dirExists(path string) bool {
	fi, err := os.Stat(path)
	return err == nil && fi.IsDir()
}

// readPID reads <supervise>/pid and returns the positive integer pid it
// contains. Any read or parse failure, or a non-positive value, reports
// not-ok: a pid we cannot trust must not fabricate an up status.
func readPID(supervise string) (int, bool) {
	raw, err := os.ReadFile(filepath.Join(supervise, "pid"))
	if err != nil {
		return 0, false
	}
	pid, err := strconv.Atoi(strings.TrimSpace(string(raw)))
	if err != nil || pid <= 0 {
		return 0, false
	}
	return pid, true
}

// okMarkerPresent reports whether <supervise>/ok contains the runit ok
// marker (at least one NUL byte). The file may be a FIFO on real runit
// installs, so the read is non-blocking (O_RDONLY|O_NONBLOCK); with no
// pending writer the FIFO reads empty, which is exactly the healthy
// steady state and still counts as present. Any open error reports
// not-present (Honest Visibility: unverifiable means down).
func okMarkerPresent(supervise string) bool {
	fd, err := os.OpenFile(filepath.Join(supervise, "ok"), os.O_RDONLY|syscall.O_NONBLOCK, 0)
	if err != nil {
		return false
	}
	defer fd.Close()

	buf := make([]byte, readLimit)
	n, err := fd.Read(buf)
	switch {
	case n > 0:
		return strings.Contains(string(buf[:n]), okMarker)
	case err == nil || errors.Is(err, io.EOF):
		// n==0 with no error (or plain EOF) is the FIFO steady
		// state: no pending writer, supervisor functioning — the
		// marker counts as present.
		return true
	default:
		// Any other read error leaves the marker unverifiable.
		return false
	}
}
