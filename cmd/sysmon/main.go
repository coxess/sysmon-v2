// Command sysmon is the Android Sysmon agent entry point
// (IMPLEMENTATION_PLAN M0/M9). It loads the configuration, sets up
// structured JSON logging, wires every collector into the shared rish
// shell source, persists events and alerts in SQLite, evaluates them
// through the detection engine, exposes the authenticated REST API,
// and runs until SIGINT/SIGTERM with a graceful shutdown.
package main

import (
	"bytes"
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"syscall"
	"time"

	"android-sysmon/internal/agent"
	"android-sysmon/internal/api"
	"android-sysmon/internal/config"
	"android-sysmon/internal/event"
	"android-sysmon/internal/logger"
	"android-sysmon/internal/pipeline"
	"android-sysmon/internal/shellsource"
	"android-sysmon/internal/storage"

	androidcollector "android-sysmon/internal/collector/android"
	fscollector "android-sysmon/internal/collector/filesystem"
	hostcollector "android-sysmon/internal/collector/host"
	netcollector "android-sysmon/internal/collector/network"
	proccollector "android-sysmon/internal/collector/process"
	svccollector "android-sysmon/internal/collector/services"
	thermcollector "android-sysmon/internal/collector/thermal"

	"android-sysmon/internal/detection"
)

// defaultConfigPath is used when neither -config nor SYSMON_CONFIG is
// set.
const defaultConfigPath = "configs/sysmon.yaml"

// defaultRulesPath is used when neither -rules nor SYSMON_RULES is
// set.
const defaultRulesPath = "configs/detection.yaml"

// boundedQueueCapacity is the event pipeline queue size. The pipeline
// drops and counts events beyond this bound instead of growing memory
// without limit (TDD §4.3, RISK-008).
const boundedQueueCapacity = 256

// fsScanInterval is the filesystem collector polling interval. It is
// deliberately slower than the metrics cadence: a directory scan with
// SHA-256 hashing is the most expensive collector and TDD §10 does
// not pin a faster target.
const fsScanInterval = 60 * time.Second

// runitServiceDir is the runit service supervision directory on this
// device; the services collector checks up/down state per configured
// name beneath it.
const runitServiceDir = "/data/data/com.termux/files/usr/var/service"

// retentionInterval is how often the retention policy runs. The first
// sweep runs immediately at startup (see runRetentionSweep) so a
// freshly restarted agent still enforces retention; the ticker only
// schedules the follow-ups.
const retentionInterval = time.Hour

// walCheckpointThreshold is the minimum number of rows removed by a
// retention sweep before the sweeper runs a WAL checkpoint. Large
// deletes leave the WAL bloated and the main DB file only shrinks on
// checkpoint; tiny sweeps skip the cost.
const walCheckpointThreshold = 1000

// vacuumThreshold is the minimum number of rows removed by a sweep
// before the sweeper also runs VACUUM. DELETE frees pages inside the
// database file but keeps them reserved; only VACUUM returns the space
// to the filesystem. Steady-state sweeps stay far below this (hourly
// deletes roughly equal the hourly insert), so the cost is paid once
// when a policy change or long outage leaves a huge expired backlog.
const vacuumThreshold = 100000

// apiShutdownTimeout bounds the graceful API drain on shutdown.
const apiShutdownTimeout = 5 * time.Second

func main() {
	os.Exit(run())
}

func run() int {
	configPath := flag.String("config", "", "path to YAML configuration file")
	rulesPath := flag.String("rules", "", "path to detection rules YAML file")
	flag.Parse()
	if *configPath == "" {
		*configPath = os.Getenv("SYSMON_CONFIG")
	}
	if *configPath == "" {
		*configPath = defaultConfigPath
	}
	if *rulesPath == "" {
		*rulesPath = os.Getenv("SYSMON_RULES")
	}
	if *rulesPath == "" {
		*rulesPath = defaultRulesPath
	}

	cfg, err := config.Load(*configPath)
	if err != nil {
		fmt.Fprintf(os.Stderr, "sysmon: %v\n", err)
		return 1
	}

	log := logger.New(logLevel())
	log.Info("sysmon starting",
		"config_path", *configPath,
		"rules_path", *rulesPath,
		"data_dir", cfg.DataDir,
		"server", fmt.Sprintf("%s:%d", cfg.Server.Host, cfg.Server.Port),
	)

	if err := os.MkdirAll(cfg.DataDir, 0o700); err != nil {
		log.Error("data directory not creatable", "dir", cfg.DataDir, "error", err)
		return 1
	}

	store, err := storage.New(filepath.Join(cfg.DataDir, "sysmon.db"), log)
	if err != nil {
		log.Error("storage open failed", "error", err)
		return 1
	}
	defer store.Close()

	// Detection engine: a missing rules file falls back to defaults.
	rules, err := detection.LoadRules(*rulesPath)
	if err != nil {
		log.Warn("detection rules load failed, using defaults", "error", err)
		rules = detection.DefaultRules()
		rules.Sanitize()
	}
	engine := detection.New(rules, &tapSink{
		store: store,
		tg:    newTelegramTap(cfg, log),
		log:   log,
	}, log)

	pipe := pipeline.New(boundedQueueCapacity, log)
	agent := agent.New(log, pipe)

	// Shared rish shell source: ONE Shizuku invocation per tick feeds
	// the host and network collectors (TDD §5.6).
	src := shellsource.NewSource(
		cfg.ShellSource.RishPath,
		cfg.ShellSource.Iface,
		time.Duration(cfg.ShellSource.TimeoutSec)*time.Second,
	)

	agent.Register(hostcollector.New(src, time.Duration(cfg.Sampling.HostSec)*time.Second))
	agent.Register(proccollector.NewWithRoot("/proc",
		time.Duration(cfg.Sampling.ProcessSec)*time.Second,
		cfg.ProcessSuppression.Names...))
	agent.Register(netcollector.New(src, time.Duration(cfg.Sampling.NetworkSec)*time.Second))
	agent.Register(fscollector.New(cfg.Filesystem.Paths, cfg.DataDir, fsScanInterval))

	// M12 extended telemetry: battery via Termux:API (slow-moving state),
	// thermal zones, and runit service health.
	agent.Register(androidcollector.New("termux-battery-status",
		time.Duration(cfg.Sampling.AndroidSec)*time.Second))
	agent.Register(thermcollector.New("/sys/class/thermal", 15*time.Second))
	agent.Register(svccollector.New(runitServiceDir, cfg.Services.Names, 15*time.Second))

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	// Retention loop (M6 exposes the deletes; the schedule lives here).
	// The first sweep runs immediately: a ticker-only loop leaves a
	// freshly restarted agent up to an hour behind on retention, and a
	// device that reboots every few hours could grow the DB unbounded.
	go retentionLoop(ctx, store, time.Duration(cfg.Retention.Days)*24*time.Hour, log)

	// REST API.
	apiSrv := api.New(api.Config{
		Host:  cfg.Server.Host,
		Port:  cfg.Server.Port,
		Token: cfg.Server.Token,
	}, store, log)
	apiErr := make(chan error, 1)
	go func() {
		apiErr <- apiSrv.ListenAndServe()
	}()

	// The sink persists every event, runs detection on it, and
	// persists the events the engine derives (e.g.
	// file.integrity.changed). runCtx is live for the whole agent
	// lifetime, so the closure can use it directly.
	runCtx := ctx
	sink := func(ev event.Event) {
		persist(runCtx, store, ev, log)
		for _, derived := range engine.Evaluate(runCtx, ev) {
			persist(runCtx, store, derived, log)
		}
	}

	if err := agent.Run(ctx, sink); err != nil {
		log.Error("agent failed", "error", err)
		return 1
	}

	shutdownCtx, cancel := context.WithTimeout(context.Background(), apiShutdownTimeout)
	defer cancel()
	if err := apiSrv.Shutdown(shutdownCtx); err != nil {
		log.Warn("api shutdown incomplete", "error", err)
	}
	if err := <-apiErr; err != nil && err != http.ErrServerClosed {
		log.Error("api server failed", "error", err)
	}

	log.Info("sysmon stopped", "dropped_events", pipe.Dropped())
	return 0
}

// persist stores one event; failures are logged and dropped so a
// storage hiccup never stalls collection.
func persist(ctx context.Context, store *storage.Store, ev event.Event, log *slog.Logger) {
	if ctx == nil {
		ctx = context.Background()
	}
	if err := store.InsertEvents(ctx, []event.Event{ev}); err != nil {
		log.Warn("event persist failed", "event_type", ev.Type, "error", err)
	}
}

// retentionLoop deletes events and alerts older than maxAge on every
// tick until ctx is cancelled. The first sweep runs immediately at
// startup, before the first tick, so restarts never postpone
// enforcement; each sweep that removed a large batch also truncates
// the WAL so the on-disk database file actually shrinks.
func retentionLoop(ctx context.Context, store *storage.Store, maxAge time.Duration, log *slog.Logger) {
	runSweep := func() {
		removed := runRetentionSweep(ctx, store, maxAge, log)
		if removed >= walCheckpointThreshold {
			if err := store.CheckpointWAL(ctx); err != nil {
				log.Warn("wal checkpoint failed", "error", err)
			}
		}
		if removed >= vacuumThreshold {
			if err := store.Vacuum(ctx); err != nil {
				log.Warn("vacuum failed", "error", err)
			} else {
				log.Info("vacuum reclaimed space", "rows_removed", removed)
			}
		}
	}
	runSweep()
	ticker := time.NewTicker(retentionInterval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			runSweep()
		}
	}
}

// runRetentionSweep deletes expired events and alerts once and returns
// the total number of rows removed.
func runRetentionSweep(ctx context.Context, store *storage.Store, maxAge time.Duration, log *slog.Logger) int64 {
	cutoff := time.Now().Add(-maxAge)
	var removed int64
	if n, err := store.DeleteEventsOlderThan(ctx, cutoff); err != nil {
		log.Warn("event retention failed", "error", err)
	} else {
		removed += n
		if n > 0 {
			log.Info("retention deleted events", "count", n)
		}
	}
	if n, err := store.DeleteAlertsOlderThan(ctx, cutoff); err != nil {
		log.Warn("alert retention failed", "error", err)
	} else {
		removed += n
		if n > 0 {
			log.Info("retention deleted alerts", "count", n)
		}
	}
	return removed
}

// logLevel reads the log level from the environment (default info).
func logLevel() string {
	return os.Getenv("SYSMON_LOG_LEVEL")
}

// tapSink implements detection.AlertSink: every alert is persisted and
// optionally mirrored to Telegram (fire-and-forget).
type tapSink struct {
	store *storage.Store
	tg    *telegramTap
	log   *slog.Logger
}

func (t *tapSink) InsertAlert(ctx context.Context, a storage.Alert) error {
	if err := t.store.InsertAlert(ctx, a); err != nil {
		return err
	}
	t.tg.notify(a)
	return nil
}

// telegramTap sends alert notifications through the Telegram Bot API
// when enabled and configured; delivery failures are logged and never
// block the detection pipeline.
type telegramTap struct {
	enabled bool
	url     string
	chatID  string
	client  *http.Client
	log     *slog.Logger
}

func newTelegramTap(cfg *config.Config, log *slog.Logger) *telegramTap {
	t := &telegramTap{
		enabled: cfg.Telegram.Enabled && cfg.Telegram.BotToken != "" && cfg.Telegram.ChatID != "",
		chatID:  cfg.Telegram.ChatID,
		client:  &http.Client{Timeout: 10 * time.Second},
		log:     log,
	}
	if cfg.Telegram.BotToken != "" {
		t.url = "https://api.telegram.org/bot" + cfg.Telegram.BotToken + "/sendMessage"
	}
	return t
}

func (t *telegramTap) notify(a storage.Alert) {
	if !t.enabled {
		return
	}
	go func() {
		text := fmt.Sprintf("sysmon alert: %s [%s]\n%s", a.Type, a.Severity, a.Message)
		payload, err := json.Marshal(map[string]string{
			"chat_id": t.chatID,
			"text":    text,
		})
		if err != nil {
			return
		}
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		req, err := http.NewRequestWithContext(ctx, http.MethodPost, t.url, bytes.NewReader(payload))
		if err != nil {
			return
		}
		req.Header.Set("Content-Type", "application/json")
		resp, err := t.client.Do(req)
		if err != nil {
			t.log.Warn("telegram notify failed", "error", err)
			return
		}
		resp.Body.Close()
		if resp.StatusCode >= 300 {
			t.log.Warn("telegram notify rejected", "status", resp.StatusCode)
			return
		}
		t.log.Info("telegram alert delivered", "alert_type", a.Type)
	}()
}
