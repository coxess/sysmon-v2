# 

## Android Sysmon

|Metadata|Detail|
|---|---|
|Project|Android Sysmon|
|Document|API Reference|
|Version|0.1.0|
|Status|Draft|
|API Style|REST|
|Protocol|HTTP|
|Data Format|JSON|
|Authentication|Bearer Token|
|Default Host|127.0.0.1|
|Default Port|8765|

---

# 1. Introduction

## 1.1 Purpose

Dokumen ini mendefinisikan REST API Android Sysmon yang digunakan untuk mengakses informasi sistem, telemetry, proses, network statistics, security events, dan alerts.

API dirancang agar dapat digunakan oleh:

- CLI client.
    
- Dashboard monitoring.
    
- AI agent.
    
- Remote monitoring service.
    
- Sistem integrasi eksternal yang diizinkan.
    

## 1.2 API Design Principles

1. Menggunakan RESTful resource conventions.
    
2. Menggunakan JSON sebagai format komunikasi.
    
3. Menggunakan HTTP status code secara konsisten.
    
4. Endpoint sensitif membutuhkan autentikasi.
    
5. Response memiliki struktur yang konsisten.
    
6. Data historis mendukung pagination.
    
7. API tidak menyediakan arbitrary command execution.
    
8. API hanya memberikan informasi yang dapat diakses oleh agent.
    

---

# 2. Base Configuration

## 2.1 Base URL

Default:

```
http://127.0.0.1:8765
```

Versi API:

```
/api/v1
```

Contoh:

```
http://127.0.0.1:8765/api/v1/metrics
```

## 2.2 HTTP Headers

Request yang membutuhkan autentikasi:

```
Authorization: Bearer <API_TOKEN>
Accept: application/json
```

Request dengan body JSON:

```
Content-Type: application/json
```

## 2.3 Authentication

API menggunakan Bearer Token.

Contoh:

```
GET /api/v1/system HTTP/1.1
Host: 127.0.0.1:8765
Authorization: Bearer YOUR_API_TOKEN
Accept: application/json
```

Ketentuan:

- Token dibuat secara terpisah dari source code.
    
- Token tidak boleh ditulis ke log.
    
- Token tidak boleh disimpan dalam repository.
    
- Token harus dapat dirotasi.
    
- Token tidak boleh dikirim melalui URL query parameter.
    

Endpoint `/health` dapat dikecualikan dari autentikasi karena hanya memberikan status minimal agent.

---

# 3. Standard Response Format

## 3.1 Success Response

Contoh:

```
{
  "success": true,
  "data": {
    "status": "running"
  },
  "meta": {
    "timestamp": "2026-11-11T10:00:00Z"
  }
}
```

## 3.2 Error Response

Contoh:

```
{
  "success": false,
  "error": {
    "code": "UNAUTHORIZED",
    "message": "Authentication required"
  },
  "meta": {
    "timestamp": "2026-11-11T10:00:00Z"
  }
}
```

## 3.3 Pagination Response

Contoh:

```
{
  "success": true,
  "data": [],
  "meta": {
    "limit": 50,
    "offset": 0,
    "total": 250,
    "has_more": true
  }
}
```

---

# 4. HTTP Status Codes

|Status|Description|
|---|---|
|200|Request berhasil|
|201|Resource berhasil dibuat|
|400|Request tidak valid|
|401|Autentikasi diperlukan atau gagal|
|403|Akses ditolak|
|404|Resource tidak ditemukan|
|405|HTTP method tidak didukung|
|409|Konflik resource|
|429|Request rate limit terlampaui|
|500|Internal server error|
|503|Service tidak tersedia|

---

# 5. API Endpoints

## 5.0 Dashboard UI

`GET /`

Menyajikan dashboard web ter-embed (single-file HTML+CSS+JS, tanpa dependensi eksternal). Halaman ini tidak menyajikan data sensitif; seluruh data diambil dari endpoint `/api/v1/*` menggunakan Bearer token yang dimasukkan pengguna di browser (disimpan di localStorage).

## 5.1 Health Check

**Endpoint**

```
GET /health
```

**Description**

Memeriksa apakah agent berjalan.

**Authentication:** Tidak wajib.

**Example Response**

```
{
  "success": true,
  "data": {
    "status": "running",
    "version": "0.1.0",
    "uptime_seconds": 3600
  }
}
```

---

## 5.2 System Information

**Endpoint**

```
GET /api/v1/system
```

**Description**

Mengambil informasi perangkat dan runtime yang tersedia.

**Authentication:** Required.

**Example Response**

```
{
  "success": true,
  "data": {
    "hostname": "android-server",
    "platform": "android",
    "android_version": "12",
    "architecture": "arm64",
    "runtime": "termux",
    "agent_version": "0.1.0",
    "root_access": false,
    "uptime_seconds": 86400
  }
}
```

Field yang tidak dapat diperoleh harus ditandai `null` atau omitted, bukan diisi dengan asumsi.

---

## 5.3 Host Metrics

**Endpoint**

```
GET /api/v1/metrics
```

**Description**

Mengambil telemetry performa terbaru.

**Authentication:** Required.

**Example Response**

```
{
  "success": true,
  "data": {
    "timestamp": "2026-11-11T10:00:00Z",
    "cpu": {
      "usage_percent": 12.5,
      "available": true
    },
    "memory": {
      "total_bytes": 4000000000,
      "available_bytes": 1800000000,
      "used_percent": 55.0,
      "available": true
    },
    "storage": {
      "total_bytes": 64000000000,
      "used_bytes": 32000000000,
      "available_bytes": 32000000000,
      "available": true
    }
  }
}
```

Nilai di atas merupakan contoh format, bukan hasil pengukuran perangkat.

---

## 5.4 Process Monitoring

**Endpoint**

```
GET /api/v1/processes
```

**Description**

Mengambil daftar proses yang dapat diamati oleh UID Termux.

**Authentication:** Required.

**Query Parameters**

|Parameter|Type|Description|
|---|---|---|
|limit|Integer|Jumlah maksimum hasil|
|offset|Integer|Posisi awal|
|sort|String|Urutan hasil|

**Example Request**

```
GET /api/v1/processes?limit=20&offset=0
```

**Example Response**

```
{
  "success": true,
  "data": [
    {
      "pid": 1234,
      "name": "sshd",
      "state": "sleeping",
      "cpu_percent": 0.5,
      "memory_bytes": 12582912,
      "start_time": "2026-11-11T09:00:00Z"
    }
  ],
  "meta": {
    "limit": 20,
    "offset": 0,
    "total": 1,
    "has_more": false
  }
}
```

Field resource bersifat opsional jika informasi tidak tersedia.

---

## 5.5 Event Management

**Endpoint**

```
GET /api/v1/events
```

**Description**

Mengambil riwayat event Android Sysmon.

**Authentication:** Required.

**Query Parameters**

|Parameter|Type|Description|
|---|---|---|
|limit|Integer|Maksimum hasil|
|offset|Integer|Posisi awal|
|type|String|Filter event type|
|severity|String|Filter severity|
|from|DateTime|Waktu awal|
|to|DateTime|Waktu akhir|

**Example Request**

```
GET /api/v1/events?severity=HIGH&limit=50
```

**Example Response**

```
{
  "success": true,
  "data": [
    {
      "id": "evt-001",
      "timestamp": "2026-11-11T10:00:00Z",
      "event_type": "file.integrity.changed",
      "severity": "HIGH",
      "source": "filesystem",
      "host_id": "android-server",
      "data": {
        "path": "/data/data/com.termux/files/home/config.yaml",
        "previous_hash": "abc123",
        "current_hash": "def456"
      }
    }
  ],
  "meta": {
    "limit": 50,
    "offset": 0,
    "total": 1,
    "has_more": false
  }
}
```

---

## 5.6 Alert Management

**Endpoint**

```
GET /api/v1/alerts
```

**Description**

Mengambil security alert yang dihasilkan detection engine.

**Authentication:** Required.

**Query Parameters**

|Parameter|Type|Description|
|---|---|---|
|limit|Integer|Maksimum hasil|
|offset|Integer|Posisi awal|
|severity|String|Filter severity|
|status|String|Filter status|

**Example Response**

```
{
  "success": true,
  "data": [
    {
      "id": "alert-001",
      "event_id": "evt-001",
      "title": "File Integrity Changed",
      "severity": "HIGH",
      "status": "OPEN",
      "description": "A monitored file has changed",
      "created_at": "2026-11-11T10:00:00Z"
    }
  ],
  "meta": {
    "limit": 50,
    "offset": 0,
    "total": 1,
    "has_more": false
  }
}
```

MVP hanya menyediakan pembacaan alert. Perubahan status alert dapat ditambahkan pada versi berikutnya setelah model otorisasi ditentukan.

---

## 5.7 Network Monitoring

**Endpoint**

```
GET /api/v1/network
```

**Description**

Mengambil statistik interface jaringan yang tersedia.

**Authentication:** Required.

**Example Response**

```
{
  "success": true,
  "data": [
    {
      "interface": "wlan0",
      "rx_bytes": 1024000,
      "tx_bytes": 512000,
      "rx_bytes_per_second": 2048,
      "tx_bytes_per_second": 1024,
      "available": true
    }
  ]
}
```

Data di atas merupakan ilustrasi response. Ketersediaan interface dan statistik bergantung pada permission Android.

---

# 6. Common Query Parameters

## 6.1 Pagination

Default:

```
limit=50
offset=0
```

Batas awal:

```
maximum limit=200
```

Ketentuan:

- Limit tidak boleh bernilai negatif.
    
- Offset tidak boleh bernilai negatif.
    
- Limit yang melebihi maksimum harus dibatasi atau ditolak secara konsisten.
    
- Pagination harus menghasilkan urutan yang deterministik.
    

## 6.2 Time Filtering

Format timestamp menggunakan ISO 8601 UTC.

Contoh:

```
from=2026-11-11T00:00:00Z
to=2026-11-11T23:59:59Z
```

Validasi:

- `from` tidak boleh lebih besar daripada `to`.
    
- Timestamp invalid harus menghasilkan HTTP 400.
    
- Zona waktu harus ditangani secara konsisten.
    

---

# 7. Error Codes

|Code|Description|
|---|---|
|UNAUTHORIZED|Token tidak tersedia atau invalid|
|FORBIDDEN|Akses tidak diizinkan|
|INVALID_REQUEST|Parameter tidak valid|
|RESOURCE_NOT_FOUND|Resource tidak ditemukan|
|COLLECTOR_UNAVAILABLE|Data collector tidak tersedia|
|DATABASE_ERROR|Kesalahan database|
|INTERNAL_ERROR|Kesalahan internal|
|RATE_LIMIT_EXCEEDED|Batas request terlampaui|

Error response tidak boleh membocorkan token, path internal sensitif, atau detail implementasi yang tidak diperlukan client.

---

# 8. Security Requirements

1. API bind ke `127.0.0.1` secara default.
    
2. Endpoint sensitif menggunakan Bearer Token.
    
3. Token tidak boleh muncul pada log.
    
4. API tidak boleh menerima arbitrary shell command.
    
5. API tidak boleh menyediakan arbitrary file read/write.
    
6. Request body dan query parameter harus divalidasi.
    
7. Request size harus dibatasi.
    
8. HTTP server harus memiliki timeout.
    
9. Error response tidak boleh membocorkan informasi internal.
    
10. Remote access harus menggunakan jaringan privat dan autentikasi API tetap wajib.
    

---

# 9. API Versioning

Versi API menggunakan prefix:

```
/api/v1
```

Perubahan yang tidak kompatibel harus menggunakan versi API baru.

Contoh:

```
/api/v2
```

Perubahan minor yang kompatibel dapat dilakukan dalam versi API yang sama.

---

# 10. API Integration Examples

## 10.1 Health Check

```
curl http://127.0.0.1:8765/health
```

## 10.2 Get Metrics

```
curl \
  -H "Authorization: Bearer $SYSMON_API_TOKEN" \
  http://127.0.0.1:8765/api/v1/metrics
```

## 10.3 Get Events

```
curl \
  -H "Authorization: Bearer $SYSMON_API_TOKEN" \
  "http://127.0.0.1:8765/api/v1/events?limit=20"
```

## 10.4 Get Alerts

```
curl \
  -H "Authorization: Bearer $SYSMON_API_TOKEN" \
  http://127.0.0.1:8765/api/v1/alerts
```

---

# 11. Future API Enhancements

Fitur yang dapat ditambahkan setelah MVP:

- Alert acknowledgment.
    
- Alert status updates.
    
- WebSocket event streaming.
    
- Remote event forwarding.
    
- Device registration.
    
- Multi-device API.
    
- API key rotation endpoint.
    
- Dashboard integration.
    
- SIEM integration.
    

Fitur tersebut tidak termasuk kontrak MVP.

---

# 12. Document Control

|Version|Date|Description|
|---|---|---|
|0.1.0|2026-11-11|Initial API Reference|

**Status:** Draft