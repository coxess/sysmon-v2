// Package storage implements the SQLite persistence engine for
// Android Sysmon (TDD §6, Implementation Plan Milestone 6). It owns
// the events, alerts, process_baselines and file_integrity tables,
// applies versioned sequential migrations, and exposes the repository
// API consumed by the pipeline sink, the detection engine and the
// REST API.
//
// Storage design notes:
//
//   - The driver is modernc.org/sqlite, a pure-Go SQLite build, so the
//     agent compiles with CGO disabled for android/arm64.
//   - Timestamps are stored as INTEGER unix time in nanoseconds
//     (time.Time.UnixNano). Nanosecond integers keep ordering exact
//     and avoid string parsing on every query; the representable range
//     (roughly years 1678-2262) is far beyond the agent's 7-day
//     retention horizon. Note that pre-1970 timestamps are stored as
//     negative integers and remain ordered correctly.
//   - Event.Data and Alert.Evidence maps are serialized to JSON text
//     in data_json/evidence_json. Reading them back yields JSON-typed
//     values: JSON numbers become float64, objects become
//     map[string]any, arrays []any. A nil map is stored as JSON "null"
//     and reads back as a nil map, so nil round-trips exactly.
//   - PRAGMAs are configured through DSN parameters so that every
//     pooled connection inherits them, not just the first:
//     journal_mode=WAL (crash-safe, readers never block the writer),
//     busy_timeout=5000 ms, foreign_keys=ON. The pool is capped at one
//     connection because the agent's workload is single-writer and a
//     single connection keeps memory flat on constrained devices.
package storage

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"time"

	_ "modernc.org/sqlite" // registers the pure-Go "sqlite" driver
)

// Store is a handle to the SQLite database. It is safe for concurrent
// use; all operations run through database/sql's connection pool.
type Store struct {
	db     *sql.DB
	logger *slog.Logger
}

// schemaVersionDDL bootstraps the version table. It runs before any
// versioned migration so the current schema state can be read even on
// a brand-new database file.
const schemaVersionDDL = `CREATE TABLE IF NOT EXISTS schema_version (
    version    INTEGER NOT NULL,
    applied_at INTEGER NOT NULL
)`

// migration is one sequential, atomic schema step. A migration must
// never be edited after release: fixes go into a new migration with a
// higher version.
type migration struct {
	version int
	name    string
	stmts   []string
}

// migrations lists every schema step in order. Migration 1 creates the
// four tables and the indexes required by TDD §6.
var migrations = []migration{
	{
		version: 1,
		name:    "initial schema: events, alerts, process_baselines, file_integrity",
		stmts: []string{
			// Event history (TDD §6.1). timestamp is unix nanos.
			`CREATE TABLE events (
			    id         TEXT PRIMARY KEY,
			    timestamp  INTEGER NOT NULL,
			    event_type TEXT NOT NULL,
			    severity   TEXT NOT NULL,
			    source     TEXT NOT NULL,
			    host_id    TEXT NOT NULL,
			    data_json  TEXT NOT NULL
			)`,
			// Security alerts raised by the detection engine
			// (TDD §6.2, milestone Alert shape). timestamp is unix nanos.
			`CREATE TABLE alerts (
			    id            TEXT PRIMARY KEY,
			    timestamp     INTEGER NOT NULL,
			    alert_type    TEXT NOT NULL,
			    severity      TEXT NOT NULL,
			    status        TEXT NOT NULL,
			    message       TEXT NOT NULL,
			    evidence_json TEXT NOT NULL
			)`,
			// Known-process baseline for anomaly detection (TDD §6.3).
			`CREATE TABLE process_baselines (
			    fingerprint  TEXT PRIMARY KEY,
			    process_name TEXT NOT NULL,
			    first_seen   INTEGER NOT NULL,
			    last_seen    INTEGER NOT NULL,
			    trusted      INTEGER NOT NULL DEFAULT 0
			)`,
			// File integrity baseline (TDD §6.4).
			`CREATE TABLE file_integrity (
			    path         TEXT PRIMARY KEY,
			    sha256       TEXT NOT NULL,
			    last_checked INTEGER NOT NULL,
			    status       TEXT NOT NULL
			)`,
			// Query indexes (TDD §6.5).
			`CREATE INDEX idx_events_timestamp ON events (timestamp)`,
			`CREATE INDEX idx_events_type_timestamp ON events (event_type, timestamp)`,
			`CREATE INDEX idx_alerts_severity_timestamp ON alerts (severity, timestamp)`,
			`CREATE INDEX idx_alerts_status ON alerts (status)`,
		},
	},
}

// New opens (creating if necessary) the SQLite database at dbPath,
// applies pending migrations and returns the store. A nil logger
// falls back to slog.Default(). The caller must Close the store.
func New(dbPath string, logger *slog.Logger) (*Store, error) {
	if dbPath == "" {
		return nil, errors.New("storage: dbPath is empty")
	}
	// The DSN is built as a file: URI; reject characters that would
	// silently change how the URI is parsed.
	if strings.ContainsAny(dbPath, "?#") {
		return nil, fmt.Errorf("storage: dbPath %q contains URI-reserved characters", dbPath)
	}
	if logger == nil {
		logger = slog.Default()
	}

	// Per-connection PRAGMAs ride on the DSN so pooled connections
	// created later inherit them as well (busy_timeout in
	// milliseconds; WAL and foreign_keys do not expire but are
	// re-applied per connection for consistency).
	dsn := "file:" + dbPath +
		"?_pragma=busy_timeout(5000)" +
		"&_pragma=journal_mode(WAL)" +
		"&_pragma=foreign_keys(ON)"

	db, err := sql.Open("sqlite", dsn)
	if err != nil {
		return nil, fmt.Errorf("storage: open %s: %w", dbPath, err)
	}
	// Single connection: the agent writes serially and one connection
	// avoids SQLITE_BUSY churn and keeps memory flat on Android.
	db.SetMaxOpenConns(1)

	s := &Store{db: db, logger: logger}
	if err := s.migrate(context.Background()); err != nil {
		_ = db.Close()
		return nil, err
	}
	return s, nil
}

// Close releases the database handle. Using the store afterwards
// returns errors.
func (s *Store) Close() error {
	if err := s.db.Close(); err != nil {
		return fmt.Errorf("storage: close: %w", err)
	}
	return nil
}

// migrate applies every migration newer than the recorded schema
// version. Each migration runs in one transaction together with the
// version bump, so a crash mid-migration leaves the previous schema
// and version intact and the migration is retried on next open. This
// makes New idempotent on an already-migrated database.
func (s *Store) migrate(ctx context.Context) error {
	if _, err := s.db.ExecContext(ctx, schemaVersionDDL); err != nil {
		return fmt.Errorf("storage: create schema_version: %w", err)
	}
	current, err := s.currentVersion(ctx)
	if err != nil {
		return err
	}
	for _, m := range migrations {
		if m.version <= current {
			continue
		}
		if err := s.applyMigration(ctx, m); err != nil {
			return err
		}
		s.logger.Info("storage: applied migration",
			"version", m.version, "name", m.name)
	}
	return nil
}

// applyMigration executes one migration's statements and records the
// new version, all inside a single transaction.
func (s *Store) applyMigration(ctx context.Context, m migration) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("storage: begin migration %d: %w", m.version, err)
	}
	fail := func(step string, err error) error {
		_ = tx.Rollback()
		return fmt.Errorf("storage: migration %d (%s) %s: %w", m.version, m.name, step, err)
	}
	for _, stmt := range m.stmts {
		if _, err := tx.ExecContext(ctx, stmt); err != nil {
			return fail("exec", err)
		}
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM schema_version`); err != nil {
		return fail("reset version", err)
	}
	if _, err := tx.ExecContext(ctx,
		`INSERT INTO schema_version (version, applied_at) VALUES (?, ?)`,
		m.version, time.Now().UnixNano()); err != nil {
		return fail("record version", err)
	}
	if err := tx.Commit(); err != nil {
		return fail("commit", err)
	}
	return nil
}

// currentVersion reads the recorded schema version; a database that
// has never been migrated reports version 0.
func (s *Store) currentVersion(ctx context.Context) (int, error) {
	var v int
	err := s.db.QueryRowContext(ctx, `SELECT version FROM schema_version`).Scan(&v)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, nil
	}
	if err != nil {
		return 0, fmt.Errorf("storage: read schema version: %w", err)
	}
	return v, nil
}
