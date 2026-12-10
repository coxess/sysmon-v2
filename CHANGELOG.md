# Changelog

Format: [Keep a Changelog](https://keepachangelog.com/en/1.1.0/). Versions follow [SemVer](https://semver.org/).

## [Unreleased]

### Changed

- CI: Node 24 added to the matrix, syntax check step, actions on Node 24 runtimes
- README: project structure section; removed an unmeasured memory figure

## [2.0.0] - 2026-11-23

### Added

- Dependency-free REST API: live status, history, alerts, endpoint probes
- JSONL history with time and point-count retention
- Threshold alerts with hysteresis and cooldown, Telegram notifications
- Optional Bearer token auth; `/healthz` stays open
- runit service script for Termux
