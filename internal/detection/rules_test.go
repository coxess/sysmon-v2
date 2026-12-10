// Unit tests for rule loading: defaults, file parsing, partial
// overrides, sanitization of invalid values, and the shipped
// configs/detection.yaml.
package detection

import (
	"os"
	"path/filepath"
	"reflect"
	"testing"
)

func TestLoadRulesDefaultsOnEmptyPath(t *testing.T) {
	r, err := LoadRules("")
	if err != nil {
		t.Fatalf("empty path must load defaults without error: %v", err)
	}
	if !reflect.DeepEqual(r, DefaultRules()) {
		t.Errorf("empty path rules = %+v, want defaults %+v", *r, *DefaultRules())
	}
	if len(r.Process.Allowlist) != 0 {
		t.Errorf("default allowlist must be empty, got %v", r.Process.Allowlist)
	}
	if r.Resource.CPU.ThresholdPct != 90 || r.Resource.Mem.ThresholdPct != 90 {
		t.Errorf("default thresholds = %v/%v, want 90/90",
			r.Resource.CPU.ThresholdPct, r.Resource.Mem.ThresholdPct)
	}
	if r.Resource.CPU.Streak != 3 || r.Resource.CPU.Cooldown != 10 {
		t.Errorf("default cpu streak/cooldown = %d/%d, want 3/10",
			r.Resource.CPU.Streak, r.Resource.CPU.Cooldown)
	}
}

func TestLoadRulesDefaultsOnMissingFile(t *testing.T) {
	r, err := LoadRules(filepath.Join(t.TempDir(), "nope.yaml"))
	if err != nil {
		t.Fatalf("missing file must load defaults without error: %v", err)
	}
	if !reflect.DeepEqual(r, DefaultRules()) {
		t.Errorf("missing file rules = %+v, want defaults", *r)
	}
}

func TestLoadRulesFromFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "detection.yaml")
	yaml := `
file_integrity:
  enabled: false
process:
  enabled: true
  allowlist: ["bash", "go", "tmux"]
resource:
  cpu:
    enabled: true
    threshold_pct: 80
    critical_pct: 92
    streak: 5
    cooldown: 20
  mem:
    enabled: false
    threshold_pct: 85
    critical_pct: 99
    streak: 2
    cooldown: 4
`
	if err := os.WriteFile(path, []byte(yaml), 0o600); err != nil {
		t.Fatalf("write temp rules: %v", err)
	}

	r, err := LoadRules(path)
	if err != nil {
		t.Fatalf("LoadRules: %v", err)
	}
	if r.FileIntegrity.Enabled {
		t.Error("file_integrity.enabled should be false")
	}
	if !r.Process.Enabled || len(r.Process.Allowlist) != 3 {
		t.Errorf("process rule = %+v, want enabled with 3 entries", r.Process)
	}
	cpu := r.Resource.CPU
	if cpu.ThresholdPct != 80 || cpu.CriticalPct != 92 || cpu.Streak != 5 || cpu.Cooldown != 20 {
		t.Errorf("cpu rule = %+v, want 80/92/5/20", cpu)
	}
	mem := r.Resource.Mem
	if mem.Enabled {
		t.Error("mem rule should be disabled")
	}
	if mem.ThresholdPct != 85 || mem.Streak != 2 || mem.Cooldown != 4 {
		t.Errorf("mem rule = %+v, want 85/2/4", mem)
	}
}

func TestLoadRulesPartialFileKeepsDefaults(t *testing.T) {
	path := filepath.Join(t.TempDir(), "detection.yaml")
	yaml := `
resource:
  mem:
    threshold_pct: 80
`
	if err := os.WriteFile(path, []byte(yaml), 0o600); err != nil {
		t.Fatalf("write temp rules: %v", err)
	}

	r, err := LoadRules(path)
	if err != nil {
		t.Fatalf("LoadRules: %v", err)
	}
	// Absent fields keep their defaults; explicitly disabled rules
	// stay disabled.
	if !r.FileIntegrity.Enabled || !r.Process.Enabled {
		t.Error("rules absent from the file must stay enabled")
	}
	if r.Resource.CPU.ThresholdPct != 90 || r.Resource.CPU.Streak != 3 || r.Resource.CPU.Cooldown != 10 {
		t.Errorf("cpu rule must keep defaults, got %+v", r.Resource.CPU)
	}
	if r.Resource.Mem.ThresholdPct != 80 {
		t.Errorf("mem threshold = %v, want 80", r.Resource.Mem.ThresholdPct)
	}
	if !r.Resource.Mem.Enabled {
		t.Error("mem rule present but without enabled flag must stay enabled")
	}
}

func TestLoadRulesSanitizesInvalidValues(t *testing.T) {
	path := filepath.Join(t.TempDir(), "detection.yaml")
	yaml := `
resource:
  cpu:
    threshold_pct: 0
    streak: -3
    cooldown: 0
  mem:
    critical_pct: -1
`
	if err := os.WriteFile(path, []byte(yaml), 0o600); err != nil {
		t.Fatalf("write temp rules: %v", err)
	}

	r, err := LoadRules(path)
	if err != nil {
		t.Fatalf("LoadRules: %v", err)
	}
	if r.Resource.CPU.ThresholdPct != 90 || r.Resource.CPU.Streak != 3 || r.Resource.CPU.Cooldown != 10 {
		t.Errorf("invalid cpu values must fall back to defaults, got %+v", r.Resource.CPU)
	}
	if r.Resource.Mem.CriticalPct != 95 {
		t.Errorf("invalid critical_pct must fall back to 95, got %v", r.Resource.Mem.CriticalPct)
	}
}

func TestLoadRulesTrimsAllowlistEntries(t *testing.T) {
	path := filepath.Join(t.TempDir(), "detection.yaml")
	yaml := `
process:
  allowlist: ["bash", "  ", "  go  ", ""]
`
	if err := os.WriteFile(path, []byte(yaml), 0o600); err != nil {
		t.Fatalf("write temp rules: %v", err)
	}

	r, err := LoadRules(path)
	if err != nil {
		t.Fatalf("LoadRules: %v", err)
	}
	if len(r.Process.Allowlist) != 2 || r.Process.Allowlist[0] != "bash" || r.Process.Allowlist[1] != "go" {
		t.Errorf("allowlist = %q, want [bash go]", r.Process.Allowlist)
	}
}

func TestLoadRulesParseError(t *testing.T) {
	path := filepath.Join(t.TempDir(), "detection.yaml")
	if err := os.WriteFile(path, []byte("resource: [unclosed"), 0o600); err != nil {
		t.Fatalf("write temp rules: %v", err)
	}
	if _, err := LoadRules(path); err == nil {
		t.Fatal("a malformed rules file must be an error, not silent defaults")
	}
}

func TestLoadRulesUnreadablePath(t *testing.T) {
	// A directory is readable as a path but not as a file: an error,
	// not defaults (only *missing* files fall back to defaults).
	if _, err := LoadRules(t.TempDir()); err == nil {
		t.Fatal("a directory path must produce an error")
	}
}

// TestShippedConfigParses guards the repository's
// configs/detection.yaml: it must always load cleanly.
func TestShippedConfigParses(t *testing.T) {
	path := filepath.Join("..", "..", "configs", "detection.yaml")
	if _, err := os.Stat(path); err != nil {
		t.Fatalf("shipped config missing: %v", err)
	}
	r, err := LoadRules(path)
	if err != nil {
		t.Fatalf("shipped configs/detection.yaml must parse: %v", err)
	}
	if !r.FileIntegrity.Enabled || !r.Process.Enabled || !r.Resource.CPU.Enabled || !r.Resource.Mem.Enabled {
		t.Error("shipped config must enable every rule by default")
	}
	if len(r.Process.Allowlist) == 0 {
		t.Error("shipped config must ship a non-empty process allowlist")
	}
}
