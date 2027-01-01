package application

import (
	"strings"
	"testing"
)

func TestAnnualWindow(t *testing.T) {
	w, err := newAnnualWindow(2026, "2027-01-01")
	if err != nil {
		t.Fatal(err)
	}
	// 31 December ends at 17:00 UTC: Jakarta is seven hours ahead.
	if w.to != "2026-12-31" || w.provisional || w.months != 12 || w.beforeUTC != "2026-12-31 17:00:00" {
		t.Fatalf("finished year = %+v", w)
	}
	w, err = newAnnualWindow(2026, "2026-08-15")
	if err != nil || w.to != "2026-08-15" || !w.provisional || w.months != 8 {
		t.Fatalf("running year = %+v, %v", w, err)
	}
	if _, err := newAnnualWindow(2027, "2026-12-31"); err == nil {
		t.Fatal("a year that has not begun was accepted")
	}
	if first, last := activeMonths("2026-07-01", annualWindow{from: "2026-01-01", to: "2026-12-31", months: 12}); first != 7 || last != 12 {
		t.Fatalf("books started in July: %d..%d", first, last)
	}
	if first, _ := activeMonths("2024-03-01", annualWindow{from: "2026-01-01", to: "2026-12-31", months: 12}); first != 1 {
		t.Fatalf("older books start in January, got %d", first)
	}
}

func TestAnnualChecksReportDifferences(t *testing.T) {
	rep := &AnnualReport{}
	rep.TrialTotal.Movement = SidePair{Debit: 500, Credit: 500}
	rep.Inventory = AnnualInventory{Total: 1000, TransferNet: 100, Book: 850, Tolerance: 50}
	rep.Receivable = PartySection{AccountName: "Piutang Usaha", Balance: 300, Documents: 250}
	failed := map[string]int64{}
	for _, c := range rep.Checks(SidePair{Debit: 500, Credit: 400}) {
		if !c.OK() {
			failed[c.Name] = c.Diff()
		}
	}
	// 900 against 850 is inside the inventory tolerance; the other two are not.
	if len(failed) != 2 || failed["Buku besar vs neraca saldo (kredit)"] != -100 || failed["Piutang: akun vs dokumen terbuka"] != 50 {
		t.Fatalf("failed = %v", failed)
	}
}

func TestPlainMemoAndPeak(t *testing.T) {
	for in, want := range map[string]string{
		"[L:business_expense.create:JRN/2026/1] GAJI\nA  B": "GAJI A B",
		"[Lunas] bayar":  "[Lunas] bayar",
		"[L:tanpa akhir": "[L:tanpa akhir",
	} {
		if got := plainMemo(in); got != want {
			t.Errorf("plainMemo(%q) = %q, want %q", in, got, want)
		}
	}
	if got := peakMonth(MonthlyRow{Months: [12]int64{0, 5, 9, 9}}); got != "Mar" {
		t.Errorf("peak = %s", got)
	}
	if got := peakMonth(MonthlyRow{Months: [12]int64{-4}}); got != "–" {
		t.Errorf("peak without expense = %s", got)
	}
	if got := percentText(0.2714); got != "27,1%" {
		t.Errorf("percentText = %s", got)
	}
}

// A file with warnings still renders, and says what to do about them.
func TestSummaryExplainsWarnings(t *testing.T) {
	rep := &AnnualReport{Year: 2026, Start: "2026-01-01", End: "2026-12-31", BooksStart: "2026-07-01",
		FirstMonth: 7, LastMonth: 12, Unposted: 3, UncountedStock: 2, UncountedValue: 900}
	rep.TrialTotal.Closing = SidePair{Debit: 10}
	b := newAnnualBook()
	defer func() { _ = b.f.Close() }()
	if err := b.f.SetSheetName("Sheet1", sheetSummary); err != nil {
		t.Fatal(err)
	}
	writeSummarySheet(b, rep, rep.Checks(SidePair{}), annualRefs{})
	if b.err != nil {
		t.Fatal(b.err)
	}
	rows, err := b.f.GetRows(sheetSummary)
	if err != nil {
		t.Fatal(err)
	}
	var all []string
	for _, r := range rows {
		all = append(all, strings.Join(r, "|"))
	}
	text := strings.Join(all, "\n")
	for _, want := range []string{"Perlu ditinjau", "Keuangan > Posting", "Kesehatan Data", "dimulai 1 Juli 2026"} {
		if !strings.Contains(text, want) {
			t.Errorf("summary does not mention %q:\n%s", want, text)
		}
	}
}
