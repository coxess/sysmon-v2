// Package event defines the universal event schema shared by every
// Android Sysmon component (TDD §4.1) and the fixed event type and
// severity vocabularies (TDD §4.2).
package event

import (
	"crypto/rand"
	"encoding/hex"
	"time"
)

// Event types carried in Event.Type.
const (
	TypeHostMetrics          = "host.metrics"
	TypeProcessStarted       = "process.started"
	TypeProcessStopped       = "process.stopped"
	TypeNetworkStats         = "network.interface.stats"
	TypeFileCreated          = "file.created"
	TypeFileModified         = "file.modified"
	TypeFileIntegrityChanged = "file.integrity.changed"
	TypeProcessAnomaly       = "process.anomaly"
	TypeAndroidBattery       = "android.battery"
	TypeServiceStatus        = "service.status"
	TypeThermalMetrics       = "thermal.metrics"
)

// Severity levels carried in Event.Severity.
const (
	SeverityInfo   = "INFO"
	SeverityLow    = "LOW"
	SeverityMedium = "MEDIUM"
	SeverityHigh   = "HIGH"
)

// Event is the universal schema every component exchanges. All events
// must pass through the event pipeline (TDD dependency rule 4).
type Event struct {
	ID        string         `json:"id"`
	Timestamp time.Time      `json:"timestamp"`
	Type      string         `json:"event_type"`
	Severity  string         `json:"severity"`
	Source    string         `json:"source"`
	HostID    string         `json:"host_id"`
	Data      map[string]any `json:"data"`
}

// New returns an Event with a fresh ID and the current timestamp.
// Callers still need to set Type and Severity (and optionally Source,
// HostID and Data); the pipeline rejects events that leave them empty.
func New(typ, severity, source string, data map[string]any) Event {
	return Event{
		ID:        NewID(),
		Timestamp: time.Now(),
		Type:      typ,
		Severity:  severity,
		Source:    source,
		Data:      data,
	}
}

// NewID returns a random 128-bit identifier encoded as 32 hex chars.
// It uses only the standard library; no external UUID dependency.
func NewID() string {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		// crypto/rand is expected to never fail on supported platforms;
		// degrade to a time-derived value so an ID is always produced.
		n := time.Now().UnixNano()
		for i := range b {
			b[i] = byte(n >> (uint(i%8) * 8))
		}
	}
	return hex.EncodeToString(b[:])
}
