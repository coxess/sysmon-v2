// Command sysmon is the Android Sysmon agent entry point
// (IMPLEMENTATION_PLAN M0). It loads the configuration, sets up
// structured JSON logging and the event pipeline, runs the agent
// lifecycle until SIGINT/SIGTERM, and exits cleanly.
package main

import (
	"context"
	"flag"
	"fmt"
	"os"
	"os/signal"
	"syscall"

	"android-sysmon/internal/agent"
	"android-sysmon/internal/config"
	"android-sysmon/internal/event"
	"android-sysmon/internal/logger"
	"android-sysmon/internal/pipeline"
)

// defaultConfigPath is used when neither -config nor SYSMON_CONFIG is
// set.
const defaultConfigPath = "configs/sysmon.yaml"

// boundedQueueCapacity is the event pipeline queue size. The pipeline
// drops and counts events beyond this bound instead of growing memory
// without limit (TDD §4.3, RISK-008).
const boundedQueueCapacity = 256

func main() {
	os.Exit(run())
}

func run() int {
	configPath := flag.String("config", "", "path to YAML configuration file")
	flag.Parse()
	if *configPath == "" {
		*configPath = os.Getenv("SYSMON_CONFIG")
	}
	if *configPath == "" {
		*configPath = defaultConfigPath
	}

	cfg, err := config.Load(*configPath)
	if err != nil {
		fmt.Fprintf(os.Stderr, "sysmon: %v\n", err)
		return 1
	}

	log := logger.New(logLevel())
	log.Info("sysmon starting",
		"config_path", *configPath,
		"data_dir", cfg.DataDir,
		"server", fmt.Sprintf("%s:%d", cfg.Server.Host, cfg.Server.Port),
	)

	pipe := pipeline.New(boundedQueueCapacity, log)
	agent := agent.New(log, pipe)

	// Collectors are registered here as milestones land (host, process,
	// network, filesystem, android). M0/M1 delivers the lifecycle
	// machinery; without collectors the agent still runs and shuts down
	// cleanly.
	registerCollectors(agent, cfg, log)

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	// The sink is where downstream stages (detection, storage) plug in
	// during later milestones; for now events are traced at debug level.
	sink := func(ev event.Event) {
		log.Debug("event delivered",
			"id", ev.ID,
			"event_type", ev.Type,
			"severity", ev.Severity,
			"source", ev.Source,
			"timestamp", ev.Timestamp.Format("2006-01-02T15:04:05Z07:00"),
		)
	}

	if err := agent.Run(ctx, sink); err != nil {
		log.Error("agent failed", "error", err)
		return 1
	}

	log.Info("sysmon stopped", "dropped_events", pipe.Dropped())
	return 0
}

// logLevel reads the log level from the environment (default info).
func logLevel() string {
	return os.Getenv("SYSMON_LOG_LEVEL")
}

// registerCollectors wires the collectors enabled by configuration.
// It is intentionally minimal for M0/M1: concrete collectors belong to
// later milestones and register against the fixed Collector interface.
func registerCollectors(a *agent.Agent, cfg *config.Config, log interface {
	Info(string, ...any)
	Warn(string, ...any)
}) {
	_ = a
	_ = cfg
	_ = log
}
