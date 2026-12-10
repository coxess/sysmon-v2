// Package android implements the Android battery collector (TDD §5.5,
// IMPLEMENTATION_PLAN Milestone 12). Every tick it runs the Termux:API
// command `termux-battery-status` and emits exactly one android.battery
// event (Severity INFO, Source "android") carrying percentage, charging
// status, temperature, voltage and the additional fields the command
// reports.
//
// Honest Visibility (TDD §9): a command failure or timeout skips the
// emission entirely — no event with fabricated zeros is produced — and
// the collector keeps running for the next tick.
package android

import (
	"context"
	"encoding/json"
	"fmt"
	"os/exec"
	"strconv"
	"time"

	"android-sysmon/internal/collector"
	"android-sysmon/internal/event"
)

const (
	// Name is the collector identity and the event Source field
	// (TDD §4.2: source "android").
	Name = "android"
	// DefaultInterval is the battery sampling period when the caller
	// passes a non-positive interval (TDD §5.5 / config AndroidSec:
	// 60 seconds).
	DefaultInterval = 60 * time.Second
	// BatteryCmd is the Termux:API command executed every tick. It is
	// fixed and read-only; no external input is forwarded to the
	// shell (TDD §9).
	BatteryCmd = "termux-battery-status"
	// runnerTimeout bounds every command invocation so a hung
	// Termux:API round-trip cannot stall the collector goroutine.
	runnerTimeout = 12 * time.Second
)

// defaultRunner executes cmd with args and returns its stdout. It is
// the production runner behind New; tests inject fakes via
// NewWithRunner so unit tests never invoke the real Termux:API.
func defaultRunner(ctx context.Context, cmd string, args []string) ([]byte, error) {
	ctx, cancel := context.WithTimeout(ctx, runnerTimeout)
	defer cancel()
	return exec.CommandContext(ctx, cmd, args...).Output()
}

// battery mirrors the JSON fields of `termux-battery-status` this
// collector reports (SRS FR-AND-001, verified output on the target
// device). Which keys actually land in the event Data map is decided
// per field below (Honest Visibility: missing or non-numeric values
// are omitted, never faked).
type battery struct {
	Percentage  any     `json:"percentage"`
	Status      string  `json:"status"`
	Plugged     any     `json:"plugged"`
	Health      string  `json:"health"`
	Temperature float64 `json:"temperature"`
	Voltage     int64   `json:"voltage"`
	Current     any     `json:"current"`
	Present     bool    `json:"present"`
}

// androidCollector implements collector.Collector for battery telemetry.
// Collect is called serially on one agent goroutine, so it needs no
// internal synchronization.
type androidCollector struct {
	run func(ctx context.Context, args []string) ([]byte, error)

	interval time.Duration
}

// Compile-time assertion: *androidCollector implements collector.Collector.
var _ collector.Collector = (*androidCollector)(nil)

// New creates a battery collector that runs the fixed Termux:API
// command termuxBatteryCmd (empty selects `termux-battery-status`)
// every interval. A non-positive interval falls back to DefaultInterval
// (60s, TDD §5.5 / config sampling.android_sec).
func New(termuxBatteryCmd string, interval time.Duration) collector.Collector {
	cmd := termuxBatteryCmd
	if cmd == "" {
		cmd = BatteryCmd
	}
	return &androidCollector{
		run: func(ctx context.Context, _ []string) ([]byte, error) {
			// The command list is fixed and read-only (TDD §9):
			// exactly the battery command, no extra arguments.
			return defaultRunner(ctx, cmd, nil)
		},
		interval: normalize(interval),
	}
}

// NewWithRunner creates a battery collector around the injected runner,
// for hermetic tests: run receives the fixed command argument list and
// must return the command stdout.
func NewWithRunner(run func(ctx context.Context, args []string) ([]byte, error), interval time.Duration) collector.Collector {
	return &androidCollector{
		run:      run,
		interval: normalize(interval),
	}
}

// normalize clamps a non-positive interval to the TDD §5.5 default.
func normalize(d time.Duration) time.Duration {
	if d <= 0 {
		return DefaultInterval
	}
	return d
}

// Name implements collector.Collector.
func (c *androidCollector) Name() string { return Name }

// Interval implements collector.Collector.
func (c *androidCollector) Interval() time.Duration { return c.interval }

// Collect implements collector.Collector: one tick runs the battery
// command and returns exactly one android.battery event. A command
// failure, timeout or unparseable output skips the emission (nil
// events, nil error) instead of fabricating a zero sample. Returning
// nil error keeps the agent's log noise floor low; the battery being
// temporarily unqueryable is normal on Android.
func (c *androidCollector) Collect(ctx context.Context) ([]event.Event, error) {
	if err := ctx.Err(); err != nil {
		return nil, fmt.Errorf("android collector: not sampling, context done: %w", err)
	}
	if c.run == nil {
		return nil, fmt.Errorf("android collector: nil runner")
	}

	raw, err := c.run(ctx, []string{BatteryCmd})
	if err != nil {
		return nil, nil // skip tick: no event without a real reading
	}

	b, err := parseBattery(raw)
	if err != nil {
		return nil, nil // skip tick: unparseable output is not faked
	}

	return []event.Event{b.event()}, nil
}

// parseBattery decodes one `termux-battery-status` JSON payload.
func parseBattery(raw []byte) (battery, error) {
	var b battery
	if err := json.Unmarshal(raw, &b); err != nil {
		return battery{}, fmt.Errorf("parse %s output: %w", BatteryCmd, err)
	}
	return b, nil
}

// event renders the battery sample as an android.battery event. Keys
// the command did not report in a usable form are omitted rather than
// written as fake zeros (Honest Visibility).
func (b battery) event() event.Event {
	data := make(map[string]any, 8)
	if v, ok := toFloat(b.Percentage); ok {
		data["percentage"] = v
	}
	if b.Status != "" {
		data["status"] = b.Status
	}
	if v, ok := pluggedString(b.Plugged); ok {
		data["plugged"] = v
	}
	if b.Health != "" {
		data["health"] = b.Health
	}
	if b.Temperature != 0 {
		// termux-battery-status reports temperature already in
		// degrees Celsius (verified on the target device), so no
		// millidegree conversion applies here.
		data["temperature_c"] = b.Temperature
	}
	if b.Voltage != 0 {
		data["voltage_mv"] = b.Voltage
	}
	if v, ok := toFloat(b.Current); ok {
		data["current_ua"] = v
	}
	data["present"] = b.Present

	return event.New(event.TypeAndroidBattery, event.SeverityInfo, Name, data)
}

// toFloat converts a JSON value to float64. Termux:API field types are
// not fully stable across versions (percentage may arrive as a number
// or a string), so numeric strings are accepted too.
func toFloat(v any) (float64, bool) {
	switch t := v.(type) {
	case float64:
		return t, true
	case string:
		f, err := strconv.ParseFloat(t, 64)
		if err != nil {
			return 0, false
		}
		return f, true
	default:
		return 0, false
	}
}

// pluggedString normalizes the plugged field: Termux:API may report a
// string ("PLUGGED_AC", "PLUGGED_USB", "UNPLUGGED", ...) or a number.
func pluggedString(v any) (string, bool) {
	switch t := v.(type) {
	case string:
		return t, true
	case float64:
		return strconv.FormatFloat(t, 'f', -1, 64), true
	default:
		return "", false
	}
}
