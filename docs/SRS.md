

## Android Sysmon

|Metadata|Detail|
|---|---|
|Project|Android Sysmon|
|Document|Software Requirements Specification|
|Version|0.1.0|
|Status|Draft|
|Platform|Android 12 / Termux|
|Architecture|Modular Monolith|
|Primary Language|Go|
|Privilege|Unrooted|

---

# 1. Introduction

## 1.1 Purpose

Dokumen ini mendefinisikan kebutuhan fungsional dan nonfungsional Android Sysmon sebagai sistem monitoring dan security telemetry untuk perangkat Android yang digunakan sebagai headless server.

SRS menjadi acuan implementasi, pengujian, dan validasi setiap fitur.

## 1.2 Product Scope

Android Sysmon merupakan agent monitoring yang berjalan di lingkungan Termux dan mengumpulkan informasi sistem yang dapat diakses oleh pengguna tanpa root.

Sistem memiliki dua fokus utama:

1. **Performance Monitoring**
    
    - CPU utilization
        
    - Memory utilization
        
    - Storage utilization
        
    - Network interface statistics
        
    - Process monitoring
        
2. **Security Monitoring**
    
    - Perubahan file yang dipantau
        
    - Perubahan integritas file
        
    - Aktivitas proses yang terlihat
        
    - Deteksi anomali berdasarkan aturan
        
    - Pencatatan security event
        

## 1.3 Intended Users

- Administrator perangkat Android headless.
    
- Developer yang menjalankan layanan di Termux.
    
- Pengguna yang membutuhkan monitoring performa dan keamanan perangkat.
    

## 1.4 Definitions

|Istilah|Definisi|
|---|---|
|Agent|Program utama Android Sysmon|
|Collector|Modul pengumpul data|
|Event|Informasi aktivitas atau kondisi sistem|
|Telemetry|Data monitoring yang dikumpulkan|
|Detection Rule|Aturan untuk mendeteksi kondisi mencurigakan|
|Baseline|Kondisi normal yang dijadikan pembanding|
|Unprivileged|Berjalan tanpa akses root|

---

# 2. System Overview

## 2.1 System Architecture

Android Sysmon menggunakan arsitektur modular monolith.

Alur utama:

1. Collector mengambil data dari sumber yang tersedia.
    
2. Normalizer menyeragamkan format data.
    
3. Event pipeline meneruskan data ke komponen berikutnya.
    
4. Detection engine mengevaluasi aturan.
    
5. Storage menyimpan telemetry dan security event.
    
6. REST API menyediakan akses terhadap data monitoring.
    

## 2.2 Operating Environment

|Komponen|Spesifikasi|
|---|---|
|Operating System|Android 12|
|Runtime|Termux|
|Language|Go|
|Architecture|ARM64, jika didukung perangkat|
|Database|SQLite|
|Event Format|JSON|
|API|REST|
|Remote Access|Tailscale|
|Execution|Background service|

## 2.3 System Constraints

1. Sistem tidak membutuhkan root.
    
2. Sistem hanya boleh mengakses resource yang diizinkan Android.
    
3. Visibilitas proses dibatasi oleh permission dan sandbox Android.
    
4. Tidak semua informasi jaringan dapat dibaca dari `/proc`.
    
5. Background execution dapat dipengaruhi oleh kebijakan baterai dan OEM.
    
6. Ketersediaan Termux API bergantung pada instalasi aplikasi pendukung dan permission.
    
7. Sistem tidak boleh mengklaim memiliki visibilitas penuh seperti EDR pada Linux dengan akses root.
    

---

# 3. Functional Requirements

Prioritas:

- **P0:** Wajib untuk MVP.
    
- **P1:** Penting, tetapi dapat menyusul MVP.
    
- **P2:** Pengembangan lanjutan.
    

## 3.1 Host Monitoring

|ID|Requirement|Priority|
|---|---|---|
|FR-HOST-001|Sistem harus membaca informasi CPU yang tersedia.|P0|
|FR-HOST-002|Sistem harus menghitung CPU utilization berdasarkan perubahan counter dalam interval waktu.|P0|
|FR-HOST-003|Sistem harus membaca informasi penggunaan dan ketersediaan memori.|P0|
|FR-HOST-004|Sistem harus membaca kapasitas dan penggunaan storage pada direktori yang dapat diakses.|P0|
|FR-HOST-005|Sistem harus mengumpulkan informasi uptime perangkat atau lingkungan yang tersedia.|P1|
|FR-HOST-006|Sistem harus menyimpan telemetry host secara berkala.|P0|

**Acceptance Criteria:**

- CPU utilization menghasilkan nilai persentase yang valid.
    
- Informasi memori dapat dibaca dan disimpan.
    
- Penggunaan storage dapat ditampilkan.
    
- Kegagalan membaca suatu metric tidak menghentikan seluruh agent.
    

## 3.2 Process Monitoring

|ID|Requirement|Priority|
|---|---|---|
|FR-PROC-001|Sistem harus mendeteksi proses yang terlihat oleh UID Termux.|P0|
|FR-PROC-002|Sistem harus mengumpulkan PID dan nama proses.|P0|
|FR-PROC-003|Sistem harus mengumpulkan informasi penggunaan resource proses jika tersedia.|P1|
|FR-PROC-004|Sistem harus mendeteksi perubahan proses yang terlihat.|P0|
|FR-PROC-005|Sistem harus membedakan proses berdasarkan PID dan waktu mulai proses untuk menghindari kesalahan akibat PID reuse.|P1|
|FR-PROC-006|Sistem harus mencatat proses yang tidak dapat dibaca atau diinspeksi.|P1|

**Acceptance Criteria:**

- Sistem dapat menampilkan daftar proses yang memang dapat diakses.
    
- Perubahan proses menghasilkan event.
    
- Proses yang tidak memiliki permission tidak menyebabkan agent crash.
    
- Sistem tidak mengklaim dapat melihat semua proses Android.
    

## 3.3 Network Monitoring

|ID|Requirement|Priority|
|---|---|---|
|FR-NET-001|Sistem harus mendeteksi interface jaringan yang dapat diakses.|P0|
|FR-NET-002|Sistem harus membaca counter RX dan TX jika tersedia.|P0|
|FR-NET-003|Sistem harus menghitung perubahan traffic berdasarkan interval sampling.|P0|
|FR-NET-004|Sistem harus mencatat perubahan status interface jika dapat dideteksi.|P1|
|FR-NET-005|Sistem harus menangani interface yang tidak tersedia tanpa menghentikan agent.|P0|

**Acceptance Criteria:**

- RX dan TX dapat dikumpulkan dari interface yang tersedia.
    
- Traffic rate dihitung berdasarkan delta counter.
    
- Interface yang tidak dapat dibaca menghasilkan status unavailable, bukan nilai palsu.
    

**Batasan:** Monitoring koneksi per proses dan inspeksi seluruh koneksi jaringan tidak termasuk MVP karena keterbatasan permission Android.

## 3.4 Filesystem Monitoring

|ID|Requirement|Priority|
|---|---|---|
|FR-FS-001|Sistem harus memantau direktori yang ditentukan dalam konfigurasi.|P0|
|FR-FS-002|Sistem harus mendeteksi file baru jika mekanisme monitoring mendukungnya.|P0|
|FR-FS-003|Sistem harus mendeteksi perubahan file.|P0|
|FR-FS-004|Sistem harus mendukung pemeriksaan integritas menggunakan SHA-256.|P0|
|FR-FS-005|Sistem harus menyediakan mekanisme polling sebagai fallback ketika filesystem event tidak tersedia.|P1|
|FR-FS-006|Sistem harus mengabaikan direktori yang tidak termasuk konfigurasi monitoring.|P0|

**Acceptance Criteria:**

- File dalam direktori yang dipantau dapat diperiksa.
    
- Perubahan hash menghasilkan integrity event.
    
- Direktori yang tidak dapat diakses dilaporkan sebagai error.
    
- Sistem tidak melakukan perubahan atau penghapusan file.
    

## 3.5 Security Detection

|ID|Requirement|Priority|
|---|---|---|
|FR-SEC-001|Sistem harus menyediakan detection engine berbasis aturan.|P0|
|FR-SEC-002|Sistem harus mendeteksi perubahan integritas file yang dipantau.|P0|
|FR-SEC-003|Sistem harus mendeteksi anomali proses berdasarkan informasi yang tersedia.|P1|
|FR-SEC-004|Sistem harus menghasilkan security event ketika aturan terpenuhi.|P0|
|FR-SEC-005|Sistem harus memberikan severity pada setiap security event.|P0|
|FR-SEC-006|Sistem harus memungkinkan aturan diaktifkan atau dinonakt|