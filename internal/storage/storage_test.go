// Hermetic tests for the storage engine: every test creates its own
// SQLite database file inside t.TempDir() and touches nothing outside
// it. Storage engine tests (TDD §6, Milestone 6 Definition of Done).
package storage

import (
	"context"
	"path/filepath"
	"testing"
	"time"

	"android-sysmon/internal/event"
)

// newTestStore opens a fresh store backed by a file in t.TempDir and
// registers cleanup on t.
func newTestStore(t *testing.T) *Store {
	t.Helper()
	path := filepath.Join(t.TempDir(), "sysmon.db")
	s, err := New(path, nil)
	if err != nil {
		t.Fatalf("New(%s): %v", path, err)
	}
	t.Cleanup(func() { _ = s.Close() })
	return s
}

// pragmaString queries a PRAGMA that returns text.
func pragmaString(t *testing.T, s *Store, name string) string {
	t.Helper()
	var v string
	if err := s.db.QueryRow("PRAGMA " + name).Scan(&v); err != nil {
		t.Fatalf("PRAGMA %s: %v", name, err)
	}
	return v
}

// pragmaInt queries a PRAGMA that returns an integer.
func pragmaInt(t *testing.T, s *Store, name string) int64 {
	t.Helper()
	var v int64
	if err := s.db.QueryRow("PRAGMA " + name).Scan(&v); err != nil {
		t.Fatalf("PRAGMA %s: %v", name, err)
	}
	return v
}

func TestNewPragmas(t *testing.T) {
	s := newTestStore(t)
	if got := pragmaString(t, s, "journal_mode"); got != "wal" {
		t.Errorf("journal_mode = %q, want %q", got, "wal")
	}
	if got := pragmaInt(t, s, "foreign_keys"); got != 1 {
		t.Errorf("foreign_keys = %d, want 1", got)
	}
	if got := pragmaInt(t, s, "busy_timeout"); got != 5000 {
		t.Errorf("busy_timeout = %d, want 5000", got)
	}
}

func TestNewMigrationsIdempotent(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "sysmon.db")

	s1, err := New(path, nil)
	if err != nil {
		t.Fatalf("first New: %v", err)
	}
	v1, err := s1.currentVersion(ctx)
	if err != nil {
		t.Fatalf("currentVersion: %v", err)
	}
	if v1 != len(migrations) {
		t.Errorf("after first New: schema version = %d, want %d", v1, len(migrations))
	}
	// All four data tables must exist besides schema_version.
	var tables int
	if err := s1.db.QueryRow(`SELECT COUNT(*) FROM sqlite_master
	    WHERE type = 'table' AND name IN
	    ('events','alerts','process_baselines','file_integrity','schema_version')`).
		Scan(&tables); err != nil {
		t.Fatalf("count tables: %v", err)
	}
	if tables != 5 {
		t.Errorf("tables found = %d, want 5", tables)
	}
	var indexes int
	if err := s1.db.QueryRow(`SELECT COUNT(*) FROM sqlite_master
	    WHERE type = 'index' AND name IN
	    ('idx_events_timestamp','idx_events_type_timestamp',
	     'idx_alerts_severity_timestamp','idx_alerts_status')`).
		Scan(&indexes); err != nil {
		t.Fatalf("count indexes: %v", err)
	}
	if indexes != 4 {
		t.Errorf("indexes found = %d, want 4", indexes)
	}
	if err := s1.Close(); err != nil {
		t.Fatalf("first Close: %v", err)
	}

	// Reopening the same file must be a no-op for migrations and the
	// store must remain usable.
	s2, err := New(path, nil)
	if err != nil {
		t.Fatalf("reopen New: %v", err)
	}
	defer s2.Close()
	v2, err := s2.currentVersion(ctx)
	if err != nil {
		t.Fatalf("currentVersion after reopen: %v", err)
	}
	if v2 != len(migrations) {
		t.Errorf("after reopen: schema version = %d, want %d", v2, len(migrations))
	}
}

func TestNewPersistenceAcrossReopen(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "sysmon.db")

	s1, err := New(path, nil)
	if err != nil {
		t.Fatalf("first New: %v", err)
	}
	ts := time.Now().Truncate(time.Second)
	ev := eventFixture("persist-1", event.TypeProcessStarted, event.SeverityInfo, ts, nil)
	if err := s1.InsertEvents(ctx, []event.Event{ev}); err != nil {
		t.Fatalf("InsertEvents: %v", err)
	}
	if err := s1.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}

	s2, err := New(path, nil)
	if err != nil {
		t.Fatalf("reopen New: %v", err)
	}
	defer s2.Close()
	got, err := s2.ListEvents(ctx, Filter{})
	if err != nil {
		t.Fatalf("ListEvents after reopen: %v", err)
	}
	if len(got) != 1 {
		t.Fatalf("got %d events after reopen, want 1", len(got))
	}
	assertEventEqual(t, ev, got[0])
}

func TestNewInvalidPath(t *testing.T) {
	if _, err := New("", nil); err == nil {
		t.Error("New with empty path: got nil error, want error")
	}
	if _, err := New(filepath.Join(t.TempDir(), "bad?name.db"), nil); err == nil {
		t.Error("New with URI-reserved path: got nil error, want error")
	}
}

func TestCloseThenOperationsError(t *testing.T) {
	ctx := context.Background()
	s := newTestStore(t)
	if err := s.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
	ev := eventFixture("x", event.TypeProcessStarted, event.SeverityInfo, time.Now(), nil)
	if err := s.InsertEvents(ctx, []event.Event{ev}); err == nil {
		t.Error("InsertEvents after Close: got nil error, want error")
	}
	if _, err := s.ListEvents(ctx, Filter{}); err == nil {
		t.Error("ListEvents after Close: got nil error, want error")
	}
}
