package config

import (
	"os"
	"path/filepath"
	"testing"
)

func TestLoadDefaultsOnEmptyPath(t *testing.T) {
	cfg, err := Load("")
	if err != nil {
		t.Fatalf("Load(\"\"): %v", err)
	}
	checkDefaults(t, cfg)
}

func TestLoadDefaultsOnEmptyFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "empty.yaml")
	if err := os.WriteFile(path, []byte(""), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg, err := Load(path)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	checkDefaults(t, cfg)
}

func checkDefaults(t *testing.T, cfg *Config) {
	t.Helper()
	if cfg.Server.Host != "127.0.0.1" {
		t.Errorf("Server.Host = %q", cfg.Server.Host)
	}
	if cfg.Server.Port != 8765 {
		t.Errorf("Server.Port = %d", cfg.Server.Port)
	}
	if cfg.Sampling.HostSec != 5 || cfg.Sampling.ProcessSec != 5 ||
		cfg.Sampling.NetworkSec != 10 || cfg.Sampling.AndroidSec != 60 {
		t.Errorf("Sampling = %+v", cfg.Sampling)
	}
	if cfg.Retention.Days != 7 {
		t.Errorf("Retention.Days = %d", cfg.Retention.Days)
	}
	if cfg.ShellSource.TimeoutSec != 12 {
		t.Errorf("ShellSource.TimeoutSec = %d", cfg.ShellSource.TimeoutSec)
	}
	if cfg.ShellSource.Iface != "wlan0" {
		t.Errorf("ShellSource.Iface = %q", cfg.ShellSource.Iface)
	}
	if !filepath.IsAbs(cfg.ShellSource.RishPath) || filepath.Base(cfg.ShellSource.RishPath) != "bin_rish_env" {
		t.Errorf("ShellSource.RishPath = %q, want expanded ~/bin_rish_env", cfg.ShellSource.RishPath)
	}
	if cfg.DataDir != "./data" {
		t.Errorf("DataDir = %q", cfg.DataDir)
	}
}

func TestLoadPartialOverrides(t *testing.T) {
	path := filepath.Join(t.TempDir(), "sysmon.yaml")
	content := `
server:
  port: 9999
sampling:
  host_sec: 30
filesystem:
  paths:
    - ~/notes
shell_source:
  iface: eth1
`
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg, err := Load(path)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}

	if cfg.Server.Port != 9999 {
		t.Errorf("Port = %d, want 9999", cfg.Server.Port)
	}
	if cfg.Server.Host != "127.0.0.1" {
		t.Errorf("unspecified Host must keep default, got %q", cfg.Server.Host)
	}
	if cfg.Sampling.HostSec != 30 {
		t.Errorf("HostSec = %d, want 30", cfg.Sampling.HostSec)
	}
	if cfg.Sampling.NetworkSec != 10 {
		t.Errorf("unspecified NetworkSec must keep default, got %d", cfg.Sampling.NetworkSec)
	}
	home := os.Getenv("HOME")
	want := filepath.Join(home, "notes")
	if len(cfg.Filesystem.Paths) != 1 || cfg.Filesystem.Paths[0] != want {
		t.Errorf("Paths = %v, want [%s]", cfg.Filesystem.Paths, want)
	}
	if cfg.ShellSource.Iface != "eth1" {
		t.Errorf("Iface = %q, want eth1", cfg.ShellSource.Iface)
	}
	if cfg.ShellSource.TimeoutSec != 12 {
		t.Errorf("unspecified TimeoutSec must keep default, got %d", cfg.ShellSource.TimeoutSec)
	}
	if cfg.DataDir != "./data" {
		t.Errorf("DataDir = %q, want default", cfg.DataDir)
	}
}

func TestLoadInvalidValuesFallBackToDefaults(t *testing.T) {
	path := filepath.Join(t.TempDir(), "sysmon.yaml")
	content := `
server:
  port: -5
sampling:
  host_sec: 0
  network_sec: -3
shell_source:
  timeout_sec: -1
retention:
  days: 0
`
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg, err := Load(path)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if cfg.Server.Port != 8765 || cfg.Sampling.HostSec != 5 ||
		cfg.Sampling.NetworkSec != 10 || cfg.ShellSource.TimeoutSec != 12 ||
		cfg.Retention.Days != 7 {
		t.Errorf("invalid values not defaulted: %+v", cfg)
	}
}

func TestLoadMissingFileIsError(t *testing.T) {
	if _, err := Load("/nonexistent/path/sysmon.yaml"); err == nil {
		t.Error("missing config file must be an error, not silent defaults")
	}
}

func TestLoadInvalidYAMLIsError(t *testing.T) {
	path := filepath.Join(t.TempDir(), "bad.yaml")
	if err := os.WriteFile(path, []byte("server:\n  port: [unclosed\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := Load(path); err == nil {
		t.Error("invalid YAML must be an error")
	}
}

func TestSecretsFromEnvironment(t *testing.T) {
	t.Setenv(EnvAPIToken, "api-secret")
	t.Setenv(EnvTelegramToken, "tg-secret")

	path := filepath.Join(t.TempDir(), "sysmon.yaml")
	// Token fields are yaml:"-" so they can never come from a file.
	if err := os.WriteFile(path, []byte("server:\n  token: from-file\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg, err := Load(path)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if cfg.Server.Token != "api-secret" {
		t.Errorf("Server.Token = %q, want env value", cfg.Server.Token)
	}
	if cfg.Telegram.BotToken != "tg-secret" {
		t.Errorf("Telegram.BotToken = %q, want env value", cfg.Telegram.BotToken)
	}
}

func TestExampleConfigLoads(t *testing.T) {
	// The shipped example must always parse and produce defaults.
	cfg, err := Load("../../configs/sysmon.yaml")
	if err != nil {
		t.Fatalf("Load(example): %v", err)
	}
	checkDefaults(t, cfg)
	if cfg.Telegram.Enabled {
		t.Error("example config must not enable Telegram by default")
	}
	if cfg.Server.Token != "" {
		t.Error("example config must not contain a token")
	}
}
