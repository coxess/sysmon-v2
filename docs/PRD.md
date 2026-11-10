
# ANDROID SYSMON

**Version:** 0.1.0  
**Status:** Draft  
**Product Type:** Headless System Monitoring & Security Telemetry Agent  
**Target Platform:** Android 12 / Termux  
**Primary Language:** Go  
**Deployment Model:** Background Daemon  
**Privilege Model:** Unrooted / Non-Root

---

## 1. PRODUCT OVERVIEW

### 1.1 Product Description

Android Sysmon adalah sistem monitoring dan security telemetry agent yang dirancang untuk berjalan secara kontinu pada perangkat Android yang difungsikan sebagai headless server.

Sistem ini bertugas mengumpulkan, memproses, menyimpan, dan menganalisis aktivitas sistem untuk memberikan visibilitas terhadap kondisi operasional serta potensi aktivitas mencurigakan.

Android Sysmon mengadopsi pendekatan modular dengan pemisahan antara telemetry collector, event processing engine, detection engine, storage, dan remote interface.

Sistem dirancang agar dapat berjalan tanpa akses root melalui lingkungan Termux, dengan memanfaatkan interface sistem Android dan Linux yang tersedia bagi aplikasi.

### 1.2 Problem Statement

Penggunaan perangkat Android sebagai headless server menimbulkan beberapa tantangan:

1. Minimnya visibilitas terhadap kondisi sistem secara kontinu.
    
2. Tidak adanya monitoring terpusat terhadap aktivitas proses.
    
3. Kesulitan mendeteksi perubahan file konfigurasi dan executable.
    
4. Keterbatasan pemantauan aktivitas jaringan.
    
5. Tidak adanya sistem deteksi anomali yang menghubungkan performa sistem dengan aktivitas keamanan.
    
6. Sulitnya melakukan investigasi ketika terjadi gangguan atau aktivitas tidak normal.
    

### 1.3 Product Goals

- Menyediakan monitoring resource secara kontinu.
    
- Mengumpulkan telemetry proses dan aktivitas sistem yang dapat diakses.
    
- Mendeteksi perubahan file penting.
    
- Mengidentifikasi pola aktivitas abnormal.
    
- Menyimpan event secara persisten.
    
- Menyediakan akses monitoring jarak jauh.
    
- Meminimalkan penggunaan CPU, RAM, dan storage.
    

---

## 2. TARGET PLATFORM & ENVIRONMENT

### 2.1 Primary Environment

|Parameter|Spesifikasi|
|---|---|
|Device|Vivo Y20s|
|Device Identifier|V2029|
|Operating System|Android 12|
|Runtime Environment|Termux|
|Execution Mode|Headless|
|Root Access|Not Required|
|Network Access|Wi-Fi / Tailscale|
|Primary Role|Personal AI / Application Server|

### 2.2 Runtime Requirements

- Go compiler untuk proses build.
    
- Binary executable native ARM64 apabila perangkat menggunakan ABI arm64-v8a.
    
- Termux sebagai execution environment.
    
- Termux untuk informasi perangkat tertentu.
    
- SQLite untuk persistent storage.
    
- Termux untuk startup otomatis.
    
- termux-services untuk daemon management.
    

### 2.3 System Constraints

Sistem harus menghormati pembatasan Android, termasuk:

- Application sandbox.
    
- SELinux enforcement.
    
- Restricted `/proc` access.
    
- Background execution restrictions.
    
- Permission boundaries.
    
- Keterbatasan akses network socket dan system logs.
    

Sistem tidak boleh mengasumsikan bahwa seluruh interface Linux tersedia seperti pada distribusi server konvensional.

---

## 3. SYSTEM ARCHITECTURE

### 3.1 Architectural Components

**A. Telemetry Collector**

Bertanggung jawab mengambil informasi dari sistem operasi.

Submodules:

- Host Collector
    
- Process Collector
    
- Network Collector
    
- Filesystem Collector
    
- Android Device Collector
    

**B. Event Processing Engine**

Bertanggung jawab melakukan:

- Event normalization.
    
- Timestamp assignment.
    
- Event classification.
    
- Event validation.
    
- Internal event distribution.
    

**C. Detection Engine**

Bertanggung jawab melakukan:

- Rule-based detection.
    
- Process baseline comparison.
    
- File integrity verification.
    
- Resource anomaly detection.
    
- Security event classification.
    

**D. Storage Engine**

Bertanggung jawab menyimpan:

- System metrics.
    
- Process events.
    
- Network events.
    
- Security alerts.
    
- File integrity records.
    

**E. API & Remote Interface**

Menyediakan:

- System status.
    
- Historical metrics.
    
- Event queries.
    
- Security alerts.
    
- Health check.
    
- Remote monitoring access.
    

### 3.2 Data Flow

Telemetry Sources → Collectors → Event Processing → Detection Engine → Storage Engine → REST API / Dashboard.

---

## 4. FUNCTIONAL REQUIREMENTS

### FR-001: Host Resource Monitoring

Sistem harus mampu mengambil informasi:

- CPU utilization.
    
- RAM utilization.
    
- Available memory.
    
- Storage usage.
    
- System uptime.
    
- Battery level.
    
- Battery temperature.
    
- Thermal information apabila tersedia.
    

Sampling interval default: 5 detik.

### FR-002: Process Monitoring

Sistem harus mampu:

- Mengidentifikasi proses yang dapat terlihat.
    
- Mengumpulkan PID dan PPID.
    
- Mengambil nama proses.
    
- Mengambil command line apabila diizinkan.
    
- Mengukur penggunaan CPU dan memory.
    
- Mendeteksi proses baru dan proses yang berhenti.
    

Sampling interval default: 5 detik.

Process visibility dibatasi oleh permission Android. Sistem wajib mengidentifikasi keterbatasan tersebut.

### FR-003: Network Monitoring

Sistem harus mampu:

- Mengumpulkan statistik RX/TX interface.
    
- Mengukur perubahan penggunaan bandwidth.
    
- Memantau konektivitas jaringan.
    
- Mendeteksi perubahan pola traffic berdasarkan data yang tersedia.
    
- Mencatat endpoint koneksi yang dapat diakses.
    

Sampling interval default: 10 detik.

### FR-004: Filesystem Monitoring

Sistem harus mampu:

- Memantau direktori konfigurasi yang diizinkan.
    
- Mendeteksi file baru.
    
- Mendeteksi modifikasi file.
    
- Mendeteksi penghapusan file.
    
- Menghitung SHA-256 file penting.
    
- Membandingkan hash dengan integrity baseline.
    

### FR-005: Security Detection

Detection engine harus mendukung:

- Unknown process detection.
    
- Process behavior anomaly.
    
- File integrity violation.
    
- Unexpected service termination.
    
- Abnormal resource consumption.
    
- Suspicious configuration modification.
    

Setiap detection event harus memiliki severity:

- INFO
    
- LOW
    
- MEDIUM
    
- HIGH
    
- CRITICAL
    

### FR-006: Event Logging

Semua event harus mempunyai struktur data konsisten.

Minimum event attributes:

- Event ID.
    
- Timestamp.
    
- Event type.
    
- Severity.
    
- Source module.
    
- Event data.
    
- Host identifier.
    

### FR-007: Persistent Storage

Sistem menggunakan SQLite sebagai penyimpanan utama.

JSONL digunakan untuk:

- Debugging.
    
- Event export.
    
- Backup.
    
- External processing.
    

Retention policy default: 7 hari, dapat dikonfigurasi.

### FR-008: REST API

Sistem menyediakan endpoint:

|Method|Endpoint|Description|
|---|---|---|
|GET|/api/v1/health|Agent health|
|GET|/api/v1/system|Host information|
|GET|/api/v1/metrics|Resource metrics|
|GET|/api/v1/processes|Visible processes|
|GET|/api/v1/events|Event history|
|GET|/api/v1/alerts|Security alerts|
|GET|/api/v1/network|Network metrics|

Semua endpoint API harus dilindungi autentikasi bearer token.

### FR-009: Background Service

Sistem harus:

- Berjalan tanpa GUI.
    
- Mendukung startup otomatis.
    
- Mendukung graceful shutdown.
    
- Mendukung restart setelah crash melalui service manager.
    
- Menyediakan health status.
    
- Menyimpan log operasional.
    

---

## 5. NON-FUNCTIONAL REQUIREMENTS

### NFR-001: Performance

Target awal:

- Idle CPU overhead rata-rata di bawah 3% pada kondisi pengujian.
    
- Memory footprint target di bawah 50 MB.
    
- Sampling tidak boleh menyebabkan blocking berkepanjangan.
    
- Collector harus memiliki timeout dan error handling.
    

Angka tersebut merupakan target pengujian, bukan jaminan performa sebelum benchmark.

### NFR-002: Reliability

- Agent mampu berjalan selama 72 jam pengujian kontinu.
    
- Kegagalan satu collector tidak boleh menghentikan seluruh agent.
    
- Storage failure harus menghasilkan error log.
    
- Service harus dapat dipulihkan setelah crash.
    

### NFR-003: Security

- Tidak menyimpan credential dalam source code.
    
- API wajib menggunakan token autentikasi.
    
- Tidak membuka API ke jaringan publik secara default.
    
- File konfigurasi sensitif harus memiliki permission yang sesuai.
    
- Event logging tidak boleh membocorkan secret atau token.
    
- Agent tidak boleh melakukan tindakan remediation destruktif secara otomatis.
    

### NFR-004: Maintainability

- Modular architecture.
    
- Clear package boundaries.
    
- Structured logging.
    
- Configurable sampling intervals.
    
- Unit testing untuk setiap collector.
    
- Dokumentasi API dan konfigurasi.
    

---

## 6. USER INTERFACE REQUIREMENTS

Versi awal tidak memerlukan aplikasi Android atau GUI native.

Interface utama berupa:

1. Command Line Interface.
    
2. REST API.
    
3. Web Dashboard pada tahap lanjutan.
    

CLI minimal menyediakan:

- `sysmon start`
    
- `sysmon stop`
    
- `sysmon status`
    
- `sysmon health`
    
- `sysmon events`
    
- `sysmon version`
    

---

## 7. PROJECT SCOPE

### 7.1 MVP Scope

Fitur wajib pada versi pertama:

- Host resource monitoring.
    
- Visible process monitoring.
    
- Basic network interface monitoring.
    
- Filesystem integrity monitoring.
    
- Structured event logging.
    
- SQLite storage.
    
- Basic detection engine.
    
- CLI interface.
    
- Background service.
    

### 7.2 Future Scope

Fitur yang belum menjadi prioritas:

- Full system-wide process visibility.
    
- Kernel-level telemetry.
    
- eBPF integration.
    
- Advanced behavioral analysis.
    
- Machine learning anomaly detection.
    
- Automated incident response.
    
- Multi-device management.
    
- Centralized SIEM integration.
    

Fitur tersebut memerlukan evaluasi kemampuan hardware, kernel, permission, dan kebutuhan privilege.

---

## 8. ACCEPTANCE CRITERIA

MVP dianggap berhasil apabila:

1. Agent dapat dijalankan pada Vivo Y20s melalui Termux.
    
2. Host metrics dapat dikumpulkan dan disimpan.
    
3. Process collector mampu mengidentifikasi proses yang terlihat.
    
4. Network collector mampu membaca statistik interface yang tersedia.
    
5. Filesystem collector mampu mendeteksi perubahan file uji.
    
6. Event tersimpan secara konsisten dalam SQLite.
    
7. Detection engine mampu menghasilkan minimal tiga jenis alert.
    
8. API dapat diakses menggunakan autentikasi.
    
9. Agent dapat berjalan sebagai background service.
    
10. Pengujian stabilitas 72 jam dapat diselesaikan tanpa kegagalan fatal.
    

---

## 9. DEVELOPMENT ROADMAP

|Phase|Deliverable|
|---|---|
|Phase 1|Core Agent & Host Collector|
|Phase 2|Process & Network Collector|
|Phase 3|Filesystem Integrity|
|Phase 4|Detection Engine|
|Phase 5|SQLite & REST API|
|Phase 6|Background Deployment|
|Phase 7|Stability & Performance Testing|
|Phase 8|Remote Dashboard|

Setiap fase harus memiliki hasil implementasi dan pengujian yang dapat diverifikasi sebelum berlanjut ke fase berikutnya.

---

## 10. PROJECT SUCCESS METRICS

Keberhasilan proyek diukur berdasarkan:

- Telemetry collection reliability.
    
- Event processing consistency.
    
- Detection accuracy.
    
- Resource overhead.
    
- Storage efficiency.
    
- Service uptime.
    
- API availability.
    
- Recovery capability.
    

---

## 11. ENGINEERING PRINCIPLES

1. Reliability over feature quantity.
    
2. Least privilege by default.
    
3. Modular and testable components.
    
4. No assumptions about unrestricted Android access.
    
5. Observable system behavior.
    
6. Explicit error reporting.
    
7. Security-first data handling.
    
8. Incremental implementation and verification.
    

---

## 12. FINAL PRODUCT DEFINITION

Android Sysmon adalah lightweight, modular, headless system monitoring dan security telemetry agent untuk perangkat Android yang digunakan sebagai server.

Produk menggabungkan host performance monitoring, process telemetry, network observation, filesystem integrity monitoring, serta rule-based security detection dalam satu agent berbasis Go.

Prioritas pengembangan adalah menghasilkan monitoring agent yang stabil, efisien, dapat diobservasi, dan mampu bekerja dalam batasan Android tanpa root.

**End of Document**