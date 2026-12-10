# 

## Android Sysmon

|Metadata|Detail|
|---|---|
|Project|Android Sysmon|
|Document|Implementation Plan|
|Version|0.1.1|
|Status|Draft|
|Target Platform|Android 12 / Termux|
|Primary Language|Go|
|Architecture|Modular Monolith|
|Development Approach|Incremental Development|

---

# 1. Introduction

## 1.1 Purpose

Dokumen ini mendefinisikan tahapan implementasi Android Sysmon berdasarkan PRD, TDD, SRS, dan Threat Model.

Dokumen menjadi panduan teknis bagi developer maupun AI coding agent dalam mengembangkan sistem secara bertahap.

## 1.2 Implementation Principles

Implementasi harus mengikuti prinsip berikut:

1. Modular development: setiap komponen dikembangkan secara terpisah.
    
2. Incremental delivery: setiap milestone menghasilkan komponen yang dapat diuji.
    
3. Test-driven verification: setiap fitur memiliki pengujian.
    
4. Least privilege: agent hanya menggunakan akses yang diperlukan.
    
5. Graceful degradation: kegagalan satu collector tidak menghentikan seluruh agent.
    
6. Resource efficiency: penggunaan CPU, RAM, dan storage harus dikendalikan.
    
7. Documentation-first: perubahan arsitektur harus diikuti pembaruan dokumentasi.
    

## 1.3 Development Strategy

Pengembangan menggunakan pendekatan bottom-up:

- Membuat fondasi aplikasi.
    
- Mengembangkan collector.
    
- Membuat event pipeline.
    
- Mengimplementasikan storage.
    
- Mengembangkan detection engine.
    
- Menyediakan REST API.
    
- Mengintegrasikan seluruh modul.
    
- Melakukan pengujian dan deployment.
    

---

# 2. Project Structure

Struktur repository yang digunakan:

```
android-sysmon/
│
├── cmd/
│   └── sysmon/
│       └── main.go
│
├── internal/
│   ├── agent/
│   ├── collector/
│   │   ├── host/
│   │   ├── process/
│   │   ├── network/
│   │   ├── filesystem/
│   │   └── android/
│   │
│   ├── pipeline/
│   ├── detection/
│   ├── storage/
│   ├── api/
│   ├── config/
│   └── logger/
│
├── configs/
│   └── sysmon.yaml
│
├── deployments/
│   └── runit/
│
├── scripts/
│   ├── build.sh
│   └── install.sh
│
├── tests/
│   ├── integration/
│   └── fixtures/
│
├── docs/
│   ├── PRD.md
│   ├── TDD.md
│   ├── SRS.md
│   ├── THREAT_MODEL.md
│   ├── IMPLEMENTATION_PLAN.md
│   ├── TEST_PLAN.md
│   └── API_REFERENCE.md
│
├── go.mod
├── go.sum
├── README.md
└── CHANGELOG.md
```

Struktur dapat berkembang berdasarkan kebutuhan implementasi, tetapi perubahan harus memiliki alasan teknis.

---

# 3. Development Milestones

## Milestone 0: Project Initialization

**Objective:** Mempersiapkan lingkungan dan fondasi repository.

### Tasks

- Mempersiapkan repository Git.
    
- Memastikan Go tersedia pada Termux.
    
- Menginisialisasi Go module.
    
- Membuat struktur direktori.
    
- Membuat konfigurasi awal.
    
- Menyiapkan logging.
    
- Membuat entry point aplikasi.
    
- Menyiapkan mekanisme graceful shutdown.
    

### Deliverables

- Repository awal.
    
- Go module.
    
- Struktur proyek.
    
- Aplikasi dapat dijalankan.
    
- Logging dasar.
    

### Definition of Done

- Program berhasil dikompilasi.
    
- Program dapat dijalankan di perangkat target.
    
- Program dapat membaca konfigurasi.
    
- Program dapat berhenti secara normal.
    

---

## Milestone 1: Core Agent

**Objective:** Membuat fondasi runtime Android Sysmon.

### Tasks

- Membuat agent lifecycle manager.
    
- Membuat interface collector.
    
- Membuat event model.
    
- Membuat event pipeline.
    
- Membuat shared shell source (rish) sebagai sumber telemetry lintas-UID (lihat TDD §5.6).
    
- Membuat bounded channel.
    
- Membuat mekanisme collector registration.
    
- Membuat error handling.
    
- Membuat mekanisme pencatatan dropped event.
    

### Deliverables

- Core agent.
    
- Event model.
    
- Collector interface.
    
- Event pipeline.
    

### Definition of Done

- Agent dapat menjalankan beberapa collector.
    
- Event dapat diteruskan melalui pipeline.
    
- Kegagalan satu collector tidak menghentikan collector lain.
    
- Pipeline tidak menggunakan memory tanpa batas.
    

---

## Milestone 2: Host Monitoring

**Objective:** Mengimplementasikan monitoring resource perangkat.

### Tasks

- Membaca CPU information.
    
- Menghitung CPU utilization.
    
- Membaca memory information.
    
- Membaca storage usage.
    
- Mengumpulkan uptime jika tersedia.
    
- Membuat host metrics event.
    
- Mengimplementasikan interval sampling.
    

### Deliverables

- Host collector.
    
- CPU metrics.
    
- Memory metrics.
    
- Storage metrics.
    

### Definition of Done

- Semua metric yang tersedia dapat dikumpulkan.
    
- CPU utilization dihitung berdasarkan delta counter.
    
- Metric yang tidak tersedia dilaporkan secara eksplisit.
    
- Collector tidak menyebabkan crash ketika sumber data gagal dibaca.
    

---

## Milestone 3: Process Monitoring

**Objective:** Mengimplementasikan monitoring proses yang terlihat oleh UID Termux.

### Tasks

- Membaca daftar PID dari `/proc`.
    
- Membaca process name.
    
- Membaca process state jika tersedia.
    
- Mengumpulkan penggunaan resource proses jika tersedia.
    
- Mendeteksi proses baru.
    
- Mendeteksi proses yang berhenti.
    
- Mengidentifikasi proses menggunakan PID dan starttime.
    
- Membuat process event.
    

### Deliverables

- Process collector.
    
- Process inventory.
    
- Process lifecycle events.
    

### Definition of Done

- Proses yang dapat diakses berhasil diinventarisasi.
    
- Perubahan proses menghasilkan event.
    
- PID reuse tidak menghasilkan identifikasi proses yang keliru.
    
- Proses yang tidak dapat diakses tidak menyebabkan agent berhenti.
    

---

## Milestone 4: Network Monitoring

**Objective:** Mengimplementasikan monitoring statistik interface jaringan.

### Tasks

- Mendeteksi interface jaringan.
    
- Membaca RX bytes.
    
- Membaca TX bytes.
    
- Menghitung RX rate.
    
- Menghitung TX rate.
    
- Mendeteksi perubahan interface jika memungkinkan.
    
- Membuat network event.
    

### Deliverables

- Network collector.
    
- Network statistics.
    
- Network interface events.
    

### Definition of Done

- Interface yang tersedia dapat dideteksi.
    
- Counter RX/TX berhasil dikumpulkan jika permission mengizinkan.
    
- Traffic rate dihitung berdasarkan delta waktu.
    
- Interface yang tidak tersedia ditandai unavailable.
    

---

## Milestone 5: Filesystem Monitoring

**Objective:** Mengimplementasikan monitoring perubahan file.

### Tasks

- Membuat konfigurasi direktori monitoring.
    
- Mengimplementasikan filesystem watcher.
    
- Membuat polling fallback.
    
- Mendeteksi file baru.
    
- Mendeteksi file yang dimodifikasi.
    
- Mengimplementasikan SHA-256 hashing.
    
- Membuat integrity baseline.
    
- Menghasilkan integrity event.
    

### Deliverables

- Filesystem collector.
    
- File integrity checker.
    
- Integrity baseline storage.
    

### Definition of Done

- Direktori yang dikonfigurasi dapat dipantau.
    
- Perubahan file menghasilkan event.
    
- Hash dapat dibandingkan dengan baseline.
    
- File yang tidak dapat diakses ditangani dengan aman.
    
- Baseline tidak diperbarui otomatis tanpa kebijakan eksplisit.
    

---

## Milestone 6: Storage Engine

**Objective:** Menyediakan penyimpanan telemetry dan security event.

### Tasks

- Mengintegrasikan SQLite.
    
- Membuat database migration.
    
- Membuat events table.
    
- Membuat alerts table.
    
- Membuat process baseline table.
    
- Membuat file integrity table.
    
- Mengimplementasikan repository interface.
    
- Mengimplementasikan batch insert.
    
- Mengimplementasikan retention policy.
    

### Deliverables

- SQLite storage.
    
- Database schema.
    
- Repository layer.
    
- Retention mechanism.
    

### Definition of Done

- Event dapat disimpan dan dibaca kembali.
    
- Operasi database menggunakan transaksi.
    
- Database error dapat ditangani.
    
- Query berdasarkan waktu dan kategori berjalan.
    
- Retention tidak menghapus data secara sembarangan.
    

---

## Milestone 7: Detection Engine

**Objective:** Mengembangkan mekanisme deteksi berbasis aturan.

### Tasks

- Membuat detection engine interface.
    
- Membuat rule model.
    
- Membuat rule configuration.
    
- Mengimplementasikan file integrity detection.
    
- Mengimplementasikan process anomaly detection.
    
- Mengimplementasikan resource anomaly detection.
    
- Menghasilkan security alert.
    
- Menyimpan alert ke database.
    
- Mengirim notifikasi alert melalui Telegram Bot API (opsional via konfigurasi; tidak aktif bila tidak dikonfigurasi).
    

### Deliverables

- Detection engine.
    
- Detection rules.
    
- Security alert generator.
    

### Definition of Done

- Rule dapat dievaluasi terhadap event.
    
- Rule dapat diaktifkan dan dinonaktifkan.
    
- Alert memiliki severity dan evidence.
    
- Detection tidak menjalankan tindakan otomatis.
    

---

## Milestone 8: REST API

**Objective:** Menyediakan akses monitoring melalui HTTP API.

### Tasks

- Membuat HTTP server.
    
- Membuat health endpoint.
    
- Membuat system endpoint.
    
- Membuat metrics endpoint.
    
- Membuat processes endpoint.
    
- Membuat events endpoint.
    
- Membuat alerts endpoint.
    
- Membuat network endpoint.
    
- Mengimplementasikan Bearer Token authentication.
    
- Mengimplementasikan pagination.
    
- Membuat API error response standar.
    

### Deliverables

- REST API.
    
- Authentication middleware.
    
- API documentation.
    

### Definition of Done

- Semua endpoint MVP dapat digunakan.
    
- Endpoint sensitif membutuhkan autentikasi.
    
- API bind ke localhost secara default.
    
- API tidak menyediakan arbitrary shell execution.
    
- Request invalid menghasilkan response yang konsisten.
    

---

## Milestone 9: Service Integration

**Objective:** Mengintegrasikan seluruh komponen menjadi satu agent.

### Tasks

- Menghubungkan seluruh collector ke pipeline.
    
- Menghubungkan pipeline ke storage.
    
- Menghubungkan detection engine.
    
- Menghubungkan REST API.
    
- Membuat service configuration.
    
- Membuat runit service definition.
    
- Menyiapkan Termux integration.
    
- Menguji restart dan graceful shutdown.
    

### Deliverables

- Integrated Android Sysmon agent.
    
- Background service.
    
- Startup configuration.
    

### Definition of Done

- Seluruh modul berjalan bersama.
    
- Agent dapat dijalankan sebagai background service.
    
- Graceful shutdown berjalan.
    
- Kegagalan komponen ditangani tanpa crash total.
    
- Perilaku setelah reboot diuji pada perangkat target.
    

---

## Milestone 10: Testing and Optimization

**Objective:** Memastikan kualitas dan stabilitas MVP.

### Tasks

- Unit testing.
    
- Integration testing.
    
- API testing.
    
- Security testing.
    
- Resource usage testing.
    
- Database integrity testing.
    
- Stress testing.
    
- Stability testing 72 jam.
    
- Memperbaiki bug.
    
- Memperbarui dokumentasi.
    

### Deliverables

- Test report.
    
- Performance report.
    
- Security test report.
    
- MVP release candidate.
    

### Definition of Done

- Acceptance criteria pada SRS terpenuhi.
    
- Tidak ada bug kritis yang diketahui.
    
- Target resource usage dievaluasi.
    
- Stabilitas 72 jam telah diuji.
    
- Keterbatasan yang belum terselesaikan didokumentasikan.
    

---

## Milestone 11: Dashboard

**Objective:** Menyediakan dashboard web untuk agent v2 agar kriteria cutover (bagian 10.2) dapat terpenuhi.

### Tasks

- Membuat dashboard single-file (HTML+CSS+JS) yang di-embed ke binary melalui go:embed.
    
- Mengadaptasi gaya visual dari dashboard sysmon lama tanpa menyalin mekanisme polling snapshot-nya.
    
- Mengintegrasikan sumber data REST v2: `/health`, `/api/v1/metrics`, `/api/v1/events` (host.metrics, network.interface.stats), `/api/v1/alerts`.
    
- Mengimplementasikan token flow: input sekali, disimpan di localStorage, dikirim sebagai Bearer pada setiap fetch, diminta ulang saat 401.
    
- Menyajikan dashboard pada route `/` dari internal/api.
    
- Grafik tren CPU, memori, disk, dan jaringan; panel status, uptime, dan alert.
    
- Polling 5 detik, tanpa dependensi eksternal (tanpa CDN).
    

### Deliverables

- Dashboard ter-embed dalam binary.
    
- Route `/` aktif pada API server.
    

### Definition of Done

- `/` mengembalikan HTML dashboard.
    
- Seluruh panel terisi dari API v2 dengan Bearer token.
    
- Panel menandai data tidak tersedia secara eksplisit; tidak ada nilai nol palsu.
    
- Baterai belum ditampilkan sampai Android collector (TDD §5.5) diimplementasikan.
    

## Milestone 12: Extended Telemetry & Dashboard Panels

**Objective:** Memperluas cakupan telemetry untuk kebutuhan operasional headless server (baterai, termal, layanan runit) dan menampilkan semuanya sebagai panel dashboard.

### Tasks

- Mengimplementasikan Android battery collector (TDD §5.5) via Termux:API (`termux-battery-status`): persentase, status pengisian, suhu, tegangan; event `android.battery`.
    
- Mengimplementasikan thermal collector: membaca zona termal yang dapat diakses dari `/sys/class/thermal/thermal_zone*` (nama + suhu °C); event `thermal.metrics`.
    
- Mengimplementasikan services collector untuk daftar layanan runit yang dikonfigurasi: status up/down dibaca dari keberadaan proses supervisi (`<svdir>/<nama>/supervise/`); event `service.status`.
    
- Menambahkan panel dashboard: baterai (persentase, charging, suhu), suhu zona teratas, status layanan, feed aktivitas terakhir (event proses/file terbaru), disk dalam GB, dan total trafik sejak boot.
    
- Feed aktivitas dan panel lain wajib menerapkan Honest Visibility: layanan/data yang tidak tersedia ditandai eksplisit, bukan nol palsu.
    

### Deliverables

- Collector baterai, termal, dan services.
    
- Panel dashboard yang menampilkan seluruh telemetry baru.
    

### Definition of Done

- Event baru mengalir ke storage dan API.
    
- Panel dashboard menampilkan baterai, termal, status layanan, dan feed aktivitas dari data live.
    
- Seluruh collector baru memiliki unit test hermetic yang lulus.
    

---

# 4. Dependency Matrix

|Milestone|Dependency|
|---|---|
|M0 - Initialization|None|
|M1 - Core Agent|M0|
|M2 - Host Monitoring|M1|
|M3 - Process Monitoring|M1|
|M4 - Network Monitoring|M1|
|M5 - Filesystem Monitoring|M1|
|M6 - Storage Engine|M1|
|M7 - Detection Engine|M1, M5, M6|
|M8 - REST API|M1, M6|
|M9 - Service Integration|M2-M8|
|M10 - Testing|M9|
|M11 - Dashboard|M8|
|M12 - Extended Telemetry|M1, M8, M11|

Milestone 2 sampai 6 dapat dikembangkan secara paralel setelah fondasi core agent stabil, selama kontrak interface telah disepakati.

---

# 5. Implementation Priorities

## P0 - MVP Critical

- Core agent.
    
- Host monitoring.
    
- Process monitoring.
    
- Network interface statistics.
    
- Filesystem integrity.
    
- SQLite storage.
    
- Basic detection engine.
    
- REST API authentication.
    
- Background service.
    

## P1 - MVP Enhancement

- Advanced detection rules.
    
- Process resource monitoring.
    
- Filesystem event optimization.
    
- API pagination.
    
- Retention management.
    
- Resource optimization.
    
- Improved event integrity.
    

## P2 - Future Development

- Remote event forwarding.
    
- SIEM integration.
    
- Advanced anomaly detection.
    
- Multi-device monitoring.
    
- Automated response.
    
- Kernel-level telemetry, apabila tersedia melalui platform dan permission yang sesuai.
    

---

# 6. AI Agent Development Guidelines

Bagian ini menjadi aturan kerja untuk AI coding agent yang berkontribusi pada repository Android Sysmon.

## 6.1 General Rules

1. Baca PRD, TDD, SRS, dan Threat Model sebelum mengubah kode.
    
2. Ikuti struktur arsitektur yang telah ditentukan.
    
3. Jangan mengubah kontrak interface tanpa alasan teknis.
    
4. Jangan mengimplementasikan fitur di luar scope milestone tanpa persetujuan.
    
5. Jangan menganggap semua resource Android dapat diakses.
    
6. Jangan menggunakan root sebagai solusi default.
    
7. Jangan menambahkan dependency tanpa alasan yang jelas.
    
8. Jangan menghapus test yang gagal hanya untuk membuat build berhasil.
    
9. Jangan mengklaim fitur selesai sebelum pengujian berhasil.
    

## 6.2 Task Execution Protocol

Setiap task harus mengikuti tahapan:

1. Membaca requirement terkait.
    
2. Memeriksa kode dan struktur repository saat ini.
    
3. Mengidentifikasi dependency.
    
4. Menyusun rencana perubahan.
    
5. Mengimplementasikan perubahan.
    
6. Menjalankan unit test.
    
7. Menjalankan integration test yang relevan.
    
8. Memeriksa efek samping.
    
9. Memperbarui dokumentasi.
    
10. Melaporkan hasil pekerjaan.
    

## 6.3 Completion Report

Setiap milestone harus menghasilkan laporan:

|Field|Description|
|---|---|
|Milestone|Milestone yang dikerjakan|
|Completed Tasks|Task yang selesai|
|Modified Files|File yang diubah|
|Tests Executed|Pengujian yang dijalankan|
|Test Results|Hasil pengujian|
|Known Issues|Masalah yang belum selesai|
|Limitations|Keterbatasan teknis|
|Next Step|Rekomendasi tahap berikutnya|

## 6.4 Prohibited Actions

AI coding agent tidak boleh:

- Menghapus atau mengubah data pengguna tanpa izin.
    
- Menjalankan arbitrary shell command melalui API produk.
    
- Menambahkan mekanisme privilege escalation.
    
- Mengaktifkan root secara otomatis.
    
- Mengubah permission sistem tanpa persetujuan.
    
- Menghentikan proses secara otomatis.
    
- Mengirim telemetry ke server eksternal tanpa konfigurasi dan persetujuan.
    
- Mengklaim monitoring menyeluruh ketika hanya sebagian resource yang terlihat.
    

## 6.5 Git Workflow

Gunakan commit kecil berdasarkan milestone.

Contoh:

```
chore: initialize project structure
feat: implement core agent lifecycle
feat: add host metrics collector
feat: add process monitoring
feat: add network interface collector
feat: implement filesystem integrity checker
feat: integrate sqlite storage
feat: add detection engine
feat: expose authenticated REST API
test: add integration test suite
```

---

# 7. Release Strategy

|Version|Scope|
|---|---|
|0.1.0|Project initialization and core agent|
|0.2.0|Host monitoring|
|0.3.0|Process and network monitoring|
|0.4.0|Filesystem integrity monitoring|
|0.5.0|Storage and detection engine|
|0.6.0|REST API|
|0.7.0|Background service integration|
|0.8.0|Testing and optimization|
|0.9.0|Dashboard|
|0.9.1|Extended telemetry & dashboard panels|
|1.0.0|MVP stable release|

Versi merupakan target pengembangan dan dapat berubah sesuai hasil implementasi.

---

# 8. Risk Management

|Risk ID|Risk|Mitigation|
|---|---|---|
|RISK-001|Android restricts `/proc` access|Implement capability detection and fallback|
|RISK-002|Background process termination|Test Termux and battery settings|
|RISK-003|High resource consumption|Sampling control and bounded pipeline|
|RISK-004|Database growth|Retention policy and batch writes|
|RISK-005|Collector failure|Independent collector lifecycle|
|RISK-006|API exposure|Localhost binding and authentication|
|RISK-007|Incompatible dependencies|Validate builds on target ARM64 device|
|RISK-008|Telemetry loss|Backpressure handling and dropped-event counters|

---

# 9. Project Completion Criteria

Android Sysmon MVP dinyatakan selesai apabila:

- Seluruh milestone wajib telah diselesaikan.
    
- Functional requirements P0 telah diimplementasikan atau dinyatakan tidak feasible dengan bukti.
    
- Seluruh acceptance criteria SRS telah dievaluasi.
    
- Unit dan integration tests berjalan.
    
- Security controls MVP telah diterapkan.
    
- Stabilitas 72 jam telah diuji.
    
- Dokumentasi teknis diperbarui.
    
- Release notes tersedia.
    

---

# 10. Parallel-Run & Cutover Strategy

Sistem pemantauan lama (Python sysmon, port 8081) tetap berjalan sebagai dashboard operasional selama implementasi Android Sysmon.

## 10.1 Aturan Parallel-Run

- Sistem lama tidak dimodifikasi selama masa paralel, kecuali penyesuaian `SYSMON_POLL` menjadi 10 detik untuk mengurangi beban Shizuku yang serial.
    
- v2 berjalan pada port tersendiri (default 8765 sesuai API Reference); port diverifikasi bebas konflik sebelum integrasi layanan.
    
- Kedua sistem berbagi sumber `rish`; total duty cycle Shizuku dipantau agar tidak saturasi.
    

## 10.2 Kriteria Cutover

Sysmon lama dipensiunkan atau dipertahankan sebagai fallback setelah:

- Dashboard v2 setara untuk kebutuhan operasional harian.
    
- Notifikasi alert Telegram berjalan setara pada v2.
    
- Uji stabilitas 72 jam (Milestone 10) lulus pada perangkat target.
    

## 10.3 Rollback

Selama masa paralel tidak ada dependensi dua arah. Rollback cukup menghentikan service v2 dan mengembalikan interval sampling sistem lama.

---

# 11. Document Control

|Version|Date|Description|
|---|---|---|
|0.1.0|2026-11-11|Initial implementation plan|
|0.1.1|2026-11-11|Menambahkan shared shell source rish (M1), notifikasi Telegram (M7), dan bab Parallel-Run & Cutover|

**Status:** Draft