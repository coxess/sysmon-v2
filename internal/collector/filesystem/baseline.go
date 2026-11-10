// Baseline persistence for the filesystem collector: one JSON file
// under the collector's dataDir mapping watched file path to its
// trusted fingerprint (IMPLEMENTATION_PLAN Milestone 5). The baseline
// is the integrity reference behind baseline_match; it is written only
// on the first run and by UpdateBaseline, never by observed changes.
package filesystem

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
)

// baselineFileName is the single JSON file stored under dataDir.
const baselineFileName = "filesystem_baseline.json"

// baselineEntry is the trusted fingerprint of one file.
type baselineEntry struct {
	SHA256    string `json:"sha256"`
	Size      int64  `json:"size"`
	MtimeUnix int64  `json:"mtime_unix"`
}

// baselineFile maps watched file path to trusted fingerprint, stored
// as JSON: {"<path>": {"sha256": "...", "size": N, "mtime_unix": N}}.
type baselineFile map[string]baselineEntry

// baselinePath is the on-disk location of the baseline store.
func (c *Collector) baselinePath() string {
	return filepath.Join(c.dataDir, baselineFileName)
}

// readBaseline loads the baseline from disk. It returns (nil, nil)
// when no baseline exists yet (first run); a malformed file is an
// error, because silently rebuilding would accept a possibly tampered
// state as trusted.
func readBaseline(path string) (baselineFile, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return nil, nil
		}
		return nil, fmt.Errorf("filesystem: read baseline: %w", err)
	}
	var b baselineFile
	if err := json.Unmarshal(data, &b); err != nil {
		return nil, fmt.Errorf("filesystem: corrupt baseline %s: %w", path, err)
	}
	return b, nil
}

// saveBaseline writes the baseline atomically (temp file + rename) so
// a crash mid-write cannot destroy the trusted reference.
func saveBaseline(path string, b baselineFile) error {
	data, err := json.MarshalIndent(b, "", "  ")
	if err != nil {
		return err
	}
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, "."+baselineFileName+".tmp-")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	if _, err := tmp.Write(data); err != nil {
		tmp.Close()
		os.Remove(tmpName)
		return err
	}
	if err := tmp.Close(); err != nil {
		os.Remove(tmpName)
		return err
	}
	// os.CreateTemp already applies 0600 permissions.
	return os.Rename(tmpName, path)
}

// toBaseline converts one scan into baseline entries.
func toBaseline(scan map[string]fileState) baselineFile {
	b := make(baselineFile, len(scan))
	for path, st := range scan {
		b[path] = baselineEntry{
			SHA256:    st.SHA256,
			Size:      st.Size,
			MtimeUnix: st.MtimeUnix,
		}
	}
	return b
}

// matchBaseline reports whether one observed file state matches the
// trusted baseline entry for path. Unknown paths and any difference in
// size, mtime or digest do not match. Files recorded without a digest
// (hash_skipped) are compared on size and mtime only; a file above the
// hash cap always differs in size from any baselined file below it, so
// this never hides a swap.
func matchBaseline(b baselineFile, path string, st fileState) bool {
	e, ok := b[path]
	if !ok {
		return false
	}
	if e.Size != st.Size || e.MtimeUnix != st.MtimeUnix {
		return false
	}
	if !st.HashSkipped && e.SHA256 != st.SHA256 {
		return false
	}
	return true
}
