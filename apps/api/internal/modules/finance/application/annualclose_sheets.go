package application

import (
	"context"
	"errors"
	"strconv"

	"github.com/xuri/excelize/v2"

	"mini-erp/internal/modules/finance/contracts"
	"mini-erp/internal/modules/finance/infrastructure"
	"mini-erp/internal/shared/apperror"
	"mini-erp/internal/shared/tableexport"
)

// The eight sheets, in tab order.
const (
	sheetSummary   = "Ringkasan"
	sheetTrial     = "Neraca Saldo"
	sheetMonthly   = "Laba Rugi Bulanan"
	sheetExpense   = "Analisis Beban"
	sheetBalance   = "Neraca"
	sheetParties   = "Piutang & Hutang"
	sheetInventory = "Persediaan"
	sheetLedger    = "Buku Besar"
)

var annualSheets = []struct{ name, about string }{
	{sheetSummary, "Angka utama, grafik, dan pemeriksaan silang"},
	{sheetTrial, "Saldo awal, mutasi debit/kredit, dan saldo akhir semua akun"},
	{sheetMonthly, "Pendapatan, HPP, dan beban per akun, Januari–Desember"},
	{sheetExpense, "Beban dari yang terbesar, sebaran bulanan, transaksi terbesar"},
	{sheetBalance, "Aset, kewajiban, dan modal dibanding akhir tahun sebelumnya"},
	{sheetParties, "Umur dokumen terbuka dan sisa per pelanggan/pemasok"},
	{sheetInventory, "Nilai stok per produk pada akhir periode, dari yang terbesar"},
	{sheetLedger, "Semua baris jurnal setahun; bisa difilter per akun, pihak, produk"},
}

const (
	colAccount   = "Akun"
	colCode      = "Kode"
	colShareOmz  = ">% omzet"
	labelTotal   = "Total"
	labelProfit  = "Laba bersih"
	labelGross   = "Laba kotor"
	labelExpense = "Beban usaha"
	labelRevenue = "Omzet bersih"
)

var shortMonths = []string{"Jan", "Feb", "Mar", "Apr", "Mei", "Jun", "Jul", "Agu", "Sep", "Okt", "Nov", "Des"}

// maxAnnualLedgerLines keeps the ledger inside one Excel sheet (1.048.576 rows).
const maxAnnualLedgerLines = 1_000_000

// AnnualClose renders the year as one styled .xlsx (analysis/006). The caller
// must Close the file.
func (s *Service) AnnualClose(ctx context.Context, branchID int64, year int) (*tableexport.File, error) {
	rep, err := s.AnnualReport(ctx, branchID, year)
	if err != nil {
		return nil, err
	}
	b := newAnnualBook()
	if err := s.writeAnnual(ctx, branchID, b, rep); err != nil {
		_ = b.f.Close()
		return nil, err
	}
	return tableexport.FromExcelize(annualFileName(rep), b.f), nil
}

func annualFileName(rep *AnnualReport) string {
	name := "tutup-tahunan-" + strconv.Itoa(rep.Year)
	if rep.Provisional {
		name += "-sementara"
	}
	return name + ".xlsx"
}

// annualRefs are the cells the summary charts point at, known only after the
// other sheets are written.
type annualRefs struct {
	revenueRow, profitRow     int
	expenseFirst, expenseLast int
}

// No document properties: excelize 2.9 writes core.xml with unprefixed names that
// stricter readers (exceljs) refuse.
func (s *Service) writeAnnual(ctx context.Context, branchID int64, b *annualBook, rep *AnnualReport) error {
	b.keep(b.f.SetSheetName("Sheet1", annualSheets[0].name))
	for _, sh := range annualSheets[1:] {
		_, err := b.f.NewSheet(sh.name)
		b.keep(err)
	}

	var refs annualRefs
	writeTrialSheet(b, rep)
	refs.revenueRow, refs.profitRow = writeMonthlySheet(b, rep)
	refs.expenseFirst, refs.expenseLast = writeExpenseSheet(b, rep)
	writeBalanceSheetAnnual(b, rep)
	writePartiesSheet(b, rep)
	writeInventorySheet(b, rep)
	ledger, err := s.writeLedgerAnnual(ctx, branchID, b, rep)
	if err != nil {
		return err
	}
	// Last, because it reports whether everything above agrees.
	writeSummarySheet(b, rep, rep.Checks(ledger), refs)
	if b.err != nil {
		return apperror.Internal(b.err)
	}
	return nil
}

func share(part, whole int64) float64 {
	if whole == 0 {
		return 0
	}
	return float64(part) / float64(whole)
}

// accountTypeLabel is the type as the application's screens spell it.
func accountTypeLabel(t string) string {
	switch t {
	case contracts.AccountAsset:
		return "Aset"
	case contracts.AccountLiability:
		return "Kewajiban"
	case contracts.AccountEquity:
		return "Modal"
	case contracts.AccountIncome:
		return "Pendapatan"
	default:
		return "Beban"
	}
}

func writeTrialSheet(b *annualBook, rep *AnnualReport) {
	s := b.sheet(sheetPlan{name: sheetTrial, widths: []float64{10, 38, 13, 20, 20, 20, 20, 20, 20}, freezeCols: 2, freezeRows: 5})
	s.opening("Neraca Saldo", rep, "Akun pendapatan dan beban mulai dari nol tiap 1 Januari; laba sebelumnya ada di baris Laba ditahan.")
	s.head(colCode, colAccount, "Tipe", ">Saldo awal debit", ">Saldo awal kredit", ">Mutasi debit", ">Mutasi kredit", ">Saldo akhir debit", ">Saldo akhir kredit")
	first := s.row + 1
	for _, r := range rep.Trial {
		s.put(0, s.at(lookText, r.Code), s.at(lookText, r.Name), s.at(lookText, accountTypeLabel(r.Type)),
			s.at(lookMoney, r.Opening.Debit), s.at(lookMoney, r.Opening.Credit),
			s.at(lookMoney, r.Movement.Debit), s.at(lookMoney, r.Movement.Credit),
			s.at(lookMoney, r.Closing.Debit), s.at(lookMoney, r.Closing.Credit))
	}
	t, last := rep.TrialTotal, s.row
	cells := []any{s.at(lookTotal, labelTotal), s.at(lookTotal, ""), s.at(lookTotal, "")}
	for i, v := range []int64{t.Opening.Debit, t.Opening.Credit, t.Movement.Debit, t.Movement.Credit, t.Closing.Debit, t.Closing.Credit} {
		cells = append(cells, s.total(lookTotal.as(fmtMoney), 4+i, first, last, v))
	}
	s.put(20, cells...)
	s.flush()
}

// total is a SUM cell over rows first..last, or the plain value of an empty
// table.
func (s *annualSheet) total(l look, col, first, last int, v int64) excelize.Cell {
	if last < first {
		return s.at(l, v)
	}
	return s.calc(l, sumOf(col, first, last), v)
}

// Column layout of the monthly sheet.
const (
	monthCol      = 3 // C = January
	monthTotalCol = monthCol + 12
	monthColumns  = 14 // twelve months, total, share
)

// monthCells writes twelve months, the total and its share of revenue. With a
// formula builder the months and total are live.
func (s *annualSheet) monthCells(l look, r MonthlyRow, revenue int64, formula func(col int) string) []any {
	out := make([]any, 0, monthColumns)
	money := l.as(fmtMoney)
	for i, v := range r.Months {
		if formula == nil {
			out = append(out, s.at(money, v))
			continue
		}
		out = append(out, s.calc(money, formula(monthCol+i), v))
	}
	out = append(out, s.calc(money, sumAcross(s.row+1), r.Total))
	return append(out, s.at(l.as(fmtPercent), share(r.Total, revenue)))
}

func sumAcross(row int) string {
	return "SUM(" + cellAt(monthCol, row) + ":" + cellAt(monthTotalCol-1, row) + ")"
}

// minus subtracts the months (and total) of another row.
func (m MonthlyRow) minus(o MonthlyRow) MonthlyRow {
	for i := range m.Months {
		m.Months[i] -= o.Months[i]
	}
	m.Total -= o.Total
	return m
}

func writeMonthlySheet(b *annualBook, rep *AnnualReport) (revenueRow, profitRow int) {
	widths := []float64{9, 36}
	for range shortMonths {
		widths = append(widths, 15)
	}
	s := b.sheet(sheetPlan{name: sheetMonthly, widths: append(widths, 18, 10), freezeCols: 2, freezeRows: 5})
	s.opening("Laba Rugi Bulanan", rep, "Retur penjualan mengurangi pendapatan. % omzet dihitung dari total setahun.")
	names := []string{colCode, colAccount}
	for _, m := range shortMonths {
		names = append(names, ">"+m)
	}
	s.head(append(names, ">"+labelTotal, colShareOmz)...)
	omzet := rep.Revenue.Total

	group := func(title, footing string, sec MonthlySection) int {
		s.section(title, monthTotalCol+1)
		first := s.row + 1
		for _, r := range sec.Rows {
			s.put(0, append([]any{s.at(lookText, r.Code), s.at(lookText, r.Name)}, s.monthCells(lookText, r, omzet.Total, nil)...)...)
		}
		last := s.row
		var formula func(int) string
		if last >= first {
			formula = func(col int) string { return sumOf(col, first, last) }
		}
		return s.put(20, append([]any{s.at(lookTotal, ""), s.at(lookTotal, footing)}, s.monthCells(lookTotal, sec.Total, omzet.Total, formula)...)...)
	}
	difference := func(label string, r MonthlyRow, a, less int) int {
		return s.put(22, append([]any{s.at(lookTotal, ""), s.at(lookTotal, label)}, s.monthCells(lookTotal, r, omzet.Total,
			func(col int) string { return cellAt(col, a) + "-" + cellAt(col, less) })...)...)
	}

	gross := omzet.minus(rep.Cogs.Total)
	revenueRow = group("Pendapatan", labelRevenue, rep.Revenue)
	cogsRow := group("Harga pokok penjualan", "Total HPP", rep.Cogs)
	grossRow := difference(labelGross, gross, revenueRow, cogsRow)
	expenseRow := group(labelExpense, "Total beban usaha", rep.Expense)
	profitRow = difference(labelProfit, gross.minus(rep.Expense.Total), grossRow, expenseRow)
	s.flush()
	return revenueRow, profitRow
}

// Column layout of the expense sheet.
const expMonthCol = 9 // I = January

// rankedExpenses orders the year's expense accounts by size.
func rankedExpenses(rep *AnnualReport) []MonthlyRow {
	rows := append([]MonthlyRow{}, rep.Expense.Rows...)
	sortMonthlyDesc(rows)
	return rows
}

// peakMonth is the month with the largest amount, or "–" when there is none.
func peakMonth(r MonthlyRow) string {
	best := -1
	for i, v := range r.Months {
		if v > 0 && (best < 0 || v > r.Months[best]) {
			best = i
		}
	}
	if best < 0 {
		return "–"
	}
	return shortMonths[best]
}

func writeExpenseSheet(b *annualBook, rep *AnnualReport) (first, last int) {
	widths := []float64{6, 9, 34, 18, 11, 10, 17, 12}
	for range shortMonths {
		widths = append(widths, 14)
	}
	s := b.sheet(sheetPlan{name: sheetExpense, widths: widths, freezeCols: 3})
	s.opening("Analisis Beban", rep, "HPP tidak termasuk (lihat Laba Rugi Bulanan). Makin gelap sel bulan, makin besar beban bulan itu bagi akunnya.")
	names := []string{"|No", colCode, colAccount, ">Total setahun", ">% beban", colShareOmz, ">Rata-rata/bulan", "|Tertinggi"}
	for _, m := range shortMonths {
		names = append(names, ">"+m)
	}
	s.head(names...)
	rows, total := rankedExpenses(rep), rep.Expense.Total
	active := int64(rep.ActiveMonths())
	first = s.row + 1
	for i, r := range rows {
		s.put(0, s.expenseCells(lookText, []any{i + 1, r.Code, r.Name}, r, rep, active, nil)...)
		s.heat(s.row)
	}
	last = s.row
	var formula func(int) string
	if last >= first {
		formula = func(col int) string { return sumOf(col, first, last) }
	}
	s.put(20, s.expenseCells(lookTotal, []any{"", "", "Total beban usaha"}, total, rep, active, formula)...)
	if last >= first {
		s.expenseChart(cellAt(1, s.row+2), rep.Year, first, min(last, first+9), 900, 320)
		for range 23 {
			s.blank()
		}
	}
	s.topExpenses(rep)
	s.flush()
	return first, last
}

// expenseCells is one ranked row; the footing passes a formula builder.
func (s *annualSheet) expenseCells(l look, key []any, r MonthlyRow, rep *AnnualReport, active int64, formula func(int) string) []any {
	cells := make([]any, 0, expMonthCol+11)
	cells = append(cells, s.at(l.centred(), key[0]))
	for _, k := range key[1:] {
		cells = append(cells, s.at(l, k))
	}
	money, row := l.as(fmtMoney), strconv.Itoa(s.row+1)
	months := cellAt(expMonthCol, s.row+1) + ":" + cellAt(expMonthCol+11, s.row+1)
	cells = append(cells, s.calc(money, "SUM("+months+")", r.Total),
		s.at(l.as(fmtPercent), share(r.Total, rep.Expense.Total.Total)),
		s.at(l.as(fmtPercent), share(r.Total, rep.Revenue.Total.Total)),
		s.calc(money, "D"+row+"/"+strconv.FormatInt(active, 10), float64(r.Total)/float64(active)),
		s.at(l.centred(), peakMonth(r)))
	for i, v := range r.Months {
		if formula == nil {
			cells = append(cells, s.at(money, v))
			continue
		}
		cells = append(cells, s.calc(money, formula(expMonthCol+i), v))
	}
	return cells
}

// heat shades the twelve months of one row by size (one hue, light to dark),
// so a spike shows against the account's own usual level.
func (s *annualSheet) heat(row int) {
	ref := cellAt(expMonthCol, row) + ":" + cellAt(expMonthCol+11, row)
	s.b.keep(s.b.f.SetConditionalFormat(s.name, ref, []excelize.ConditionalFormatOptions{{
		Type: "2_color_scale", Criteria: "=", MinType: "num", MinValue: "0", MaxType: "max",
		MinColor: "#" + inkWhite, MaxColor: "#" + heatHigh}}))
}

// topExpenses itemises the largest entries. Long text runs over the empty
// month columns to its right, so no cell has to be merged.
func (s *annualSheet) topExpenses(rep *AnnualReport) {
	names := []string{"|No", colCode, colAccount, ">Nominal", "|Tanggal", "", "Nomor jurnal", "", "Keterangan", "", "", "", "", "Pihak", "", "Cabang", ""}
	s.section(strconv.Itoa(topExpenseCount)+" transaksi beban terbesar", len(names))
	s.put(0, s.at(lookNote, "Tanpa HPP dan akun selisih stok/retur/pembulatan, yang dijurnal otomatis dan saling menutup."))
	s.head(names...)
	for i, e := range rep.TopExpenses {
		cells := s.fill(lookText, len(names))
		cells[0], cells[1], cells[2] = s.at(lookText.centred(), i+1), s.at(lookText, e.Code), s.at(lookText, e.Account)
		cells[3], cells[4], cells[6] = s.at(lookMoney, e.Amount), s.at(lookDate.centred(), excelDay(e.Date)), s.at(lookText, e.Number)
		cells[8], cells[13], cells[15] = s.at(lookText, shorten(e.Memo, 70)), s.at(lookText, e.Party), s.at(lookText, e.Branch)
		for _, empty := range []int{5, 7, 9, 10, 11, 12, 14, 16} {
			cells[empty] = s.at(lookText, nil)
		}
		s.put(0, cells...)
	}
	if len(rep.TopExpenses) == 0 {
		s.put(0, s.at(lookNote, "Belum ada beban pada periode ini."))
	}
}

func writeBalanceSheetAnnual(b *annualBook, rep *AnnualReport) {
	s := b.sheet(sheetPlan{name: sheetBalance, widths: []float64{10, 44, 22, 22, 22}, freezeCols: 2, freezeRows: 5})
	s.opening("Neraca", rep, "Laba tahun buku belum dipindahkan ke modal; sistem tidak membuat jurnal penutup.")
	prior := strconv.Itoa(rep.Year - 1)
	s.head(colCode, colAccount, ">"+longDay(rep.End), ">31 Desember "+prior, ">Perubahan")
	money := lookTotal.as(fmtMoney)
	footing := func(label string, end, last int64, formula func(col int) string) int {
		row := s.row + 1
		return s.put(20, s.at(lookTotal, ""), s.at(lookTotal, label), s.calc(money, formula(3), end), s.calc(money, formula(4), last),
			s.calc(money, cellAt(3, row)+"-"+cellAt(4, row), end-last))
	}
	group := func(title string, sec BalanceSection) int {
		s.section(title, 5)
		first := s.row + 1
		for _, r := range sec.Rows {
			row := s.row + 1
			s.put(0, s.at(lookText, r.Code), s.at(lookText, r.Name), s.at(lookMoney, r.End), s.at(lookMoney, r.Prior),
				s.calc(lookMoney, cellAt(3, row)+"-"+cellAt(4, row), r.End-r.Prior))
		}
		last := s.row
		return footing("Total "+title, sec.End, sec.Prior, func(col int) string {
			if last < first {
				return "0"
			}
			return sumOf(col, first, last)
		})
	}
	group("Aset", rep.Assets)
	liabilities := group("Kewajiban", rep.Liabilities)
	equity := group("Modal", rep.Equity)
	s.blank()
	footing("Total kewajiban + modal", rep.Liabilities.End+rep.Equity.End, rep.Liabilities.Prior+rep.Equity.Prior,
		func(col int) string { return cellAt(col, liabilities) + "+" + cellAt(col, equity) })
	s.flush()
}

func writePartiesSheet(b *annualBook, rep *AnnualReport) {
	s := b.sheet(sheetPlan{name: sheetParties, widths: []float64{14, 40, 19, 19, 19, 19, 19, 19, 19}, freezeCols: 2})
	s.opening("Piutang & Hutang", rep, "Saldo per pihak dari buku. Umur dihitung dari tanggal order yang belum lunas.")
	s.section("Umur dokumen terbuka per "+longDay(rep.End), 9)
	s.head(colCode, colAccount, ">0–30 hari", ">31–60 hari", ">61–90 hari", ">Lebih dari 90 hari", ">Total dokumen", ">Saldo akun", ">Selisih")
	for _, p := range []PartySection{rep.Receivable, rep.Payable} {
		row := s.row + 1
		s.put(0, s.at(lookText, p.AccountCode), s.at(lookText, p.AccountName),
			s.at(lookMoney, p.Aging.Current), s.at(lookMoney, p.Aging.D31_60), s.at(lookMoney, p.Aging.D61_90), s.at(lookMoney, p.Aging.Over90),
			s.calc(lookMoney, "SUM("+cellAt(3, row)+":"+cellAt(6, row)+")", p.Documents), s.at(lookMoney, p.Balance),
			s.calc(lookMoney, cellAt(8, row)+"-"+cellAt(7, row), p.Balance-p.Documents))
	}
	s.blank()
	s.partyTable("Piutang per pelanggan", rep.Receivable)
	s.blank()
	s.partyTable("Hutang per pemasok", rep.Payable)
	s.flush()
}

func (s *annualSheet) partyTable(title string, p PartySection) {
	s.section(title, 4)
	s.head(colCode, "Nama", ">Sisa", ">% dari total")
	first := s.row + 1
	line := func(code, name string, v int64) {
		s.put(0, s.at(lookText, code), s.at(lookText, name), s.at(lookMoney, v), s.at(lookPercent, share(v, p.Balance)))
	}
	for _, r := range p.Parties {
		line(r.PartyCode, r.PartyName, r.Balance)
	}
	if p.Unassigned != 0 {
		line("", "Tanpa pihak (penjualan umum / penyesuaian)", p.Unassigned)
	}
	last := s.row
	s.put(20, s.at(lookTotal, ""), s.at(lookTotal, labelTotal), s.total(lookTotal.as(fmtMoney), 3, first, last, p.Balance), s.at(lookTotal, ""))
}

func writeInventorySheet(b *annualBook, rep *AnnualReport) {
	s := b.sheet(sheetPlan{name: sheetInventory, widths: []float64{18, 52, 16, 20, 22, 11, 12}, freezeCols: 2, freezeRows: 6})
	s.opening("Persediaan", rep, "Stok dan harga modal rata-rata pada akhir periode. Baris Total mengikuti filter.")
	inv := rep.Inventory
	extra := 0
	if inv.Residual != 0 {
		extra = 1
	}
	first := s.row + 3
	last := max(first, first+len(inv.Rows)+extra-1)
	s.put(20, s.at(lookTotal, labelTotal), s.at(lookTotal, ""), s.at(lookTotal, ""), s.at(lookTotal, ""),
		s.calc(lookTotal.as(fmtMoney), "SUBTOTAL(109,"+cellAt(5, first)+":"+cellAt(5, last)+")", inv.Total), s.at(lookTotal, ""), s.at(lookTotal, ""))
	s.head("Kode", "Produk", ">Stok", ">Harga modal rata-rata", ">Nilai", ">% nilai", ">Kumulatif")
	var running int64
	for _, r := range inv.Rows {
		running += r.Value
		qty := lookMoney.as(fmtQty)
		if r.Qty != float64(int64(r.Qty)) {
			qty = lookMoney.as(fmtQtyFrac)
		}
		s.put(0, s.at(lookText, r.Code), s.at(lookText, r.Name), s.at(qty, r.Qty), s.at(lookMoney, float64(r.Value)/r.Qty),
			s.at(lookMoney, r.Value), s.at(lookPercent, share(r.Value, inv.Total)), s.at(lookPercent, share(running, inv.Total)))
	}
	if extra == 1 {
		s.put(0, s.at(lookText, ""), s.at(lookText, "Sisa nilai pada posisi tanpa stok"), s.at(lookMoney, 0), s.at(lookMoney, 0),
			s.at(lookMoney, inv.Residual), s.at(lookPercent, share(inv.Residual, inv.Total)), s.at(lookText, ""))
	}
	s.filter(first-1, last, 7)
	s.flush()
}

// filter turns the header row into an autofilter over the table.
func (s *annualSheet) filter(header, last, columns int) {
	s.b.keep(s.b.f.AutoFilter(s.name, cellAt(1, header)+":"+cellAt(columns, max(last, header+1)), nil))
}

// ledgerWriter streams the general ledger: one row per journal leg with its
// account, so the sheet can be filtered and pivoted.
type ledgerWriter struct {
	svc      *Service
	s        *annualSheet
	rep      *AnnualReport
	accounts map[int64]contracts.Account
	position map[string]int // account code -> trial row
	current  string         // account being written
	next     int            // next trial row whose opening balance is unwritten
	running  int64
	credit   bool
	total    SidePair
	parties  map[int64]string
	products map[int64]string
	batch    []infrastructure.LedgerAllRow
}

// ledgerBatch is how many legs share one name lookup.
const ledgerBatch = 2000

func (s *Service) writeLedgerAnnual(ctx context.Context, branchID int64, b *annualBook, rep *AnnualReport) (SidePair, error) {
	accounts, err := s.accountsByID(ctx)
	if err != nil {
		return SidePair{}, err
	}
	widths := []float64{9, 30, 12, 24, 46, 28, 34}
	heads := []string{colCode, colAccount, "Tanggal", "Nomor", "Keterangan", "Pihak", "Produk"}
	if rep.Multi {
		widths, heads = append(widths, 20), append(heads, "Cabang")
	}
	sh := b.sheet(sheetPlan{name: sheetLedger, widths: append(widths, 18, 18, 20), freezeCols: 2, freezeRows: 6})
	sh.opening("Buku Besar", rep, "Satu baris per baris jurnal. Baris Total mengikuti filter; Saldo berjalan per akun.")
	debit := len(heads) + 1
	move := rep.TrialTotal.Movement
	cells := append([]any{sh.at(lookTotal, labelTotal)}, sh.fill(lookTotal, len(heads)-1)...)
	money := lookTotal.as(fmtMoney)
	sh.put(20, append(cells, sh.calc(money, subtotalBelow(debit), move.Debit), sh.calc(money, subtotalBelow(debit+1), move.Credit), sh.at(lookTotal, ""))...)
	header := sh.head(append(heads, ">Debit", ">Kredit", ">Saldo")...)

	w := &ledgerWriter{svc: s, s: sh, rep: rep, accounts: accounts, parties: map[int64]string{}, products: map[int64]string{},
		position: map[string]int{}}
	for i, r := range rep.Trial {
		w.position[r.Code] = i
	}
	err = s.repo.EachLedgerLine(ctx, branchID, rep.Start+" 00:00:00", rep.End+" 23:59:59", maxAnnualLedgerLines, func(l infrastructure.LedgerAllRow) error {
		w.batch = append(w.batch, l)
		if len(w.batch) < ledgerBatch {
			return nil
		}
		w.flush(ctx)
		return b.err
	})
	if errors.Is(err, infrastructure.ErrLedgerTooLarge) {
		return SidePair{}, apperror.Conflict("Buku besar setahun melebihi batas satu lembar Excel (1 juta baris); pilih satu cabang")
	}
	if err != nil {
		return SidePair{}, apperror.Internal(err)
	}
	w.flush(ctx)
	w.openThrough(len(rep.Trial) - 1)
	sh.filter(header, sh.row, debit+2)
	sh.flush()
	return w.total, nil
}

// subtotalBelow sums the visible cells of a column under the ledger header.
func subtotalBelow(col int) string {
	return "SUBTOTAL(109," + cellAt(col, 7) + ":" + cellAt(col, excelize.TotalRows) + ")"
}

// flush resolves the names of the batch in one read each and writes its rows.
func (w *ledgerWriter) flush(ctx context.Context) {
	var partyIDs, productIDs []int64
	for _, l := range w.batch {
		if _, known := w.parties[l.PartyID]; l.PartyID != 0 && !known {
			w.parties[l.PartyID] = ""
			partyIDs = append(partyIDs, l.PartyID)
		}
		if _, known := w.products[l.ProductID]; l.ProductID != 0 && !known {
			w.products[l.ProductID] = ""
			productIDs = append(productIDs, l.ProductID)
		}
	}
	for id, label := range w.svc.partyLabels(ctx, partyIDs) {
		w.parties[id] = label.Name
	}
	for id, label := range w.svc.productLabels(ctx, productIDs) {
		w.products[id] = label.Name
	}
	for _, l := range w.batch {
		w.leg(l)
	}
	w.batch = w.batch[:0]
}

// leg writes one journal leg with the account's running balance.
func (w *ledgerWriter) leg(l infrastructure.LedgerAllRow) {
	a := w.accounts[l.AccountID]
	w.enter(a)
	w.total.add(SidePair{Debit: l.Debit, Credit: l.Credit})
	if w.credit {
		w.running += l.Credit - l.Debit
	} else {
		w.running += l.Debit - l.Credit
	}
	w.row(a, l)
}

// enter moves to an account: the opening rows of every trial-balance account up
// to and including it are written first, so an account without activity is
// listed too. The trial balance and the legs share one order: account code.
func (w *ledgerWriter) enter(a contracts.Account) {
	if a.Code == w.current {
		return
	}
	w.current = a.Code
	w.start(a.Type, 0)
	if at, ok := w.position[a.Code]; ok {
		w.openThrough(at)
	}
}

// openThrough writes the opening rows up to trial row `at`.
func (w *ledgerWriter) openThrough(at int) {
	for ; w.next <= at; w.next++ {
		r := w.rep.Trial[w.next]
		w.start(r.Type, r.Opening.Debit-r.Opening.Credit)
		if w.running != 0 {
			w.row(contracts.Account{Code: r.Code, Name: r.Name}, infrastructure.LedgerAllRow{Date: w.rep.Start, Memo: "Saldo awal"})
		}
	}
}

// start sets the running balance in the account's normal direction.
func (w *ledgerWriter) start(accountType string, net int64) {
	w.credit = accountType != contracts.AccountAsset && accountType != contracts.AccountExpense
	w.running = net
	if w.credit {
		w.running = -net
	}
}

// row writes one line of the sheet followed by the running balance.
func (w *ledgerWriter) row(a contracts.Account, l infrastructure.LedgerAllRow) {
	s := w.s
	cells := []any{s.at(lookText, a.Code), s.at(lookText, a.Name), s.at(lookDate, excelDay(l.Date)), s.at(lookText, l.Number),
		s.at(lookText, plainMemo(l.Memo)), s.at(lookText, w.parties[l.PartyID]), s.at(lookText, w.products[l.ProductID])}
	if w.rep.Multi {
		cells = append(cells, s.at(lookText, w.rep.branchNames[l.BranchID]))
	}
	s.put(0, append(cells, s.at(lookMoney, l.Debit), s.at(lookMoney, l.Credit), s.at(lookMoney, w.running))...)
}
