import { test, expect } from "@playwright/test";
import { call, today } from "../helpers/api";
import { readXlsx, sheetByName } from "../helpers/xlsx";
import { loginAs } from "../helpers/ui";

// Ekspor Tutup Tahunan (analysis/006): dari menu, unduh sungguhan, lalu angka di berkas = laporan di layar.
const SHEETS = ["Ringkasan", "Neraca Saldo", "Laba Rugi Bulanan", "Analisis Beban", "Neraca", "Piutang & Hutang", "Persediaan", "Buku Besar"];

test.describe("E28 Tutup Tahunan", () => {
  test("akuntan mengunduh tahun berjalan; delapan lembar, laba dan aset sama dengan laporan", async ({ page }) => {
    const year = today().slice(0, 4);
    await loginAs(page, "akuntan");
    await page.goto("/finance/reports/annual-close");
    await expect(page.getByRole("heading", { level: 1, name: "Tutup Tahunan" })).toBeVisible();
    if (process.env.E2E_SHOT) await page.screenshot({ path: `${process.env.E2E_SHOT}-desktop.png`, fullPage: true });

    await page.getByLabel("Tahun", { exact: true }).selectOption(year);
    await expect(page.getByText(`Tahun ${year} belum berakhir`)).toBeVisible();
    const [dl] = await Promise.all([
      page.waitForEvent("download", { timeout: 60_000 }),
      page.getByRole("button", { name: "Unduh Excel" }).click(),
    ]);
    expect(dl.suggestedFilename()).toBe(`tutup-tahunan-${year}-sementara.xlsx`);
    const sheets = await readXlsx((await dl.path())!);
    expect(sheets.map((s) => s.name)).toEqual(SHEETS);

    const pl = (await call("akuntan", "GET", `/finance/reports/profit-loss?from=${year}-01-01&to=${today()}`)).data;
    const bs = (await call("akuntan", "GET", `/finance/reports/balance-sheet?date=${today()}`)).data;
    const figure = (label: string) => {
      const row = sheetByName(sheets, "Ringkasan")!.rows.find((r) => r[0] === label && typeof r[1] === "number");
      expect(row, `baris "${label}" di Ringkasan`).toBeTruthy();
      return Number(row![1]);
    };
    expect(figure("Laba bersih")).toBe(pl.profit);
    expect(figure("Beban usaha")).toBe(pl.expense);
    expect(figure("Total aset")).toBe(bs.totalAssets);
  });

  test("halaman terbaca di HP tanpa geser samping", async ({ page }) => {
    await page.setViewportSize({ width: 390, height: 844 });
    await loginAs(page, "akuntan");
    await page.goto("/finance/reports/annual-close");
    await expect(page.getByRole("button", { name: "Unduh Excel" })).toBeVisible();
    const overflow = await page.evaluate(() => document.documentElement.scrollWidth - document.documentElement.clientWidth);
    expect(overflow).toBeLessThanOrEqual(0);
    if (process.env.E2E_SHOT) await page.screenshot({ path: `${process.env.E2E_SHOT}-hp.png`, fullPage: true });
  });
});
