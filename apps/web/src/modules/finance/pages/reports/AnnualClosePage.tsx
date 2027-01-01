import { useId, useState } from "react";
import type { FormEvent } from "react";
import { Link } from "react-router-dom";
import { FileSpreadsheet } from "lucide-react";
import { Button, FormField, SectionCard, SelectInput } from "@/shared/components/ui";
import { Toolbar } from "@/shared/components/patterns";
import { Notice } from "@/shared/components/feedback/notice";
import { formatDate, todayWIB } from "@/shared/lib/format";
import { formatApiError } from "@/shared/services/http-client";
import { toast } from "@/shared/stores/toast.store";
import { useAuthStore } from "@/modules/auth/stores/auth.store";
import { ROUTE_PATHS } from "@/app/routes/route-paths";
import { financeReportsService } from "@/modules/finance/services/reports.service";
import { defaultClosingYear, defaultYearMonth, yearOptions } from "@/modules/finance/lib/report-periods";
import { BranchScopeSelect } from "@/modules/finance/components/BranchScopeSelect";
import { ReportShell } from "@/modules/finance/components/ReportShell";

/** Isi berkas, urut sesuai tab di Excel. */
const SHEETS: { name: string; about: string }[] = [
  { name: "Ringkasan", about: "Laba, kas, dan aset setahun, grafik, serta pemeriksaan apakah semua lembar cocok" },
  { name: "Neraca Saldo", about: "Saldo awal, debit, kredit, dan saldo akhir semua akun" },
  { name: "Laba Rugi Bulanan", about: "Pendapatan, HPP, dan beban per akun dari Januari sampai Desember" },
  { name: "Analisis Beban", about: "Beban dari yang terbesar, bulan tertingginya, dan 25 transaksi terbesar" },
  { name: "Neraca", about: "Aset, kewajiban, dan modal dibanding akhir tahun sebelumnya" },
  { name: "Piutang & Hutang", about: "Umur tagihan dan sisa per pelanggan atau pemasok" },
  { name: "Persediaan", about: "Jumlah dan nilai stok per produk pada akhir tahun" },
  { name: "Buku Besar", about: "Semua baris jurnal setahun, bisa difilter per akun" },
];

/** Yang mengubah angka tahun itu, jadi sebaiknya selesai sebelum berkas dipakai. */
const PREPARATIONS: { label: string; about: string; to: string; perm: string }[] = [
  { label: "Jurnal semua dokumen", about: "Dokumen yang belum dijurnal tidak ikut terhitung.", to: ROUTE_PATHS.financePosting, perm: "finance.posting.view" },
  { label: "Catat penyusutan dan penyesuaian", about: "Sistem tidak membuat jurnal ini secara otomatis.", to: ROUTE_PATHS.financeJournalNew, perm: "finance.manage" },
  { label: "Periksa stok awal", about: "Stok yang belum diopname membuat nilai persediaan meleset.", to: ROUTE_PATHS.dataHealth, perm: "dashboard.alerts.view_all" },
  { label: "Tutup semua bulan", about: "Setelah ditutup, angka tahun itu tidak berubah lagi.", to: ROUTE_PATHS.financePeriods, perm: "finance.manage" },
];

export default function AnnualClosePage() {
  const yearId = useId();
  const can = useAuthStore((s) => s.can);
  const [year, setYear] = useState(defaultClosingYear());
  const [branch, setBranch] = useState("");
  const [downloading, setDownloading] = useState(false);
  const running = year === defaultYearMonth().year;
  const preparations = PREPARATIONS.filter((p) => can(p.perm));

  async function download(e: FormEvent<HTMLFormElement>) {
    e.preventDefault();
    setDownloading(true);
    try {
      await financeReportsService.downloadAnnualClose(year, branch);
      toast.success("Excel Tutup Tahunan diunduh");
    } catch (err) {
      toast.danger("Gagal mengunduh Excel", formatApiError(err));
    } finally {
      setDownloading(false);
    }
  }

  return (
    <ReportShell title="Tutup Tahunan" description="Satu berkas Excel berisi pembukuan setahun untuk analisis dan tutup buku.">
      <form onSubmit={(e) => void download(e)}>
        <Toolbar
          primary={
            <>
              <FormField label="Tahun" htmlFor={yearId}>
                <SelectInput id={yearId} value={year} onChange={(e) => setYear(Number(e.target.value))}>
                  {yearOptions().map((y) => (
                    <option key={y} value={y}>
                      {y}
                    </option>
                  ))}
                </SelectInput>
              </FormField>
              <BranchScopeSelect value={branch} onChange={setBranch} />
              <Button type="submit" loading={downloading}>
                <FileSpreadsheet aria-hidden /> Unduh Excel
              </Button>
            </>
          }
        />
      </form>

      {running && (
        <Notice tone="warning" title={`Tahun ${year} belum berakhir`}>
          Angka dihitung sampai {formatDate(todayWIB())} dan berkasnya ditandai sementara.
        </Notice>
      )}

      <div className="grid items-start gap-4 lg:grid-cols-5">
        <SectionCard className="lg:col-span-3" flush title="Isi berkas" description="Delapan lembar dalam satu berkas.">
          <dl className="divide-y divide-border">
            {SHEETS.map((s) => (
              <div key={s.name} className="grid gap-x-4 gap-y-0.5 px-5 py-3 sm:grid-cols-[11rem_1fr]">
                <dt className="text-sm font-medium text-foreground">{s.name}</dt>
                <dd className="text-sm text-muted-foreground">{s.about}</dd>
              </div>
            ))}
          </dl>
        </SectionCard>

        {preparations.length > 0 && (
          <SectionCard className="lg:col-span-2" flush title="Sebelum diunduh" description="Supaya angkanya lengkap dan tidak berubah lagi.">
            <ul className="divide-y divide-border">
              {preparations.map((p) => (
                <li key={p.to} className="px-5 py-3">
                  <Link to={p.to} className="inline-block py-1 text-sm font-medium text-primary hover:underline">
                    {p.label}
                  </Link>
                  <p className="text-sm text-muted-foreground">{p.about}</p>
                </li>
              ))}
            </ul>
          </SectionCard>
        )}
      </div>
    </ReportShell>
  );
}
