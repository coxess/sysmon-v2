// Rule model and YAML loading for the detection engine (Milestone 7).
// Rules live in configs/detection.yaml and are loaded with yaml.v3.
// A missing file yields sane defaults; a file that exists but fails
// to parse is an error so a typo never silently disarms detection.
package detection

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"strings"

	"gopkg.in/yaml.v3"
)

// Default rule values applied when configs/detection.yaml is missing
// or when individual fields are unset or invalid.
const (
	DefaultThresholdPct = 90.0
	DefaultCriticalPct  = 95.0
	DefaultStreak       = 3
	DefaultCooldown     = 10
)

// FileIntegrityRule configures the file integrity detection rule.
type FileIntegrityRule struct {
	// Enabled turns the rule on or off (rules can be disabled
	// without removing them from the configuration file).
	Enabled bool `yaml:"enabled"`
}

// ProcessRule configures the process anomaly detection rule.
type ProcessRule struct {
	Enabled bool `yaml:"enabled"`
	// Allowlist holds exact process names that may start without
	// raising an alert. An empty allowlist reports every started
	// process.
	Allowlist []string `yaml:"allowlist"`
}

// ResourceRule configures one resource anomaly rule (CPU or memory).
// An alert fires after ThresholdPct is exceeded for Streak
// consecutive ticks; while the breach continues, repeats are
// suppressed for Cooldown ticks. Sustained use at or above
// CriticalPct escalates the alert severity to HIGH.
type ResourceRule struct {
	Enabled      bool    `yaml:"enabled"`
	ThresholdPct float64 `yaml:"threshold_pct"`
	CriticalPct  float64 `yaml:"critical_pct"`
	Streak       int     `yaml:"streak"`
	Cooldown     int     `yaml:"cooldown"`
}

// ResourceRules groups the per-resource anomaly rules. Each rule keeps
// its own streak and cooldown state inside the engine.
type ResourceRules struct {
	CPU ResourceRule `yaml:"cpu"`
	Mem ResourceRule `yaml:"mem"`
}

// Rules is the full detection rule set loaded from
// configs/detection.yaml.
type Rules struct {
	FileIntegrity FileIntegrityRule `yaml:"file_integrity"`
	Process       ProcessRule       `yaml:"process"`
	Resource      ResourceRules     `yaml:"resource"`
}

// DefaultRules returns the rule set used when no configuration file is
// loaded: every rule enabled, empty process allowlist, CPU and memory
// thresholds at 90% (critical 95%), streak 3 and cooldown 10 ticks.
func DefaultRules() *Rules {
	return &Rules{
		FileIntegrity: FileIntegrityRule{Enabled: true},
		Process:       ProcessRule{Enabled: true},
		Resource: ResourceRules{
			CPU: ResourceRule{
				Enabled:      true,
				ThresholdPct: DefaultThresholdPct,
				CriticalPct:  DefaultCriticalPct,
				Streak:       DefaultStreak,
				Cooldown:     DefaultCooldown,
			},
			Mem: ResourceRule{
				Enabled:      true,
				ThresholdPct: DefaultThresholdPct,
				CriticalPct:  DefaultCriticalPct,
				Streak:       DefaultStreak,
				Cooldown:     DefaultCooldown,
			},
		},
	}
}

// LoadRules reads the rule file at path. An empty path or a missing
// file returns the defaults; a file that exists but fails to parse is
// an error. Fields absent from the file keep their defaults, and
// invalid numeric values (zero or negative thresholds, streak or
// cooldown) are replaced by the defaults.
func LoadRules(path string) (*Rules, error) {
	rules := DefaultRules()
	if strings.TrimSpace(path) == "" {
		return rules, nil
	}

	raw, err := os.ReadFile(path)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return rules, nil
		}
		return nil, fmt.Errorf("detection: read rules %s: %w", path, err)
	}
	if err := yaml.Unmarshal(raw, rules); err != nil {
		return nil, fmt.Errorf("detection: parse rules %s: %w", path, err)
	}
	rules.Sanitize()
	return rules, nil
}

// Sanitize repairs values that would disable or destabilize the
// engine: non-positive thresholds, streaks and cooldowns fall back to
// the defaults, and the allowlist is trimmed of empty entries.
// Explicitly disabled rules are left disabled.
func (r *Rules) Sanitize() {
	r.Resource.CPU.sanitize()
	r.Resource.Mem.sanitize()

	cleaned := r.Process.Allowlist[:0]
	for _, name := range r.Process.Allowlist {
		name = strings.TrimSpace(name)
		if name != "" {
			cleaned = append(cleaned, name)
		}
	}
	r.Process.Allowlist = cleaned
}

func (r *ResourceRule) sanitize() {
	if r.ThresholdPct <= 0 {
		r.ThresholdPct = DefaultThresholdPct
	}
	if r.CriticalPct <= 0 {
		r.CriticalPct = DefaultCriticalPct
	}
	if r.Streak <= 0 {
		r.Streak = DefaultStreak
	}
	if r.Cooldown <= 0 {
		r.Cooldown = DefaultCooldown
	}
}
