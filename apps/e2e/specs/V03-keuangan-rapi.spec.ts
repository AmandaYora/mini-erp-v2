import { test, expect, type Page } from "@playwright/test";
import { confirmDelivery, confirmSO, createDelivery, createSO, drainPosting, ok, partyByCode, productByCode, today } from "../helpers/api";
import { loginAs } from "../helpers/ui";

// V02 hanya memeriksa halaman yang melebar. Di sini: isi kolom tidak saling menimpa, nominal tidak
// terpotong, dan tab laporan yang terbuka terlihat (temuan pengguna 2027-01-01).

const REPORTS = ["trial-balance", "profit-loss", "balance-sheet", "cash", "tax-summary", "tax-detail", "inventory-value", "margin", "receivables-payables", "annual-close"];
const WITH_TABLE = new Set(["trial-balance", "profit-loss", "balance-sheet", "cash", "tax-detail", "inventory-value", "margin", "receivables-payables"]);
const WIDTHS = [390, 768, 1366];
const BIG = 888_888_888_888;

/** Cacat tata letak pada layar yang sedang terbuka. */
async function defects(page: Page): Promise<string[]> {
  return page.evaluate(() => {
    const found: string[] = [];
    const main = document.querySelector("main") ?? document.body;
    const textBox = (el: Element) => {
      const range = document.createRange();
      range.selectNodeContents(el);
      return range.getBoundingClientRect();
    };
    for (const row of main.querySelectorAll("tr, [role=row]")) {
      const cells = [...row.children].filter((c) => c.getClientRects().length > 0 && c.textContent?.trim());
      cells.slice(1).forEach((cell, i) => {
        const left = textBox(cells[i]);
        if (left.right > textBox(cell).left + 1) found.push(`kolom menimpa: "${cells[i].textContent}" dengan "${cell.textContent}"`);
      });
    }
    for (const el of main.querySelectorAll("*")) {
      if (el.children.length > 0 || !/\d/.test(el.textContent ?? "") || el.clientWidth < 2) continue;
      if (el.scrollWidth > el.clientWidth + 1 && getComputedStyle(el).overflowX !== "visible") found.push(`terpotong: "${el.textContent}"`);
    }
    const tabs = main.querySelector('[aria-label="Laporan keuangan"]');
    const active = tabs?.querySelector('[aria-current="page"]');
    if (tabs && !active) found.push("tab aktif tidak ditandai");
    if (tabs && active) {
      const box = tabs.getBoundingClientRect();
      const tab = active.getBoundingClientRect();
      if (tab.left < box.left - 1 || tab.right > box.right + 1) found.push(`tab aktif di luar layar: "${active.textContent}"`);
    }
    return [...new Set(found)].slice(0, 5);
  });
}

test.describe("V03 halaman Keuangan rapi", () => {
  test.beforeAll(async () => {
    const p = await productByCode("P010");
    const c = await partyByCode("customers", "C003");
    const so = await createSO("admin", c.id, [{ p, qty: 2 }], {
      paymentTerms: "net", dueDate: today(14), taxType: "exclude", taxRate: 11,
      taxInvoiceNumber: "010.000-26.00000303", taxInvoiceDate: today(),
    });
    await confirmSO("admin", so.id);
    const dn = await createDelivery("gudang", so.id, [{ p, qty: 2 }]);
    await confirmDelivery("gudang", dn.id);
    // Laporan hanya membaca jurnal: tanpa posting semua tabel kosong dan uji ini lulus tanpa memeriksa apa pun.
    await drainPosting();
    await ok("admin", "POST", "/finance/journals/manual", {
      date: today(), memo: "Uji tata letak kas",
      lines: [{ accountCode: "1000", debit: 100_000, credit: 0 }, { accountCode: "3000", debit: 0, credit: 100_000 }],
    });
  });

  test("laporan dengan nominal ratusan miliar: tanpa kolom menimpa, nominal terpotong, atau tab tersembunyi", async ({ page }) => {
    test.setTimeout(240_000);
    await loginAs(page, "admin");
    // Angka seed kecil; respons laporan dibesarkan di browser agar database uji tidak berubah.
    await page.route(/\/api\/v1\/finance\/reports\//, async (route) => {
      const res = await route.fetch();
      const type = res.headers()["content-type"] ?? "";
      if (!type.includes("json")) return route.fulfill({ response: res });
      const keys = /^(debit|credit|total\w*|amount|revenue|cogs|gross|profit|expense|opening\w*|closing\w*|in|out|value|balance|avgCost)$/;
      const text = JSON.stringify(await res.json(), (k, v) => (typeof v === "number" && keys.test(k) && k !== "total" ? BIG : v));
      return route.fulfill({ response: res, body: text });
    });
    const found: string[] = [];
    for (const w of WIDTHS) {
      await page.setViewportSize({ width: w, height: 900 });
      for (const r of REPORTS) {
        await page.goto(`/finance/reports/${r}`);
        await page.waitForLoadState("networkidle");
        if (WITH_TABLE.has(r)) expect(await page.locator("main tr, main [role=row]").count(), `${r}: tabel berisi`).toBeGreaterThan(1);
        found.push(...(await defects(page)).map((d) => `${w} ${r}: ${d}`));
      }
    }
    expect(found, found.join("\n")).toEqual([]);
  });

  test("Buku Besar langsung terisi dan halaman kerja tidak bertumpuk", async ({ page }) => {
    await loginAs(page, "admin");
    const found: string[] = [];
    for (const w of WIDTHS) {
      await page.setViewportSize({ width: w, height: 900 });
      for (const r of ["general-ledger", "posting", "expenses", "journals", "accounts", "periods", "integrity", "cost-restatement"]) {
        await page.goto(`/finance/${r}`);
        await page.waitForLoadState("networkidle");
        if (r === "general-ledger") await expect(page.getByRole("heading", { name: "Semua akun" })).toBeVisible();
        found.push(...(await defects(page)).map((d) => `${w} ${r}: ${d}`));
      }
    }
    expect(found, found.join("\n")).toEqual([]);
  });
});
