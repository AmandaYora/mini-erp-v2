package application

import (
	"strconv"
	"strings"
	"time"

	"github.com/xuri/excelize/v2"

	"mini-erp/internal/shared/tableexport"
)

// Writing kit of the annual close workbook: one palette, one set of looks and
// a streamed sheet, so the eight sheets cannot drift apart (analysis/006
// DESAIN.md). Colours are the application's own theme tokens.
const (
	inkNavy    = "1E3A5F"
	inkText    = "121824"
	inkMuted   = "5C6470"
	inkRule    = "E0E3E8"
	inkWhite   = "FFFFFF"
	fillTotal  = "E8F1FC"
	fillSoft   = "F1F4F7"
	inkGood    = "0B7643"
	fillGood   = "E0F9E8"
	inkWarn    = "9D580C"
	fillWarn   = "FFF2D2"
	chartBlue  = "355E95"
	chartTeal  = "1AA598"
	heatHigh   = "A9C1E0"
	annualFont = "Calibri"
	centre     = "center"
)

const (
	fmtMoney   = `#,##0_);(#,##0);"–"_)`
	fmtPercent = `0.0%_);(0.0%);"–"_)`
	fmtQty     = `#,##0_);(#,##0);"–"_)`
	fmtQtyFrac = `#,##0.00_);(#,##0.00);"–"_)`
	fmtDate    = `dd/mm/yyyy`
)

// look is one cell style; equal looks share one style id.
type look struct {
	num         string
	size        float64
	bold        bool
	italic      bool
	link        bool
	ink         string
	fill        string
	align       string
	wrap        bool
	indent      int
	top, bottom string
}

var (
	lookTitle   = look{size: 18, bold: true, ink: inkNavy}
	lookSub     = look{ink: inkMuted}
	lookLink    = look{ink: chartBlue, link: true}
	lookSection = look{size: 12, bold: true, ink: inkNavy, bottom: inkNavy}
	lookHead    = look{bold: true, ink: inkWhite, fill: inkNavy, wrap: true}
	lookHeadR   = look{bold: true, ink: inkWhite, fill: inkNavy, wrap: true, align: "right"}
	lookHeadC   = look{bold: true, ink: inkWhite, fill: inkNavy, wrap: true, align: centre}
	lookText    = look{bottom: inkRule}
	lookWrap    = look{bottom: inkRule, wrap: true, ink: inkMuted}
	lookMoney   = look{num: fmtMoney, bottom: inkRule}
	lookPercent = look{num: fmtPercent, bottom: inkRule}
	lookDate    = look{num: fmtDate, bottom: inkRule, align: "left"}
	lookTotal   = look{bold: true, fill: fillTotal, top: inkNavy}
	lookNote    = look{ink: inkMuted}
	lookGood    = look{bold: true, ink: inkGood, fill: fillGood, bottom: inkRule, align: centre}
	lookWarn    = look{bold: true, ink: inkWarn, fill: fillWarn, bottom: inkRule, align: centre}
)

// as returns the look with another number format.
func (l look) as(num string) look { l.num = num; return l }

// centred returns the look with centred text.
func (l look) centred() look { l.align = centre; return l }

// annualBook is the workbook being written.
type annualBook struct {
	f      *excelize.File
	styles map[look]int
	err    error
}

func newAnnualBook() *annualBook {
	return &annualBook{f: excelize.NewFile(), styles: map[look]int{}}
}

// keep records the first failure; every later call is then a no-op for the
// caller, which checks err once at the end.
func (b *annualBook) keep(err error) {
	if b.err == nil && err != nil {
		b.err = err
	}
}

// style resolves a look to its style id, creating it once.
func (b *annualBook) style(l look) int {
	if id, ok := b.styles[l]; ok {
		return id
	}
	size, ink := l.size, l.ink
	if size == 0 {
		size = 10
	}
	if ink == "" {
		ink = inkText
	}
	st := &excelize.Style{
		Font:      &excelize.Font{Family: annualFont, Size: size, Bold: l.bold, Italic: l.italic, Color: ink},
		Alignment: &excelize.Alignment{Vertical: centre, Horizontal: l.align, WrapText: l.wrap, Indent: l.indent},
	}
	if l.indent > 0 && l.align == "" {
		st.Alignment.Horizontal = "left" // an indent needs an explicit side
	}
	if l.link {
		st.Font.Underline = "single"
	}
	if l.fill != "" {
		st.Fill = excelize.Fill{Type: "pattern", Pattern: 1, Color: []string{l.fill}}
	}
	if l.top != "" {
		st.Border = append(st.Border, excelize.Border{Type: "top", Color: l.top, Style: 1})
	}
	if l.bottom != "" {
		st.Border = append(st.Border, excelize.Border{Type: "bottom", Color: l.bottom, Style: 1})
	}
	if l.num != "" {
		num := l.num
		st.CustomNumFmt = &num
	}
	id, err := b.f.NewStyle(st)
	b.keep(err)
	b.styles[l] = id
	return id
}

// annualSheet appends rows to one sheet. Widths and panes are fixed when it is
// created: a streamed sheet cannot change them afterwards.
type annualSheet struct {
	b    *annualBook
	name string
	sw   *excelize.StreamWriter
	row  int
}

// sheetPlan is what must be known before the first row.
type sheetPlan struct {
	name   string
	widths []float64
	// freezeCols/freezeRows keep the key columns and the header in view.
	freezeCols, freezeRows int
}

func (b *annualBook) sheet(p sheetPlan) *annualSheet {
	s := &annualSheet{b: b, name: p.name}
	// Before the stream writer exists: it writes these properties when created.
	off, fit := false, true
	b.keep(b.f.SetSheetView(p.name, 0, &excelize.ViewOptions{ShowGridLines: &off}))
	tab := inkNavy
	b.keep(b.f.SetSheetProps(p.name, &excelize.SheetPropsOptions{FitToPage: &fit, TabColorRGB: &tab}))
	sw, err := b.f.NewStreamWriter(p.name)
	if err != nil {
		b.keep(err)
		return s
	}
	s.sw = sw
	for i, w := range p.widths {
		b.keep(sw.SetColWidth(i+1, i+1, w))
		// The stream ignores this copy; chart placement measures columns by it.
		col := colName(i + 1)
		b.keep(b.f.SetColWidth(p.name, col, col, w))
	}
	if p.freezeCols > 0 || p.freezeRows > 0 {
		pane := "bottomRight"
		switch {
		case p.freezeCols == 0:
			pane = "bottomLeft"
		case p.freezeRows == 0:
			pane = "topRight"
		}
		b.keep(sw.SetPanes(&excelize.Panes{Freeze: true, XSplit: p.freezeCols, YSplit: p.freezeRows,
			TopLeftCell: cellAt(p.freezeCols+1, p.freezeRows+1), ActivePane: pane}))
	}
	b.page(p)
	return s
}

// page sets up printing: A4 landscape, one page wide, numbered, with the
// header rows repeated.
func (b *annualBook) page(p sheetPlan) {
	a4, wide, tall, landscape := 9, 1, 0, "landscape"
	b.keep(b.f.SetPageLayout(p.name, &excelize.PageLayoutOptions{Size: &a4, Orientation: &landscape, FitToWidth: &wide, FitToHeight: &tall}))
	side, top, bottom := 0.4, 0.5, 0.6
	b.keep(b.f.SetPageMargins(p.name, &excelize.PageLayoutMarginsOptions{Left: &side, Right: &side, Top: &top, Bottom: &bottom}))
	b.keep(b.f.SetHeaderFooter(p.name, &excelize.HeaderFooterOptions{OddFooter: "&L&8&A&R&8Halaman &P dari &N"}))
	if p.freezeRows > 0 {
		row := strconv.Itoa(p.freezeRows)
		b.keep(b.f.SetDefinedName(&excelize.DefinedName{Name: "_xlnm.Print_Titles", Scope: p.name,
			RefersTo: "'" + p.name + "'!$" + row + ":$" + row}))
	}
}

// at styles a value.
func (s *annualSheet) at(l look, v any) excelize.Cell {
	return excelize.Cell{StyleID: s.b.style(l), Value: v}
}

// calc styles a formula together with the value the server computed, so
// previewers that do not calculate still show the figure.
func (s *annualSheet) calc(l look, formula string, v any) excelize.Cell {
	return excelize.Cell{StyleID: s.b.style(l), Formula: formula, Value: v}
}

// put appends a row and returns its number. height 0 keeps the default.
func (s *annualSheet) put(height float64, cells ...any) int {
	s.row++
	if s.sw == nil || s.b.err != nil {
		return s.row
	}
	var opts []excelize.RowOpts
	if height > 0 {
		opts = append(opts, excelize.RowOpts{Height: height})
	}
	s.b.keep(s.sw.SetRow(cellAt(1, s.row), cells, opts...))
	return s.row
}

func (s *annualSheet) blank() { s.put(0) }

// fill repeats a look over n empty cells.
func (s *annualSheet) fill(l look, n int) []any {
	out := make([]any, n)
	for i := range out {
		out[i] = s.at(l, "")
	}
	return out
}

// head writes a table header; ">" right-aligns a name and "|" centres it.
func (s *annualSheet) head(names ...string) int {
	cells := make([]any, len(names))
	for i, n := range names {
		if right, ok := strings.CutPrefix(n, ">"); ok {
			cells[i] = s.at(lookHeadR, right)
			continue
		}
		if middle, ok := strings.CutPrefix(n, "|"); ok {
			cells[i] = s.at(lookHeadC, middle)
			continue
		}
		cells[i] = s.at(lookHead, n)
	}
	return s.put(24, cells...)
}

// section writes a heading ruled over n columns.
func (s *annualSheet) section(title string, n int) int {
	return s.put(22, append([]any{s.at(lookSection, title)}, s.fill(lookSection, n-1)...)...)
}

// opening writes the title block every sheet starts with (A1 = title).
func (s *annualSheet) opening(title string, rep *AnnualReport, note string) {
	s.put(30, s.at(lookTitle, title))
	s.put(0, s.at(lookSub, rep.subtitle()))
	if s.name == sheetSummary {
		s.blank()
		return
	}
	s.put(0, s.at(lookLink, "Kembali ke Ringkasan"))
	s.b.keep(s.b.f.SetCellHyperLink(s.name, cellAt(1, s.row), "'"+sheetSummary+"'!A1", "Location"))
	s.put(0, s.at(lookNote, note))
}

func (s *annualSheet) flush() {
	if s.sw != nil && s.b.err == nil {
		s.b.keep(s.sw.Flush())
	}
}

// cellAt is "B7" for (2, 7). Coordinates here are always in range.
func cellAt(col, row int) string {
	name, _ := excelize.CoordinatesToCellName(col, row)
	return name
}

// sumOf is SUM over rows from..to of a column.
func sumOf(col, from, to int) string { return "SUM(" + cellAt(col, from) + ":" + cellAt(col, to) + ")" }

var excelEpoch = time.Date(1899, 12, 30, 0, 0, 0, 0, time.UTC)

// excelDay turns YYYY-MM-DD into Excel's day number; malformed input stays text.
func excelDay(day string) any {
	t, err := time.Parse("2006-01-02", day)
	if err != nil {
		return day
	}
	return int(t.Sub(excelEpoch).Hours() / 24)
}

// plainMemo makes a journal memo readable on one line: the machine tag the
// data migration put in front ("[L:event:JRN/…] ") repeats the number column.
func plainMemo(memo string) string {
	if strings.HasPrefix(memo, "[L:") {
		if _, rest, ok := strings.Cut(memo, "]"); ok {
			memo = rest
		}
	}
	return strings.Join(strings.Fields(memo), " ")
}

// shorten cuts long text to max runes.
func shorten(s string, limit int) string { return tableexport.Truncate(s, limit) }

// longDay is "31 Desember 2026".
func longDay(day string) string {
	t, err := time.Parse("2006-01-02", day)
	if err != nil {
		return day
	}
	return strconv.Itoa(t.Day()) + " " + monthLabel(int(t.Month())) + " " + strconv.Itoa(t.Year())
}

// subtitle says whose books these are, for when, and in what unit.
func (r *AnnualReport) subtitle() string {
	who := strings.Join(r.Branches, ", ")
	if r.Company != "" {
		who = r.Company + ", " + who
	}
	text := who + ". " + longDay(r.Start) + " – " + longDay(r.End) + ", dalam rupiah."
	if r.Provisional {
		text += " SEMENTARA: tahun belum berakhir."
	}
	return text
}
