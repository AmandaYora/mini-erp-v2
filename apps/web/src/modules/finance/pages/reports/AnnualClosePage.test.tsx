import { cleanup, fireEvent, render, screen, waitFor } from "@testing-library/react";
import { MemoryRouter } from "react-router-dom";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { useAuthStore } from "@/modules/auth/stores/auth.store";

const downloadAnnualClose = vi.fn();
vi.mock("@/modules/finance/services/reports.service", () => ({
  financeReportsService: { downloadAnnualClose: (...a: unknown[]) => downloadAnnualClose(...a) },
}));
const success = vi.fn();
const danger = vi.fn();
vi.mock("@/shared/stores/toast.store", () => ({
  toast: { success: (...a: unknown[]) => success(...a), danger: (...a: unknown[]) => danger(...a) },
}));

import { defaultClosingYear, defaultYearMonth } from "@/modules/finance/lib/report-periods";
import AnnualClosePage from "@/modules/finance/pages/reports/AnnualClosePage";

function open(permissions = ["finance.report.view"]) {
  useAuthStore.setState({ permissions, ready: true });
  return render(
    <MemoryRouter>
      <AnnualClosePage />
    </MemoryRouter>,
  );
}

beforeEach(() => {
  for (const m of [downloadAnnualClose, success, danger]) m.mockReset();
  downloadAnnualClose.mockResolvedValue(undefined);
});
afterEach(cleanup);

describe("halaman Tutup Tahunan", () => {
  it("mengunduh tahun yang sedang ditutup untuk cabang aktif", async () => {
    open();
    fireEvent.click(screen.getByRole("button", { name: /unduh excel/i }));
    await waitFor(() => expect(success).toHaveBeenCalled());
    expect(downloadAnnualClose).toHaveBeenCalledWith(defaultClosingYear(), "");
  });

  it("menandai tahun berjalan sebagai sementara", () => {
    open();
    const { year } = defaultYearMonth();
    fireEvent.change(screen.getByLabelText("Tahun"), { target: { value: String(year) } });
    expect(screen.getByText(`Tahun ${year} belum berakhir`)).toBeTruthy();
    fireEvent.change(screen.getByLabelText("Tahun"), { target: { value: String(year - 1) } });
    expect(screen.queryByText(/belum berakhir/)).toBeNull();
  });

  it("menampilkan pesan server bila gagal", async () => {
    downloadAnnualClose.mockRejectedValue({ status: 409, message: "pilih satu cabang" });
    open();
    fireEvent.click(screen.getByRole("button", { name: /unduh excel/i }));
    await waitFor(() => expect(danger).toHaveBeenCalledWith("Gagal mengunduh Excel", "pilih satu cabang"));
  });

  it("hanya menautkan persiapan yang boleh dibuka", () => {
    open(["finance.report.view", "finance.posting.view"]);
    expect(screen.getByRole("link", { name: "Jurnal semua dokumen" })).toBeTruthy();
    expect(screen.queryByRole("link", { name: "Tutup semua bulan" })).toBeNull();
  });
});
