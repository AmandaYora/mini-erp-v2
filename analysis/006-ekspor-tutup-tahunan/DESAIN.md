# Brief desain — Excel Tutup Tahunan

**Subjek:** buku satu tahun. **Audiens:** pemilik dan akuntan, di Excel desktop; kadang pratinjau di HP.
**Tugas utama:** dalam beberapa detik tahu laba, beban terbesar, dan apakah angkanya sudah cocok.

## Temuan riset → keputusan (diakses 2027-01-01)

| Temuan | Keputusan |
|---|---|
| KPI di atas lembar laporan; data mentah terpisah ([CleanChart](https://www.cleanchart.app/blog/financial-report-excel-template)) | Ringkasan dibuka dengan 6 KPI; Buku Besar jadi lembar data terakhir |
| Total tiap skedul harus cocok ke neraca saldo ([OCTA](https://weareocta.com/resources/templates/audit-lead-schedule-template/)); indeks bertaut ([a3solutions](https://a3solutions.com/blog/year-end-close-checklist/)) | Tabel "Pemeriksaan" + "Daftar isi" bertaut di Ringkasan |
| Konvensi format konsisten dan dijelaskan di dalam berkas ([20 prinsip ICAEW](https://www.cornerstoneresults.com/wp-content/uploads/2018/06/20-Principles-for-Good-Spreadsheet-Practice.pdf), [FAST](https://fast-standard.org/wp-content/uploads/2019/10/FAST-Standard-02c-July-2019.pdf)) | Satu set gaya untuk semua lembar; kunci baca di Ringkasan |
| Hindari sel gabungan, beri judul di A1, nama lembar jelas, kontras ≥ 4,5:1 ([Microsoft](https://support.microsoft.com/en-us/accessibility/excel/accessibility-best-practices-with-excel-spreadsheets), [Canada.ca](https://a11y.canada.ca/en/accessible-excel-workbooks-in-microsoft-365/)) | Tanpa sel gabungan; A1 = judul; status selalu teks, bukan warna saja |

## Arah

Tenang seperti laporan cetak yang rapi, bukan dasbor ramai. **Ciri khas:** tabel pemeriksaan silang yang membuktikan
angka antarlembar cocok. Selebihnya: garis tipis, ruang kosong, satu warna utama.

- **Warna** (dari token aplikasi): navy `#1E3A5F` (judul, kepala tabel), teks `#121824`, sekunder `#5C6470`, garis
  `#E0E3E8`, latar total `#E8F1FC`, grafik `#355E95` + `#1AA598` (lolos uji buta warna), hijau/kuning hanya untuk status.
- **Huruf:** Calibri (ada di Windows dan Mac). Judul 18, KPI 16, isi 10.
- **Angka:** rupiah utuh, negatif dalam kurung, nol ditulis "–" (sama dengan aplikasi).
- **Grafik:** omzet & laba bersih per bulan; beban terbesar. Gradasi satu warna pada sel bulan (bukan sparkline: excelize 2.9.0 membuangnya pada lembar streaming).
- **Tata letak:** kepala tabel dibekukan, garis kisi mati, A4 mendatar pas satu halaman lebar, nomor halaman.

## Lembar

Ringkasan · Neraca Saldo · Laba Rugi Bulanan · Analisis Beban · Neraca · Piutang & Hutang · Persediaan · Buku Besar

## Halaman web

Berpola: meniru laporan keuangan lain (`ReportShell` + `ReportToolbar`), tab "Tutup Tahunan".
