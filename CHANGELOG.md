

All notable changes to Android Sysmon will be documented in this file.

This project follows the principles of [Keep a Changelog](https://keepachangelog.com/en/1.1.0/), and uses Semantic Versioning when applicable.

## [Unreleased]

### Added (2026-12-10)

- Published as sysmon v3 in the `coxess/sysmon-v2` repository; the Node.js v2 code stays on the `node-v2` branch.
- CI: gofmt, go vet, tests with the race detector, android/arm64 cross-build.
- MIT license, `.editorconfig`.

### Changed (2026-12-10)

- README rewritten for the implemented agent (it still described the pre-implementation plan).

### Security (2026-12-10)

- `/debug/pprof/` now requires the Bearer token. It was registered without auth, so with `SYSMON_PPROF=1` on a LAN-wide listener anyone on the network could read profiles.

### Added (2026-11-11)

- Milestone 0: entry point `cmd/sysmon` dengan config loading (YAML + env secrets), JSON logging (`slog`), bounded queue, serta graceful shutdown SIGINT/SIGTERM.
    - Milestone 1: event model universal, collector interface, event pipeline dengan dropped-event counter, shared Shizuku shell source (rish, TDD §5.6) dengan mutex + min-age cache, dan agent lifecycle manager.
    

### Added (implementation, 2026-11-11)

- Milestone 2: host metrics collector — CPU utilization dari delta rish, `/proc/meminfo`, statfs `/data`, uptime, load.

    
- Milestone 3: process collector — inventaris `/proc`, identitas pid+starttime (PID-reuse safe), event started/stopped.

    
- Milestone 4: network collector — rate rx/tx dari shared reading, penanganan counter reset.

    
- Milestone 5: filesystem collector — polling scanner, SHA-256, baseline JSON tanpa auto-rebaseline.

    
- Milestone 6: SQLite storage — modernc.org/sqlite, migrasi versi, batch insert, filter query, retention delete.

    
- Milestone 7: detection engine — file integrity, allowlist proses, threshold resource dengan streak/cooldown + `configs/detection.yaml`.

    
- Milestone 8: REST API terautentikasi — 7 endpoint sesuai API_REFERENCE, Bearer auth, envelope + pagination standar.

    
- Milestone 9: wiring penuh di `cmd/sysmon` (storage + detection + Telegram tap + retention loop + API) dan deployment runit service `sysmon-v2` — parallel-run dengan sysmon lama Python sesuai IMPLEMENTATION_PLAN §10.

    
- Allowlist proses produksi berbasis data alert 24 jam pertama (rantai rish, runit, service Termux).

### Planned

- Extended telemetry: battery (Termux:API), thermal, runit services collectors + dashboard panels (M12).

### Added (implementation, 2026-11-11)

- Milestone 11: dashboard web ter-embed di `GET /` (go:embed single-file, polling `/api/v1/*` dengan Bearer token + localStorage, chart canvas, tanpa dependensi eksternal).

- Implementation of the core monitoring agent.
    
- Host and process telemetry collectors.
    
- Network interface monitoring.
    
- Filesystem integrity monitoring.
    
- Event storage and detection engine.
    
- REST API implementation.
    
- Android background service integration.
    
- Automated testing and performance optimization.
    
### Changed (cutover, 2026-11-12)

- Cutover dilakukan atas keputusan pengguna sebelum uji 72 jam selesai: service sysmon lama Python (:8081) dimatikan (`sv down`, rollback = `sv up sysmon`); seluruh beban pemantauan berpindah ke Android Sysmon v2 (:8765).
    
- Cron `monitor_check.py` dan `monitor_daily.py` dimigrasi dari API v1 ke API v2 (Bearer auth); paging 24 jam di daily digest disesuaikan dengan clamp `limit` maksimum 200 pada API.
    
- Kriteria cutover dashboard-parity dan Telegram-parity telah terpenuhi; kriteria uji 72 jam dipercepat — M10 berjalan sebagai observasi pasca-cutover.
    
- TDD §5.6: shared Shizuku shell source (rish) — satu invokasi gabungan per tick, parsing stdout+stderr, pelaporan `unavailable` saat gagal.
    
- Threat Model §3.6: trust boundary Shizuku Shell (rish); mitigasi THR-EOP-001 diperluas.
    
- Implementation Plan: tugas shell source pada M1, notifikasi alert Telegram pada M7, bab baru #10 Parallel-Run & Cutover Strategy.
    
- README & TDD: Technology Stack kini mencantumkan Shizuku (`rish`).

## [0.1.0] - 2026-11-11

### Added

- `docs/PRD.md`: Product Requirements Document.
    
- `docs/TDD.md`: Technical Design Document.
    
- `docs/SRS.md`: Software Requirements Specification.
    
- `docs/THREAT_MODEL.md`: Security threat model based on STRIDE.
    
- `docs/IMPLEMENTATION_PLAN.md`: Development milestones and implementation guidelines.
    
- `docs/TEST_PLAN.md`: Testing strategy and acceptance criteria.
    
- `docs/API_REFERENCE.md`: Initial REST API contract.
    

### Notes

- This release represents the initial documentation baseline.
    
- No production implementation is included in this version.
    
- Technical specifications remain subject to revision when implementation reveals platform limitations.
    

---

## Changelog Guidelines

Use the following categories when documenting changes:

- **Added**: New functionality, components, or documentation.
    
- **Changed**: Changes to existing functionality or specifications.
    
- **Deprecated**: Features scheduled for removal.
    
- **Removed**: Removed functionality or components.
    
- **Fixed**: Bug fixes.
    
- **Security**: Security-related improvements or fixes.
    

## Versioning Policy

Android Sysmon follows Semantic Versioning:

`MAJOR.MINOR.PATCH`

- **MAJOR**: Incompatible API or architecture changes.
    
- **MINOR**: New functionality that remains backward-compatible.
    
- **PATCH**: Backward-compatible bug fixes.
    

During the `0.x.x` development phase, APIs and internal architecture may change as the project evolves.

Version `1.0.0` will be considered when the MVP implementation meets the acceptance criteria defined in the SRS and Test Plan.