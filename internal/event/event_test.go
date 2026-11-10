package event

import (
	"encoding/json"
	"strings"
	"testing"
	"time"
)

func TestEventConstants(t *testing.T) {
	// The type and severity vocabularies are frozen contracts shared
	// with sibling modules; catch accidental renames.
	wantTypes := map[string]string{
		TypeHostMetrics:          "host.metrics",
		TypeProcessStarted:       "process.started",
		TypeProcessStopped:       "process.stopped",
		TypeNetworkStats:         "network.interface.stats",
		TypeFileCreated:          "file.created",
		TypeFileModified:         "file.modified",
		TypeFileIntegrityChanged: "file.integrity.changed",
		TypeProcessAnomaly:       "process.anomaly",
	}
	for got, want := range wantTypes {
		if got != want {
			t.Errorf("event type constant = %q, want %q", got, want)
		}
	}
	wantSev := map[string]string{
		SeverityInfo:   "INFO",
		SeverityLow:    "LOW",
		SeverityMedium: "MEDIUM",
		SeverityHigh:   "HIGH",
	}
	for got, want := range wantSev {
		if got != want {
			t.Errorf("severity constant = %q, want %q", got, want)
		}
	}
}

func TestEventJSONTags(t *testing.T) {
	ts := time.Date(2026, 11, 11, 8, 0, 0, 0, time.UTC)
	ev := Event{
		ID:        "abc",
		Timestamp: ts,
		Type:      TypeHostMetrics,
		Severity:  SeverityInfo,
		Source:    "host",
		HostID:    "device-1",
		Data:      map[string]any{"cpu_pct": 12.5},
	}
	raw, err := json.Marshal(ev)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	var decoded map[string]any
	if err := json.Unmarshal(raw, &decoded); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	for _, key := range []string{"id", "timestamp", "event_type", "severity", "source", "host_id", "data"} {
		if _, ok := decoded[key]; !ok {
			t.Errorf("JSON output missing key %q (got %s)", key, raw)
		}
	}
	if decoded["event_type"] != TypeHostMetrics {
		t.Errorf("event_type = %v, want %q", decoded["event_type"], TypeHostMetrics)
	}
}

func TestNewID(t *testing.T) {
	seen := make(map[string]bool, 1000)
	for i := 0; i < 1000; i++ {
		id := NewID()
		if len(id) != 32 {
			t.Fatalf("NewID length = %d, want 32 hex chars", len(id))
		}
		if strings.ToLower(id) != id {
			t.Fatalf("NewID not lowercase hex: %q", id)
		}
		if seen[id] {
			t.Fatalf("NewID collision after %d iterations: %q", i, id)
		}
		seen[id] = true
	}
}

func TestNewFillsIDAndTimestamp(t *testing.T) {
	before := time.Now()
	ev := New(TypeFileCreated, SeverityLow, "filesystem", nil)
	if ev.ID == "" {
		t.Error("New did not fill ID")
	}
	if ev.Timestamp.Before(before) {
		t.Errorf("New timestamp %v before test start %v", ev.Timestamp, before)
	}
	if ev.Type != TypeFileCreated || ev.Severity != SeverityLow || ev.Source != "filesystem" {
		t.Errorf("New did not store fields: %+v", ev)
	}
}
