package integration

import (
	"bytes"
	"fmt"
	"math"
	"net/http"
	"strconv"
	"strings"
	"testing"

	"github.com/xuri/excelize/v2"

	"mini-erp/internal/bootstrap"
	branchapp "mini-erp/internal/modules/branch/application"
	financeapp "mini-erp/internal/modules/finance/application"
	"mini-erp/internal/shared/timeutil"
)

// journal posts a two-leg manual journal.
func journal(t *testing.T, branchID int64, date, debit, credit string, amount int64) {
	t.Helper()
	lines := []financeapp.ManualLine{{AccountCode: debit, Debit: amount}, {AccountCode: credit, Credit: amount}}
	if _, err := testMods.finance.Service().Manual(ctx(), 0, branchID, date, "uji "+debit, lines); err != nil {
		t.Fatalf("journal %s: %v", date, err)
	}
}

// closingYear is last year: a finished year whatever day the test runs on.
func closingYear(t *testing.T) int {
	t.Helper()
	y, err := strconv.Atoi(timeutil.TodayWIB()[:4])
	if err != nil {
		t.Fatal(err)
	}
	return y - 1
}

// seedTwoYears books a small year and the one before it: last year earned
// 500.000 and spent 200.000, so 300.000 is carried into the closing year.
func seedTwoYears(t *testing.T, branchID int64, year int) {
	t.Helper()
	day := func(y int, rest string) string { return fmt.Sprintf("%d-%s", y, rest) }
	journal(t, branchID, day(year-1, "10-01"), "1000", "3000", 1_000_000)
	journal(t, branchID, day(year-1, "11-15"), "6000", "1000", 200_000)
	journal(t, branchID, day(year-1, "12-31"), "1000", "4000", 500_000)
	journal(t, branchID, day(year, "01-01"), "1000", "4000", 2_000_000)
	journal(t, branchID, day(year, "02-10"), "6000", "1000", 300_000)
	journal(t, branchID, day(year, "03-10"), "6020", "1000", 700_000)
	journal(t, branchID, day(year, "12-31"), "6000", "1000", 100_000)
}

// The figures of the year: income and expense start at zero on 1 January, what
// was earned before is retained earnings, and every total equals the report the
// screens show for the same period.
func TestAnnualReportFigures(t *testing.T) {
	freshDB(t)
	fx := newShop(t, ctx())
	fin, year := testMods.finance.Service(), closingYear(t)
	seedTwoYears(t, fx.branchID, year)

	rep, err := fin.AnnualReport(ctx(), fx.branchID, year)
	if err != nil {
		t.Fatalf("annual: %v", err)
	}
	from, to := fmt.Sprintf("%d-01-01", year), fmt.Sprintf("%d-12-31", year)
	pl, err := fin.ProfitLoss(ctx(), fx.branchID, from, to)
	if err != nil {
		t.Fatal(err)
	}
	c := rep.Current
	if c.Revenue != pl.Revenue || c.Expense != pl.Expense || c.Profit != pl.Profit || c.Profit != 900_000 {
		t.Fatalf("profit and loss %+v differs from the report %+v", c, pl)
	}
	bs, err := fin.BalanceSheet(ctx(), fx.branchID, to)
	if err != nil {
		t.Fatal(err)
	}
	if c.Assets != bs.TotalAssets || c.Liabilities+c.Equity != bs.TotalLiaEq || c.Assets != 2_200_000 || c.Cash != 2_200_000 {
		t.Fatalf("balance %+v differs from the report assets=%d lia+eq=%d", c, bs.TotalAssets, bs.TotalLiaEq)
	}
	if rep.Prior.Profit != 300_000 || rep.Prior.Assets != 1_300_000 {
		t.Fatalf("prior year = %+v", rep.Prior)
	}
	assertAnnualTrial(t, rep)
	// Monthly spread and ranking.
	for _, r := range rep.Expense.Rows {
		if r.Code == "6000" && (r.Months[1] != 300_000 || r.Months[11] != 100_000 || r.Total != 400_000) {
			t.Fatalf("6000 by month = %+v", r)
		}
	}
	if len(rep.TopExpenses) != 3 || rep.TopExpenses[0].Code != "6020" || rep.TopExpenses[0].Amount != 700_000 {
		t.Fatalf("top expenses = %+v", rep.TopExpenses)
	}
	// The fixture's stock arrived today, after the closing year ended.
	if rep.Inventory.Total != 0 || len(rep.Inventory.Rows) != 0 {
		t.Fatalf("inventory of %d counts stock that arrived later: %+v", year, rep.Inventory)
	}
	if rep.Provisional || rep.ActiveMonths() != 12 || rep.OpenMonths != 12 {
		t.Fatalf("provisional=%v active=%d open=%d", rep.Provisional, rep.ActiveMonths(), rep.OpenMonths)
	}

}

// The running year ends today and is marked provisional; a year that has not
// begun is refused.
func TestAnnualReportYears(t *testing.T) {
	freshDB(t)
	fx := newShop(t, ctx())
	fin, year := testMods.finance.Service(), closingYear(t)
	now, err := fin.AnnualReport(ctx(), fx.branchID, year+1)
	if err != nil {
		t.Fatalf("running year: %v", err)
	}
	if !now.Provisional || now.End != timeutil.TodayWIB() || now.Inventory.Total <= 0 {
		t.Fatalf("running year: provisional=%v end=%s stock=%d", now.Provisional, now.End, now.Inventory.Total)
	}
	for _, bad := range []int{year + 2, 1999, 0} {
		if _, err := fin.AnnualReport(ctx(), fx.branchID, bad); err == nil {
			t.Fatalf("year %d accepted", bad)
		}
	}
}

func assertAnnualTrial(t *testing.T, rep *financeapp.AnnualReport) {
	t.Helper()
	byKey := map[string]financeapp.AnnualTrialRow{}
	for _, r := range rep.Trial {
		byKey[r.Code] = r
	}
	if got := byKey["1000"].Opening.Debit; got != 1_300_000 {
		t.Fatalf("cash opening = %d", got)
	}
	if got := byKey["6000"]; got.Opening != (financeapp.SidePair{}) || got.Closing.Debit != 400_000 {
		t.Fatalf("expense must start at zero: %+v", got)
	}
	if got := byKey[""]; got.Opening.Credit != 300_000 || got.Closing.Credit != 300_000 {
		t.Fatalf("retained earnings row = %+v", got)
	}
	for name, p := range map[string]financeapp.SidePair{"opening": rep.TrialTotal.Opening, "movement": rep.TrialTotal.Movement, "closing": rep.TrialTotal.Closing} {
		if p.Debit != p.Credit || p.Debit == 0 {
			t.Fatalf("%s does not balance: %+v", name, p)
		}
	}
}

// annualWorkbook downloads the file through the service.
func annualWorkbook(t *testing.T, branchID int64, year int) *excelize.File {
	t.Helper()
	file, err := testMods.finance.Service().AnnualClose(ctx(), branchID, year)
	if err != nil {
		t.Fatalf("workbook: %v", err)
	}
	defer file.Close()
	var buf bytes.Buffer
	if err := file.Send(&buf); err != nil {
		t.Fatalf("send: %v", err)
	}
	f, err := excelize.OpenReader(&buf)
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	t.Cleanup(func() { _ = f.Close() })
	return f
}

// The file: eight sheets in order, every formula agrees with the value the
// server wrote next to it, and the ledger sheet adds up to the trial balance.
func TestAnnualWorkbook(t *testing.T) {
	freshDB(t)
	fx := newShop(t, ctx())
	year := closingYear(t)
	seedTwoYears(t, fx.branchID, year)
	dn := confirmedDelivery(t, fx, timeutil.TodayWIB(), "none", 0, 2)
	if _, err := testMods.finance.Service().Post(ctx(), 0, fx.branchID, "delivery", dn); err != nil {
		t.Fatalf("post: %v", err)
	}

	f := annualWorkbook(t, fx.branchID, year)
	want := "Ringkasan|Neraca Saldo|Laba Rugi Bulanan|Analisis Beban|Neraca|Piutang & Hutang|Persediaan|Buku Besar"
	if got := strings.Join(f.GetSheetList(), "|"); got != want {
		t.Fatalf("sheets = %s", got)
	}
	assertFormulas(t, f)
	rows, err := f.GetRows("Buku Besar", excelize.Options{RawCellValue: true})
	if err != nil {
		t.Fatal(err)
	}
	// Opening rows: cash, equity and retained earnings; then 4 journals × 2 legs.
	if got := len(rows) - 6; got != 3+8 {
		t.Fatalf("ledger rows = %d\n%v", got, rows)
	}
	if last := rows[6]; last[4] != "Saldo awal" || last[len(last)-1] != "1300000" {
		t.Fatalf("first ledger row = %v", last)
	}
	summary, err := f.GetRows("Ringkasan")
	if err != nil {
		t.Fatal(err)
	}
	text := fmt.Sprint(summary)
	if strings.Count(text, "Cocok") != 7 {
		t.Fatalf("not every tie-out agrees:\n%s", text)
	}
	// The running year carries stock, a sale and its receivable: same guarantees.
	running := annualWorkbook(t, fx.branchID, year+1)
	assertFormulas(t, running)
	if got, _ := running.GetCellValue("Ringkasan", "A2"); !strings.Contains(got, "SEMENTARA") {
		t.Fatalf("running year is not marked provisional: %q", got)
	}
}

// assertFormulas recomputes every formula of the file and compares it with the
// value the server wrote next to it.
func assertFormulas(t *testing.T, f *excelize.File) {
	t.Helper()
	checked := 0
	for _, sheet := range f.GetSheetList() {
		rows, err := f.GetRows(sheet, excelize.Options{RawCellValue: true})
		if err != nil {
			t.Fatal(err)
		}
		for r, row := range rows {
			for c, cached := range row {
				cell, _ := excelize.CoordinatesToCellName(c+1, r+1)
				if assertFormula(t, f, sheet, cell, cached, len(rows)) {
					checked++
				}
			}
		}
	}
	if checked < 50 {
		t.Fatalf("only %d formulas checked", checked)
	}
}

func assertFormula(t *testing.T, f *excelize.File, sheet, cell, cached string, lastRow int) bool {
	t.Helper()
	formula, err := f.GetCellFormula(sheet, cell)
	if err != nil || formula == "" {
		return false
	}
	// Bound the open-ended ledger range: the calculator walks every row.
	if end := strconv.Itoa(excelize.TotalRows); strings.Contains(formula, end) {
		if err := f.SetCellFormula(sheet, cell, strings.ReplaceAll(formula, end, strconv.Itoa(lastRow))); err != nil {
			t.Fatal(err)
		}
	}
	calc, err := f.CalcCellValue(sheet, cell, excelize.Options{RawCellValue: true})
	if err != nil {
		t.Fatalf("%s!%s %s: %v", sheet, cell, formula, err)
	}
	a, _ := strconv.ParseFloat(calc, 64)
	b, _ := strconv.ParseFloat(cached, 64)
	if math.Abs(a-b) > 0.01 {
		t.Fatalf("%s!%s %s = %s, server wrote %s", sheet, cell, formula, calc, cached)
	}
	return true
}

// The endpoint: permission, branch scope and validation follow the tax package.
func TestAnnualCloseEndpoint(t *testing.T) {
	freshDB(t)
	fx := newShop(t, ctx())
	if err := bootstrap.EnsureAuthz(ctx(), testMods.user.Service()); err != nil {
		t.Fatalf("seed authz: %v", err)
	}
	second, err := testMods.branch.Service().CreateBranch(ctx(), 0, branchapp.CreateBranchInput{Code: "CB2", Name: "Cabang Dua"})
	if err != nil {
		t.Fatalf("branch: %v", err)
	}
	year := closingYear(t)
	seedTwoYears(t, fx.branchID, year)
	journal(t, second.ID, fmt.Sprintf("%d-05-05", year), "6040", "1000", 45_000)

	h := routeServer(t).Handler()
	base := []string{"finance.view", "finance.report.view"}
	own := twoBranchUser(t, "thn-own", base, fx.branchID, second.ID)
	all := twoBranchUser(t, "thn-all", append([]string{"finance.report.all_branches"}, base...), fx.branchID, second.ID)
	none := twoBranchUser(t, "thn-none", []string{"finance.view"}, fx.branchID)
	path := "/api/v1/finance/export/annual-close?year=" + strconv.Itoa(year)

	for _, c := range []struct {
		name, path, token string
		want              int
	}{
		{"own branch", path, own, http.StatusOK},
		{"no report permission", path, none, http.StatusForbidden},
		{"all branches without the permission", path + "&branch=all", own, http.StatusForbidden},
		{"all branches", path + "&branch=all", all, http.StatusOK},
		{"missing year", "/api/v1/finance/export/annual-close", own, http.StatusBadRequest},
		{"year not begun", "/api/v1/finance/export/annual-close?year=" + strconv.Itoa(year+2), own, http.StatusBadRequest},
	} {
		rec := doReq(h, "GET", c.path, c.token, "")
		if rec.Code != c.want {
			t.Fatalf("%s = %d, want %d: %.200s", c.name, rec.Code, c.want, rec.Body.String())
		}
	}
	rec := doReq(h, "GET", path, own, "")
	if got := rec.Header().Get("Content-Disposition"); got != fmt.Sprintf(`attachment; filename="tutup-tahunan-%d.xlsx"`, year) {
		t.Fatalf("file name = %s", got)
	}
	if strings.Contains(sheetText(t, rec.Body.Bytes(), "Buku Besar"), "Transport") {
		t.Fatal("own branch file carries another branch's journal")
	}
	both := doReq(h, "GET", path+"&branch=all", all, "").Body.Bytes()
	if got := sheetCell(t, both, "Buku Besar", "H6"); got != "Cabang" {
		t.Fatalf("all-branch ledger H6 = %q, want Cabang", got)
	}
	if !strings.Contains(sheetText(t, both, "Analisis Beban"), "Beban Transport dan BBM") {
		t.Fatal("all-branch file misses the second branch's expense")
	}
}
