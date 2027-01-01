package application

import (
	"sort"
	"strconv"

	"github.com/xuri/excelize/v2"
)

// The opening sheet: headline figures, two charts, and the proof that the
// other sheets agree with each other.

func sortMonthlyDesc(rows []MonthlyRow) {
	sort.SliceStable(rows, func(i, j int) bool { return rows[i].Total > rows[j].Total })
}

const summaryColumns = 6

func writeSummarySheet(b *annualBook, rep *AnnualReport, checks []AnnualCheck, refs annualRefs) {
	s := b.sheet(sheetPlan{name: sheetSummary, widths: []float64{36, 24, 24, 24, 24, 62}})
	s.opening("Tutup Tahunan "+strconv.Itoa(rep.Year), rep, "")
	s.kpis(rep)
	s.summaryCharts(rep, refs)
	s.overview(rep)
	s.blank()
	s.checks(rep, checks)
	s.blank()
	s.contents()
	s.blank()
	s.notes(rep)
	s.flush()
}

// kpis is the strip of six headline figures.
func (s *annualSheet) kpis(rep *AnnualReport) {
	c := rep.Current
	ofRevenue := func(v int64) string {
		if c.Revenue == 0 {
			return " "
		}
		return percentText(share(v, c.Revenue)) + " dari omzet"
	}
	items := []struct {
		label string
		value int64
		note  string
	}{
		{labelRevenue, c.Revenue, "setelah retur"},
		{labelGross, c.Gross, ofRevenue(c.Gross)},
		{labelExpense, c.Expense, ofRevenue(c.Expense)},
		{labelProfit, c.Profit, ofRevenue(c.Profit)},
		{"Kas dan bank", c.Cash, "per " + longDay(rep.End)},
		{"Total aset", c.Assets, "per " + longDay(rep.End)},
	}
	var labels, values, notes []any
	for _, it := range items {
		labels = append(labels, s.at(look{ink: inkMuted, fill: fillSoft, top: inkNavy, indent: 1}, it.label))
		values = append(values, s.at(look{size: 16, bold: true, ink: inkNavy, fill: fillSoft, num: `#,##0;(#,##0);"–"`, align: "left", indent: 1}, it.value))
		notes = append(notes, s.at(look{ink: inkMuted, fill: fillSoft, indent: 1}, it.note))
	}
	s.put(20, labels...)
	s.put(28, values...)
	s.put(20, notes...)
}

// percentText is "27,1%" — decimal comma, like the application.
func percentText(v float64) string {
	raw := strconv.FormatFloat(v*100, 'f', 1, 64)
	return raw[:len(raw)-2] + "," + raw[len(raw)-1:] + "%"
}

// overview compares the year with the one before.
func (s *annualSheet) overview(rep *AnnualReport) {
	s.section("Ikhtisar", 5)
	s.head("Uraian", ">"+strconv.Itoa(rep.Year), ">"+strconv.Itoa(rep.Year-1), ">Perubahan", ">Perubahan %")
	c, p := rep.Current, rep.Prior
	for _, r := range []struct {
		label    string
		now, old int64
		strong   bool
	}{
		{labelRevenue, c.Revenue, p.Revenue, false},
		{"Harga pokok penjualan", c.Cogs, p.Cogs, false},
		{labelGross, c.Gross, p.Gross, true},
		{labelExpense, c.Expense, p.Expense, false},
		{labelProfit, c.Profit, p.Profit, true},
		{"Total aset", c.Assets, p.Assets, false},
		{"Total kewajiban", c.Liabilities, p.Liabilities, false},
		{"Total modal", c.Equity, p.Equity, false},
	} {
		l := lookText
		if r.strong {
			l = lookTotal
		}
		row := s.row + 1
		var change any = "–"
		if r.old != 0 {
			change = share(r.now-r.old, absInt64(r.old))
		}
		pct := l.as(fmtPercent)
		pct.align = "right"
		s.put(0, s.at(l, r.label), s.at(l.as(fmtMoney), r.now), s.at(l.as(fmtMoney), r.old),
			s.calc(l.as(fmtMoney), cellAt(2, row)+"-"+cellAt(3, row), r.now-r.old), s.at(pct, change))
	}
}

// checks prints each tie-out with both figures, so a reader can follow it.
func (s *annualSheet) checks(rep *AnnualReport, checks []AnnualCheck) {
	s.section("Pemeriksaan", summaryColumns)
	s.head("Yang dicocokkan", ">Angka 1", ">Angka 2", ">Selisih", "|Status", "Keterangan")
	for _, c := range checks {
		row := s.row + 1
		status, height := s.at(lookGood, "Cocok"), 0.0
		about := c.LeftLabel + " = " + c.RightLabel + "."
		if !c.OK() {
			status, height = s.at(lookWarn, "Perlu ditinjau"), 30
			about = c.LeftLabel + " ≠ " + c.RightLabel + ". " + c.Explanation
		}
		s.put(height, s.at(lookText, c.Name), s.at(lookMoney, c.Left), s.at(lookMoney, c.Right),
			s.calc(lookMoney, cellAt(2, row)+"-"+cellAt(3, row), c.Diff()), status, s.at(lookWrap, about))
	}
	s.readiness(readiness{"Dokumen belum dijurnal", rep.Unposted, 0, "Semua dokumen tahun ini sudah dijurnal.",
		"Jurnal dulu lewat Keuangan > Posting, lalu unduh ulang."})
	s.readiness(readiness{"Bulan yang belum ditutup", rep.OpenMonths, 0, "Semua bulan sudah ditutup; angka tidak akan berubah.",
		"Angka masih bisa berubah. Tutup lewat Keuangan > Periode."})
	s.readiness(readiness{"Produk dengan stok awal belum diopname", int(rep.UncountedStock), rep.UncountedValue, "Tidak ada.",
		"Angka 1 = jumlah produk, angka 2 = nilainya. Stoknya kemungkinan bukan stok fisik, sehingga total aset dan modal ikut meleset. Lihat Pantauan > Kesehatan Data."})
}

// readiness is a check against zero; value is the amount behind the count.
type readiness struct {
	name      string
	n         int
	value     int64
	good, bad string
}

func (s *annualSheet) readiness(r readiness) {
	status, about, height := s.at(lookGood, "Selesai"), r.good, 0.0
	if r.n > 0 {
		status, about = s.at(lookWarn, "Perlu ditinjau"), r.bad
	}
	if len(about) > 80 {
		height = 42
	}
	value := s.at(lookText, nil)
	if r.value != 0 {
		value = s.at(lookMoney, r.value)
	}
	s.put(height, s.at(lookText, r.name), s.at(lookMoney, r.n), value, s.at(lookText, nil), status, s.at(lookWrap, about))
}

func (s *annualSheet) contents() {
	s.section("Daftar isi", summaryColumns)
	link := lookLink
	link.bottom = inkRule
	for _, sh := range annualSheets[1:] {
		cells := append([]any{s.at(link, sh.name), s.at(lookText, sh.about)}, s.fill(lookText, summaryColumns-2)...)
		s.put(0, cells...)
		s.b.keep(s.b.f.SetCellHyperLink(s.name, cellAt(1, s.row), "'"+sh.name+"'!A1", "Location"))
	}
}

func (s *annualSheet) notes(rep *AnnualReport) {
	s.section("Catatan", summaryColumns)
	lines := []string{
		"Angka dalam rupiah utuh. Angka dalam kurung berarti minus; tanda – berarti nol.",
		"Akun pendapatan dan beban dihitung dari nol setiap 1 Januari. Laba tahun-tahun sebelumnya ada di " + retainedBefore + ".",
		"Beban usaha tidak memuat harga pokok penjualan (HPP).",
		"Sistem tidak membuat jurnal penyusutan aset dan jurnal penutup secara otomatis. Catat lewat jurnal manual bila diperlukan.",
	}
	if rep.Provisional {
		lines = append([]string{"SEMENTARA: tahun " + strconv.Itoa(rep.Year) + " belum berakhir. Angka dihitung sampai " + longDay(rep.End) + "."}, lines...)
	}
	if rep.BooksStart > rep.Start {
		lines = append(lines, "Pembukuan di sistem ini dimulai "+longDay(rep.BooksStart)+". Bulan sebelumnya kosong; nilainya sudah masuk ke saldo awal, tanpa rincian.")
	}
	for _, l := range lines {
		s.put(0, s.at(lookNote, l))
	}
}

// summaryCharts places the two charts side by side and reserves their rows.
func (s *annualSheet) summaryCharts(rep *AnnualReport, refs annualRefs) {
	months := func(row int) string {
		return "'" + sheetMonthly + "'!$" + colName(monthCol) + "$" + strconv.Itoa(row) + ":$" + colName(monthCol+11) + "$" + strconv.Itoa(row)
	}
	const headerRow = 5 // of the monthly sheet
	series := func(row int, color string) excelize.ChartSeries {
		return excelize.ChartSeries{Name: "'" + sheetMonthly + "'!$B$" + strconv.Itoa(row), Categories: months(headerRow), Values: months(row),
			Fill: excelize.Fill{Type: "pattern", Pattern: 1, Color: []string{color}}}
	}
	chart := baseChart("Omzet dan laba bersih per bulan", excelize.Col, 620, 300)
	chart.Series = []excelize.ChartSeries{series(refs.revenueRow, chartBlue), series(refs.profitRow, chartTeal)}
	chart.Legend = excelize.ChartLegend{Position: "bottom"}
	chart.YAxis.NumFmt = excelize.ChartNumFmt{CustomNumFmt: fmtMillions}
	chart.YAxis.MajorGridLines = true
	s.b.keep(s.b.f.AddChart(s.name, cellAt(1, s.row+1), chart))
	if refs.expenseLast >= refs.expenseFirst {
		s.expenseChart(cellAt(4, s.row+1), rep.Year, refs.expenseFirst, min(refs.expenseLast, refs.expenseFirst+4), 620, 300)
	}
	for range 19 {
		s.blank()
	}
}

// fmtMillions labels an axis in juta; the cells keep whole rupiah.
const fmtMillions = `#,##0,,"  jt";-#,##0,,"  jt";0`

func colName(col int) string {
	name, _ := excelize.ColumnNumberToName(col)
	return name
}

func baseChart(title string, kind excelize.ChartType, width, height uint) *excelize.Chart {
	plain := excelize.Font{Family: annualFont, Size: 9, Color: inkMuted}
	return &excelize.Chart{
		Type:      kind,
		Dimension: excelize.ChartDimension{Width: width, Height: height},
		// No Family here: excelize 2.9 panics on a chart title with one.
		Title:  []excelize.RichTextRun{{Text: title, Font: &excelize.Font{Size: 12, Bold: true, Color: inkNavy}}},
		XAxis:  excelize.ChartAxis{Font: plain},
		YAxis:  excelize.ChartAxis{Font: plain},
		Border: excelize.ChartLine{Type: excelize.ChartLineNone},
		Format: excelize.GraphicOptions{OffsetX: 4, OffsetY: 4, AltText: title},
	}
}

// expenseChart ranks the largest expense accounts as horizontal bars, labelled
// directly so no axis is needed to read them.
func (s *annualSheet) expenseChart(cell string, year, first, last int, width, height uint) {
	span := func(col string) string {
		return "'" + sheetExpense + "'!$" + col + "$" + strconv.Itoa(first) + ":$" + col + "$" + strconv.Itoa(last)
	}
	chart := baseChart("Beban usaha terbesar "+strconv.Itoa(year), excelize.Bar, width, height)
	chart.Series = []excelize.ChartSeries{{Name: "'" + sheetExpense + "'!$D$5", Categories: span("C"), Values: span("D"),
		Fill: excelize.Fill{Type: "pattern", Pattern: 1, Color: []string{chartBlue}}}}
	chart.Legend = excelize.ChartLegend{Position: "none"}
	chart.XAxis.ReverseOrder = true
	chart.YAxis.None = true
	chart.PlotArea = excelize.ChartPlotArea{ShowVal: true, NumFmt: excelize.ChartNumFmt{CustomNumFmt: `#,##0`}}
	s.b.keep(s.b.f.AddChart(s.name, cell, chart))
}
