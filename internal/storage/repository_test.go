// Repository API tests: batch insert fidelity, filters, pagination,
// retention deletes and batch atomicity. All databases live in
// t.TempDir() only.
package storage

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"testing"
	"time"

	"android-sysmon/internal/event"
)

// eventFixture builds an event with the given identity and data.
func eventFixture(id, typ, severity string, ts time.Time, data map[string]any) event.Event {
	return event.Event{
		ID:        id,
		Timestamp: ts,
		Type:      typ,
		Severity:  severity,
		Source:    "test-source",
		HostID:    "host-test",
		Data:      data,
	}
}

// alertFixture builds an alert with the given identity and evidence.
func alertFixture(id, typ, severity, status string, ts time.Time, evidence map[string]any) Alert {
	return Alert{
		ID:        id,
		Timestamp: ts,
		Type:      typ,
		Severity:  severity,
		Status:    status,
		Message:   "message for " + id,
		Evidence:  evidence,
	}
}

// assertEventEqual compares every field; timestamps compare by instant
// (storage drops the monotonic clock reading and timezone name).
func assertEventEqual(t *testing.T, want, got event.Event) {
	t.Helper()
	if got.ID != want.ID {
		t.Errorf("ID = %q, want %q", got.ID, want.ID)
	}
	if got.Type != want.Type {
		t.Errorf("Type = %q, want %q", got.Type, want.Type)
	}
	if got.Severity != want.Severity {
		t.Errorf("Severity = %q, want %q", got.Severity, want.Severity)
	}
	if got.Source != want.Source {
		t.Errorf("Source = %q, want %q", got.Source, want.Source)
	}
	if got.HostID != want.HostID {
		t.Errorf("HostID = %q, want %q", got.HostID, want.HostID)
	}
	if !got.Timestamp.Equal(want.Timestamp) {
		t.Errorf("Timestamp = %v, want %v", got.Timestamp, want.Timestamp)
	}
	if !reflect.DeepEqual(got.Data, want.Data) {
		t.Errorf("Data = %#v, want %#v", got.Data, want.Data)
	}
}

// assertAlertEqual compares every field of an alert.
func assertAlertEqual(t *testing.T, want, got Alert) {
	t.Helper()
	if got.ID != want.ID || got.Type != want.Type ||
		got.Severity != want.Severity || got.Status != want.Status ||
		got.Message != want.Message {
		t.Errorf("alert identity mismatch: got %+v, want %+v", got, want)
	}
	if !got.Timestamp.Equal(want.Timestamp) {
		t.Errorf("Timestamp = %v, want %v", got.Timestamp, want.Timestamp)
	}
	if !reflect.DeepEqual(got.Evidence, want.Evidence) {
		t.Errorf("Evidence = %#v, want %#v", got.Evidence, want.Evidence)
	}
}

func TestInsertEventsReadBackFidelity(t *testing.T) {
	ctx := context.Background()
	s := newTestStore(t)

	// Data values are written in JSON-typed shape on purpose: the
	// storage contract serializes Data to JSON, so numbers come back
	// as float64 and nested containers as map[string]any / []any.
	base := time.Now().Truncate(time.Second).Add(-time.Hour)
	want := []event.Event{
		eventFixture("ev-1", event.TypeProcessStarted, event.SeverityInfo,
			base, map[string]any{
				"pid":         float64(4242),
				"name":        "com.termux",
				"cpu_percent": 12.5,
				"trusted":     true,
				"tags":        []any{"shell", "login"},
				"nested":      map[string]any{"k": "v"},
			}),
		eventFixture("ev-2", event.TypeFileIntegrityChanged, event.SeverityHigh,
			base.Add(time.Minute), nil), // nil Data must round-trip as nil
		eventFixture("ev-3", event.TypeFileCreated, event.SeverityLow,
			base.Add(2*time.Minute), map[string]any{}), // empty map round-trips empty
		eventFixture("ev-4", event.TypeHostMetrics, event.SeverityInfo,
			base.Add(3*time.Minute), map[string]any{"mem_used": float64(0.62)}),
		eventFixture("ev-5", event.TypeProcessAnomaly, event.SeverityMedium,
			base.Add(4*time.Minute), map[string]any{"reason": "new process"}),
	}

	if err := s.InsertEvents(ctx, want); err != nil {
		t.Fatalf("InsertEvents: %v", err)
	}
	got, err := s.ListEvents(ctx, Filter{})
	if err != nil {
		t.Fatalf("ListEvents: %v", err)
	}
	if len(got) != len(want) {
		t.Fatalf("got %d events, want %d", len(got), len(want))
	}
	for i := range want {
		assertEventEqual(t, want[i], got[i]) // ascending timestamp order == insertion order
	}
}

func TestInsertEventsEmptyBatch(t *testing.T) {
	ctx := context.Background()
	s := newTestStore(t)
	if err := s.InsertEvents(ctx, nil); err != nil {
		t.Errorf("InsertEvents(nil): %v", err)
	}
	if err := s.InsertEvents(ctx, []event.Event{}); err != nil {
		t.Errorf("InsertEvents(empty): %v", err)
	}
	got, err := s.ListEvents(ctx, Filter{})
	if err != nil {
		t.Fatalf("ListEvents: %v", err)
	}
	if len(got) != 0 {
		t.Errorf("got %d events after empty batches, want 0", len(got))
	}
}

func TestInsertEventsBatchAtomic(t *testing.T) {
	ctx := context.Background()
	s := newTestStore(t)

	// Pre-existing event that the failing batch will collide with.
	dup := eventFixture("dup-id", event.TypeHostMetrics, event.SeverityInfo,
		time.Now().Truncate(time.Second), nil)
	if err := s.InsertEvents(ctx, []event.Event{dup}); err != nil {
		t.Fatalf("seed insert: %v", err)
	}

	fresh := eventFixture("fresh-id", event.TypeHostMetrics, event.SeverityInfo,
		time.Now().Truncate(time.Second), map[string]any{"n": float64(1)})
	// Second row collides on the primary key -> whole batch must roll back.
	if err := s.InsertEvents(ctx, []event.Event{fresh, dup}); err == nil {
		t.Fatal("InsertEvents with duplicate ID: got nil error, want error")
	}

	got, err := s.ListEvents(ctx, Filter{})
	if err != nil {
		t.Fatalf("ListEvents: %v", err)
	}
	if len(got) != 1 || got[0].ID != "dup-id" {
		t.Fatalf("after failed batch got %v, want only the pre-existing dup-id", ids(got))
	}
}

func ids(events []event.Event) []string {
	out := make([]string, len(events))
	for i, ev := range events {
		out[i] = ev.ID
	}
	return out
}

// eventSet returns five events spanning types, severities and times.
func eventSet(base time.Time) []event.Event {
	return []event.Event{
		eventFixture("s-0", event.TypeProcessStarted, event.SeverityInfo, base, nil),
		eventFixture("s-1", event.TypeProcessStarted, event.SeverityInfo, base.Add(time.Minute), nil),
		eventFixture("s-2", event.TypeProcessStopped, event.SeverityInfo, base.Add(2*time.Minute), nil),
		eventFixture("s-3", event.TypeFileCreated, event.SeverityLow, base.Add(3*time.Minute), nil),
		eventFixture("s-4", event.TypeFileIntegrityChanged, event.SeverityHigh, base.Add(4*time.Minute), nil),
	}
}

func TestListEventsFilters(t *testing.T) {
	ctx := context.Background()
	s := newTestStore(t)
	base := time.Now().Truncate(time.Second).Add(-time.Hour)
	set := eventSet(base)
	if err := s.InsertEvents(ctx, set); err != nil {
		t.Fatalf("InsertEvents: %v", err)
	}

	cases := []struct {
		name   string
		filter Filter
		want   []string
	}{
		{"no filter", Filter{}, []string{"s-0", "s-1", "s-2", "s-3", "s-4"}},
		{"single type", Filter{Types: []string{event.TypeProcessStarted}}, []string{"s-0", "s-1"}},
		{"two types", Filter{Types: []string{event.TypeProcessStopped, event.TypeFileCreated}}, []string{"s-2", "s-3"}},
		{"severities", Filter{Severities: []string{event.SeverityInfo, event.SeverityHigh}}, []string{"s-0", "s-1", "s-2", "s-4"}},
		{"type + severity", Filter{Types: []string{event.TypeProcessStarted}, Severities: []string{event.SeverityLow}}, nil},
		{"from inclusive", Filter{From: ptr(base.Add(2 * time.Minute))}, []string{"s-2", "s-3", "s-4"}},
		{"to inclusive", Filter{To: ptr(base.Add(time.Minute))}, []string{"s-0", "s-1"}},
		{"window", Filter{From: ptr(base.Add(time.Minute)), To: ptr(base.Add(3 * time.Minute))}, []string{"s-1", "s-2", "s-3"}},
		{"limit", Filter{Limit: 2}, []string{"s-0", "s-1"}},
		{"limit offset", Filter{Limit: 2, Offset: 2}, []string{"s-2", "s-3"}},
		{"offset beyond end", Filter{Offset: 10}, nil},
		{"limit 0 means unlimited", Filter{Limit: 0}, []string{"s-0", "s-1", "s-2", "s-3", "s-4"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := s.ListEvents(ctx, tc.filter)
			if err != nil {
				t.Fatalf("ListEvents: %v", err)
			}
			if !equalIDs(ids(got), tc.want) {
				t.Errorf("ListEvents = %v, want %v", ids(got), tc.want)
			}
		})
	}
}

// equalIDs compares ID lists treating nil and empty as equal.
func equalIDs(got, want []string) bool {
	if len(got) == 0 && len(want) == 0 {
		return true
	}
	return reflect.DeepEqual(got, want)
}

func ptr(t time.Time) *time.Time { return &t }

func TestInsertAlertReadBack(t *testing.T) {
	ctx := context.Background()
	s := newTestStore(t)

	want := alertFixture("al-1", event.TypeFileIntegrityChanged, event.SeverityHigh, "open",
		time.Now().Truncate(time.Second), map[string]any{
			"path":  "/data/data/com.termux/files/home/config.yaml",
			"old":   "sha256:aaa",
			"new":   "sha256:bbb",
			"score": float64(87),
		})
	if err := s.InsertAlert(ctx, want); err != nil {
		t.Fatalf("InsertAlert: %v", err)
	}
	// nil Evidence must round-trip as nil.
	nilEv := alertFixture("al-2", event.TypeProcessAnomaly, event.SeverityMedium, "open",
		time.Now().Truncate(time.Second), nil)
	if err := s.InsertAlert(ctx, nilEv); err != nil {
		t.Fatalf("InsertAlert(al-2): %v", err)
	}

	got, err := s.ListAlerts(ctx, AlertFilter{})
	if err != nil {
		t.Fatalf("ListAlerts: %v", err)
	}
	if len(got) != 2 {
		t.Fatalf("got %d alerts, want 2", len(got))
	}
	assertAlertEqual(t, want, got[0])
	assertAlertEqual(t, nilEv, got[1])
}

func TestListAlertsFilters(t *testing.T) {
	ctx := context.Background()
	s := newTestStore(t)
	base := time.Now().Truncate(time.Second)

	fixtures := []Alert{
		alertFixture("a-0", event.TypeFileIntegrityChanged, event.SeverityHigh, "open", base, nil),
		alertFixture("a-1", event.TypeProcessAnomaly, event.SeverityMedium, "ack", base.Add(time.Minute), nil),
		alertFixture("a-2", event.TypeFileIntegrityChanged, event.SeverityHigh, "closed", base.Add(2*time.Minute), nil),
		alertFixture("a-3", event.TypeProcessAnomaly, event.SeverityLow, "open", base.Add(3*time.Minute), nil),
	}
	for _, a := range fixtures {
		if err := s.InsertAlert(ctx, a); err != nil {
			t.Fatalf("InsertAlert(%s): %v", a.ID, err)
		}
	}

	cases := []struct {
		name   string
		filter AlertFilter
		want   []string
	}{
		{"no filter", AlertFilter{}, []string{"a-0", "a-1", "a-2", "a-3"}},
		{"status", AlertFilter{Statuses: []string{"open"}}, []string{"a-0", "a-3"}},
		{"severity", AlertFilter{Severities: []string{event.SeverityHigh}}, []string{"a-0", "a-2"}},
		{"type", AlertFilter{Types: []string{event.TypeProcessAnomaly}}, []string{"a-1", "a-3"}},
		{"type + status", AlertFilter{Types: []string{event.TypeFileIntegrityChanged}, Statuses: []string{"open"}}, []string{"a-0"}},
		{"window", AlertFilter{From: ptr(base.Add(time.Minute)), To: ptr(base.Add(2 * time.Minute))}, []string{"a-1", "a-2"}},
		{"limit", AlertFilter{Limit: 3}, []string{"a-0", "a-1", "a-2"}},
		{"limit offset", AlertFilter{Limit: 1, Offset: 1}, []string{"a-1"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := s.ListAlerts(ctx, tc.filter)
			if err != nil {
				t.Fatalf("ListAlerts: %v", err)
			}
			gotIDs := make([]string, len(got))
			for i, a := range got {
				gotIDs[i] = a.ID
			}
			if !equalIDs(gotIDs, tc.want) {
				t.Errorf("ListAlerts = %v, want %v", gotIDs, tc.want)
			}
		})
	}
}

func TestRetentionDeletes(t *testing.T) {
	ctx := context.Background()
	s := newTestStore(t)
	base := time.Now().Truncate(time.Second)

	old := []event.Event{
		eventFixture("old-0", event.TypeHostMetrics, event.SeverityInfo, base.Add(-48*time.Hour), nil),
		eventFixture("old-1", event.TypeHostMetrics, event.SeverityInfo, base.Add(-47*time.Hour), nil),
		eventFixture("old-2", event.TypeProcessStarted, event.SeverityInfo, base.Add(-46*time.Hour), nil),
	}
	recent := []event.Event{
		eventFixture("new-0", event.TypeHostMetrics, event.SeverityInfo, base, nil),
		eventFixture("new-1", event.TypeProcessStarted, event.SeverityInfo, base.Add(time.Minute), nil),
	}
	if err := s.InsertEvents(ctx, append(append([]event.Event{}, old...), recent...)); err != nil {
		t.Fatalf("InsertEvents: %v", err)
	}

	n, err := s.DeleteEventsOlderThan(ctx, base.Add(-24*time.Hour))
	if err != nil {
		t.Fatalf("DeleteEventsOlderThan: %v", err)
	}
	if n != 3 {
		t.Errorf("deleted %d events, want 3", n)
	}
	// Second run at the same cutoff deletes nothing (strictly older).
	n, err = s.DeleteEventsOlderThan(ctx, base.Add(-24*time.Hour))
	if err != nil {
		t.Fatalf("DeleteEventsOlderThan (second): %v", err)
	}
	if n != 0 {
		t.Errorf("second delete removed %d events, want 0", n)
	}
	got, err := s.ListEvents(ctx, Filter{})
	if err != nil {
		t.Fatalf("ListEvents: %v", err)
	}
	if !reflect.DeepEqual(ids(got), []string{"new-0", "new-1"}) {
		t.Errorf("remaining events = %v, want [new-0 new-1]", ids(got))
	}

	// Alerts follow the same retention semantics.
	if err := s.InsertAlert(ctx, alertFixture("old-a", event.TypeProcessAnomaly,
		event.SeverityMedium, "open", base.Add(-48*time.Hour), nil)); err != nil {
		t.Fatalf("InsertAlert(old-a): %v", err)
	}
	if err := s.InsertAlert(ctx, alertFixture("new-a", event.TypeProcessAnomaly,
		event.SeverityMedium, "open", base, nil)); err != nil {
		t.Fatalf("InsertAlert(new-a): %v", err)
	}
	n, err = s.DeleteAlertsOlderThan(ctx, base.Add(-24*time.Hour))
	if err != nil {
		t.Fatalf("DeleteAlertsOlderThan: %v", err)
	}
	if n != 1 {
		t.Errorf("deleted %d alerts, want 1", n)
	}
	alerts, err := s.ListAlerts(ctx, AlertFilter{})
	if err != nil {
		t.Fatalf("ListAlerts: %v", err)
	}
	if len(alerts) != 1 || alerts[0].ID != "new-a" {
		t.Errorf("remaining alerts = %v, want [new-a]", alerts)
	}
}

// TestCheckpointWALTruncatesLog verifies the WAL file physically
// shrinks to zero after CheckpointWAL: retention deletes free pages
// but only a checkpoint returns disk space, so a failed/no-op
// checkpoint would silently grow the on-disk footprint.
func TestCheckpointWALTruncatesLog(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "sysmon.db")
	s, err := New(path, nil)
	if err != nil {
		t.Fatalf("New(%s): %v", path, err)
	}
	t.Cleanup(func() { _ = s.Close() })

	// Write and delete a batch so the WAL has real content to flush.
	base := time.Now().Truncate(time.Second)
	batch := make([]event.Event, 0, 50)
	for i := 0; i < 50; i++ {
		batch = append(batch, eventFixture(fmt.Sprintf("cp-%d", i),
			event.TypeHostMetrics, event.SeverityInfo,
			base.Add(time.Duration(i)*time.Second), nil))
	}
	if err := s.InsertEvents(ctx, batch); err != nil {
		t.Fatalf("InsertEvents: %v", err)
	}
	if _, err := s.DeleteEventsOlderThan(ctx, base.Add(time.Hour)); err != nil {
		t.Fatalf("DeleteEventsOlderThan: %v", err)
	}

	walPath := path + "-wal"
	before, err := os.Stat(walPath)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("stat WAL: %v", err)
	}
	if before != nil && before.Size() > 0 {
		if err := s.CheckpointWAL(ctx); err != nil {
			t.Fatalf("CheckpointWAL: %v", err)
		}
		after, err := os.Stat(walPath)
		if err != nil && !errors.Is(err, fs.ErrNotExist) {
			t.Fatalf("stat WAL after checkpoint: %v", err)
		}
		if after != nil && after.Size() > 0 {
			t.Errorf("WAL size after checkpoint = %d, want 0 (truncated)", after.Size())
		}
	}
	// Data operations still work after a checkpoint.
	n, err := s.CountEvents(ctx, Filter{})
	if err != nil || n != 0 {
		t.Errorf("CountEvents after checkpoint = %d, %v; want 0, nil", n, err)
	}
}
