// Repository API over the SQLite schema: batch event inserts, alert
// persistence, filtered listing and retention deletes. All queries use
// prepared statements or parameter binding (TDD §6.5). Batch inserts
// run inside a single transaction so a partial batch is never visible
// (Implementation Plan Milestone 6, Definition of Done).
package storage

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"android-sysmon/internal/event"
)

// Alert is a security alert produced by the detection engine (Milestone 7).
type Alert struct {
	ID        string
	Timestamp time.Time
	Type      string
	Severity  string
	Status    string
	Message   string
	// Evidence carries the supporting facts that triggered the alert.
	// It is stored JSON-encoded in evidence_json; nil stores as JSON
	// "null" and reads back as a nil map.
	Evidence map[string]any
}

// Filter selects events for ListEvents. Zero-length slices mean "no
// constraint"; nil From/To mean "unbounded". From and To are inclusive.
// Limit <= 0 means no limit; Offset <= 0 means no offset.
type Filter struct {
	Types      []string
	Severities []string
	From       *time.Time
	To         *time.Time
	Limit      int
	Offset     int
	// OrderDesc requests newest-first ordering. The (event_type,
	// timestamp) index serves DESC scans as efficiently as ASC.
	OrderDesc bool
}

// AlertFilter selects alerts for ListAlerts, with the same semantics
// as Filter.
type AlertFilter struct {
	Types      []string
	Severities []string
	Statuses   []string
	From       *time.Time
	To         *time.Time
	Limit      int
	Offset     int
}

const (
	listEventsBase = `SELECT id, timestamp, event_type, severity, source, host_id, data_json FROM events`
	insertEventSQL = `INSERT INTO events
	    (id, timestamp, event_type, severity, source, host_id, data_json)
	    VALUES (?, ?, ?, ?, ?, ?, ?)`

	listAlertsBase = `SELECT id, timestamp, alert_type, severity, status, message, evidence_json FROM alerts`
	insertAlertSQL = `INSERT INTO alerts
	    (id, timestamp, alert_type, severity, status, message, evidence_json)
	    VALUES (?, ?, ?, ?, ?, ?, ?)`
)

// InsertEvents persists a batch of events atomically: every insert
// runs inside one transaction, so either the whole batch is stored or
// nothing changes. A nil or empty batch is a no-op.
func (s *Store) InsertEvents(ctx context.Context, events []event.Event) error {
	if len(events) == 0 {
		return nil
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("storage: begin event batch: %w", err)
	}
	stmt, err := tx.PrepareContext(ctx, insertEventSQL)
	if err != nil {
		_ = tx.Rollback()
		return fmt.Errorf("storage: prepare event insert: %w", err)
	}
	defer stmt.Close()

	for _, ev := range events {
		dataJSON, err := json.Marshal(ev.Data)
		if err != nil {
			_ = tx.Rollback()
			return fmt.Errorf("storage: marshal event %s data: %w", ev.ID, err)
		}
		_, err = stmt.ExecContext(ctx,
			ev.ID, ev.Timestamp.UnixNano(), ev.Type, ev.Severity,
			ev.Source, ev.HostID, string(dataJSON))
		if err != nil {
			_ = tx.Rollback()
			return fmt.Errorf("storage: insert event %s: %w", ev.ID, err)
		}
	}
	if err := tx.Commit(); err != nil {
		_ = tx.Rollback()
		return fmt.Errorf("storage: commit event batch: %w", err)
	}
	return nil
}

// ListEvents returns events matching f in ascending timestamp order
// (ties broken by ID for stable pagination). It never returns a nil
// slice; an empty result is an empty slice.
func (s *Store) ListEvents(ctx context.Context, f Filter) ([]event.Event, error) {
	query, args := buildListQuery(listEventsBase, "event_type",
		f.Types, f.Severities, nil, f.From, f.To, f.Limit, f.Offset, f.OrderDesc)
	rows, err := s.db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, fmt.Errorf("storage: list events: %w", err)
	}
	defer rows.Close()

	events := make([]event.Event, 0)
	for rows.Next() {
		var ev event.Event
		var nanos int64
		var dataJSON string
		if err := rows.Scan(&ev.ID, &nanos, &ev.Type, &ev.Severity,
			&ev.Source, &ev.HostID, &dataJSON); err != nil {
			return nil, fmt.Errorf("storage: scan event: %w", err)
		}
		ev.Timestamp = time.Unix(0, nanos)
		if err := json.Unmarshal([]byte(dataJSON), &ev.Data); err != nil {
			return nil, fmt.Errorf("storage: unmarshal event %s data: %w", ev.ID, err)
		}
		events = append(events, ev)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("storage: iterate events: %w", err)
	}
	return events, nil
}

// CountEvents returns how many events match f, ignoring Limit/Offset.
// It is a single COUNT query against the same filters ListEvents uses,
// so list endpoints can serve exact totals without materialising the
// full result set.
func (s *Store) CountEvents(ctx context.Context, f Filter) (int64, error) {
	query, args := buildCountQuery("event_type",
		f.Types, f.Severities, f.From, f.To)
	var n int64
	if err := s.db.QueryRowContext(ctx, query, args...).Scan(&n); err != nil {
		return 0, fmt.Errorf("storage: count events: %w", err)
	}
	return n, nil
}

// CountAlerts returns how many alerts match f, ignoring Limit/Offset.
func (s *Store) CountAlerts(ctx context.Context, f AlertFilter) (int64, error) {
	query, args := buildCountQuery("alert_type",
		f.Types, f.Severities, f.From, f.To)
	var n int64
	if err := s.db.QueryRowContext(ctx, query, args...).Scan(&n); err != nil {
		return 0, fmt.Errorf("storage: count alerts: %w", err)
	}
	return n, nil
}

// InsertAlert persists one alert. Inserting a duplicate ID is an error.
func (s *Store) InsertAlert(ctx context.Context, a Alert) error {
	evidenceJSON, err := json.Marshal(a.Evidence)
	if err != nil {
		return fmt.Errorf("storage: marshal alert %s evidence: %w", a.ID, err)
	}
	_, err = s.db.ExecContext(ctx, insertAlertSQL,
		a.ID, a.Timestamp.UnixNano(), a.Type, a.Severity,
		a.Status, a.Message, string(evidenceJSON))
	if err != nil {
		return fmt.Errorf("storage: insert alert %s: %w", a.ID, err)
	}
	return nil
}

// ListAlerts returns alerts matching f in ascending timestamp order
// (ties broken by ID for stable pagination). It never returns a nil
// slice; an empty result is an empty slice.
func (s *Store) ListAlerts(ctx context.Context, f AlertFilter) ([]Alert, error) {
	query, args := buildListQuery(listAlertsBase, "alert_type",
		f.Types, f.Severities, f.Statuses, f.From, f.To, f.Limit, f.Offset, false)
	rows, err := s.db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, fmt.Errorf("storage: list alerts: %w", err)
	}
	defer rows.Close()

	alerts := make([]Alert, 0)
	for rows.Next() {
		var a Alert
		var nanos int64
		var evidenceJSON string
		if err := rows.Scan(&a.ID, &nanos, &a.Type, &a.Severity,
			&a.Status, &a.Message, &evidenceJSON); err != nil {
			return nil, fmt.Errorf("storage: scan alert: %w", err)
		}
		a.Timestamp = time.Unix(0, nanos)
		if err := json.Unmarshal([]byte(evidenceJSON), &a.Evidence); err != nil {
			return nil, fmt.Errorf("storage: unmarshal alert %s evidence: %w", a.ID, err)
		}
		alerts = append(alerts, a)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("storage: iterate alerts: %w", err)
	}
	return alerts, nil
}

// DeleteEventsOlderThan removes events strictly older than cutoff and
// returns the number of rows removed. Retention scheduling happens at
// the integration layer; the store only exposes the delete.
func (s *Store) DeleteEventsOlderThan(ctx context.Context, cutoff time.Time) (int64, error) {
	res, err := s.db.ExecContext(ctx, `DELETE FROM events WHERE timestamp < ?`, cutoff.UnixNano())
	if err != nil {
		return 0, fmt.Errorf("storage: delete events older than %s: %w", cutoff, err)
	}
	n, err := res.RowsAffected()
	if err != nil {
		return 0, fmt.Errorf("storage: count deleted events: %w", err)
	}
	return n, nil
}

// DeleteAlertsOlderThan removes alerts strictly older than cutoff and
// returns the number of rows removed.
func (s *Store) DeleteAlertsOlderThan(ctx context.Context, cutoff time.Time) (int64, error) {
	res, err := s.db.ExecContext(ctx, `DELETE FROM alerts WHERE timestamp < ?`, cutoff.UnixNano())
	if err != nil {
		return 0, fmt.Errorf("storage: delete alerts older than %s: %w", cutoff, err)
	}
	n, err := res.RowsAffected()
	if err != nil {
		return 0, fmt.Errorf("storage: count deleted alerts: %w", err)
	}
	return n, nil
}

// CheckpointWAL flushes the write-ahead log back into the main
// database file and truncates it. Retention deletes free pages inside
// the database but the on-disk file keeps its size (and the WAL keeps
// growing) until a checkpoint runs, so large retention sweeps call
// this to actually return disk space.
func (s *Store) CheckpointWAL(ctx context.Context) error {
	if err := ctx.Err(); err != nil {
		return fmt.Errorf("storage: wal checkpoint: %w", err)
	}
	// TRUNCATE mode blocks until every reader is out of the WAL; with
	// the single-connection pool there are no concurrent readers, so
	// this completes promptly.
	if _, err := s.db.ExecContext(ctx, `PRAGMA wal_checkpoint(TRUNCATE)`); err != nil {
		return fmt.Errorf("storage: wal checkpoint: %w", err)
	}
	return nil
}

// Vacuum rebuilds the database file, returning free pages to the
// filesystem. DELETE keeps freed pages reserved for future inserts,
// which is right for steady-state churn but wrong after a massive
// retention sweep: the file would stay at its high-water size forever.
// Vacuum rewrites the whole file and can take seconds on mobile
// storage, so only retention sweeps above the vacuum threshold call it.
func (s *Store) Vacuum(ctx context.Context) error {
	if err := ctx.Err(); err != nil {
		return fmt.Errorf("storage: vacuum: %w", err)
	}
	if _, err := s.db.ExecContext(ctx, `VACUUM`); err != nil {
		return fmt.Errorf("storage: vacuum: %w", err)
	}
	return nil
}

// buildCountQuery builds a SELECT COUNT(*) query with the same WHERE
// conditions buildListQuery applies, for exact pagination totals.
func buildCountQuery(typeCol string, types, severities []string,
	from, to *time.Time) (string, []any) {

	var conds []string
	var args []any
	conds = appendInClause(conds, typeCol, types, &args)
	conds = appendInClause(conds, "severity", severities, &args)
	if from != nil {
		conds = append(conds, "timestamp >= ?")
		args = append(args, from.UnixNano())
	}
	if to != nil {
		conds = append(conds, "timestamp <= ?")
		args = append(args, to.UnixNano())
	}
	query := "SELECT COUNT(*) FROM events"
	if typeCol == "alert_type" {
		query = "SELECT COUNT(*) FROM alerts"
	}
	if len(conds) > 0 {
		query += " WHERE " + strings.Join(conds, " AND ")
	}
	return query, args
}

// buildListQuery assembles the SELECT statement for events and alerts:
// equality IN filters, an inclusive time window, ascending timestamp
// order and pagination. typeCol is the event/alert type column name
// ("event_type" for events, "alert_type" for alerts). Pagination uses
// parameter binding, including the LIMIT -1 OFFSET n form for offset
// without limit.
func buildListQuery(base, typeCol string, types, severities, statuses []string,
	from, to *time.Time, limit, offset int, orderDesc bool) (string, []any) {

	var conds []string
	var args []any

	conds = appendInClause(conds, typeCol, types, &args)
	conds = appendInClause(conds, "severity", severities, &args)
	conds = appendInClause(conds, "status", statuses, &args)
	if from != nil {
		conds = append(conds, "timestamp >= ?")
		args = append(args, from.UnixNano())
	}
	if to != nil {
		conds = append(conds, "timestamp <= ?")
		args = append(args, to.UnixNano())
	}

	query := base
	if len(conds) > 0 {
		query += " WHERE " + strings.Join(conds, " AND ")
	}
	if orderDesc {
		query += " ORDER BY timestamp DESC, id DESC"
	} else {
		query += " ORDER BY timestamp ASC, id ASC"
	}

	switch {
	case limit > 0 && offset > 0:
		query += " LIMIT ? OFFSET ?"
		args = append(args, limit, offset)
	case limit > 0:
		query += " LIMIT ?"
		args = append(args, limit)
	case offset > 0:
		query += " LIMIT -1 OFFSET ?"
		args = append(args, offset)
	}
	return query, args
}

// appendInClause appends "col IN (?, ...)" for the non-empty vals and
// binds the values.
func appendInClause(conds []string, col string, vals []string, args *[]any) []string {
	if len(vals) == 0 {
		return conds
	}
	placeholders := make([]string, len(vals))
	for i, v := range vals {
		placeholders[i] = "?"
		*args = append(*args, v)
	}
	return append(conds, col+" IN ("+strings.Join(placeholders, ", ")+")")
}
