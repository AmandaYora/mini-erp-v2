# ADR-0028: Sesi tahan respons refresh yang hilang, dan akhir sesi tanpa loop logout

## Status
Accepted (2026-11-24). Keluhan pengguna 2026-11-24: "auto logout dan tidak bisa login kembali". Merevisi
perilaku grace rotasi refresh token dari F1-10 / A-21 (`docs/plan/menuju-pengganti-production`).

## Context
Bukti dari log dan `user_sessions` produksi:

- **Respons rotasi hilang → semua sesi dicabut (23 Nov, SF).** `POST /auth/refresh` butuh 16 dtk, padahal klien
  memutus setelah 15 dtk. Server sudah memutar token (`rotated_at` = awal request), lalu menjawab 500, sehingga klien
  tetap memegang token lama. Selama 30 dtk grace, server menjawab token lama dengan `refresh_raced`. Klien lalu
  mengulang request dengan access token basi dan gagal lagi. Setelah grace lewat, server menganggapnya replay dan
  mencabut **semua** sesi pengguna di semua perangkat.
- **Loop logout (16.956 × `POST /auth/logout` 401 dalam 72 jam).** Setelah refresh ditolak, handler sesi-habis
  memanggil `logout()`. Request `POST /auth/logout` tanpa token dijawab 401, interceptor menganggapnya sesi habis lagi,
  lalu `logout()` jalan lagi tanpa henti. Loop ini tetap jalan di halaman login. Setelah login berhasil, iterasi
  berikutnya membawa token **baru** dan mencabutnya, sehingga pengguna "tidak bisa login kembali".
- **Batas absolut 30 hari (24 Nov, vioniyoora).** Sesi dari 25 Okt habis tepat waktu (OQ-A02, tetap). Pengguna yang
  terakhir mengetik sandi 30 hari lalu sering sudah lupa sandinya. Pesan "Sesi berakhir" untuk kredensial salah
  membuatnya tampak seperti gangguan server.
- Penyebab 500 tidak pernah tercatat: `apperror.Internal` menyimpan `Err`, tetapi tidak ada yang menulisnya ke log.

## Decision
1. **Token sebelumnya yang dipakai lagi di dalam `RefreshReuseGrace` (30 dtk) memutar sesi lagi** dan mengirim
   pasangan baru, tidak lagi menjawab `refresh_raced`. CAS memakai hash token yang *sekarang* berlaku. Semua
   pemeriksaan lain tetap berlaku: kedaluwarsa, batas absolut, user aktif, dan peran. `refresh_raced` hanya untuk
   CAS yang kalah dari request yang masih berjalan. Di luar grace, perilakunya tetap: replay = cabut semua sesi
   pengguna.
2. **Rotasi di DB dilepas dari pembatalan request** (`context.WithoutCancel`). Klien yang menyerah di tengah
   statement tidak lagi meninggalkan rotasi yang sudah di-commit tetapi dilaporkan sebagai 500.
3. **Klien mengulang refresh sekali, segera (1,5 dtk)**, saat refresh tak terjangkau (timeout/5xx/jaringan) atau
   mendapat `refresh_raced` tanpa pasangan baru di storage. Ulangan itu jatuh di dalam grace. Penolakan eksplisit
   (400/401/403) tidak diulang.
4. **Akhir sesi di klien:**
   - 401 dari `/auth/logout` tidak pernah dianggap sesi habis.
   - Handler sesi-habis hanya membersihkan sesi lokal (`endSession`), tanpa memanggil server.
   - `logout()` memanggil server hanya bila ada access token.
   - 401 untuk request yang membawa token lama, sementara storage sudah berisi token lain (login baru atau refresh tab
     lain), diulang dengan token sekarang dan tidak mengakhiri sesi.
   - 401 tanpa token sama sekali ditolak apa adanya.
5. **Penyebab error internal ditulis ke baris log request** (`"error"`, bersama `request_id`) lewat
   `response.CauseRecorder`, dan tidak pernah ke body respons.
6. **Login yang ditolak** menjawab "Nama pengguna/email atau kata sandi salah". Kalimatnya sama untuk semua penyebab,
   jadi tetap tidak membocorkan apakah usernamenya ada. Akun tanpa peran (sandi benar) menjawab "Akun belum memiliki
   peran, hubungi administrator".

## Consequences
- Sesi bertahan dari respons refresh yang hilang karena timeout, 500, atau sinyal HP, selama klien mengulang dalam
  30 dtk. Ulangan otomatis (keputusan 3) memastikan hal itu tanpa menunggu klik pengguna.
- Jendela keamanan: token sebelumnya yang dicuri dan dipakai dalam 30 dtk setelah rotasi kini mendapat pasangan
  baru, padahal dulu hanya `refresh_raced`. Jendela ini sama seperti "reuse interval" pada penyedia identitas umum.
  Pemakai sah yang memegang token sekarang akan jatuh ke deteksi replay di luar grace, dan semua sesi dicabut.
- Dua tab tanpa Web Locks yang memutar bersamaan bisa sama-sama sukses. Storage berisi pasangan yang ditulis
  terakhir, dan keduanya tetap sah di dalam grace.
- Batas absolut 30 hari tidak berubah: tetap login ulang sebulan sekali. Pengguna yang lupa sandi direset admin
  lewat halaman Pengguna.
- Respons hilang lalu perangkat langsung tidur lebih dari 30 dtk sebelum mengulang tetap berakhir sebagai replay.
  Ini diterima demi deteksi pencurian token.
