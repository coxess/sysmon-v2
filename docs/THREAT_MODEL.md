# 

## Android Sysmon

|Metadata|Detail|
|---|---|
|Project|Android Sysmon|
|Document|Threat Model|
|Version|0.1.0|
|Status|Draft|
|Platform|Android 12 / Termux|
|Security Model|Unprivileged Agent|
|Methodology|STRIDE|

---

# 1. Introduction

## 1.1 Purpose

Dokumen ini mengidentifikasi ancaman keamanan terhadap Android Sysmon, aset yang perlu dilindungi, potensi jalur serangan, serta strategi mitigasi.

Threat Model digunakan sebagai pedoman dalam merancang fitur keamanan dan menentukan batas tanggung jawab sistem.

## 1.2 Security Objectives

Android Sysmon memiliki tujuan keamanan berikut:

1. Menjaga integritas telemetry dan security event.
    
2. Melindungi konfigurasi dan kredensial agent.
    
3. Mencegah akses API tanpa otorisasi.
    
4. Mendeteksi aktivitas mencurigakan yang dapat diamati.
    
5. Menjaga ketersediaan layanan monitoring.
    
6. Menghindari tindakan otomatis yang berpotensi merusak sistem.
    

## 1.3 Security Assumptions

- Android Sysmon berjalan tanpa root.
    
- Agent berjalan menggunakan UID Termux.
    
- Perangkat dapat menjalankan layanan lain di luar Android Sysmon.
    
- Perangkat dapat terhubung melalui Wi-Fi atau jaringan seluler.
    
- Akses remote dapat menggunakan Tailscale.
    
- Android dan Termux tetap menjadi lapisan keamanan utama perangkat.
    

---

# 2. Assets Identification

Aset merupakan komponen atau informasi yang memiliki nilai dan harus dilindungi.

|ID|Asset|Description|Priority|
|---|---|---|---|
|AST-001|Configuration|Konfigurasi agent dan detection rules|High|
|AST-002|API Token|Kredensial akses REST API|Critical|
|AST-003|Telemetry Database|Data monitoring dan security events|High|
|AST-004|Integrity Baseline|Hash file yang dijadikan referensi|High|
|AST-005|Agent Binary|Executable utama Android Sysmon|High|
|AST-006|Event Logs|Catatan aktivitas sistem|High|
|AST-007|Network Interface Data|Statistik komunikasi jaringan|Medium|
|AST-008|Process Metadata|Informasi proses yang dapat diamati|Medium|

---

# 3. Trust Boundaries

Sistem memiliki beberapa batas kepercayaan.

## 3.1 Android Operating System

Android merupakan lingkungan eksekusi utama. Agent bergantung pada permission dan pembatasan yang diberikan sistem operasi.

## 3.2 Termux Environment

Termux merupakan lingkungan tempat agent dijalankan. File, konfigurasi, database, dan executable berada dalam ruang akses Termux.

## 3.3 Local API

REST API menjadi antarmuka antara agent dengan client monitoring.

Akses default dibatasi ke localhost.

## 3.4 Remote Network

Tailscale dapat digunakan sebagai jalur akses remote. Koneksi remote harus tetap menggunakan autentikasi API.

## 3.5 External Input

Konfigurasi, parameter API, file yang dipantau, dan data yang masuk ke agent dianggap sebagai input yang tidak boleh langsung dipercaya.

## 3.6 Shizuku Shell (rish)

`rish` memberikan agent akses shell-UID Android (di atas UID Termux) untuk membaca telemetry lintas-UID. Batas kepercayaan ini mewajibkan: perintah `rish` bersifat tetap dan read-only, tidak ada input eksternal yang diteruskan ke shell, dan seluruh output `rish` diperlakukan sebagai data tidak terpercaya sebelum diparse (lihat TDD §5.6).

---

# 4. Threat Analysis

Analisis ancaman menggunakan kategori STRIDE.

|Category|Description|
|---|---|
|Spoofing|Pemalsuan identitas atau kredensial|
|Tampering|Modifikasi data atau konfigurasi|
|Repudiation|Penyangkalan aktivitas|
|Information Disclosure|Kebocoran informasi|
|Denial of Service|Gangguan ketersediaan sistem|
|Elevation of Privilege|Peningkatan hak akses tanpa otorisasi|

## 4.1 Spoofing

### THR-SPOOF-001: Unauthorized API Access

**Description:**  
Pihak yang tidak berwenang mencoba mengakses REST API Android Sysmon.

**Potential Impact:**

- Informasi sistem dapat terekspos.
    
- Data telemetry dapat diakses tanpa izin.
    
- Informasi security event dapat diketahui pihak lain.
    

**Mitigation:**

- Gunakan Bearer Token.
    
- Terapkan autentikasi pada endpoint sensitif.
    
- Bind API ke localhost secara default.
    
- Gunakan jaringan privat untuk remote access.
    
- Jangan menyimpan token di repository.
    

## 4.2 Tampering

### THR-TAMP-001: Configuration Manipulation

**Description:**  
Konfigurasi agent atau detection rules dimodifikasi tanpa otorisasi.

**Potential Impact:**

- Detection rule dinonaktifkan.
    
- Direktori monitoring diubah.
    
- Interval pengumpulan data dimanipulasi.
    

**Mitigation:**

- Batasi permission file konfigurasi.
    
- Validasi konfigurasi saat startup.
    
- Catat perubahan konfigurasi.
    
- Simpan checksum konfigurasi sebagai referensi integritas.
    

### THR-TAMP-002: Database Manipulation

**Description:**  
Database telemetry atau security event dimodifikasi atau dihapus.

**Potential Impact:**

- Hilangnya bukti aktivitas.
    
- Integritas histori monitoring terganggu.
    
- Hasil analisis menjadi tidak akurat.
    

**Mitigation:**

- Batasi akses database.
    
- Gunakan transaksi SQLite.
    
- Catat kegagalan database.
    
- Sediakan mekanisme backup.
    
- Pertimbangkan pemeriksaan integritas database secara berkala.
    

### THR-TAMP-003: File Integrity Baseline Manipulation

**Description:**  
Hash referensi dimodifikasi sehingga perubahan file tidak lagi terdeteksi.

**Potential Impact:**

- File yang telah dimodifikasi dapat dianggap normal.
    
- Detection engine menghasilkan false negative.
    

**Mitigation:**

- Simpan baseline dengan permission terbatas.
    
- Catat setiap perubahan baseline.
    
- Pisahkan event perubahan baseline dari event perubahan file.
    
- Hindari memperbarui baseline secara otomatis tanpa persetujuan.
    

## 4.3 Repudiation

### THR-REP-001: Event Log Deletion

**Description:**  
Security event dihapus sehingga aktivitas tertentu tidak dapat ditelusuri.

**Potential Impact:**

- Investigasi menjadi tidak lengkap.
    
- Timeline aktivitas terganggu.
    

**Mitigation:**

- Catat aktivitas penting.
    
- Gunakan timestamp konsisten.
    
- Catat kegagalan penyimpanan.
    
- Pertimbangkan hash chaining untuk mendeteksi manipulasi histori.
    

Catatan: Hash chaining hanya membantu mendeteksi perubahan jika anchor atau checkpoint disimpan di lokasi terpisah yang dipercaya.

## 4.4 Information Disclosure

### THR-INFO-001: Sensitive Information Exposure

**Description:**  
Informasi sensitif seperti token, konfigurasi, metadata proses, atau telemetry terekspos.

**Potential Impact:**

- Kredensial dapat disalahgunakan.
    
- Informasi aktivitas perangkat dapat diketahui pihak lain.
    

**Mitigation:**

- Hindari logging token.
    
- Batasi akses file.
    
- Minimalkan data sensitif yang dikumpulkan.
    
- Terapkan autentikasi API.
    
- Hindari menampilkan informasi sensitif dalam response API.
    

### THR-INFO-002: Unauthorized Remote Access

**Description:**  
REST API diakses melalui jaringan yang tidak dipercaya.

**Potential Impact:**

- Data monitoring terekspos.
    
- API dapat disalahgunakan.
    

**Mitigation:**

- Bind localhost secara default.
    
- Gunakan Tailscale untuk remote access.
    
- Jangan membuka port API ke internet publik.
    
- Terapkan autentikasi meskipun koneksi melalui jaringan privat.
    

## 4.5 Denial of Service

### THR-DOS-001: Event Flooding

**Description:**  
Event dalam jumlah besar membebani pipeline, database, atau storage.

**Potential Impact:**

- CPU dan RAM meningkat.
    
- Database membesar.
    
- Event penting terlambat diproses atau hilang.
    

**Mitigation:**

- Gunakan bounded channel.
    
- Terapkan rate limiting.
    
- Gunakan batch database writes.
    
- Terapkan retention policy.
    
- Catat jumlah event yang terlewat.
    

### THR-DOS-002: Resource Exhaustion

**Description:**  
Agent atau aktivitas lain menyebabkan resource perangkat habis.

**Potential Impact:**

- Layanan monitoring tidak responsif.
    
- Perangkat mengalami penurunan performa.
    
- Database gagal menerima data baru.
    

**Mitigation:**

- Batasi penggunaan CPU dan memori.
    
- Atur interval polling.
    
- Terapkan timeout.
    
- Hindari operasi blocking tanpa batas waktu.
    
- Sediakan graceful degradation.
    

## 4.6 Elevation of Privilege

### THR-EOP-001: Unauthorized Privilege Escalation

**Description:**  
Agent atau komponen lain mencoba memperoleh akses yang melebihi permission yang diberikan.

**Potential Impact:**

- Akses terhadap data di luar ruang lingkup agent.
    
- Risiko kerusakan sistem.
    
- Pelanggaran batas keamanan Android.
    

**Mitigation:**

- Jalankan agent tanpa root.
    
- Jangan meminta permission yang tidak diperlukan.
    
- Hindari arbitrary shell execution.
    
- Validasi seluruh input API.
    
- Gunakan least privilege.
    
- Invokasi `rish` dibatasi pada perintah tetap read-only; tidak ada argumen dari input eksternal yang diteruskan ke shell (lihat §3.6).
    

---

# 5. Attack Surface

Attack surface merupakan bagian sistem yang berpotensi menjadi jalur masuk serangan.

|Component|Attack Surface|Risk|
|---|---|---|
|REST API|HTTP requests|Unauthorized access|
|Configuration|YAML files|Configuration tampering|
|SQLite|Database files|Data manipulation|
|Filesystem Collector|Watched directories|Malicious file changes|
|Event Pipeline|Incoming events|Event flooding|
|Remote Access|Tailscale connectivity|Unauthorized remote access|
|Agent Binary|Executable replacement|Binary tampering|

---

# 6. Security Controls

## 6.1 Authentication and Authorization

- API menggunakan Bearer Token.
    
- Token tidak disimpan di source code.
    
- Endpoint sensitif wajib memvalidasi token.
    
- API tidak boleh bind ke interface publik secara default.
    

## 6.2 Data Protection

- Database hanya dapat diakses oleh UID Termux dan pihak yang diberi izin.
    
- File konfigurasi dan kredensial memiliki permission terbatas.
    
- Token tidak boleh ditulis ke log.
    
- Backup harus mempertimbangkan perlindungan data.
    

## 6.3 Input Validation

- Validasi seluruh parameter API.
    
- Batasi ukuran request.
    
- Validasi path direktori monitoring.
    
- Hindari path traversal.
    
- Tolak konfigurasi yang tidak valid.
    

## 6.4 Process Isolation

- Agent berjalan tanpa root.
    
- Tidak menjalankan command dari input API.
    
- Tidak melakukan privilege escalation.
    
- Tidak menghentikan proses secara otomatis.
    

## 6.5 Monitoring Integrity

- Pemeriksaan hash file menggunakan SHA-256.
    
- Catat perubahan konfigurasi.
    
- Catat kegagalan collector.
    
- Catat kegagalan penyimpanan event.
    

---

# 7. Security Logging

Security event minimal memiliki:

|Field|Description|
|---|---|
|Event ID|Identitas unik event|
|Timestamp|Waktu kejadian|
|Severity|Tingkat risiko|
|Source|Modul penghasil event|
|Event Type|Kategori aktivitas|
|Description|Penjelasan aktivitas|
|Evidence|Data pendukung|
|Detection Rule|Rule yang memicu event|

Event harus dapat ditelusuri berdasarkan waktu, kategori, severity, dan sumber.

---

# 8. Risk Assessment

Skala:

- Low: Dampak terbatas.
    
- Medium: Membutuhkan investigasi.
    
- High: Berpotensi mengganggu keamanan atau operasional.
    
- Critical: Berpotensi menyebabkan kompromi serius.
    

|Threat ID|Threat|Impact|Initial Risk|Priority|
|---|---|---|---|---|
|THR-SPOOF-001|Unauthorized API Access|High|High|P0|
|THR-TAMP-001|Configuration Manipulation|High|High|P0|
|THR-TAMP-002|Database Manipulation|High|High|P1|
|THR-TAMP-003|Baseline Manipulation|High|High|P0|
|THR-REP-001|Event Log Deletion|Medium|Medium|P1|
|THR-INFO-001|Sensitive Information Exposure|High|High|P0|
|THR-INFO-002|Unauthorized Remote Access|High|High|P0|
|THR-DOS-001|Event Flooding|Medium|Medium|P1|
|THR-DOS-002|Resource Exhaustion|High|High|P1|
|THR-EOP-001|Privilege Escalation|Critical|High|P0|

Risk level merupakan penilaian awal dan perlu diperbarui setelah pengujian serta implementasi.

---

# 9. Security Limitations

Android Sysmon memiliki keterbatasan berikut:

1. Tidak memiliki akses root.
    
2. Tidak dapat menjamin visibilitas seluruh proses Android.
    
3. Tidak dapat menjamin pemantauan seluruh koneksi jaringan.
    
4. Tidak dapat menjamin deteksi seluruh perubahan filesystem.
    
5. Tidak memiliki akses langsung ke seluruh kernel telemetry.
    
6. Tidak dapat menjamin perlindungan terhadap penyerang yang telah memperoleh kontrol penuh atas perangkat.
    
7. Tidak dapat menjamin integritas log lokal jika penyerang memiliki akses yang cukup untuk memodifikasi seluruh lingkungan Termux.
    

Android Sysmon berfungsi sebagai host telemetry dan security monitoring agent dengan hak akses terbatas, bukan sebagai pengganti antivirus, EDR, atau sistem keamanan kernel-level.

---

# 10. Future Security Enhancements

Pengembangan keamanan lanjutan dapat mencakup:

- Hash chaining untuk event integrity.
    
- Remote event forwarding ke server eksternal.
    
- Deteksi perubahan konfigurasi agent.
    
- Baseline perilaku proses.
    
- Deteksi anomali berbasis statistik.
    
- Signed configuration.
    
- Backup database terenkripsi.
    
- Integrasi SIEM.
    
- Remote health monitoring.
    

Fitur-fitur tersebut tidak termasuk MVP.

---

# 11. Document Control

|Version|Date|Description|
|---|---|---|
|0.1.0|2026-11-11|Initial Threat Model|
|0.1.1|2026-11-11|Menambahkan trust boundary Shizuku Shell (rish) §3.6 dan mitigasi rish pada THR-EOP-001|

**Status:** Draft