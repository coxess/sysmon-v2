# sysmon v3: Android Sysmon

[![CI](https://github.com/coxess/sysmon-v2/actions/workflows/ci.yml/badge.svg)](https://github.com/coxess/sysmon-v2/actions/workflows/ci.yml)
[![License: MIT](https://img.shields.io/badge/license-MIT-blue.svg)](LICENSE)
![Go](https://img.shields.io/badge/go-1.27-00add8)
![Platform: Android / Termux](https://img.shields.io/badge/platform-Android%20%C2%B7%20Termux-3ddc84)

A monitoring and security telemetry agent for Android phones used as headless servers.
One Go binary collects host, process, network, filesystem, battery, thermal and service
telemetry, stores it as events in SQLite, runs detection rules, pushes alerts to Telegram,
and serves an authenticated REST API with a built-in web dashboard. No root.

It runs in production on a vivo Y20s (Android 12, no screen) that also serves my
[portfolio](https://github.com/coxess/portofolio); the live CPU, memory, disk and uptime
figures on that site come from this agent's `/api/v1/metrics`.

> This is the third generation. v1 was a Python script, v2 the Node.js API now kept on the
> [`node-v2`](https://github.com/coxess/sysmon-v2/tree/node-v2) branch. v3 replaced it in
> production on 2026-11-12 after a parallel run (see [CHANGELOG](CHANGELOG.md)).

## Features

| Area | What it does |
| --- | --- |
| Host | CPU (via Shizuku `rish`, cross-UID), memory, `/data` storage, load, uptime |
| Processes | inventory and start/stop events; identity is pid + start time, so a reused PID is not mistaken for the same process; noise allowlist |
| Network | per-interface rx/tx rates, survives counter resets |
| Filesystem | SHA-256 integrity baseline for configured paths; changes become events, no silent re-baseline |
| Android | battery (Termux:API), thermal zones, runit service states |
| Detection | file integrity, process allowlist, resource thresholds with streak and cooldown (`configs/detection.yaml`) |
| Storage | SQLite (pure Go, no cgo), versioned migrations, batch inserts, retention with WAL checkpoint and auto-VACUUM |
| Alerts | Telegram notifications, delivery logged |
| API | Bearer auth, standard response envelope, SQL-backed pagination, newest first |
| Dashboard | single HTML file embedded with `go:embed` at `GET /`, no external assets |

Unavailable telemetry is reported as unavailable, never as zero.

## Architecture

```text
   collectors: host, process, network, filesystem, battery, thermal, services
        │        (shared rish shell source: one call per tick, cached)
        ▼
   bounded event pipeline ── dropped-event counter
        │
   ┌────┴─────────────┬───────────────────┐
   ▼                  ▼                   ▼
SQLite store     detection engine ──▶ Telegram alerts
(retention)
   │
   ▼
REST API + dashboard (net/http, Bearer auth) ◀── Tailscale / nginx
```

## Quick start (Termux)

```bash
pkg install golang
git clone https://github.com/coxess/sysmon-v2.git && cd sysmon-v2
go build -o bin/sysmon ./cmd/sysmon

export SYSMON_API_TOKEN="$(head -c 16 /dev/urandom | od -An -tx1 | tr -d ' \n')"
export SYSMON_CONFIG=configs/sysmon.yaml SYSMON_RULES=configs/detection.yaml
./bin/sysmon
curl -s localhost:8765/health
curl -s -H "Authorization: Bearer $SYSMON_API_TOKEN" localhost:8765/api/v1/metrics
```

CPU and cross-UID process data need [Shizuku](https://shizuku.rikka.app/) with `rish` set up;
without it those readings are reported as unavailable.

### As a runit service

```sh
#!/data/data/com.termux/files/usr/bin/sh
# $PREFIX/var/service/sysmon-v2/run
export SYSMON_API_TOKEN="$(cat "$HOME/.sysmon-v2/token.txt")"
export SYSMON_CONFIG="$HOME/.sysmon-v2/sysmon.yaml"
export SYSMON_RULES="$HOME/.sysmon-v2/detection.yaml"
exec "$HOME/.sysmon-v2/bin/sysmon" 2>&1
```

Keep the token out of the run script itself; read it from a file with mode 600.

## Configuration

Secrets come only from the environment; config files hold no tokens.

| Variable | Purpose |
| --- | --- |
| `SYSMON_API_TOKEN` | Bearer token for `/api/v1/*` (required) |
| `SYSMON_TELEGRAM_BOT_TOKEN` | Telegram bot token, when `telegram.enabled` |
| `SYSMON_CONFIG` / `SYSMON_RULES` | paths to `sysmon.yaml` and `detection.yaml` |
| `SYSMON_PPROF` | `1` enables `/debug/pprof/<profile>` (token required) for diagnostics |

`configs/sysmon.yaml` sets the listen address (default `127.0.0.1:8765`), sampling intervals,
watched paths, Telegram chat and the process allowlist. Remote access is meant to go through
Tailscale or a reverse proxy, not a public port.

## API

| Method | Path | Auth |
| --- | --- | --- |
| GET | `/health` | none |
| GET | `/` | none; the dashboard asks for the token in the browser |
| GET | `/api/v1/system` | Bearer |
| GET | `/api/v1/metrics` | Bearer |
| GET | `/api/v1/processes` | Bearer |
| GET | `/api/v1/events` | Bearer, paginated, filter by type and time |
| GET | `/api/v1/alerts` | Bearer, paginated |
| GET | `/api/v1/network` | Bearer |

Full contract: [docs/API_REFERENCE.md](docs/API_REFERENCE.md).

## Project structure

```text
cmd/sysmon/            entry point: config, wiring, retention loop, graceful shutdown
internal/
  agent/               collector lifecycle
  collector/           host, process, network, filesystem, android, thermal, services
  shellsource/         shared Shizuku rish source with min-age cache
  pipeline/, event/    bounded queue and the universal event model
  detection/           rule engine and rule loading
  storage/             SQLite repository, migrations, retention
  api/                 HTTP server, auth, handlers, pagination
  dashboard/           embedded single-file web UI
  config/, logger/     YAML + env config, slog JSON logging
configs/               example sysmon.yaml and detection.yaml
docs/                  PRD, SRS, TDD, threat model, test plan, API reference
```

## Development

```bash
go vet ./...
go test ./...
```

CI runs `gofmt`, `go vet`, the test suite with the race detector, and a cross-build for
`android/arm64` on every push and pull request. A few tests check that unreadable files are
skipped; they fail when run as root (for example inside proot), because root can read everything.

## Documentation

| Document | Contents |
| --- | --- |
| [PRD](docs/PRD.md) | goals, users, scope |
| [SRS](docs/SRS.md) | functional and non-functional requirements |
| [TDD](docs/TDD.md) | technical design |
| [Threat model](docs/THREAT_MODEL.md) | STRIDE analysis and mitigations |
| [Implementation plan](docs/IMPLEMENTATION_PLAN.md) | milestones, parallel run and cutover |
| [Test plan](docs/TEST_PLAN.md) | strategy and acceptance criteria |
| [API reference](docs/API_REFERENCE.md) | endpoint contract |

## Limits

Without root, Android limits what any app can see: other apps' processes, some `/proc` and `/sys`
entries and per-connection network data may be unavailable. This agent reports those gaps; it is
not a replacement for a privileged Linux EDR.

## Credits

Designed and run by [Alfi Irfandiari](https://github.com/coxess). Built with an AI-assisted
workflow: commits authored as "Hermes Agent" were written by my on-device AI agent from the
specs in `docs/`.

## License

[MIT](LICENSE)
