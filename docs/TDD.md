
# Android Sysmon

**Version:** 0.1.0  
**Status:** Draft  
**Product:** Android Sysmon  
**Platform:** Android 12 / Termux  
**Primary Language:** Go  
**Architecture:** Modular Monolithic Agent  
**Deployment:** Headless Background Daemon  
**Privilege Model:** Unprivileged / Non-Root

---

## 1. Architectural Decisions

Android Sysmon menggunakan pendekatan Modular Monolith, bukan microservices.

Alasan pemilihan:

- Perangkat memiliki resource terbatas.
    
- Tidak memerlukan banyak proses tambahan.
    
- Komunikasi antarmodul menggunakan Go interfaces dan channels.
    
- Deployment dan debugging lebih sederhana.
    
- Setiap modul dapat diuji secara independen.
    

### Technology Stack

|Layer|Technology|
|---|---|
|Runtime|Go|
|OS Interface|`/proc`, `/sys` (Termux UID), Shizuku `rish` (lintas-UID, lihat §5.6), Termux API|
|File Events|fsnotify / polling fallback|
|Database|SQLite|
|Database Driver|modernc.org/sqlite|
|Logging|slog|
|API|net/http|
|Authentication|Bearer Token|
|Configuration|YAML|
|Remote Access|Tailscale|
|Service Manager|runit|

## 2. High-Level System Architecture

```
OPERATING SYSTEM
Android Kernel / Termux Environment
             |
             v
      COLLECTOR LAYER
  +----------+----------+
  |          |          |
 Host     Process    Network
 Collector Collector Collector
  |          |          |
  +----------+----------+
             |
       Filesystem
       Collector
             |
             v
       EVENT PIPELINE
  +-----------------------+
  | Event Bus             |
  | Normalizer            |
  | Validation            |
  +-----------------------+
             |
             v
       PROCESSING LAYER
  +------------+------------+
  |                         |
Detection Engine       Storage Engine
  |                         |
Rules                  SQLite
Baseline               JSONL
  |                         |
  +------------+------------+
             |
             v
       INTERFACE LAYER
  +-----------------------+
  | CLI                   |
  | REST API              |
  | Remote Dashboard      |
  +-----------------------+
```

## 3. Repository Architecture

```
android-sysmon/
│
├── cmd/
│   └── sysmon/
│       └── main.go
│
├── internal/
│   ├── agent/
│   │   ├── agent.go
│   │   └── lifecycle.go
│   │
│   ├── collector/
│   │   ├── collector.go
│   │   ├── host/
│   │   ├── process/
│   │   ├── network/
│   │   ├── filesystem/
│   │   └── android/
│   │
│   ├── pipeline/
│   │   ├── event.go
│   │   ├── bus.go
│   │   └── normalizer.go
│   │
│   ├── detection/
│   │   ├── engine.go
│   │   ├── rules.go
│   │   └── baseline.go
│   │
│   ├── storage/
│   │   ├── interface.go
│   │   ├── sqlite.go
│   │   └── migrations/
│   │
│   ├── api/
│   │   ├── router.go
│   │   ├── middleware.go
│   │   └── handlers/
│   │
│   ├── config/
│   └── logger/
│
├── configs/
│   └── sysmon.yaml
│
├── scripts/
│   ├── build.sh
│   └── install.sh
│
├── deployments/
│   └── runit/
│
├── tests/
│   ├── integration/
│   └── fixtures/
│
├── docs/
│
├── go.mod
└── README.md
```

### Dependency Rules

1. Collector tidak boleh mengakses database secara langsung.
    
2. Detection Engine tidak boleh bergantung pada implementasi collector.
    
3. API hanya boleh berkomunikasi dengan service layer.
    
4. Semua event harus melewati pipeline.
    
5. Konfigurasi hanya dimuat melalui config package.
    
6. Semua modul harus mendukung context cancellation.
    

## 4. Event Architecture

### 4.1 Universal Event Schema

```
type Event struct {
    ID        string         `json:"id"`
    Timestamp time.Time      `json:"timestamp"`
    Type      string         `json:"event_type"`
    Severity  string         `json:"severity"`
    Source    string         `json:"source"`
    HostID    string         `json:"host_id"`
    Data      map[string]any `json:"data"`
}
```

### 4.2 Event Classification

|Event|Source|Severity|
|---|---|---|
|`host.metrics`|host|INFO|
|`process.started`|process|INFO|
|`process.stopped`|process|INFO|
|`network.interface.stats`|network|INFO|
|`file.created`|filesystem|LOW|
|`file.modified`|filesystem|LOW|
|`file.integrity.changed`|detection|HIGH|
|`process.anomaly`|detection|MEDIUM|

### 4.3 Event Pipeline

1. Collector menghasilkan raw event.
    
2. Normalizer memberikan format konsisten.
    
3. Validator memeriksa kelengkapan data.
    
4. Event masuk ke internal channel.
    
5. Detection Engine mengevaluasi event.
    
6. Storage menyimpan event dan alert.
    

Channel harus memiliki kapasitas terbatas. Jika antrean penuh, sistem harus mencatat telemetry loss dan menghindari pertumbuhan penggunaan memory yang tidak terkendali.

## 5. Collector Implementation

|Collector|Data Source|Mechanism|
|---|---|---|
|Host|`/proc/stat`|CPU calculation|
|Host|`/proc/meminfo`|Memory metrics|
|Host|`statfs`|Disk metrics|
|Process|`/proc/[pid]`|Process enumeration|
|Process|`/proc/[pid]/stat`|CPU dan process state|
|Network|`/sys/class/net`|RX/TX counters|
|Filesystem|inotify|Event-driven monitoring|
|Android|Termux|Battery telemetry|

### 5.1 Host Collector

Mengumpulkan:

- CPU utilization.
    
- RAM utilization.
    
- Available memory.
    
- Storage usage.
    
- System uptime.
    

CPU utilization dihitung menggunakan selisih cumulative CPU ticks dari dua sampling.

### 5.2 Process Collector

Mengumpulkan:

- PID dan PPID.
    
- Process name.
    
- Command line jika tersedia.
    
- CPU usage.
    
- Memory usage.
    
- Process start dan termination.
    

Process identity harus memperhitungkan PID dan process start time untuk menghindari kesalahan akibat PID reuse.

### 5.3 Network Collector

Mengumpulkan:

- Network interface.
    
- RX bytes.
    
- TX bytes.
    
- Traffic rate.
    
- Network availability.
    

Tidak mengasumsikan akses terhadap seluruh koneksi socket Android.

### 5.4 Filesystem Collector

Menggunakan fsnotify jika tersedia.

Fallback menggunakan polling dan hash comparison.

Fungsi:

- File creation detection.
    
- File modification detection.
    
- File deletion detection.
    
- SHA-256 integrity verification.
    

### 5.5 Android Collector

Menggunakan Termux untuk:

- Battery level.
    
- Battery temperature.
    
- Informasi baterai tambahan yang tersedia.
    

Sampling default: 60 detik.

### 5.6 Shared Shizuku Shell Source (rish)

Sebagian telemetry lintas-UID tidak dapat dibaca langsung dari UID Termux karena pembatasan SELinux/hidepid Android. Pada perangkat target telah terverifikasi bahwa `/proc/stat`, `/proc/net/dev`, dan `/proc/loadavg` memerlukan jalur Shizuku shell (`rish`).

Desain sumber data:

- `rish` bukan collector, melainkan shared OS-interface source yang dikonsumsi collector host, process, dan network.
    
- Satu invokasi `rish` gabungan per tick membaca sekaligus `/proc/stat` (CPU + btime), `/proc/net/dev`, dan `/proc/loadavg`; hasilnya di-fan-out ke collector terkait setelah diparse.
    
- Shizuku mengeksekusi perintah secara serial, sehingga invokasi paralel per collector dilarang karena akan saling antre.
    
- stdout dan stderr dibaca sebagai satu kesatuan saat parsing karena shell Shizuku dapat menggabungkan sebagian output ke stderr.
    
- Setiap invokasi diberi timeout ketat (12 detik). Kegagalan dilaporkan sebagai telemetry `unavailable`, bukan nilai nol (Honest Visibility).
    
- Biaya terukur satu invokasi ±1,7 detik pada perangkat target; dengan sampling host 5 detik duty cycle tetap sehat. Floor praktis sampling ±2 detik; di bawah itu consumer `rish` lain (cron, operator manual) dapat saling menunggu.
    
- Invokasi dilakukan melalui wrapper `~/bin_rish_env` yang menyiapkan environment Android; `RISH_APPLICATION_ID` diset pada run script service. Agent tidak mengelola binary rish sendiri.
    
- Perintah `rish` bersifat tetap dan read-only; tidak ada input eksternal yang diteruskan ke shell.

## 6. Database Design

SQLite menjadi primary persistent storage.

### 6.1 Events Table

```
CREATE TABLE events (
    id TEXT PRIMARY KEY,
    timestamp TEXT NOT NULL,
    event_type TEXT NOT NULL,
    severity TEXT NOT NULL,
    source TEXT NOT NULL,
    host_id TEXT NOT NULL,
    data_json TEXT NOT NULL
);
```

### 6.2 Alerts Table

```
CREATE TABLE alerts (
    id TEXT PRIMARY KEY,
    event_id TEXT NOT NULL,
    rule_id TEXT NOT NULL,
    severity TEXT NOT NULL,
    description TEXT NOT NULL,
    created_at TEXT NOT NULL,
    status TEXT NOT NULL
);
```

### 6.3 Process Baselines Table

```
CREATE TABLE process_baselines (
    fingerprint TEXT PRIMARY KEY,
    process_name TEXT NOT NULL,
    first_seen TEXT NOT NULL,
    last_seen TEXT NOT NULL,
    trusted INTEGER NOT NULL DEFAULT 0
);
```

### 6.4 File Integrity Table

```
CREATE TABLE file_integrity (
    path TEXT PRIMARY KEY,
    sha256 TEXT NOT NULL,
    last_checked TEXT NOT NULL,
    status TEXT NOT NULL
);
```

### 6.5 Database Indexes

- `events(timestamp)`
    
- `events(event_type, timestamp)`
    
- `alerts(severity, created_at)`
    
- `alerts(status)`
    

Database harus menggunakan prepared statements, transaksi batch, dan retention cleanup.

## 7. Configuration Design

File: `configs/sysmon.yaml`

```
agent:
  name: android-sysmon
  mode: unprivileged
  log_level: info

monitoring:
  host:
    enabled: true
    interval: 5s

  process:
    enabled: true
    interval: 5s

  network:
    enabled: true
    interval: 10s

  filesystem:
    enabled: true
    mode: hybrid

  android:
    enabled: true
    battery_interval: 60s

detection:
  enabled: true

storage:
  driver: sqlite
  path: ./data/sysmon.db
  retention_days: 7

api:
  enabled: true
  host: 127.0.0.1
  port: 8765
  auth_enabled: true
```

API token tidak boleh disimpan langsung di YAML. Gunakan environment variable atau file secret dengan permission terbatas.

## 8. REST API Design

Base path: `/api/v1`

|Method|Endpoint|Function|
|---|---|---|
|GET|`/health`|Health check|
|GET|`/`|Dashboard UI (embedded)|
|GET|`/api/v1/system`|Host information|
|GET|`/api/v1/metrics`|Resource metrics|
|GET|`/api/v1/processes`|Visible processes|
|GET|`/api/v1/events`|Event history|
|GET|`/api/v1/alerts`|Security alerts|
|GET|`/api/v1/network`|Network telemetry|

API requirements:

- Bearer token authentication.
    
- Pagination untuk event history.
    
- Request timeout.
    
- Structured error responses.
    
- Localhost binding by default.
    

## 9. Security Architecture

Security principles:

1. Default bind ke `127.0.0.1`.
    
2. Remote access melalui Tailscale.
    
3. Bearer token untuk endpoint sensitif.
    
4. Tidak ada arbitrary shell execution dari API.
    
5. Tidak ada arbitrary file access.
    
6. Tidak menyimpan credential dalam event database.
    
7. Tidak mencatat token dalam application logs.
    
8. Monitoring bersifat read-only.
    
9. Invokasi `rish` menggunakan perintah tetap yang read-only tanpa input eksternal; kegagalan `rish` dilaporkan sebagai telemetry `unavailable`.
    

Detection Engine hanya menghasilkan alert pada MVP. Tidak ada automatic process termination, penghapusan file, atau perubahan konfigurasi sistem.

## 10. Resource Management

|Parameter|Target|
|---|---|
|RAM|Below 50 MB|
|Idle CPU overhead|Below 3%|
|Host sampling|5 seconds|
|Process sampling|5 seconds|
|Network sampling|10 seconds|
|Database retention|7 days|
|Stability test|72 hours|

Semua angka merupakan target pengujian, bukan jaminan performa.

Sampling adaptif dapat dipertimbangkan pada pengembangan selanjutnya.

## 11. Testing Strategy

### 11.1 Unit Testing

- CPU calculation.
    
- Memory calculation.
    
- Process parser.
    
- Network counter delta.
    
- SHA-256 verification.
    
- Event normalization.
    
- Detection rule evaluation.
    

### 11.2 Integration Testing

- Collector ke event pipeline.
    
- Pipeline ke SQLite.
    
- Detection Engine ke alert storage.
    
- API ke database.
    
- Daemon lifecycle.
    

### 11.3 Device Testing

- Continuous execution selama 72 jam.
    
- Screen off testing.
    
- Device reboot testing.
    
- Network disconnect/reconnect.
    
- File modification testing.
    
- Process lifecycle testing.
    
- CPU, RAM, dan battery profiling.
    

Setiap collector harus melaporkan status:

- `healthy`
    
- `degraded`
    
- `unavailable`
    

## 12. Technical Definition of Done

Implementasi dianggap memenuhi TDD apabila:

- Struktur modular telah terbentuk.
    
- Semua collector memiliki interface konsisten.
    
- Event schema distandardisasi.
    
- SQLite berhasil menyimpan dan mengambil event.
    
- Detection Engine mampu mengevaluasi rule.
    
- API memiliki autentikasi.
    
- Graceful shutdown bekerja.
    
- Daemon berjalan melalui runit.
    
- Unit tests lulus.
    
- Integration tests lulus.
    
- Batasan Android terdokumentasi.
    

## 13. Technical Roadmap

|Phase|Deliverable|
|---|---|
|Phase 0|Environment Validation|
|Phase 1|Core Agent & Host Collector|
|Phase 2|Process & Network Collector|
|Phase 3|Filesystem Integrity|
|Phase 4|Detection Engine|
|Phase 5|SQLite & REST API|
|Phase 6|Background Deployment|
|Phase 7|Stability & Performance Testing|
|Phase 8|Remote Dashboard|

## 14. Engineering Principles

1. Reliability over feature quantity.
    
2. Least privilege by default.
    
3. Modular and testable components.
    
4. No assumptions about unrestricted Android access.
    
5. Observable system behavior.
    
6. Explicit error reporting.
    
7. Security-first data handling.
    
8. Incremental implementation and verification.
    

---

## 15. Final Technical Definition

Android Sysmon adalah lightweight, modular, headless system monitoring dan security telemetry agent untuk perangkat Android yang digunakan sebagai server.

Produk menggabungkan host performance monitoring, process telemetry, network observation, filesystem integrity monitoring, serta rule-based security detection dalam satu agent berbasis Go.

Prioritas pengembangan adalah menghasilkan monitoring agent yang stabil, efisien, dapat diobservasi, dan mampu bekerja dalam batasan Android tanpa root.

**END OF TECHNICAL DESIGN DOCUMENT**