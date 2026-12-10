// Package config loads the agent configuration from YAML with sane
// defaults (TDD §7). Configuration is loaded only through this package
// (TDD dependency rule 5).
//
// Secrets (API token, Telegram bot token) must not be stored in the
// YAML file; they are read from environment variables with fixed
// names: SYSMON_API_TOKEN and SYSMON_TELEGRAM_BOT_TOKEN.
package config

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"gopkg.in/yaml.v3"
)

// Environment variables that override secret fields.
const (
	EnvAPIToken       = "SYSMON_API_TOKEN"
	EnvTelegramToken  = "SYSMON_TELEGRAM_BOT_TOKEN"
	envHome           = "HOME"
	defaultPort       = 8765
	defaultHost       = "127.0.0.1"
	defaultHostSec    = 5
	defaultProcessSec = 5
	defaultNetworkSec = 10
	defaultAndroidSec = 60
	defaultTimeoutSec = 12
	defaultDataDir    = "./data"
	defaultRishPath   = "~/bin_rish_env"
	defaultIface      = "wlan0"
	defaultRetention  = 7
)

// Server holds REST API server settings (binds to localhost by
// default, TDD §9).
type Server struct {
	Host  string `yaml:"host"`
	Port  int    `yaml:"port"`
	Token string `yaml:"-"` // never stored in YAML; env SYSMON_API_TOKEN
}

// Sampling holds collector sampling intervals in seconds.
type Sampling struct {
	HostSec    int `yaml:"host_sec"`
	ProcessSec int `yaml:"process_sec"`
	NetworkSec int `yaml:"network_sec"`
	AndroidSec int `yaml:"android_sec"`
}

// Filesystem lists the directories monitored by the filesystem
// collector.
type Filesystem struct {
	Paths []string `yaml:"paths"`
}

// Telegram holds optional alert notification settings.
type Telegram struct {
	Enabled  bool   `yaml:"enabled"`
	BotToken string `yaml:"-"` // never stored in YAML; env SYSMON_TELEGRAM_BOT_TOKEN
	ChatID   string `yaml:"chat_id"`
}

// Retention holds event retention settings.
type Retention struct {
	Days int `yaml:"days"`
}

// ShellSource configures the shared rish source (TDD §5.6).
type ShellSource struct {
	RishPath   string `yaml:"rish_path"`
	Iface      string `yaml:"iface"`
	TimeoutSec int    `yaml:"timeout_sec"`
}

// Services lists the runit services monitored by the services
// collector. Empty entries are ignored.
type Services struct {
	Names []string `yaml:"names"`
}

// ProcessSuppression lists exact process names whose lifecycle events
// (process.started / process.stopped) the process collector never
// emits. The names are the agent's own monitoring toolchain, measured
// to dominate the events table without carrying security signal.
type ProcessSuppression struct {
	// Names are exact /proc/<pid>/stat comm names (the short name,
	// not the full command line). Unknown names are always emitted.
	Names []string `yaml:"names"`
}

// Config is the root configuration. Sections use the fixed contract
// names shared with sibling modules.
type Config struct {
	Server             Server             `yaml:"server"`
	Sampling           Sampling           `yaml:"sampling"`
	Filesystem         Filesystem         `yaml:"filesystem"`
	Telegram           Telegram           `yaml:"telegram"`
	Retention          Retention          `yaml:"retention"`
	ShellSource        ShellSource        `yaml:"shell_source"`
	Services           Services           `yaml:"services"`
	ProcessSuppression ProcessSuppression `yaml:"process_suppression"`
	DataDir            string             `yaml:"data_dir"`
}

// Load reads the YAML file at path and returns a Config with defaults
// applied for every unset or invalid value. An empty path returns the
// defaults without reading any file. A file that exists but fails to
// parse is an error; a missing file is also an error so a typo in the
// path does not silently run with defaults.
func Load(path string) (*Config, error) {
	cfg := defaultConfig()

	if strings.TrimSpace(path) == "" {
		applySecretEnv(cfg)
		return cfg, nil
	}

	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("read config %s: %w", path, err)
	}
	if err := yaml.Unmarshal(raw, cfg); err != nil {
		return nil, fmt.Errorf("parse config %s: %w", path, err)
	}

	cfg.applyDefaults()
	applySecretEnv(cfg)
	return cfg, nil
}

func defaultConfig() *Config {
	cfg := &Config{}
	cfg.applyDefaults()
	return cfg
}

// applyDefaults fills unset or invalid values. yaml.Unmarshal into a
// defaulted struct only overwrites keys present in the file, so this is
// idempotent.
func (c *Config) applyDefaults() {
	if c.Server.Host == "" {
		c.Server.Host = defaultHost
	}
	if c.Server.Port <= 0 {
		c.Server.Port = defaultPort
	}

	if c.Sampling.HostSec <= 0 {
		c.Sampling.HostSec = defaultHostSec
	}
	if c.Sampling.ProcessSec <= 0 {
		c.Sampling.ProcessSec = defaultProcessSec
	}
	if c.Sampling.NetworkSec <= 0 {
		c.Sampling.NetworkSec = defaultNetworkSec
	}
	if c.Sampling.AndroidSec <= 0 {
		c.Sampling.AndroidSec = defaultAndroidSec
	}

	if c.Retention.Days <= 0 {
		c.Retention.Days = defaultRetention
	}

	if c.ShellSource.RishPath == "" {
		c.ShellSource.RishPath = defaultRishPath
	}
	if c.ShellSource.Iface == "" {
		c.ShellSource.Iface = defaultIface
	}
	if c.ShellSource.TimeoutSec <= 0 {
		c.ShellSource.TimeoutSec = defaultTimeoutSec
	}

	if c.DataDir == "" {
		c.DataDir = defaultDataDir
	}

	c.ShellSource.RishPath = expandHome(c.ShellSource.RishPath)
	c.DataDir = expandHome(c.DataDir)
	for i, p := range c.Filesystem.Paths {
		c.Filesystem.Paths[i] = expandHome(p)
	}
}

// applySecretEnv overrides secret fields from environment variables.
// Secrets are deliberately not loaded from YAML (TDD §7).
func applySecretEnv(c *Config) {
	if v := os.Getenv(EnvAPIToken); v != "" {
		c.Server.Token = v
	}
	if v := os.Getenv(EnvTelegramToken); v != "" {
		c.Telegram.BotToken = v
	}
}

// expandHome resolves a leading ~ to the user's home directory.
func expandHome(path string) string {
	if path == "~" {
		return os.Getenv(envHome)
	}
	if strings.HasPrefix(path, "~/") {
		return filepath.Join(os.Getenv(envHome), path[2:])
	}
	return path
}
