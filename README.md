# Disbursement API

Service untuk mencatat dan menyetujui pencairan dana. Operator mengajukan disbursement,
admin menyetujui atau menolaknya, dan setiap perubahan tercatat di audit log yang terpisah.

Dua hal yang paling menentukan bentuk service ini: **pengajuan tidak boleh terduplikasi**
ketika client melakukan retry, dan **persetujuan tidak boleh terjadi dua kali** ketika dua
admin menekan tombol yang sama pada saat bersamaan. Alasan di balik kedua mekanisme itu
ditulis terpisah di [ARCHITECTURE.md](./ARCHITECTURE.md).

Dibangun dengan Go 1.26 + Gin di atas PostgreSQL 18, memakai `database/sql` tanpa ORM.

---

## Menjalankan

### Docker

```bash
docker compose up --build
```

Service tersedia di `http://localhost:8080`. Migration dan seed user berjalan otomatis saat
aplikasi start, jadi tidak ada langkah tambahan.

### Lokal

Butuh PostgreSQL 18 yang sudah berjalan. Versi 16 dan 17 **tidak cukup** — schema memakai
`uuidv7()` yang baru masuk ke core pada versi 18.

```bash
cp .env.example .env          # sesuaikan kredensial database
set -a && source .env && set +a
go run ./cmd
```

### Migration

Migration di-`embed` ke dalam binary dan dijalankan otomatis saat startup. Konsekuensinya:
**mengubah file `.sql` tidak berpengaruh sampai binary dikompilasi ulang.**

Menambah migration berarti menambah file baru di `migrations/` dengan nomor urut berikutnya.
File yang sudah pernah dijalankan tidak boleh diedit — `golang-migrate` mencatat versi yang
sudah diterapkan dan tidak akan menjalankannya ulang.

---

## Autentikasi

Semua endpoint kecuali `/auth/*` dan `/health` membutuhkan header:

```
Authorization: Bearer <access_token>
```

Access token berlaku 15 menit, refresh token 7 hari. Saat access token kadaluarsa, tukarkan
refresh token di `/auth/refresh` untuk mendapatkan pasangan baru.

**Refresh token bersifat sekali pakai.** Setiap kali ditukar, token lama langsung
di-revoke dan client menerima token baru. Client harus menyimpan token terbaru dan membuang
yang lama — mengirim token yang sudah ditukar akan mematikan seluruh sesi tersebut, karena
sistem menganggapnya sebagai indikasi token bocor.

Ini juga berarti **dua permintaan refresh yang berjalan bersamaan akan memutus sesi.**
Client sebaiknya menjaga agar hanya ada satu proses refresh dalam satu waktu.

### User bawaan

| Username | Password | Role |
|---|---|---|
| `superadmin` | `superadmin123` | superadmin |
| `admin` | `admin123` | admin |
| `operator` | `operator123` | operator |

| Aksi | operator | admin | superadmin |
|---|:--:|:--:|:--:|
| Membuat disbursement | ✅ | ✅ | ✅ |
| Melihat disbursement | ✅ | ✅ | ✅ |
| Mengubah status | — | ✅ | ✅ |
| Menghapus | — | — | ✅ |
| Melihat audit log | — | — | ✅ |

Semua role melihat **seluruh** disbursement, bukan hanya miliknya sendiri. Visibilitas
bersama ini disengaja: tanpa itu, seorang operator bisa mengajukan ulang disbursement yang
sudah dibuat rekannya tanpa menyadarinya.

---

## Konvensi API

Semua response memakai envelope yang sama.

```json
{ "success": true, "data": { } }
```

```json
{ "success": true, "data": [ ], "meta": { "page": 1, "limit": 20, "total": 284, "total_pages": 15 } }
```

```json
{
  "success": false,
  "error": {
    "code": "DISBURSEMENT_ALREADY_FINALIZED",
    "message": "Disbursement is already APPROVED and can no longer be changed",
    "details": [ { "field": "amount", "message": "must be at least 10000" } ]
  }
}
```

`code` bersifat machine-readable — client sebaiknya bercabang berdasarkan nilainya, bukan
mencocokkan teks `message`. `details` hanya muncul pada kegagalan validasi.

Setiap response membawa header `X-Request-ID`. Nilainya diambil dari header request bila
client mengirimkannya sebagai UUID yang valid, dan digenerate bila tidak. Nilai yang sama
muncul di seluruh baris log milik request tersebut, sehingga sebuah laporan masalah dari
client bisa langsung ditelusuri.

### Status code

| Kondisi | Status |
|---|---|
| Berhasil | `200`, `201` (create) |
| Validasi gagal, parameter atau header salah | `400` |
| Token tidak ada, tidak valid, atau kadaluarsa | `401` |
| Role tidak berhak | `403` |
| Tidak ditemukan, termasuk yang sudah dihapus | `404` |
| Method tidak tersedia pada endpoint | `405` |
| Status sudah final, atau `Idempotency-Key` dipakai ulang dengan body berbeda | `409` |
| Melebihi rate limit | `429`, disertai `Retry-After` |
| Kegagalan tak terduga | `500` |
| Database tidak dapat dijangkau (`/health`) | `503` |

Disbursement yang sudah dihapus mengembalikan `404`, bukan `410`, agar keberadaan datanya
tidak bocor ke pihak yang tidak berhak melihatnya.

---

## Endpoint

Spesifikasi mesin-terbaca ada di [`api-specification/openapi.yaml`](./api-specification/openapi.yaml) (OpenAPI 3.0.3) —
bisa dibuka di editor.swagger.io atau diimpor ke Postman dan Insomnia.

### `POST /auth/login`

```json
{ "username": "admin", "password": "admin123" }
```

```json
{
  "success": true,
  "data": {
    "access_token": "eyJhbGciOi...",
    "refresh_token": "3Yk9...",
    "token_type": "Bearer",
    "expires_in": 900
  }
}
```

### `POST /auth/refresh`

```json
{ "refresh_token": "3Yk9..." }
```

Mengembalikan pasangan token baru. Token yang dikirim langsung tidak berlaku lagi.

### `POST /auth/logout`

```json
{ "refresh_token": "3Yk9..." }
```

Idempoten — memanggil dua kali tetap `200`. Access token yang sudah terbit **tidak** ikut
dibatalkan; lihat [Catatan Operasional](#catatan-operasional).

### `GET /disbursements`

| Parameter | Tipe | Keterangan |
|---|---|---|
| `page` | number | Default `1` |
| `limit` | number | Default `20`, maksimum `100` |
| `search` | string | Partial match pada `recipient_name`, case-insensitive |
| `status` | string | `PENDING`, `APPROVED`, `REJECTED` |
| `date_from` | date | `YYYY-MM-DD`, inklusif |
| `date_to` | date | `YYYY-MM-DD`, inklusif |
| `sort_by` | string | `created_at` atau `amount` (default `created_at`) |
| `sort_order` | string | `asc` atau `desc` (default `desc`) |

`limit` di atas 100 diturunkan ke 100, dan `meta` selalu melaporkan nilai yang benar-benar
dipakai — bukan yang diminta. Disbursement yang sudah dihapus tidak pernah muncul.

### `GET /disbursements/:id`

Mengembalikan seluruh field, termasuk `updated_at`, `approved_by`, dan `admin_note`.

### `POST /disbursements`

```json
{
  "recipient_name": "Budi Santoso",
  "account_number": "1234567890",
  "bank_code": "BCA",
  "amount": 1250000,
  "note": "Pembayaran supplier"
}
```

`recipient_name`, `account_number`, `bank_code`, dan `amount` wajib. `amount` harus bilangan
bulat minimal `10000`.

Status awal selalu `PENDING`. `admin_fee` dihitung otomatis — `2500` bila
`amount < 5.000.000`, `5000` bila lebih besar atau sama. `created_by` diambil dari token,
bukan dari body.

Mendukung header `Idempotency-Key`; lihat [Idempotency](#idempotency).

### `POST /disbursements/batch`

```json
{ "disbursements": [
    { "recipient_name": "Budi Santoso", "account_number": "1234567890", "bank_code": "BCA", "amount": 1250000 },
    { "recipient_name": "Siti Rahayu",  "account_number": "1234567890", "bank_code": "BNI", "amount": 9000 }
]}
```

Maksimal 100 item. Item yang lolos validasi tetap dibuat meski ada item lain yang gagal,
dan hasilnya dilaporkan per index. Status HTTP selalu `200` — keberhasilan tiap item ada di
dalam body, bukan pada status code.

```json
{ "success": true, "data": [
    { "index": 0, "success": true,  "data": { "id": "019f...", "admin_fee": 2500 } },
    { "index": 1, "success": false, "error": {
        "code": "VALIDATION_ERROR", "message": "Request validation failed",
        "details": [ { "field": "amount", "message": "must be at least 10000" } ] } }
]}
```

Array kosong atau lebih dari 100 item ditolak `400` — keduanya kesalahan di level request,
bukan kegagalan per item.

### `PATCH /disbursements/:id/status` — admin, superadmin

```json
{ "status": "APPROVED", "note": "Sudah diverifikasi" }
```

`status` hanya boleh `APPROVED` atau `REJECTED`. `approved_by` diambil dari token.

`note` disimpan ke kolom **`admin_note`**, tidak menimpa `note` milik pengaju. Bila `note`
tidak dikirim, nilai `admin_note` sebelumnya dipertahankan.

### `DELETE /disbursements/:id` — superadmin

Soft delete. Hanya disbursement `PENDING` yang bisa dihapus; selain itu `409`. Baris tidak
hilang dari database, hanya ditandai `deleted_at`.

### `GET /audit-logs` — superadmin

Filter: `entity_id`, `action`, `date_from`, `date_to`, plus `page` dan `limit`.

```json
{
  "id": "019fdc...",
  "entity_id": "019fdc...",
  "action": "status_changed",
  "actor": "admin",
  "before": { "status": "PENDING" },
  "after": { "status": "APPROVED" },
  "created_at": "2026-06-12T08:00:00Z"
}
```

`before` dan `after` hanya memuat field yang benar-benar berubah, jadi entri untuk
perubahan status tanpa catatan hanya berisi `status`.

### `GET /health`

`200` bila database dapat dijangkau, `503` bila tidak. Tidak membutuhkan autentikasi.

---

## Perilaku yang Perlu Diketahui Client

### Idempotency

`POST /disbursements` dan `POST /disbursements/batch` menerima header:

```
Idempotency-Key: 550e8400-e29b-41d4-a716-446655440000
```

Nilainya **harus UUID**. Header yang bukan UUID ditolak `400` dan disbursement tidak dibuat.
Penolakan ini disengaja — bila header yang rusak diabaikan diam-diam, client dengan
generator key bermasalah akan mengira dirinya terlindungi dari duplikasi padahal tidak, dan
baru menyadarinya lewat pencairan ganda.

Bila key yang sama dikirim ulang dalam 24 jam dengan body yang sama, response yang tersimpan
dikembalikan apa adanya beserta header `X-Idempotent-Replayed: true`, tanpa membuat baris
baru. Body yang berbeda dengan key yang sama ditolak `409`.

Tanpa header ini endpoint tetap berfungsi normal, hanya tanpa jaminan idempotency.

Untuk batch, satu key berlaku untuk **seluruh** array. Replay mengembalikan hasil yang sama
persis, termasuk item yang gagal. Client tidak bisa mengirim ulang hanya item yang gagal
dengan key yang sama — perbaiki item tersebut lalu kirim dengan key baru.

### Perubahan status hanya sekali

Disbursement yang sudah `APPROVED` atau `REJECTED` tidak bisa diubah lagi. Bila dua
permintaan persetujuan masuk bersamaan untuk disbursement yang sama, tepat satu yang
berhasil dan sisanya menerima `409` dengan pesan yang menyebutkan status yang menghalangi.

Client tidak perlu melakukan penguncian apa pun di sisinya.

### Rate limit

Batas dihitung per user, dari `sub` pada token:

| Endpoint | Batas |
|---|---|
| `POST /disbursements` dan `POST /disbursements/batch` | 30 request/menit |
| Endpoint lain | 120 request/menit |

Keduanya bucket terpisah, jadi membuat disbursement sampai mentok tidak memblokir operasi
baca. Response `429` menyertakan `Retry-After` berisi detik hingga slot berikutnya.

Satu request batch dihitung sebagai satu request, berapa pun jumlah itemnya.

`/auth/*` tidak dibatasi.

---

## Konfigurasi

Seluruh konfigurasi lewat environment variable. Variabel wajib yang belum diisi dilaporkan
**sekaligus** saat startup, bukan satu per satu, sehingga tidak perlu restart berulang kali
untuk menemukan semuanya.

| Variabel | Default | Keterangan |
|---|---|---|
| `APP_PORT` | `8080` | Port HTTP |
| `APP_ENV` | `development` | `production` mengaktifkan Gin release mode |
| `LOG_LEVEL` | `info` | `debug`, `info`, `warn`, `error` |
| `APP_SHUTDOWN_TIMEOUT` | `10s` | Batas waktu graceful shutdown |
| `DB_HOST` | — | **Wajib** |
| `DB_PORT` | `5432` | |
| `DB_USER` | — | **Wajib** |
| `DB_PASSWORD` | — | **Wajib** |
| `DB_NAME` | — | **Wajib** |
| `DB_SSLMODE` | `disable` | |
| `DB_MAX_OPEN_CONNS` | `25` | |
| `DB_MAX_IDLE_CONNS` | `5` | Tidak boleh melebihi `DB_MAX_OPEN_CONNS` |
| `DB_CONN_MAX_LIFETIME` | `5m` | |
| `DB_LOCK_TIMEOUT` | `3s` | Batas tunggu row lock |
| `DB_IDLE_IN_TRANSACTION_TIMEOUT` | `10s` | Membunuh transaksi yang menggantung |
| `JWT_SECRET` | — | **Wajib**, minimal 32 karakter |
| `JWT_ACCESS_TOKEN_TTL` | `15m` | |
| `JWT_REFRESH_TOKEN_TTL` | `168h` | 7 hari |
| `IDEMPOTENCY_TTL` | `24h` | |
| `RATE_LIMIT_ENABLED` | `true` | `false` mematikan rate limiting |
| `RATE_LIMIT_CREATE_PER_MINUTE` | `30` | |
| `RATE_LIMIT_STANDARD_PER_MINUTE` | `120` | |
| `RATE_LIMIT_IDLE_TTL` | `10m` | Bucket user yang menganggur dibuang setelah ini |
| `CLEANUP_INTERVAL` | `1h` | Selang sapuan penghapusan baris kadaluarsa |
| `CLEANUP_TIMEOUT` | `30s` | Batas waktu satu kali sapuan |
| `AUDIT_BUFFER_SIZE` | `1000` | Kapasitas antrean audit |
| `AUDIT_WRITE_TIMEOUT` | `5s` | |
| `AUDIT_DRAIN_TIMEOUT` | `5s` | Batas mengosongkan antrean saat shutdown |

`DB_LOCK_TIMEOUT` dan `DB_IDLE_IN_TRANSACTION_TIMEOUT` dipasang sebagai parameter koneksi,
sehingga berlaku untuk seluruh session tanpa perlu diset ulang per query.

---

## Schema Database

Lima tabel, satu file migration per tabel di `migrations/`.

### `users`

| Kolom | Tipe | Keterangan |
|---|---|---|
| `id` | `UUID` PK | `uuidv7()` |
| `username` | `VARCHAR(50)` | `UNIQUE` |
| `password_hash` | `VARCHAR(255)` | bcrypt cost 10 |
| `role` | `user_role` | enum `operator` / `admin` / `superadmin` |
| `created_at`, `updated_at` | `TIMESTAMPTZ` | |

### `refresh_tokens`

| Kolom | Tipe | Keterangan |
|---|---|---|
| `id` | `UUID` PK | |
| `user_id` | `UUID` FK → `users` | `ON DELETE CASCADE` |
| `token_hash` | `VARCHAR(64)` | `UNIQUE`, SHA-256 hex — token asli tidak pernah disimpan |
| `family_id` | `UUID` | Tetap sama sepanjang rantai rotasi satu sesi login |
| `expires_at`, `revoked_at`, `created_at` | `TIMESTAMPTZ` | |

Index: `UNIQUE(token_hash)` melayani lookup saat refresh, partial index
`(family_id) WHERE revoked_at IS NULL` melayani pencabutan satu rantai sekaligus, dan
`(expires_at)` melayani sapuan penghapusan berkala.

### `disbursements`

| Kolom | Tipe | Keterangan |
|---|---|---|
| `id` | `UUID` PK | |
| `recipient_name` | `VARCHAR(150)` | |
| `account_number` | `VARCHAR(34)` | |
| `bank_code` | `VARCHAR(20)` | |
| `amount` | `BIGINT` | Rupiah penuh — **tidak pernah floating point** |
| `admin_fee` | `BIGINT` | |
| `note` | `TEXT` | Alasan pengaju, tidak berubah setelah dibuat |
| `admin_note` | `TEXT` | Catatan reviewer, hanya ditulis lewat `PATCH /status` |
| `status` | `disbursement_status` | enum |
| `created_by`, `approved_by` | `UUID` FK → `users` | `ON DELETE RESTRICT` |
| `created_at`, `updated_at`, `deleted_at` | `TIMESTAMPTZ` | |

Constraint:

- `amount >= 10000` — aturan bisnis yang juga ditegakkan database, bukan hanya di service
- `admin_fee >= 0`
- `deleted_at IS NULL OR status = 'PENDING'` — hanya disbursement `PENDING` yang boleh
  dihapus, ditegakkan secara struktural

Formula `admin_fee` sengaja **tidak** dijadikan constraint. Tarif bisa berubah, dan baris
lama harus tetap valid dengan tarif yang berlaku saat dibuat.

Seluruh index bersifat partial `WHERE deleted_at IS NULL`, sehingga query aktif tidak pernah
menelusuri baris yang sudah dihapus:

| Index | Melayani |
|---|---|
| `(created_at DESC, id DESC)` | Listing default dan filter tanggal |
| `(amount DESC, id DESC)` | `sort_by=amount` |
| `(status, created_at DESC, id DESC)` | Filter status yang selektif |
| `GIN (recipient_name gin_trgm_ops)` | `search` dengan `ILIKE '%...%'` |

Trigram index diperlukan karena B-tree tidak bisa melayani pola dengan wildcard di depan.
Pada pengujian dengan 50 ribu baris, planner memilihnya untuk kata kunci selektif dan untuk
`COUNT(*)` pagination; untuk kata kunci umum planner lebih memilih index `created_at` karena
bisa berhenti lebih awal setelah `LIMIT`.

Kolom `id` dipakai sebagai tie-breaker pengurutan. Karena `uuidv7()` bersifat time-ordered,
tie-breaker itu konsisten dengan urutan pembuatan.

### `idempotency_keys`

| Kolom | Tipe | Keterangan |
|---|---|---|
| `idempotency_key` | `UUID` PK | Key dari client, dipakai langsung sebagai primary key |
| `request_hash` | `VARCHAR(64)` | SHA-256 dari body request |
| `response_status` | `SMALLINT` | |
| `response_body` | `JSON` | |
| `created_at`, `expires_at` | `TIMESTAMPTZ` | |

Primary key-nya adalah key itu sendiri. Tabel ini hanya teridentifikasi oleh satu nilai,
sehingga menambahkan surrogate `id` berarti dua unique index untuk satu identitas. Tipenya
`UUID` (16 byte) dan bukan teks (37 byte), karena handler sudah memastikan formatnya —
sekaligus membuat aturan itu terbaca langsung dari schema.

### `audit_logs`

| Kolom | Tipe | Keterangan |
|---|---|---|
| `id` | `UUID` PK | |
| `entity_id` | `UUID` | **Tanpa** foreign key — disengaja |
| `action` | `audit_action` | enum `created` / `status_changed` / `deleted` |
| `actor` | `VARCHAR(50)` | Username, sengaja didenormalisasi |
| `actor_id` | `UUID` | |
| `before`, `after` | `JSONB` | |
| `created_at` | `TIMESTAMPTZ` | Waktu perubahan terjadi, bukan waktu baris ditulis |

Tidak adanya foreign key ke `disbursements` disengaja: jejak audit harus tetap ada meski
yang dicatatnya lenyap, dan pengecekan FK akan menambah contention pada jalur tulis yang
justru ingin dijaga ringan.

Index: `(entity_id, created_at DESC)`, `(action, created_at DESC)`, `(created_at DESC)`.

---

## Bagaimana Service Ini Dibangun

### Struktur kode

```
cmd/                 wiring, graceful shutdown
internal/config      env → struct, semua masalah dilaporkan sekaligus
internal/handler     bind + validasi DTO → panggil service → map ke HTTP
internal/service     seluruh aturan bisnis
internal/repository  hanya SQL, mengembalikan domain error
internal/model       tipe domain
internal/middleware  request_id, access log, recovery, auth, RBAC, rate limit
internal/apperr      tipe error yang membawa status HTTP-nya sendiri
internal/response    envelope response
internal/reqctx      nilai yang menempel pada request context
internal/logger      setup slog
```

Handler tidak memuat aturan bisnis — tugasnya membaca request, memanggil service, dan
menerjemahkan error menjadi HTTP. Repository hanya berisi SQL dan mengembalikan error
domain seperti `ErrNotFound`, sehingga service yang memutuskan artinya.

`apperr` dan `response` sengaja dipisah meski terlihat satu urusan: `response` mengimpor
Gin, sedangkan `apperr` dipakai service — menggabungkannya akan menyeret Gin ke seluruh
service layer.

### Transaksi

Operasi yang butuh transaksi memakai `WithTx`, yang menerima closure dan menangani
`BEGIN`/`COMMIT`/`ROLLBACK` sendiri:

```go
err := transactions.WithTx(ctx, func(q repository.Queryer) error { ... })
```

Closure-nya menerima `Queryer`, bukan `*sql.Tx`, sehingga service secara teknis tidak bisa
memanggil `Commit` atau `Rollback` sendiri. Panic di dalamnya di-rollback lalu di-panic
ulang — tanpa itu, satu panic akan meninggalkan transaksi terbuka yang menahan row lock
sampai `idle_in_transaction_session_timeout` membereskannya.

### Structured logging

Log berformat JSON dengan `log/slog`. Setiap baris membawa `request_id`, dan `user` bila
request-nya terautentikasi:

```json
{"timestamp":"2026-06-12T08:00:00Z","level":"INFO","msg":"request completed",
 "method":"PATCH","path":"/disbursements/019f.../status","status_code":200,
 "latency_ms":42,"request_id":"550e8400-...","user":"admin"}
```

Propagasinya tidak dilakukan dengan mengoper logger antar layer, melainkan lewat
`slog.Handler` yang membaca `request_id` dan `user` dari `context` setiap kali sebuah record
ditulis. Efeknya, memanggil `slog.InfoContext(ctx, ...)` dari layer mana pun sudah cukup —
termasuk dari goroutine audit worker.

**Konsekuensinya, varian `*Context` wajib dipakai.** `slog.Info(...)` tetap ter-compile
tetapi kehilangan `request_id`.

Setiap error dicatat tepat di titik terjadinya, bukan dibungkus helper, agar field `source`
menunjuk ke baris yang sebenarnya.

### Worker latar

Dua goroutine berjalan di samping HTTP server:

**Audit writer** menerima entri lewat buffered channel dan menulisnya di luar transaksi
utama. `Submit` tidak pernah memblokir; bila antrean penuh, entri dibuang dan dicatat
sebagai error. Saat shutdown, HTTP server dihentikan lebih dulu, baru antrean dikosongkan —
urutan itu yang membuat pengosongan aman tanpa perlu mengunci apa pun.

Worker memakai `context.WithoutCancel`, sehingga context request tetap membawa `request_id`
tanpa ikut ter-cancel saat handler selesai. Kegagalan penulisan audit karena itu masih bisa
ditelusuri ke request yang memicunya, meski response-nya sudah lama terkirim.

**Cleanup worker** menghapus baris kadaluarsa dari `idempotency_keys` dan `refresh_tokens`,
sekali saat startup lalu tiap `CLEANUP_INTERVAL`. Sapuan saat startup penting: service yang
restart lebih sering daripada intervalnya tetap membersihkan sisa sebelumnya.

Yang dihapus hanya baris yang sudah melewati `expires_at`. **Refresh token yang sudah
di-revoke tapi belum kadaluarsa sengaja dipertahankan** — baris itulah yang dibaca deteksi
penggunaan ulang, dan menghapusnya akan mengubah replay token curian menjadi sekadar "token
tidak ditemukan".

---

## Catatan Keputusan Teknis

### Kenapa `database/sql`, bukan ORM

Dua mekanisme paling kritis di service ini adalah satu `SELECT ... FOR UPDATE` dan satu
`INSERT ... ON CONFLICT`. Keduanya ditulis apa adanya di repository, sehingga siapa pun yang
membaca kode bisa memverifikasi perilaku concurrency-nya tanpa mempercayai layer generator.

Driver-nya `pgx/v5` lewat adapter `stdlib`, bukan `lib/pq` yang sudah maintenance mode. Yang
membuat perbedaan: `pgx` memberi tipe native (`uuid`, `json`, `timestamptz`) dan error
ber-SQLSTATE, sehingga penanganan error tidak perlu mencocokkan teks pesan.

### Kenapa state idempotency di PostgreSQL, bukan Redis

Redis sempat dipertimbangkan karena TTL-nya gratis dan lookup-nya cepat, tetapi tidak bisa
ikut dalam transaksi database. Konsekuensinya ada dua sistem yang bisa tidak sepakat soal
apakah disbursement benar-benar terbuat.

Lebih menentukan lagi: Redis tidak durable secara default. Eviction karena `maxmemory` atau
restart bisa menghilangkan key **lebih cepat** daripada TTL-nya — dan key yang paling
mungkin hilang justru yang paling baru, yaitu yang sebentar lagi akan di-retry. Hasilnya
pencairan ganda, tanpa error apa pun.

Di PostgreSQL, baris idempotency key dan disbursement commit dalam satu transaksi yang sama,
jadi tidak ada celah di mana salah satu ada tanpa yang lain.

### Kenapa `response_body` bertipe `JSON`, bukan `JSONB`

`JSONB` menormalisasi urutan key saat menyimpan, sehingga response hasil replay secara nilai
sama tetapi tidak byte-identical dengan aslinya. Tipe `JSON` menyimpan teks apa adanya.
Karena kolom ini tidak pernah di-query isinya, keunggulan `JSONB` tidak relevan di sini.

### Kenapa `request_hash` disimpan

Tanpa itu, client yang mengirim key sama dengan `amount` berbeda akan menerima response
sukses milik request pertama, dan mengira pencairan keduanya berhasil — kehilangan data yang
sunyi, di endpoint yang memindahkan uang. Kasus ini dikembalikan `409`.

### Kenapa pessimistic locking untuk perubahan status

Baris tersebut memang harus dibaca lebih dulu untuk mengisi `before` pada audit log dan untuk
membedakan `404` dari `409`, jadi pembacaannya bukan biaya tambahan. Lock yang eksplisit juga
lebih mudah diverifikasi saat review dibanding lock implisit.

Lock diambil **hanya berdasarkan `id`**, bukan `id AND status = 'PENDING'`. Bila status ikut
masuk ke `WHERE`, request yang kalah balapan akan mendapat nol baris — tidak bisa dibedakan
dari "data tidak ada" — sehingga pesan errornya menjadi kabur.

`UPDATE`-nya tetap membawa `AND status = 'PENDING'` sebagai jaring pengaman, sehingga
seandainya suatu saat ada jalur kode baru yang lupa mengambil lock, race tetap tidak terjadi.

### Kenapa audit log ditulis asynchronous

Audit tidak boleh menggagalkan operasi utama. Karena itu transactional outbox **tidak**
dipakai — outbox membuat penulisan audit atomik dengan disbursement, sehingga audit yang
gagal akan me-rollback disbursement, persis kebalikan dari yang diinginkan.

Konsekuensi yang diterima: crash mendadak dapat menghilangkan entri yang masih di antrean.
Ini pertukaran langsung antara ketersediaan dan kelengkapan audit.

### Kenapa refresh token dirotasi

Rotasi tanpa deteksi penggunaan ulang hampir tidak berguna: penyerang yang sempat refresh
lebih dulu akan memegang sesi selamanya, sementara pemilik asli hanya ter-logout tanpa tahu
sebabnya. Karena itu keduanya dipakai bersama, atau tidak sama sekali. Rinciannya di
[ARCHITECTURE.md](./ARCHITECTURE.md).

### Kenapa rate limit memakai token bucket

Fixed window punya masalah batas periode: 30 request di detik terakhir satu menit ditambah
30 request di detik pertama menit berikutnya menghasilkan 60 request yang praktis bersamaan.
Token bucket tidak punya celah itu.

Reservasi yang ditolak selalu di-`Cancel()`, sehingga request yang sudah ditolak tidak ikut
menghabiskan token dan mendorong waktu tunggunya semakin jauh.

### Kenapa spesifikasi OpenAPI ditulis manual

Generator berbasis anotasi menuntut belasan baris komentar di atas tiap handler, dan itu
melawan gaya kode di sini yang sengaja dijaga bebas komentar. Konsekuensinya
[`api-specification/openapi.yaml`](./api-specification/openapi.yaml) perlu ikut diperbarui saat endpoint berubah.

---

## Catatan Operasional

- **Access token tidak bisa dicabut seketika.** Logout hanya membatalkan refresh token;
  access token yang sudah terbit tetap berlaku sampai 15 menit. Mematikannya seketika
  menuntut pengecekan daftar pencabutan di setiap request, yang membuat access token menjadi
  stateful.
- **Rate limit bersifat per instance.** State-nya in-memory, jadi dua replika berarti batas
  efektifnya dua kali lipat. Untuk multi-instance, penghitungnya perlu dipindah ke Redis.
- **`/auth/login` tidak dibatasi rate limit.** Batasnya dihitung per user, sementara login
  belum punya user. Bila brute force menjadi perhatian, batas berbasis IP perlu ditambahkan
  khusus untuk grup itu.
- **Entri audit bisa hilang saat crash**, sebagai konsekuensi penulisan asynchronous.
- **Refresh bersamaan mematikan sesi**, dan logout juga terbaca sebagai penggunaan ulang.
  Keduanya tidak berbahaya, tetapi berarti peringatan reuse bukan sinyal pencurian yang
  murni.
- **Satu kegagalan di level database membatalkan seluruh batch.** Kegagalan validasi tetap
  dilaporkan per item; hanya kegagalan database yang bersifat semua-atau-tidak.
- **Batch memakai satu token rate limit**, berapa pun jumlah itemnya. 30 batch berisi 100
  item masih lolos batas meski menghasilkan 3000 disbursement.
- **Pagination memakai offset.** Untuk data yang jauh lebih besar, keyset pagination lebih
  tepat, tetapi format `meta` mengharuskan `total` dan `total_pages`.
- **Butuh PostgreSQL 18.** `uuidv7()` baru tersedia di core sejak versi itu.

---

## Pengembangan

```bash
go test ./...
go vet ./...
```

Unit test difokuskan pada logika yang keputusannya bisa salah secara diam-diam:

- Perhitungan `admin_fee` di sekitar batas 5.000.000, termasuk tepat di nilai batasnya
- Validasi perubahan status dan penghapusan — mana yang `409`, mana yang `404`
- Penyelesaian idempotency: replay byte-identical, penolakan body berbeda, dan record yang
  commit tanpa response
- Sensitivitas `request_hash` terhadap perubahan payload, termasuk pada batch
- Rate limiter: burst, `Retry-After`, isolasi antar user, dan pembuangan bucket menganggur

Logika keputusan sengaja diekstrak menjadi fungsi murni agar bisa diuji tanpa database dan
tanpa mocking framework. Jalur yang menyentuh database diverifikasi lewat pengujian manual
terhadap PostgreSQL sungguhan, termasuk skenario concurrent.
