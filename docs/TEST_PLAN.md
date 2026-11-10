# 

## Android Sysmon

|Metadata|Detail|
|---|---|
|Project|Android Sysmon|
|Document|Test Plan|
|Version|0.1.0|
|Status|Draft|
|Target Platform|Android 12 / Termux|
|Test Strategy|Unit, Integration, System, Security, Performance|
|Reference Documents|PRD, TDD, SRS, Threat Model, Implementation Plan|

---

# 1. Introduction

## 1.1 Purpose

Dokumen ini mendefinisikan strategi, skenario, prosedur, dan kriteria pengujian Android Sysmon.

Pengujian bertujuan memastikan seluruh komponen memenuhi kebutuhan fungsional, nonfungsional, serta persyaratan keamanan yang telah ditetapkan.

## 1.2 Testing Objectives

1. Memastikan seluruh collector menghasilkan data yang valid.
    
2. Memastikan event pipeline bekerja dengan benar.
    
3. Memastikan data tersimpan secara konsisten.
    
4. Memastikan detection engine menghasilkan alert sesuai aturan.
    
5. Memastikan REST API bekerja dan memiliki autentikasi.
    
6. Memastikan agent stabil saat berjalan di background.
    
7. Mengukur penggunaan CPU, RAM, dan storage.
    
8. Mengidentifikasi keterbatasan akses Android tanpa root.
    

## 1.3 Testing Scope

Pengujian mencakup:

- Core agent.
    
- Host monitoring.
    
- Process monitoring.
    
- Network monitoring.
    
- Filesystem monitoring.
    
- Detection engine.
    
- SQLite storage.
    
- REST API.
    
- Background service.
    
- Security controls.
    
- Resource consumption.
    

## 1.4 Testing Environment

|Component|Target|
|---|---|
|Device|Vivo Y20s|
|Android|Android 12|
|Runtime|Termux|
|Architecture|ARM64, setelah diverifikasi|
|Language|Go|
|Database|SQLite|
|Network|Wi-Fi / Tailscale|
|Privilege|Unrooted|

---

# 2. Testing Methodology

## 2.1 Unit Testing

Pengujian dilakukan terhadap fungsi atau komponen secara individual.

Contoh:

- CPU utilization calculation.
    
- Memory parsing.
    
- Process parsing.
    
- Network traffic calculation.
    
- SHA-256 hashing.
    
- Detection rule evaluation.
    
- Configuration validation.
    

## 2.2 Integration Testing

Pengujian dilakukan terhadap interaksi beberapa modul.

Contoh:

- Collector ke event pipeline.
    
- Pipeline ke SQLite.
    
- Event ke detection engine.
    
- Detection engine ke alert storage.
    
- API ke database.
    

## 2.3 System Testing

Pengujian dilakukan pada keseluruhan agent yang berjalan di perangkat target.

Contoh:

- Startup.
    
- Shutdown.
    
- Background execution.
    
- Restart.
    
- Collector failure handling.
    
- Long-running operation.
    

## 2.4 Security Testing

Pengujian berfokus pada kontrol keamanan dan ketahanan terhadap input yang tidak valid.

Contoh:

- API authentication.
    
- Unauthorized requests.
    
- Invalid configuration.
    
- Path traversal.
    
- Token exposure.
    
- Event manipulation.
    
- Resource exhaustion.
    

## 2.5 Performance Testing

Pengujian dilakukan untuk mengukur penggunaan resource dan respons sistem.

Contoh:

- CPU overhead.
    
- Memory consumption.
    
- Database growth.
    
- Event processing throughput.
    
- API response time.
    

---

# 3. Test Environment Preparation

Sebelum pengujian, pastikan:

- Go compiler tersedia.
    
- Source code berhasil dikompilasi.
    
- Konfigurasi agent tersedia.
    
- Database dapat dibuat.
    
- Direktori pengujian tersedia.
    
- API port dapat digunakan.
    
- Logging dapat ditampilkan.
    
- Test environment tidak menggunakan data penting pengguna.
    

Direktori pengujian:

```
testdata/
├── filesystem/
│   ├── baseline/
│   └── modified/
├── configs/
│   ├── valid.yaml
│   └── invalid.yaml
└── fixtures/
    ├── process.json
    └── events.json
```

---

# 4. Functional Test Cases

## 4.1 Core Agent Testing

|Test ID|Scenario|Expected Result|Priority|
|---|---|---|---|
|TC-CORE-001|Start agent|Agent berjalan|P0|
|TC-CORE-002|Stop agent|Agent berhenti secara normal|P0|
|TC-CORE-003|Invalid configuration|Error ditampilkan dengan jelas|P0|
|TC-CORE-004|Collector failure|Collector lain tetap berjalan|P0|
|TC-CORE-005|Graceful shutdown|Resource dilepaskan dengan benar|P0|
|TC-CORE-006|Pipeline overload|Backpressure ditangani dan dropped event dicatat|P1|

## 4.2 Host Monitoring Testing

|Test ID|Scenario|Expected Result|Priority|
|---|---|---|---|
|TC-HOST-001|Read CPU information|CPU data berhasil dibaca|P0|
|TC-HOST-002|Calculate CPU utilization|Persentase dihitung berdasarkan delta counter|P0|
|TC-HOST-003|Read memory information|Memory data berhasil dibaca|P0|
|TC-HOST-004|Read storage information|Storage usage ditampilkan|P0|
|TC-HOST-005|Unavailable metric|Metric ditandai unavailable|P0|
|TC-HOST-006|Repeated sampling|Metric diperbarui sesuai interval|P0|

## 4.3 Process Monitoring Testing

|Test ID|Scenario|Expected Result|Priority|
|---|---|---|---|
|TC-PROC-001|Enumerate visible processes|Proses yang dapat diakses ditemukan|P0|
|TC-PROC-002|Start test process|Process started event dihasilkan jika terdeteksi|P0|
|TC-PROC-003|Stop test process|Process stopped event dihasilkan jika terdeteksi|P0|
|TC-PROC-004|PID reuse|Proses dibedakan berdasarkan starttime|P1|
|TC-PROC-005|Restricted process|Error akses ditangani dengan aman|P0|
|TC-PROC-006|Process sampling|Data diperbarui sesuai interval|P1|

## 4.4 Network Monitoring Testing

|Test ID|Scenario|Expected Result|Priority|
|---|---|---|---|
|TC-NET-001|Enumerate interfaces|Interface yang tersedia ditemukan|P0|
|TC-NET-002|Read RX counter|RX bytes berhasil dibaca jika tersedia|P0|
|TC-NET-003|Read TX counter|TX bytes berhasil dibaca jika tersedia|P0|
|TC-NET-004|Calculate traffic rate|RX/TX rate dihitung berdasarkan delta|P0|
|TC-NET-005|Interface unavailable|Status unavailable ditampilkan|P0|
|TC-NET-006|Counter reset|Perhitungan tidak menghasilkan nilai negatif|P1|

## 4.5 Filesystem Monitoring Testing

|Test ID|Scenario|Expected Result|Priority|
|---|---|---|---|
|TC-FS-001|Create monitored file|File created event dihasilkan|P0|
|TC-FS-002|Modify monitored file|File modified event dihasilkan|P0|
|TC-FS-003|Change file contents|Hash berubah|P0|
|TC-FS-004|Compare baseline|Integrity event dihasilkan|P0|
|TC-FS-005|Access restricted directory|Error dicatat tanpa crash|P0|
|TC-FS-006|Polling fallback|Perubahan terdeteksi melalui polling|P1|

## 4.6 Detection Engine Testing

|Test ID|Scenario|Expected Result|Priority|
|---|---|---|---|
|TC-SEC-001|Matching detection rule|Alert dihasilkan|P0|
|TC-SEC-002|Non-matching event|Alert tidak dihasilkan|P0|
|TC-SEC-003|Disabled detection rule|Rule tidak dijalankan|P1|
|TC-SEC-004|Invalid rule configuration|Konfigurasi ditolak|P0|
|TC-SEC-005|File integrity change|Security alert dihasilkan|P0|
|TC-SEC-006|Resource anomaly|Alert dihasilkan jika threshold terpenuhi|P1|

## 4.7 Storage Testing

|Test ID|Scenario|Expected Result|Priority|
|---|---|---|---|
|TC-STO-001|Initialize database|Database berhasil dibuat|P0|
|TC-STO-002|Insert event|Event berhasil disimpan|P0|
|TC-STO-003|Query event|Event berhasil dibaca|P0|
|TC-STO-004|Query by timestamp|Hasil sesuai rentang waktu|P0|
|TC-STO-005|Database unavailable|Error ditangani dengan aman|P0|
|TC-STO-006|Retention execution|Data kedaluwarsa dihapus sesuai kebijakan|P1|

## 4.8 REST API Testing

|Test ID|Scenario|Expected Result|Priority|
|---|---|---|---|
|TC-API-001|GET /health|Status agent dikembalikan|P0|
|TC-API-002|GET /api/v1/system|Informasi sistem dikembalikan|P0|
|TC-API-003|GET /api/v1/metrics|Metrics dikembalikan|P0|
|TC-API-004|GET /api/v1/processes|Proses yang terlihat dikembalikan|P0|
|TC-API-005|GET /api/v1/events|Event dikembalikan|P0|
|TC-API-006|GET /api/v1/alerts|Alert dikembalikan|P0|
|TC-API-007|Missing token|Request ditolak|P0|
|TC-API-008|Invalid token|Request ditolak|P0|
|TC-API-009|Valid token|Request diizinkan|P0|
|TC-API-010|Invalid query parameter|Error response konsisten|P1|
|TC-API-011|Large pagination request|Batas pagination diterapkan|P1|

## 4.9 Service Lifecycle Testing

|Test ID|Scenario|Expected Result|Priority|
|---|---|---|---|
|TC-LIFE-001|Start background service|Agent berjalan|P0|
|TC-LIFE-002|Stop background service|Agent berhenti normal|P0|
|TC-LIFE-003|Restart service|Agent dapat dijalankan kembali|P0|
|TC-LIFE-004|Device reboot|Startup otomatis diuji|P1|
|TC-LIFE-005|Screen-off operation|Agent tetap berjalan sesuai kondisi sistem|P1|
|TC-LIFE-006|Battery restriction|Dampaknya terukur dan dilaporkan|P1|

---

# 5. Security Test Cases

Pengujian keamanan dilakukan pada lingkungan milik sendiri dan tidak mengubah data penting.

|Test ID|Scenario|Expected Result|Risk|
|---|---|---|---|
|TC-SEC-001|API accessed without token|Request ditolak|High|
|TC-SEC-002|API accessed with invalid token|Request ditolak|High|
|TC-SEC-003|Token appears in logs|Token tidak boleh terekspos|High|
|TC-SEC-004|Path traversal input|Input ditolak|High|
|TC-SEC-005|Invalid configuration|Agent menolak konfigurasi|Medium|
|TC-SEC-006|Oversized HTTP request|Request dibatasi|Medium|
|TC-SEC-007|Event flooding simulation|Pipeline tetap terkendali|Medium|
|TC-SEC-008|Unauthorized database access|Akses dibatasi oleh permission|High|
|TC-SEC-009|Modified integrity baseline|Perubahan baseline tercatat|High|
|TC-SEC-010|Malformed event payload|Payload ditolak atau diisolasi|Medium|

---

# 6. Performance Testing

## 6.1 Performance Targets

Target berikut merupakan sasaran awal yang harus divalidasi pada perangkat.

|Metric|Target|
|---|---|
|Average CPU overhead|<3% saat idle|
|Memory consumption|<50 MB|
|Host sampling interval|5 seconds|
|Process sampling interval|5 seconds|
|Network sampling interval|10 seconds|
|Stability duration|72 hours|

## 6.2 Performance Test Cases

|Test ID|Scenario|Measurement|
|---|---|---|
|TC-PERF-001|Agent idle|CPU dan RAM|
|TC-PERF-002|Normal telemetry collection|CPU, RAM, event throughput|
|TC-PERF-003|High event volume|Queue usage dan dropped events|
|TC-PERF-004|Database growth|Database size|
|TC-PERF-005|Long-running operation|Resource stability|
|TC-PERF-006|API request load|Response time dan resource usage|

## 6.3 Performance Evaluation

Hasil pengujian harus mencatat:

- Average CPU utilization.
    
- Peak CPU utilization.
    
- Average memory consumption.
    
- Peak memory consumption.
    
- Database growth per day.
    
- Event processing rate.
    
- Dropped event count.
    
- API response time.
    

---

# 7. Stability Testing

## 7.1 Long-Running Test

Agent harus diuji selama minimal 72 jam.

Hal yang diamati:

1. Agent tetap aktif.
    
2. Collector tidak berhenti tanpa laporan.
    
3. Database tetap dapat digunakan.
    
4. Memory usage tidak meningkat tanpa kendali.
    
5. Event pipeline tidak mengalami deadlock.
    
6. API tetap merespons.
    
7. Error tercatat dengan benar.
    

## 7.2 Recovery Testing

Pengujian meliputi:

- Database temporarily unavailable.
    
- Collector gagal membaca sumber data.
    
- API menerima request invalid.
    
- Service dihentikan secara normal.
    
- Service dijalankan kembali.
    
- Perangkat mengalami reboot.
    

Setiap recovery test harus memastikan sistem tidak menghasilkan data palsu atau mengabaikan kegagalan.

---

# 8. Test Execution Procedure

Setiap test case harus melalui proses berikut:

1. Persiapkan environment.
    
2. Pastikan versi agent tercatat.
    
3. Siapkan input atau kondisi pengujian.
    
4. Jalankan test.
    
5. Kumpulkan output dan log.
    
6. Bandingkan hasil aktual dengan expected result.
    
7. Tandai status pengujian.
    
8. Simpan evidence.
    
9. Buat issue apabila test gagal.
    

Status pengujian:

|Status|Description|
|---|---|
|NOT RUN|Belum diuji|
|PASS|Sesuai expected result|
|FAIL|Tidak sesuai expected result|
|BLOCKED|Tidak dapat diuji karena dependency|
|NOT APPLICABLE|Tidak relevan untuk environment|

---

# 9. Test Result Template

Setiap pengujian harus mencatat:

|Field|Description|
|---|---|
|Test ID|Identitas test case|
|Test Date|Tanggal pengujian|
|Agent Version|Versi Android Sysmon|
|Environment|Informasi perangkat dan runtime|
|Expected Result|Hasil yang diharapkan|
|Actual Result|Hasil aktual|
|Status|PASS / FAIL / BLOCKED / NOT RUN|
|Evidence|Log, output, atau screenshot|
|Notes|Catatan tambahan|

---

# 10. Release Acceptance Criteria

MVP dapat dinyatakan siap dirilis apabila:

- Seluruh test case P0 telah dieksekusi.
    
- Tidak ada kegagalan kritis yang belum diselesaikan.
    
- Seluruh security test P0 lulus.
    
- API authentication berfungsi.
    
- Database menyimpan event dengan konsisten.
    
- Collector failure tidak menyebabkan agent crash.
    
- Stabilitas 72 jam telah diuji.
    
- Penggunaan resource telah diukur.
    
- Keterbatasan Android telah didokumentasikan.
    
- Release report telah dibuat.
    

Test yang tidak dapat dijalankan karena keterbatasan platform harus ditandai BLOCKED atau NOT APPLICABLE dengan alasan dan bukti, bukan dianggap PASS.

---

# 11. Document Control

|Version|Date|Description|
|---|---|---|
|0.1.0|2026-11-11|Initial Test Plan|

**Status:** Draft