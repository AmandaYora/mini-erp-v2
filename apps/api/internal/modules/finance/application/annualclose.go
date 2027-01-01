package application

import (
	"context"
	"math"
	"sort"
	"strconv"
	"strings"

	companycontracts "mini-erp/internal/modules/company/contracts"
	"mini-erp/internal/modules/finance/contracts"
	"mini-erp/internal/modules/finance/infrastructure"
	"mini-erp/internal/shared/apperror"
	"mini-erp/internal/shared/money"
	"mini-erp/internal/shared/timeutil"
)

// The annual close workbook (analysis/006): one calendar year of the
// commercial books in eight sheets that are checked against each other.
//
// There is no closing journal in this system, so income and expense accounts
// accumulate for life. A yearly statement must start them at zero: everything
// they earned before 1 January is shown as retained earnings instead (K3).

// topExpenseCount is how many of the largest expense entries are itemised.
const topExpenseCount = 25

// retainedBefore / profitOfYear name the two derived equity rows.
const (
	retainedBefore = "Laba ditahan (sebelum tahun buku)"
	profitOfYear   = "Laba tahun buku"
)

// SetCompany injects the company identity printed on the annual workbook
// (composition-root privilege).
func (s *Service) SetCompany(c companycontracts.CompanyClient) { s.company = c }

// SidePair is an amount split over its debit and credit side.
type SidePair struct{ Debit, Credit int64 }

// sideOf places a debit-minus-credit net on the side it belongs to.
func sideOf(net int64) SidePair {
	if net >= 0 {
		return SidePair{Debit: net}
	}
	return SidePair{Credit: -net}
}

func (p *SidePair) add(o SidePair) { p.Debit += o.Debit; p.Credit += o.Credit }

// AnnualTrialRow is one account of the yearly trial balance.
type AnnualTrialRow struct {
	Code, Name, Type           string
	Opening, Movement, Closing SidePair
}

// MonthlyRow is one income/expense account over the twelve months, signed in
// its section's natural direction (like PLLine).
type MonthlyRow struct {
	Code, Name string
	Months     [12]int64
	Total      int64
}

// MonthlySection is a group of accounts with its footing.
type MonthlySection struct {
	Rows  []MonthlyRow
	Total MonthlyRow
}

func (m *MonthlySection) add(r MonthlyRow) {
	for i, v := range r.Months {
		r.Total += v
		m.Total.Months[i] += v
	}
	m.Total.Total += r.Total
	m.Rows = append(m.Rows, r)
}

// BalanceRow is one balance-sheet account at the end of the year and at the
// end of the year before, in its section's natural direction.
type BalanceRow struct {
	Code, Name string
	End, Prior int64
}

// BalanceSection is a group of balance rows with its footing.
type BalanceSection struct {
	Rows       []BalanceRow
	End, Prior int64
}

func (b *BalanceSection) add(r BalanceRow) {
	b.End += r.End
	b.Prior += r.Prior
	b.Rows = append(b.Rows, r)
}

// PartySection is one control account (Piutang / Hutang) by counterparty.
type PartySection struct {
	AccountCode, AccountName string
	Parties                  []PartyBalance
	// Unassigned is what the account holds without a counterparty.
	Unassigned int64
	// Balance is the control account itself: Parties + Unassigned.
	Balance int64
	// Aging is the open documents behind the balance; Documents their total.
	Aging     AgingBuckets
	Documents int64
}

// AnnualStockRow is one product's stock value at the end of the year.
type AnnualStockRow struct {
	ProductID  int64
	Code, Name string
	Qty        float64
	Value      int64
}

// AnnualInventory is the cost ledger at the end of the year next to the books.
type AnnualInventory struct {
	Rows []AnnualStockRow
	// Residual is value left on positions without stock.
	Residual int64
	// Total is Rows + Residual; TransferNet the part moved without a journal.
	Total, TransferNet int64
	Book, Tolerance    int64
}

// Expected is what the inventory account should hold.
func (i *AnnualInventory) Expected() int64 { return i.Total - i.TransferNet }

// AnnualExpense is one of the year's largest expense entries.
type AnnualExpense struct {
	Date, Number, Code, Account, Memo, Party, Branch string
	Amount                                           int64
}

// AnnualTotals are the headline figures of one year.
type AnnualTotals struct {
	Revenue, Cogs, Gross, Expense, Profit int64
	Assets, Liabilities, Equity, Cash     int64
}

// AnnualCheck compares two figures that must agree.
type AnnualCheck struct {
	Name        string
	LeftLabel   string
	Left        int64
	RightLabel  string
	Right       int64
	Tolerance   int64
	Explanation string
}

// Diff is Left − Right.
func (c AnnualCheck) Diff() int64 { return c.Left - c.Right }

// OK reports whether the two figures agree within the tolerance.
func (c AnnualCheck) OK() bool { return absInt64(c.Diff()) <= c.Tolerance }

// AnnualReport is every figure of the workbook except the ledger lines, which
// are streamed while the file is written.
type AnnualReport struct {
	Year       int
	Start, End string
	// Provisional: the year has not ended yet, so End is today.
	Provisional bool
	Company     string
	Branches    []string
	Multi       bool
	BooksStart  string
	// FirstMonth..LastMonth are the months of the year the books cover.
	FirstMonth, LastMonth int

	Trial       []AnnualTrialRow
	TrialTotal  AnnualTrialRow
	Revenue     MonthlySection
	Cogs        MonthlySection
	Expense     MonthlySection
	Assets      BalanceSection
	Liabilities BalanceSection
	Equity      BalanceSection
	Receivable  PartySection
	Payable     PartySection
	Inventory   AnnualInventory
	TopExpenses []AnnualExpense

	Current, Prior AnnualTotals
	// Unposted counts the documents of the year still without a journal;
	// OpenMonths the months of the year whose books are not closed yet.
	Unposted, OpenMonths int
	// UncountedStock are products still sitting on their imported opening
	// quantity today, and the stock value resting on them (alert A7).
	UncountedStock int64
	UncountedValue int64

	branchNames map[int64]string
	scope       []int64
}

// annualWindow is the year as the reads need it.
type annualWindow struct {
	from, to     string // YYYY-MM-DD, inclusive
	start, end   string // the same days as timestamps
	priorEnd     string // last day before the year, as a timestamp
	beforeUTC    string // first instant after the window, UTC
	provisional  bool
	months       int // months the window touches
	year         int
	priorFrom    string
	priorThrough string
}

// newAnnualWindow validates the year. A running year ends today; a year that
// has not begun is refused.
func newAnnualWindow(year int, today string) (annualWindow, error) {
	w := annualWindow{year: year, from: strconv.Itoa(year) + "-01-01", to: strconv.Itoa(year) + "-12-31", months: 12}
	if !validYearMonth(year, 1) {
		return w, apperror.Validation("", []apperror.FieldError{{Field: "year", Message: "tahun tidak valid"}})
	}
	if w.from > today {
		return w, apperror.Validation("", []apperror.FieldError{{Field: "year", Message: "tahun ini belum dimulai"}})
	}
	if w.to > today {
		w.to, w.provisional = today, true
		w.months, _ = strconv.Atoi(today[5:7])
	}
	last, err := timeutil.ParseDateInput(w.to)
	if err != nil {
		return w, apperror.Internal(err)
	}
	w.start, w.end = w.from+" 00:00:00", w.to+" 23:59:59"
	w.priorFrom, w.priorThrough = strconv.Itoa(year-1)+"-01-01", strconv.Itoa(year-1)+"-12-31"
	w.priorEnd = w.priorThrough + " 23:59:59"
	w.beforeUTC = last.AddDate(0, 0, 1).UTC().Format("2006-01-02 15:04:05")
	return w, nil
}

// AnnualReport computes the year's figures for the branch in scope: the session
// branch, or the ctx branch set of an "all branches" report.
func (s *Service) AnnualReport(ctx context.Context, branchID int64, year int) (*AnnualReport, error) {
	w, err := newAnnualWindow(year, timeutil.TodayWIB())
	if err != nil {
		return nil, err
	}
	rep := &AnnualReport{Year: year, Start: w.from, End: w.to, Provisional: w.provisional}
	s.annualIdentity(ctx, branchID, rep)
	if rep.BooksStart, err = s.repo.BooksStart(ctx, branchID); err != nil {
		return nil, apperror.Internal(err)
	}
	rep.FirstMonth, rep.LastMonth = activeMonths(rep.BooksStart, w)
	// Before the figures, because it also costs freshly moved stock
	// (UnpostedSources): the inventory below then reads a complete ledger.
	if err := s.annualReadiness(ctx, rep, w); err != nil {
		return nil, err
	}
	if err := s.annualBooks(ctx, branchID, rep, w); err != nil {
		return nil, err
	}
	if rep.Receivable, err = s.annualParties(ctx, branchID, rep, "receivable"); err != nil {
		return nil, err
	}
	if rep.Payable, err = s.annualParties(ctx, branchID, rep, "payable"); err != nil {
		return nil, err
	}
	if err := s.annualInventory(ctx, branchID, rep, w); err != nil {
		return nil, err
	}
	return rep, s.annualTopExpenses(ctx, branchID, rep, w)
}

// annualIdentity fills who the workbook is about. Best effort, like every
// other report decoration: a missing name never blocks the figures.
func (s *Service) annualIdentity(ctx context.Context, branchID int64, rep *AnnualReport) {
	rep.scope = []int64{branchID}
	if ids, ok := infrastructure.BranchSetFrom(ctx); ok {
		rep.scope = ids
	}
	rep.Multi = len(rep.scope) > 1
	rep.branchNames = s.branchNames(ctx, rep.scope)
	for _, id := range rep.scope {
		name := rep.branchNames[id]
		if name == "" {
			name = "Cabang " + strconv.FormatInt(id, 10)
		}
		rep.Branches = append(rep.Branches, name)
	}
	if s.company == nil {
		return
	}
	if p, err := s.company.GetProfile(ctx); err == nil && p != nil {
		rep.Company = p.LegalName
		if strings.TrimSpace(rep.Company) == "" {
			rep.Company = p.Name
		}
	}
}

// annualReadiness counts what still has to happen before the year is final.
func (s *Service) annualReadiness(ctx context.Context, rep *AnnualReport, w annualWindow) error {
	for _, b := range rep.scope {
		if err := s.countUnposted(ctx, b, rep, w); err != nil {
			return err
		}
		periods, err := s.ListPeriods(ctx, b)
		if err != nil {
			return err
		}
		rep.OpenMonths += rep.ActiveMonths() - rep.closedMonths(periods)
		stock, err := s.OpeningUnverified(ctx, b, 0)
		if err != nil {
			return err
		}
		rep.UncountedStock += stock.Count
		if stock.AmountRp != nil {
			rep.UncountedValue += *stock.AmountRp
		}
	}
	return nil
}

// countUnposted adds one branch's documents of the year without a journal.
func (s *Service) countUnposted(ctx context.Context, branchID int64, rep *AnnualReport, w annualWindow) error {
	queue, err := s.UnpostedSources(ctx, branchID)
	if err != nil {
		return err
	}
	for _, it := range queue {
		if !it.Ignored && inYear(it.Date, w) {
			rep.Unposted++
		}
	}
	return nil
}

// closedMonths counts the year's covered months whose books are closed.
func (r *AnnualReport) closedMonths(periods []*infrastructure.Period) int {
	n := 0
	for _, p := range periods {
		if p.Year == r.Year && p.Month >= r.FirstMonth && p.Month <= r.LastMonth && p.Status == "closed" {
			n++
		}
	}
	return n
}

// activeMonths is the part of the window the books cover: an ERP that started
// in July has no January to average over or to close.
func activeMonths(booksStart string, w annualWindow) (first, last int) {
	first, last = 1, w.months
	if booksStart >= w.from && booksStart <= w.to {
		first, _ = strconv.Atoi(booksStart[5:7])
	}
	return first, last
}

// ActiveMonths counts the months the books cover.
func (r *AnnualReport) ActiveMonths() int { return r.LastMonth - r.FirstMonth + 1 }

// inYear reports whether a document date falls inside the window.
func inYear(date string, w annualWindow) bool {
	return len(date) >= 10 && date[:10] >= w.from && date[:10] <= w.to
}

// annualBooks fills the trial balance, the monthly profit and loss and the
// balance sheet from two grouped footings plus last year's profit.
func (s *Service) annualBooks(ctx context.Context, branchID int64, rep *AnnualReport, w annualWindow) error {
	accounts, err := s.repo.ListAccounts(ctx, "")
	if err != nil {
		return apperror.Internal(err)
	}
	opening, err := s.footings(ctx, branchID, "", w.priorEnd, fullBooks)
	if err != nil {
		return apperror.Internal(err)
	}
	monthly, err := s.repo.MonthlyFootings(ctx, branchID, w.from, w.to)
	if err != nil {
		return apperror.Internal(err)
	}
	cogs, err := s.repo.MappingAccount(ctx, "cogs")
	if err != nil {
		return apperror.Internal(err)
	}
	prior, err := s.profitLoss(ctx, branchID, w.priorFrom+" 00:00:00", w.priorEnd, fullBooks)
	if err != nil {
		return err
	}
	b := annualBuilder{rep: rep, opening: opening, monthly: monthly}
	if cogs != nil {
		b.cogsID = cogs.ID
	}
	for _, a := range accounts {
		b.account(a)
	}
	b.finish(prior)
	return nil
}

// annualBuilder turns footings into the statements of the year.
type annualBuilder struct {
	rep     *AnnualReport
	opening map[int64][2]int64
	monthly map[int64]*infrastructure.MonthFootings
	cogsID  int64
	// cash is the closing balance of every cash and bank account.
	cash int64
	// retained is the lifetime profit before the year (credit-normal).
	retained int64
}

func (b *annualBuilder) account(a *contracts.Account) {
	open, hadOpening := b.opening[a.ID]
	months, moved := b.monthly[a.ID]
	if !hadOpening && !moved {
		return
	}
	if months == nil {
		months = &infrastructure.MonthFootings{}
	}
	net := open[0] - open[1]
	temporary := a.Type == contracts.AccountIncome || a.Type == contracts.AccountExpense
	if temporary {
		b.retained -= net
		net = 0
	}
	row := AnnualTrialRow{Code: a.Code, Name: a.Name, Type: a.Type, Opening: sideOf(net)}
	for _, m := range months {
		row.Movement.add(SidePair{Debit: m[0], Credit: m[1]})
	}
	closing := net + row.Movement.Debit - row.Movement.Credit
	row.Closing = sideOf(closing)
	if net != 0 || row.Movement != (SidePair{}) {
		b.trialRow(row)
	}
	if temporary {
		b.monthlyRow(a, months)
		return
	}
	if a.IsCash {
		b.cash += closing
	}
	b.balanceRow(a, closing, net)
}

func (b *annualBuilder) trialRow(row AnnualTrialRow) {
	t := &b.rep.TrialTotal
	t.Opening.add(row.Opening)
	t.Movement.add(row.Movement)
	t.Closing.add(row.Closing)
	b.rep.Trial = append(b.rep.Trial, row)
}

func (b *annualBuilder) monthlyRow(a *contracts.Account, months *infrastructure.MonthFootings) {
	row := MonthlyRow{Code: a.Code, Name: a.Name}
	sign, section := int64(1), &b.rep.Expense
	switch {
	case a.Type == contracts.AccountIncome:
		sign, section = -1, &b.rep.Revenue
	case a.ID == b.cogsID:
		section = &b.rep.Cogs
	}
	moved := false
	for i, m := range months {
		row.Months[i] = sign * (m[0] - m[1])
		moved = moved || m != [2]int64{}
	}
	if moved {
		section.add(row)
	}
}

func (b *annualBuilder) balanceRow(a *contracts.Account, end, prior int64) {
	sign, section := int64(-1), &b.rep.Equity
	switch a.Type {
	case contracts.AccountAsset:
		sign, section = 1, &b.rep.Assets
	case contracts.AccountLiability:
		section = &b.rep.Liabilities
	}
	if end != 0 || prior != 0 {
		section.add(BalanceRow{Code: a.Code, Name: a.Name, End: sign * end, Prior: sign * prior})
	}
}

// finish adds the derived equity rows and the headline figures.
func (b *annualBuilder) finish(prior *ProfitLoss) {
	rep := b.rep
	if b.retained != 0 {
		side := sideOf(-b.retained)
		b.trialRow(AnnualTrialRow{Name: retainedBefore, Type: contracts.AccountEquity, Opening: side, Closing: side})
	}
	gross := rep.Revenue.Total.Total - rep.Cogs.Total.Total
	profit := gross - rep.Expense.Total.Total
	rep.Equity.add(BalanceRow{Name: retainedBefore, End: b.retained, Prior: b.retained - prior.Profit})
	rep.Equity.add(BalanceRow{Name: profitOfYear, End: profit, Prior: prior.Profit})
	rep.Current = AnnualTotals{Revenue: rep.Revenue.Total.Total, Cogs: rep.Cogs.Total.Total, Gross: gross,
		Expense: rep.Expense.Total.Total, Profit: profit,
		Assets: rep.Assets.End, Liabilities: rep.Liabilities.End, Equity: rep.Equity.End, Cash: b.cash}
	rep.Prior = AnnualTotals{Revenue: prior.Revenue, Cogs: prior.Cogs, Gross: prior.Gross,
		Expense: prior.Expense, Profit: prior.Profit,
		Assets: rep.Assets.Prior, Liabilities: rep.Liabilities.Prior, Equity: rep.Equity.Prior}
}

// annualParties reads one control account by counterparty, and the open
// documents behind it, at the end of the window.
func (s *Service) annualParties(ctx context.Context, branchID int64, rep *AnnualReport, kind string) (PartySection, error) {
	read := s.Receivables
	if kind == "payable" {
		read = s.Payables
	}
	var out PartySection
	parties, total, err := read(ctx, branchID, rep.End)
	if err != nil {
		return out, err
	}
	out.Parties = parties
	for _, b := range rep.scope {
		// Documents are a per-branch read; the single-branch set keeps the
		// control account on the same branch.
		aging, err := s.AgingDocuments(WithBranchScope(ctx, []int64{b}), b, kind, rep.End)
		if err != nil {
			return out, err
		}
		out.AccountCode, out.AccountName = aging.AccountCode, aging.AccountName
		out.Balance += aging.GLBalance
		out.Documents += aging.Total
		out.Aging.Current += aging.Buckets.Current
		out.Aging.D31_60 += aging.Buckets.D31_60
		out.Aging.D61_90 += aging.Buckets.D61_90
		out.Aging.Over90 += aging.Buckets.Over90
	}
	out.Unassigned = out.Balance - total
	return out, nil
}

// annualInventory values the stock at the end of the window, largest first.
func (s *Service) annualInventory(ctx context.Context, branchID int64, rep *AnnualReport, w annualWindow) error {
	positions, transferNet, err := s.repo.CostPositionsAsOf(ctx, branchID, w.beforeUTC)
	if err != nil {
		return apperror.Internal(err)
	}
	inv := &rep.Inventory
	inv.TransferNet = int64(math.Round(transferNet))
	byProduct := map[int64]*AnnualStockRow{}
	var ids []int64
	for _, p := range positions {
		value := money.Round(p.Total)
		inv.Total += value
		if p.Qty <= 1e-9 {
			inv.Residual += value
			continue
		}
		row := byProduct[p.ProductID]
		if row == nil {
			row = &AnnualStockRow{ProductID: p.ProductID}
			byProduct[p.ProductID] = row
			ids = append(ids, p.ProductID)
		}
		row.Qty += p.Qty
		row.Value += value
	}
	// Same allowance as ReconcileInventory: rounding per position.
	inv.Tolerance = 100 + int64(len(positions))
	labels := s.productLabels(ctx, ids)
	for _, id := range ids {
		row := *byProduct[id]
		row.Code, row.Name = labels[id].Code, labels[id].Name
		inv.Rows = append(inv.Rows, row)
	}
	sort.Slice(inv.Rows, func(i, j int) bool {
		if inv.Rows[i].Value == inv.Rows[j].Value {
			return inv.Rows[i].Code < inv.Rows[j].Code
		}
		return inv.Rows[i].Value > inv.Rows[j].Value
	})
	account, err := s.repo.MappingAccount(ctx, "inventory")
	if err != nil {
		return apperror.Internal(err)
	}
	if account == nil {
		return nil
	}
	for _, r := range rep.Trial {
		if r.Code == account.Code {
			inv.Book = r.Closing.Debit - r.Closing.Credit
		}
	}
	return nil
}

// automaticExpenses are the accounts the system posts by itself, often as
// pairs that cancel out. A single leg there says nothing about spending.
var automaticExpenses = []string{"cogs", "writeoff", "adjustment", "rounding_difference", "purchase_return_difference"}

// annualTopExpenses itemises the largest expense entries people recorded.
func (s *Service) annualTopExpenses(ctx context.Context, branchID int64, rep *AnnualReport, w annualWindow) error {
	mappings, err := s.repo.ListMappings(ctx)
	if err != nil {
		return apperror.Internal(err)
	}
	var exclude []int64
	for _, key := range automaticExpenses {
		if a := mappings[key]; a != nil {
			exclude = append(exclude, a.ID)
		}
	}
	legs, err := s.repo.TopExpenseLegs(ctx, branchID, w.start, w.end, exclude, topExpenseCount)
	if err != nil {
		return apperror.Internal(err)
	}
	accounts, err := s.accountsByID(ctx)
	if err != nil {
		return err
	}
	ids := make([]int64, 0, len(legs))
	for _, l := range legs {
		ids = append(ids, l.PartyID)
	}
	parties := s.partyLabels(ctx, ids)
	for _, l := range legs {
		a := accounts[l.AccountID]
		rep.TopExpenses = append(rep.TopExpenses, AnnualExpense{Date: l.Date, Number: l.Number, Code: a.Code,
			Account: a.Name, Memo: plainMemo(l.Memo), Party: parties[l.PartyID].Name, Branch: rep.branchNames[l.BranchID], Amount: l.Debit})
	}
	return nil
}

// accountsByID indexes the chart of accounts.
func (s *Service) accountsByID(ctx context.Context) (map[int64]contracts.Account, error) {
	accounts, err := s.repo.ListAccounts(ctx, "")
	if err != nil {
		return nil, apperror.Internal(err)
	}
	out := make(map[int64]contracts.Account, len(accounts))
	for _, a := range accounts {
		out[a.ID] = *a
	}
	return out, nil
}

// Checks ties the sheets to each other. ledger is the footing of the general
// ledger sheet as it was actually written.
func (r *AnnualReport) Checks(ledger SidePair) []AnnualCheck {
	docs := func(name string, p PartySection) AnnualCheck {
		return AnnualCheck{Name: name + ": akun vs dokumen terbuka", LeftLabel: "Saldo akun " + p.AccountName, Left: p.Balance,
			RightLabel: "Sisa dokumen", Right: p.Documents,
			Explanation: "Selisih biasanya saldo awal atau penyesuaian tanpa dokumen, atau dokumen yang belum dijurnal."}
	}
	return []AnnualCheck{
		{Name: "Neraca saldo seimbang", LeftLabel: "Saldo akhir debit", Left: r.TrialTotal.Closing.Debit,
			RightLabel: "Saldo akhir kredit", Right: r.TrialTotal.Closing.Credit,
			Explanation: "Ada jurnal tidak seimbang. Periksa menu Integritas."},
		{Name: "Neraca seimbang", LeftLabel: "Total aset", Left: r.Assets.End,
			RightLabel: "Kewajiban + modal", Right: r.Liabilities.End + r.Equity.End,
			Explanation: "Ada jurnal tidak seimbang. Periksa menu Integritas."},
		{Name: "Buku besar vs neraca saldo (debit)", LeftLabel: "Mutasi buku besar", Left: ledger.Debit,
			RightLabel: "Mutasi neraca saldo", Right: r.TrialTotal.Movement.Debit,
			Explanation: "Rekap harian berbeda dari baris jurnal, atau ada posting saat berkas dibuat. Unduh ulang."},
		{Name: "Buku besar vs neraca saldo (kredit)", LeftLabel: "Mutasi buku besar", Left: ledger.Credit,
			RightLabel: "Mutasi neraca saldo", Right: r.TrialTotal.Movement.Credit,
			Explanation: "Rekap harian berbeda dari baris jurnal, atau ada posting saat berkas dibuat. Unduh ulang."},
		docs("Piutang", r.Receivable),
		docs("Hutang", r.Payable),
		{Name: "Persediaan: kartu stok vs akun", LeftLabel: "Nilai kartu stok", Left: r.Inventory.Expected(),
			RightLabel: "Saldo akun persediaan", Right: r.Inventory.Book, Tolerance: r.Inventory.Tolerance,
			Explanation: "Biasanya tanggal gerak barang berbeda dari tanggal jurnalnya, atau dokumen belum dijurnal."},
	}
}
