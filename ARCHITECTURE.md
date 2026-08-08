# 1.1 Idempotency

Untuk memastikan request `POST /disbursements` yang dikirim client tidak terjadi duplikasi, maka dapat dicegah dengan menambahkan header `Idempotency-Key`.  `Idempotency-Key` yang dikirim oleh client akan disimpan dalam table `idempotency_keys` pada postgresql. Postgresql dipilah karena dapat menyimpan `idempotency_key` secara durable jika service atau database melakukan restart.

`Idempotency-Key` disimpan sebagai `PRIMARY KEY` sehingga akan disimpan secara `UNIQUE`. `Idempotency-Key` akan diset `expires_at` pada 24 jam berikutnya. Sehingga dengan fetch `idempotency_key` `expires_at > now()` akan memastikan kita hanya melihat `idempotency_key` yang berumur kurang dari 24 jam. 

Table `idempotency_keys`  juga menyimpan hash request body dan raw response body. Jika request lain menggunakan `Idempotency-Keys` yang sama dalam 24 jam berikutnya, akan dilakukan pengecekan ke table untuk mengembalikkan response yang sama jika hash request body nya juga sama. Namun jika request yang dikirim berbeda dengan `Idempotency-Key` yang sama maka akan mengembalikan status error 409 (Conflict).

Untuk request yang dikirimkan secara bersamaan, lock mechanism berjalan dengan memanfaatkan sifat`UNIQUE` pada `PRIMARY KEY`. Pada saat terjadi conflict dalam `transaction` karena insert `Idempotency-Key` yang sama, connection yang mendapat `CONFLICT` akan menunggu hingga connection yang sukses selesai commit transaksi kemudian melanjutkan resolusi dari proses `ON CONFLICT`. 

```
INSERT ... 
ON CONFLICT (idempotency_key) DO UPDATE 
... 
WHERE expires_at < now()
RETURNING idempotency_key;
```

Ketika upsert query tersebut tidak mengembalikan `idempotency_key`, maka kita dapatkan `idempotency_key` yang sama telah digunakan dalam 24 jam terakhir, sehingga proses create disbursement tidak akan dilakukan dan hanya mengirimkan cache response.

`Idempotency-Keys`  yang telah melewati masa expire akan dihapus oleh worker yang berjalan setiap jam.

# 1.2 Concurrency & Locking

Pencegahan race condition pada proses disbursement dilakukan dengan pedekatan pessimistic locking. Proses disbursement adalah proses sensitif yang melibatkan perpindahan uang. Melakukan row locking pada database secara explicit menggunakan `SELECT ... FOR UPDATE` akan mempermudah review dan audit bahwa programmer telah melakukannya dengan benar. 

Ketika proses update status disbursement dilakukan, maka `SELECT ... FOR UPDATE` akan mengunci row. Hal ini akan membuat proses yang berjalan bersamaan akan dipaksa menunggu hingga proses `transaksi` selesai (COMMIT) untuk melakukan `SELECT ... FOR UPDATE` berikutnya. Sehingga proses concurrency aman dari race condition bukan hanya dari sifat default database postgres yang bersifat isolation (menjamin transaksi yang berjalan tidak saling mengganggu), tapi juga secara programatic.  
Sistem menjalankan row locking dan update di dalam transaksi sql dengan menjalankan 

```
BEGIN;
SELECT * FROM disbursements WHERE id = $1 FOR UPDATE;
UPDATE disbursements SET status = $2 WHERE id = $1 AND status = 'PENDING';
COMMIT;
```

trade off:

- Menjalankan 2 connection roundtrip lebih banyak untuk begin dan commit transaksi.
- Tetap melakukan verbose update dengan `WHERE status = 'PENDING';`  sebagai proteksi tambahan agar hanya mengupdate row dengan status `PENDING`;
- Memerlukan `lock_timeout` dan juga `idle_in_transaction_session_timeout` untuk membebaskan row lock yang stale atau idle selama rentang waktu tertentu dalam session transaksi.



# Refresh Token

Refresh token disimpan dalam table pada postgresql. Hal ini untuk menjamin bahwa refresh token dapat disimpan secara durable dan dapat diterlusuri penggunaannya. 

Refresh token yang telah digunakan akan langsung direvoke dan kemudian dibuatkan refresh token yang baru dengan masa expire diperbaharui selama 7 hari. Hal ini untuk mempermudah user yang masih melakukan aktivitas selama 7 hari terakhir agar tidak perlu login untuk setiap 7 hari berikutnya.

Setiap refresh token baru yang dikeluarkan akan mendapatkan `family_id` yang sama dengan refresh token sebelumnya. `family_id` digenerate pada saat user login. Jika request token yang telah di revoke digunakan kembali maka seluruh refresh token dengan `family_id` yang sama akan direvoke. Hal ini didasarkan pada asumsi refresh token telah dicuri kemudian pencuri tersebut telah menggunakan refresh token tersebut. Namun karena refresh token yang sama masih digunakan oleh user yang sesungguhnya, ketika user melakukan refresh token mendapati refresh token miliknya telah di revoke, maka diasumsikan yang telah menggunakannya terlebih dahulu adalah pencuri sehingga seluruh refresh token akan di revoke untuk mencegah pencuri terus mendapatkan refresh token yang baru.

Refresh token yang telah expire akan dihapus oleh worker yang berjalan setiap jam. Hal ini diperlukan karena user yang aktif menggunakan service ini akan terus menggenerate refresh token yang baru. Sehingga diperlukan mekanisme untuk menghapus refresh token lama yang sudah expire agar tidak membebani penyimpanan dengan data yang sudah tidak berguna.

trade off:

- Database round trip diperlukan untuk proses refresh token dimana penyimpanan in-memory dapat melakukannya dengan lebih cepat.
- Diperlukan worker untuk menghapus refresh token lama agar tidak memenuhi database.

