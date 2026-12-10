// Package thermal implements the thermal zone collector
// (IMPLEMENTATION_PLAN Milestone 12). Every tick it scans
// /sys/class/thermal/thermal_zone*/ (injectable root for hermetic
// tests), reads the readable `type` and `temp` (millidegrees Celsius)
// of each zone and emits exactly one thermal.metrics event (Severity
// INFO, Source "thermal") carrying one entry per readable zone plus the
// hottest temperature.
//
// Honest Visibility (TDD §9): zones that cannot be read are skipped
// without a fabricated value; if no zone is readable the event is still
// emitted with an empty zones array and no hottest_c key — an empty
// result is honest, a zero is not.
package thermal

import (
	"context"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"

	"android-sysmon/internal/collector"
	"android-sysmon/internal/event"
)

const (
	// Name is the collector identity and the event Source field.
	Name = "thermal"
	// DefaultInterval is the thermal sampling period (M12 contract:
	// 15 seconds).
	DefaultInterval = 15 * time.Second
	// DefaultRoot is the sysfs tree scanned every tick. On Android
	// many zones are hidden from unprivileged UIDs; those that cannot
	// be read are skipped (Honest Visibility), never faked.
	DefaultRoot = "/sys/class/thermal"
	// zonePrefix matches thermal_zone0, thermal_zone1, ... dirs.
	zonePrefix = "thermal_zone"
	// milliDegrees divides the raw `temp` sysfs value, which Linux
	// exposes in millidegrees Celsius.
	milliDegrees = 1000.0
)

// zone is one readable thermal zone sample.
type zone struct {
	name  string
	tempC float64
}

// thermalCollector implements collector.Collector for thermal telemetry.
type thermalCollector struct {
	root     string
	interval time.Duration
}

// Compile-time assertion: *thermalCollector implements collector.Collector.
var _ collector.Collector = (*thermalCollector)(nil)

// New creates a thermal collector scanning sysRoot (empty selects
// DefaultRoot, /sys/class/thermal — the injectable root keeps tests
// hermetic) every interval. A non-positive interval falls back to
// DefaultInterval (15s).
//
// Sysfs note: on Android every thermal_zone* entry under
// /sys/class/thermal is a SYMLINK to the device tree, so zone
// detection follows links (os.Stat) instead of trusting the dirents'
// IsDir bit.
func New(sysRoot string, interval time.Duration) collector.Collector {
	root := sysRoot
	if root == "" {
		root = DefaultRoot
	}
	return &thermalCollector{root: root, interval: normalize(interval)}
}

// normalize clamps a non-positive interval to the M12 default.
func normalize(d time.Duration) time.Duration {
	if d <= 0 {
		return DefaultInterval
	}
	return d
}

// Name implements collector.Collector.
func (c *thermalCollector) Name() string { return Name }

// Interval implements collector.Collector.
func (c *thermalCollector) Interval() time.Duration { return c.interval }

// Collect implements collector.Collector: it scans the zone
// directories and emits exactly one thermal.metrics event. The event
// is emitted even when no zone is readable, with an empty zones array
// and no hottest_c key (honest empty, not fake zeros).
func (c *thermalCollector) Collect(ctx context.Context) ([]event.Event, error) {
	if err := ctx.Err(); err != nil {
		return nil, fmt.Errorf("thermal collector: not sampling, context done: %w", err)
	}

	zones := c.scan()

	data := make(map[string]any, 2)
	entries := make([]map[string]any, 0, len(zones))
	hottest := math.NaN()
	for _, z := range zones {
		entries = append(entries, map[string]any{"name": z.name, "temp_c": z.tempC})
		if math.IsNaN(hottest) || z.tempC > hottest {
			hottest = z.tempC
		}
	}
	data["zones"] = entries
	if !math.IsNaN(hottest) {
		data["hottest_c"] = hottest
	}

	return []event.Event{
		event.New(event.TypeThermalMetrics, event.SeverityInfo, Name, data),
	}, nil
}

// scan reads every readable thermal_zone* directory under the root,
// in sorted order so event data is deterministic. Zones whose `type`
// or `temp` cannot be read are skipped silently: hidden or restricted
// sysfs zones are normal on Android, not an error condition.
func (c *thermalCollector) scan() []zone {
	entries, err := os.ReadDir(c.root)
	if err != nil {
		return nil // no readable thermal tree at all: honest empty result
	}

	var dirs []string
	for _, e := range entries {
		if !strings.HasPrefix(e.Name(), zonePrefix) {
			continue
		}
		// Zone entries are symlinks on Android: their dirent IsDir
		// bit is false, so detect zones by stat-following the path.
		if fi, err := os.Stat(filepath.Join(c.root, e.Name())); err == nil && fi.IsDir() {
			dirs = append(dirs, e.Name())
		}
	}
	sort.Strings(dirs)

	zones := make([]zone, 0, len(dirs))
	for _, d := range dirs {
		if z, ok := readZone(filepath.Join(c.root, d)); ok {
			zones = append(zones, z)
		}
	}
	return zones
}

// readZone reads `type` and `temp` from one thermal_zone directory.
// The second return reports whether the zone is usable; the raw temp
// value in millidegrees Celsius is converted to degrees Celsius.
func readZone(dir string) (zone, bool) {
	rawType, err := os.ReadFile(filepath.Join(dir, "type"))
	if err != nil {
		return zone{}, false
	}
	name := strings.TrimSpace(string(rawType))
	if name == "" {
		return zone{}, false
	}

	rawTemp, err := os.ReadFile(filepath.Join(dir, "temp"))
	if err != nil {
		return zone{}, false
	}
	milli, err := strconv.ParseFloat(strings.TrimSpace(string(rawTemp)), 64)
	if err != nil {
		return zone{}, false
	}

	return zone{name: name, tempC: milli / milliDegrees}, true
}
