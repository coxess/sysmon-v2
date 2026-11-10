// Package filesystem implements the filesystem monitoring collector
// (IMPLEMENTATION_PLAN Milestone 5, TDD §5.4, SRS §3.4).
//
// Mechanism: a polling scanner is the primary and only mechanism.
// Every scan walks each configured path, fingerprints every regular
// file (size, mtime, SHA-256) and compares the result with the
// previous scan to emit file.created / file.modified events. This
// choice is documented per TDD §5.4 ("fsnotify if available, polling
// fallback"): polling behaves identically across Android filesystems,
// avoids inotify watch limits and battery cost on Termux, and keeps
// the collector fully hermetic under test. fsnotify remains available
// in go.mod for a future event-driven layer; the Collector contract
// below would not change.
//
// Baseline policy: the trusted baseline (path -> sha256/size/mtime, a
// single JSON file under dataDir) is written once on the very first
// run and afterwards only through UpdateBaseline (explicit admin
// re-baselining). Observed changes never rewrite the baseline
// (IMPLEMENTATION_PLAN M5 DoD).
//
// Design decisions:
//
//   - The first observed scan of a process lifetime never emits
//     events: with no baseline on disk it builds the baseline
//     (initial state is silent); with an existing baseline (restart)
//     it only adopts the observation state. This prevents a start-up
//     event storm.
//   - Deletions update the observation state silently: TDD §4.2
//     defines no deletion event type for source "filesystem". A
//     recreated file is reported as file.created again and is
//     compared against the (stale) baseline via baseline_match.
//   - Symlinks are never followed, inside or outside a watched root;
//     only a configured root path itself may be a symlink.
//   - Unreadable files and directories are skipped silently so one
//     bad path never stops the collector.
//   - Files larger than maxHashSize are not hashed; they are reported
//     with hash_skipped=true instead of a fake or truncated digest.
package filesystem

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"sync"
	"time"

	"android-sysmon/internal/collector"
	"android-sysmon/internal/event"
)

const (
	// sourceName is both the collector Name and the Event.Source value
	// (TDD §4.2: source "filesystem").
	sourceName = "filesystem"

	// defaultInterval is used when New receives a non-positive interval.
	defaultInterval = 30 * time.Second

	// maxHashSize caps SHA-256 hashing: regular files with a size up to
	// and including this limit are hashed; larger files are reported
	// with hash_skipped=true instead of an unreliable digest.
	maxHashSize int64 = 50 << 20 // 50 MB
)

// errHashTooBig signals that a file crossed maxHashSize while it was
// being read; the caller records hash_skipped instead of failing the
// scan.
var errHashTooBig = errors.New("file larger than hash size cap")

// fileState is one observed snapshot of a regular file.
type fileState struct {
	SHA256      string // empty when HashSkipped
	Size        int64
	MtimeUnix   int64
	HashSkipped bool
}

// equal reports whether two observations describe identical content,
// size and modification time.
func (s fileState) equal(other fileState) bool {
	return s.SHA256 == other.SHA256 &&
		s.Size == other.Size &&
		s.MtimeUnix == other.MtimeUnix &&
		s.HashSkipped == other.HashSkipped
}

// Collector watches the configured paths by polling: every Collect
// call walks each path, fingerprints every regular file and compares
// the result with the previous scan. See the package comment for the
// full mechanism and baseline policy.
//
// Collect and UpdateBaseline are safe for concurrent use.
type Collector struct {
	paths    []string
	dataDir  string
	interval time.Duration

	mu             sync.Mutex
	state          map[string]fileState // last observed scan
	baseline       baselineFile         // trusted reference
	baselineLoaded bool
}

// Compile-time assertion: *Collector satisfies the frozen M1 contract.
var _ collector.Collector = (*Collector)(nil)

// New returns a filesystem collector watching paths, persisting its
// integrity baseline under dataDir and sampling every interval. A
// non-positive interval falls back to defaultInterval. UpdateBaseline
// is reachable through the concrete *filesystem.Collector type.
func New(paths []string, dataDir string, interval time.Duration) collector.Collector {
	c := &Collector{
		dataDir:  dataDir,
		interval: defaultInterval,
	}
	seen := make(map[string]bool, len(paths))
	for _, p := range paths {
		if p == "" {
			continue
		}
		p = filepath.Clean(p)
		if !seen[p] {
			seen[p] = true
			c.paths = append(c.paths, p)
		}
	}
	if interval > 0 {
		c.interval = interval
	}
	return c
}

// Name implements collector.Collector.
func (c *Collector) Name() string { return sourceName }

// Interval implements collector.Collector.
func (c *Collector) Interval() time.Duration { return c.interval }

// Collect implements collector.Collector. It performs one polling
// scan and returns the transitions since the previous scan: files
// absent from the previous scan are reported as file.created, files
// whose size, mtime or SHA-256 changed as file.modified (both
// Severity LOW, TDD §4.2). The first observed scan of a process
// lifetime never emits events (see package comment). Deletions only
// update the internal state.
func (c *Collector) Collect(ctx context.Context) ([]event.Event, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	scan, err := c.scanAll(ctx)
	if err != nil {
		return nil, err
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}

	c.mu.Lock()
	defer c.mu.Unlock()

	if !c.baselineLoaded {
		b, err := readBaseline(c.baselinePath())
		if err != nil {
			return nil, err
		}
		c.baselineLoaded = true
		if b == nil {
			// First run with no baseline: build one from the current
			// state and emit nothing (no integrity noise for the
			// initial state).
			b = toBaseline(scan)
			if err := saveBaseline(c.baselinePath(), b); err != nil {
				c.baselineLoaded = false
				return nil, fmt.Errorf("filesystem: persist initial baseline: %w", err)
			}
			c.baseline = b
			c.state = scan
			return nil, nil
		}
		// A baseline already exists (restart): adopt the current scan
		// as the observation origin without emitting events.
		c.baseline = b
		c.state = scan
		return nil, nil
	}

	// Transitions vs the previous scan. The baseline is never updated
	// here; it is only read for baseline_match.
	type transition struct {
		path    string
		created bool
		current fileState
	}
	changes := make([]transition, 0, len(scan))
	for path, current := range scan {
		prev, known := c.state[path]
		switch {
		case !known:
			changes = append(changes, transition{path: path, created: true, current: current})
		case !prev.equal(current):
			changes = append(changes, transition{path: path, current: current})
		}
	}
	c.state = scan

	sort.Slice(changes, func(i, j int) bool { return changes[i].path < changes[j].path })

	events := make([]event.Event, 0, len(changes))
	for _, ch := range changes {
		typ := event.TypeFileModified
		if ch.created {
			typ = event.TypeFileCreated
		}
		events = append(events, event.New(typ, event.SeverityLow, sourceName, map[string]any{
			"path":           ch.path,
			"sha256":         ch.current.SHA256,
			"size":           ch.current.Size,
			"mtime_unix":     ch.current.MtimeUnix,
			"baseline_match": matchBaseline(c.baseline, ch.path, ch.current),
			"hash_skipped":   ch.current.HashSkipped,
		}))
	}
	return events, nil
}

// UpdateBaseline rescans every configured path and rewrites the
// integrity baseline from the current state. It never emits events
// and is the only way the baseline changes after the initial run
// (IMPLEMENTATION_PLAN M5 DoD: no automatic baseline updates).
func (c *Collector) UpdateBaseline() error {
	scan, err := c.scanAll(context.Background())
	if err != nil {
		return err
	}
	b := toBaseline(scan)
	if err := saveBaseline(c.baselinePath(), b); err != nil {
		return fmt.Errorf("filesystem: persist baseline: %w", err)
	}
	c.mu.Lock()
	c.baseline = b
	c.baselineLoaded = true
	c.mu.Unlock()
	return nil
}

// scanAll walks every configured path into one path-keyed snapshot.
// Overlapping configured roots converge on the same keys, so a file
// seen through two roots is recorded once.
func (c *Collector) scanAll(ctx context.Context) (map[string]fileState, error) {
	out := make(map[string]fileState)
	for _, root := range c.paths {
		if err := scanPath(ctx, root, out); err != nil {
			return nil, err
		}
	}
	return out, nil
}

// scanPath records the regular files below path. Errors on individual
// entries are skipped silently; only ctx cancellation aborts a scan.
func scanPath(ctx context.Context, path string, out map[string]fileState) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	info, err := os.Stat(path)
	if err != nil {
		return nil // vanished or inaccessible root: skip silently
	}
	switch {
	case info.Mode().IsRegular():
		addFileState(path, info, out)
		return nil
	case info.IsDir():
		return scanDir(ctx, path, out)
	default:
		return nil // sockets, devices, ...: not monitored
	}
}

// scanDir walks dir depth-first. Symbolic links are never followed
// (their targets, wherever they point, are not part of the watched
// tree); only the configured root path itself may be a symlink, which
// scanPath resolves via os.Stat.
func scanDir(ctx context.Context, dir string, out map[string]fileState) error {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil // unreadable directory: skip silently
	}
	for _, e := range entries {
		if err := ctx.Err(); err != nil {
			return err
		}
		full := filepath.Join(dir, e.Name())
		switch t := e.Type(); {
		case t.IsDir():
			if err := scanDir(ctx, full, out); err != nil {
				return err
			}
		case t.IsRegular():
			info, err := e.Info()
			if err != nil {
				continue // raced with deletion: skip silently
			}
			addFileState(full, info, out)
		default:
			// Symlinks, sockets, FIFOs and devices are ignored.
		}
	}
	return nil
}

// addFileState fingerprints one regular file. Unreadable files are
// dropped silently; files above maxHashSize are recorded without a
// digest (hash_skipped=true).
func addFileState(path string, info os.FileInfo, out map[string]fileState) {
	st := fileState{
		Size:      info.Size(),
		MtimeUnix: info.ModTime().Unix(),
	}
	if info.Size() > maxHashSize {
		st.HashSkipped = true
		out[path] = st
		return
	}
	sum, err := hashFile(path)
	if err != nil && !errors.Is(err, errHashTooBig) {
		return // unreadable: skip silently
	}
	if errors.Is(err, errHashTooBig) {
		// The file grew past the cap between stat and read.
		st.HashSkipped = true
	} else {
		st.SHA256 = sum
	}
	out[path] = st
}

// hashFile computes the hex-encoded SHA-256 of path's content, reading
// at most maxHashSize+1 bytes so a file that grows while being read
// cannot turn into an unbounded hashing job.
func hashFile(path string) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()

	h := sha256.New()
	n, err := io.CopyN(h, f, maxHashSize+1)
	if err != nil && !errors.Is(err, io.EOF) {
		return "", err
	}
	if n > maxHashSize {
		return "", errHashTooBig
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}
