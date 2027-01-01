# Analisis 006 — Ekspor Excel Tutup Tahunan

**Tanggal:** 2027-01-01 · **Pemicu:** pengguna butuh satu berkas Excel untuk analisis tutup tahunan (beban terbesar,
debit/kredit semua akun, dan data pendukungnya) · **Brief desain:** [DESAIN.md](DESAIN.md) ·
**Alur:** [flow.mmd](flow.mmd), [sequence.mmd](sequence.mmd)

## 1. Yang sudah ada dan celahnya

| Kebutuhan | Keadaan sekarang | Celah |
|---|---|---|
| Laba rugi, neraca, buku besar | Paket pajak (`/finance/export/tax-package`, `.xlsx`) | Tanpa rincian per bulan; tampilan polos; **buku besar maks. 60.000 baris** |
| Beban terbesar | Laba Rugi (CSV), urut kode akun | Tanpa peringkat, persentase, sebaran bulanan, transaksi terbesar |
| Neraca saldo | Mutasi debit/kredit per bulan | Tanpa saldo awal dan saldo akhir setahun |
| Piutang & hutang | Layar + CSV per tanggal | Terpisah dari berkas lain |
| Persediaan | Posisi **saat ini** saja | Tidak bisa per 31 Desember |

## 2. Temuan dari data (salinan lokal `minierp_qa`, hanya baca)

1. **±35.000 baris jurnal per bulan**, jadi setahun ±415.000 baris. Paket pajak setahun pasti ditolak (batas 60.000).
   Buku besar harus dibaca dan ditulis **per baris** (streaming), bukan dimuat ke memori. Batas lembar Excel 1.048.576.
2. **Tidak ada jurnal penutup tahunan.** Saldo akun pendapatan/beban terus menumpuk lintas tahun, dan "Laba ditahan" di
   neraca adalah laba seumur hidup. Neraca saldo tahunan yang benar memulai akun laba rugi dari 0 dan memindahkan laba
   tahun-tahun sebelumnya ke Laba ditahan.
3. **Persediaan per tanggal bisa dihitung** dari `finance_inventory_cost_movements.moved_at` (UTC; tidak ada yang kosong
   dari 39.072 baris). Perbandingan dengan akun Persediaan:

   | Per tanggal | Kartu stok | Akun Persediaan | Selisih |
   |---|---:|---:|---:|
   | 31 Jul 2026 | 282.577.719.539 | 282.577.166.243 | −553.296 |
   | 31 Agu 2026 | 284.125.450.814 | 284.639.718.368 | 514.267.554 |
   | 30 Sep 2026 | 285.273.054.273 | 285.784.210.984 | 511.156.711 |
   | 25 Okt 2026 | 283.263.123.827 | 283.264.058.918 | 935.091 |

   Selisih di tengah jalan lalu hilang lagi: ciri beda **tanggal** antara gerak barang dan jurnalnya, bukan nilai yang
   hilang. Laporan harus **menampilkan** selisih ini, tidak menyembunyikannya.
4. Pembukuan dimulai 1 Juli 2026 (ADR-0018 D9), jadi kolom Januari–Juni 2026 kosong. Berkas harus mengatakannya.
5. **Stok awal bukan stok fisik.** Seluruh 4.543 baris stok awal berisi qty persis 100 (Rp304,5 M). Per 25 Oktober 2026 masih
   ada 2.154 produk senilai Rp232,7 M yang belum pernah diopname, sementara omzet ±Rp2,7 M per bulan. Total aset dan modal di
   neraca ikut meleset. Berkas menampilkannya di Pemeriksaan (alert `inventory.opening_unverified`).

## 3. Keputusan

| # | Keputusan | Alasan |
|---|---|---|
| K1 | Endpoint baru `GET /finance/export/annual-close?year=&branch=`, izin `finance.report.view` (semua cabang: `finance.report.all_branches`) | Sama dengan Paket pajak; tujuan berkas berbeda, jadi Paket pajak tidak diubah |
| K2 | Semua angka dari fungsi laporan yang sudah ada (`profitLoss`, `footings`, `partyBalances`, `AgingDocuments`) | Angka di berkas tidak boleh berbeda dari layar |
| K3 | Akun laba rugi mulai dari 0 tiap 1 Januari; laba tahun lalu = baris "Laba ditahan", laba tahun ini terpisah | Temuan 2 |
| K4 | Buku besar: satu baris per baris jurnal, kolom akun di tiap baris, maks. 1.000.000 baris, streaming | Bisa difilter dan di-pivot; temuan 1 |
| K5 | Lembar Ringkasan memuat **pemeriksaan silang** antarlembar dengan status | Praktik kertas kerja: tiap skedul harus cocok ke neraca saldo |
| K6 | Total ditulis sebagai rumus **beserta** nilai hitungan server | Bisa ditelusuri akuntan, dan tetap terbaca di pratinjau HP/WhatsApp |
| K7 | Tahun berjalan boleh diunduh, dihitung sampai hari ini dan ditandai **sementara**; tahun depan ditolak | Berguna untuk persiapan, tidak menyesatkan |
| K8 | HPP dipisahkan dari beban usaha | Sama dengan Laba Rugi; HPP ±97 % dari seluruh beban dan akan menutupi yang lain |
| K9 | Tanpa tabel/migrasi baru | Semua data sudah ada |

## 4. Di luar cakupan

Jurnal penutup otomatis, penyusutan aset otomatis, umur piutang per pihak (layar Piutang & Hutang sudah punya per dokumen),
dan PPN/rekonsiliasi fiskal (tetap di Paket pajak).

## 5. Risiko

| Risiko | Penanganan |
|---|---|
| Unduhan lama untuk setahun penuh | Streaming, slot ekspor bersama (`tableexport.Acquire`), batas tulis 120 dtk, batas waktu klien dinaikkan |
| Posting baru saat berkas dibuat | Pemeriksaan silang menandai bila antarlembar tidak cocok |
| Interpretasi akuntansi (K3) | Ditulis di catatan berkas; mohon tinjauan akuntan |
