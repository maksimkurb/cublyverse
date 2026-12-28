// Package pdf prints the sheets of internal/xlsx on portrait A4, so a report
// has the same contents in both files.
package pdf

import (
	"bytes"
	_ "embed"
	"fmt"
	"math"
	"strconv"
	"strings"
	"time"

	"codeberg.org/go-pdf/fpdf"

	"github.com/maksimkurb/cublyverse/internal/xlsx"
)

// MIMEType is the type of the file.
const MIMEType = "application/pdf"

// Noto Sans with the Latin, Greek and Cyrillic letters only (fonts/OFL.txt).
var (
	//go:embed fonts/NotoSans-Regular.ttf
	fontRegular []byte
	//go:embed fonts/NotoSans-Bold.ttf
	fontBold []byte
)

// The page, millimetres.
const (
	pageWidth, pageHeight = 210.0, 297.0
	side, top, bottom     = 10.0, 17.0, 15.0
	width                 = pageWidth - 2*side
	limit                 = pageHeight - bottom

	font = "noto"
	// fontSize is the text of a table whose columns are at most fullWidth
	// characters wide together; wider tables get smaller letters.
	fontSize  = 9.5
	fullWidth = 98.0
	// lineHeight is the height of a line per point of the font.
	lineHeight = 0.47
	padding    = 1.0
	missing    = '\u25a1'
)

type rgb struct{ r, g, b int }

var (
	black  = rgb{0, 0, 0}
	muted  = rgb{89, 89, 89}
	border = rgb{166, 166, 166}
	grid   = rgb{217, 217, 217}
	fills  = map[xlsx.Style]rgb{
		xlsx.Head: {231, 230, 230}, xlsx.Yellow: {255, 242, 204}, xlsx.Red: {248, 203, 173}, xlsx.Blue: {221, 235, 247},
	}
)

type printer struct {
	*fpdf.Fpdf
}

// newPrinter returns an empty file with the caption at the top of every page.
func newPrinter(caption string) printer {
	p := printer{fpdf.New("P", "mm", "A4", "")}
	p.SetTitle(caption, true)
	p.SetMargins(side, top, side)
	p.SetAutoPageBreak(false, 0)
	p.SetCellMargin(padding)
	p.AddUTF8FontFromBytes(font, "", fontRegular)
	p.AddUTF8FontFromBytes(font, "B", fontBold)
	p.AliasNbPages("{pages}")
	p.SetHeaderFunc(func() {
		p.color(muted)
		p.SetFont(font, "", 8)
		p.SetXY(side, 7)
		p.CellFormat(width, 5, p.fit(clean(caption), width-2*padding), "", 0, "L", false, 0, "")
		p.SetY(top)
	})
	p.SetFooterFunc(func() {
		p.color(muted)
		p.SetFont(font, "", 8)
		// The number of pages is not known yet, so the text cannot end at the right.
		p.SetXY(side, pageHeight-11)
		p.CellFormat(width, 5, fmt.Sprintf("Страница %d из {pages}", p.PageNo()), "", 0, "L", false, 0, "")
	})
	return p
}

// Build returns the file. The caption is printed at the top of every page.
func Build(caption string, sheets []xlsx.Sheet) ([]byte, error) {
	p := newPrinter(caption)
	for i, sheet := range sheets {
		// Plain tables follow one another and save paper.
		if i == 0 || sheet.Free || sheets[i-1].Free {
			p.AddPage()
		}
		if err := p.sheet(sheet); err != nil {
			return nil, fmt.Errorf("sheet %q: %w", sheet.Name, err)
		}
	}
	var out bytes.Buffer
	if err := p.Output(&out); err != nil {
		return nil, fmt.Errorf("write the file: %w", err)
	}
	return out.Bytes(), nil
}

func (p printer) color(c rgb) { p.SetTextColor(c.r, c.g, c.b) }

// sheet prints the rows, then the charts.
func (p printer) sheet(sheet xlsx.Sheet) error {
	total := 0.0
	for _, column := range sheet.Columns {
		total += column.Width
	}
	columns := make([]float64, len(sheet.Columns))
	for i, column := range sheet.Columns {
		columns[i] = width * column.Width / total
	}
	size := fontSize * min(1, fullWidth/max(total, 1))
	rows := sheet.Rows
	var head []any
	if !sheet.Free {
		for _, column := range sheet.Columns {
			head = append(head, xlsx.Styled{Text: column.Title, Style: xlsx.Head})
		}
		rows = append([][]any{{xlsx.Styled{Text: sheet.Name, Style: xlsx.Heading}}, head}, rows...)
		if p.GetY() > top {
			p.Ln(6)
			// The heading does not stay at the bottom without its table.
			if p.GetY() > limit-40 {
				p.AddPage()
			}
		}
	}
	if sheet.OnePage {
		charts := 0.0
		for _, chart := range sheet.Charts {
			charts += chart.Height + chartGap
		}
		for range 12 {
			height := charts
			for _, row := range rows {
				cells, err := p.measure(row, columns, size)
				if err != nil {
					return err
				}
				height += cells.height
			}
			if height <= limit-p.GetY() {
				break
			}
			size *= 0.95
		}
	}
	for _, row := range rows {
		cells, err := p.measure(row, columns, size)
		if err != nil {
			return err
		}
		if p.GetY()+cells.height > limit {
			p.AddPage()
			if head != nil {
				again, err := p.measure(head, columns, size)
				if err != nil {
					return err
				}
				p.row(again, columns, size)
			}
		}
		p.row(cells, columns, size)
	}
	for _, chart := range sheet.Charts {
		if p.GetY()+chart.Height > limit {
			p.AddPage()
		}
		y := p.GetY()
		p.chart(chart, y)
		p.SetY(y + chart.Height + chartGap)
	}
	return nil
}

type cell struct {
	lines  []string
	style  xlsx.Style
	styled bool
	centre bool
}

type row struct {
	cells  []cell
	height float64
	// line is a title, a heading or a note over the whole width.
	line bool
}

// lineFonts are the sizes of the text outside the tables, relative to them.
var lineFonts = map[xlsx.Style]float64{xlsx.Title: 1.7, xlsx.Heading: 1.2, xlsx.Note: 0.85}

func bold(style xlsx.Style) string {
	if style == xlsx.Title || style == xlsx.Heading || style == xlsx.Head {
		return "B"
	}
	return ""
}

// measure formats the cells, breaks their text into lines and finds the height.
func (p printer) measure(values []any, columns []float64, size float64) (row, error) {
	if len(values) == 0 {
		return row{height: size * lineHeight * 0.8}, nil
	}
	if first, ok := values[0].(xlsx.Styled); ok && lineFonts[first.Style] != 0 {
		size *= lineFonts[first.Style]
		p.SetFont(font, bold(first.Style), size)
		lines := p.wrap(first.Text, width)
		return row{cells: []cell{{lines: lines, style: first.Style, styled: true}}, line: true, height: float64(len(lines))*size*lineHeight + padding}, nil
	}
	if len(values) > len(columns) {
		return row{}, fmt.Errorf("a row of %d cells in %d columns", len(values), len(columns))
	}
	out := row{}
	for i, value := range values {
		text, item := "", cell{}
		switch v := value.(type) {
		case nil:
		case string:
			text = v
		case xlsx.Styled:
			text, item.style, item.styled, item.centre = v.Text, v.Style, true, v.Style == xlsx.Head
		case int:
			text, item.centre = strconv.Itoa(v), true
		case float64:
			text, item.centre = strings.Replace(strconv.FormatFloat(v, 'f', 1, 64), ".", ",", 1), true
		case xlsx.Date:
			text, item.centre = time.Time(v).Format("02.01.2006 15:04"), true
		case xlsx.Month:
			text, item.centre = time.Time(v).Format("01.2006"), true
		default:
			return row{}, fmt.Errorf("unsupported type %T", value)
		}
		style := ""
		if item.styled {
			style = bold(item.style)
		}
		p.SetFont(font, style, size)
		item.lines = p.wrap(text, columns[i])
		out.cells = append(out.cells, item)
		out.height = max(out.height, float64(len(item.lines))*size*lineHeight+padding)
	}
	return out, nil
}

// row prints a measured row and moves under it.
func (p printer) row(r row, columns []float64, size float64) {
	x, y := side, p.GetY()
	p.SetDrawColor(border.r, border.g, border.b)
	p.SetLineWidth(0.2)
	for i, item := range r.cells {
		w, align, style := width, "L", ""
		cellSize := size
		if r.line {
			cellSize *= lineFonts[item.style]
		} else {
			w = columns[i]
		}
		if item.centre {
			align = "C"
		}
		if item.styled {
			style = bold(item.style)
		}
		p.color(black)
		if item.styled && item.style == xlsx.Note {
			p.color(muted)
		}
		if !r.line {
			mode := "D"
			if fill, ok := fills[item.style]; ok && item.styled {
				p.SetFillColor(fill.r, fill.g, fill.b)
				mode = "FD"
			}
			p.Rect(x, y, w, r.height, mode)
		}
		p.SetFont(font, style, cellSize)
		step := cellSize * lineHeight
		from := y + padding/2
		if item.styled && item.style == xlsx.Head {
			from = y + (r.height-step*float64(len(item.lines)))/2
		}
		for n, line := range item.lines {
			p.SetXY(x, from+float64(n)*step)
			p.CellFormat(w, step, line, "", 0, align, false, 0, "")
		}
		x += w
	}
	p.SetXY(side, y+r.height)
}

// wrap breaks a text into lines of a cell; a word longer than the cell is cut.
func (p printer) wrap(text string, w float64) []string {
	// A hair of slack: widths are rounded.
	room := w - 2*padding - 0.1
	out := []string{}
	for _, paragraph := range strings.Split(clean(text), "\n") {
		line := ""
		for _, word := range strings.Fields(paragraph) {
			joined := word
			if line != "" {
				joined = line + " " + word
			}
			if p.GetStringWidth(joined) <= room {
				line = joined
				continue
			}
			if line != "" {
				out = append(out, line)
			}
			line = ""
			for _, letter := range word {
				if line != "" && p.GetStringWidth(line+string(letter)) > room {
					out = append(out, line)
					line = ""
				}
				line += string(letter)
			}
		}
		out = append(out, line)
	}
	return out
}

// fit cuts a line that is too long.
func (p printer) fit(text string, room float64) string {
	if p.GetStringWidth(text) <= room {
		return text
	}
	letters := []rune(text)
	for len(letters) > 0 && p.GetStringWidth(string(letters)+"…") > room {
		letters = letters[:len(letters)-1]
	}
	return string(letters) + "…"
}

// clean drops emoji and control characters and replaces the letters the font
// has no picture for.
func clean(text string) string {
	return strings.Map(func(r rune) rune {
		switch {
		case r == '\n':
			return r
		case r < ' ' || r == 0x7f || r == 0x200d || (r >= 0xfe00 && r <= 0xfe0f):
			return -1
		case r > 0xffff || (r >= 0x2300 && r < 0x25a0) || (r >= 0x2600 && r < 0x2c00):
			return -1
		case r >= 0x2c00 && r < 0xfe00:
			return missing
		}
		return r
	}, strings.ReplaceAll(text, "\r\n", "\n"))
}

// Parts of a chart, millimetres.
const (
	chartGap    = 6.0
	chartTitle  = 7.0
	chartDates  = 6.0
	chartLegend = 6.0
	chartValues = 11.0
	markSize    = 0.9
)

// chart draws a chart over the whole width.
func (p printer) chart(chart xlsx.Chart, y float64) {
	p.color(black)
	p.SetFont(font, "B", 10)
	p.SetXY(side, y)
	p.CellFormat(width, chartTitle, chart.Title, "", 0, "C", false, 0, "")

	left, right := side+chartValues, side+width-4
	up := y + chartTitle + 1
	legend := p.legendLines(chart)
	down := y + chart.Height - chartDates - chartLegend*float64(legend)
	span := chart.To.Sub(chart.From).Seconds()
	atX := func(at time.Time) float64 { return left + (right-left)*at.Sub(chart.From).Seconds()/span }
	atY := func(value float64) float64 { return down - (down-up)*(value-chart.Min)/(chart.Max-chart.Min) }

	p.SetFont(font, "", 8)
	p.SetDrawColor(grid.r, grid.g, grid.b)
	p.SetLineWidth(0.15)
	for n := range int(math.Round((chart.Max-chart.Min)/chart.Step)) + 1 {
		value := chart.Min + float64(n)*chart.Step
		p.Line(left, atY(value), right, atY(value))
		p.SetXY(side, atY(value)-2)
		p.CellFormat(chartValues-1, 4, strings.Replace(strconv.FormatFloat(value, 'f', -1, 64), ".", ",", 1), "", 0, "R", false, 0, "")
	}
	step, months := xlsx.TimeStep(span / 86400)
	layout := "02.01"
	if months {
		layout = "01.2006"
	}
	for at := chart.From; !at.After(chart.To); at = at.AddDate(0, 0, int(step)) {
		p.Line(atX(at), up, atX(at), down)
		p.SetXY(atX(at)-10, down+1)
		p.CellFormat(20, 4, at.Format(layout), "", 0, "C", false, 0, "")
	}

	for _, series := range chart.Series {
		p.pen(series)
		if !series.Loose && len(series.Points) > 1 {
			for i, point := range series.Points {
				if i == 0 {
					p.MoveTo(atX(point.At), atY(point.Value))
				} else {
					p.LineTo(atX(point.At), atY(point.Value))
				}
			}
			p.DrawPath("D")
		}
		p.SetDashPattern(nil, 0)
		if series.Symbol != "" {
			for _, point := range series.Points {
				p.mark(series.Symbol, atX(point.At), atY(point.Value))
			}
		}
	}
	p.legend(chart, down+chartDates)
}

// pen takes the colour and the line of a series.
func (p printer) pen(series xlsx.Series) {
	c := rgb{}
	// The colours come from the code of the report, not from the user.
	_, _ = fmt.Sscanf(series.Color, "%02x%02x%02x", &c.r, &c.g, &c.b)
	p.SetDrawColor(c.r, c.g, c.b)
	p.SetFillColor(c.r, c.g, c.b)
	p.SetLineWidth(0.45)
	p.SetLineJoinStyle("round")
	p.SetDashPattern(nil, 0)
	if series.Dashed {
		p.SetLineWidth(0.35)
		p.SetDashPattern([]float64{1.6, 1.2}, 0)
	}
}

// mark draws a point; the shapes differ for a black and white print.
func (p printer) mark(symbol string, x, y float64) {
	const s = markSize
	switch symbol {
	case xlsx.SymbolSquare:
		p.Rect(x-s*0.9, y-s*0.9, s*1.8, s*1.8, "F")
	case xlsx.SymbolDiamond:
		p.Polygon([]fpdf.PointType{{X: x, Y: y - s*1.3}, {X: x + s*1.3, Y: y}, {X: x, Y: y + s*1.3}, {X: x - s*1.3, Y: y}}, "F")
	case xlsx.SymbolTriangle:
		p.Polygon([]fpdf.PointType{{X: x, Y: y - s*1.2}, {X: x + s*1.2, Y: y + s}, {X: x - s*1.2, Y: y + s}}, "F")
	default:
		p.Circle(x, y, s, "F")
	}
}

const legendMark, legendGap = 10.0, 6.0

// legendRows splits the names of the series into rows no wider than the page.
func (p printer) legendRows(chart xlsx.Chart) (rows [][]xlsx.Series, widths []float64) {
	p.SetFont(font, "", 8)
	for _, series := range chart.Series {
		w := legendMark + p.GetStringWidth(series.Name) + 2*padding + legendGap
		if n := len(rows); n > 0 && widths[n-1]+w <= width {
			rows[n-1] = append(rows[n-1], series)
			widths[n-1] += w
			continue
		}
		rows, widths = append(rows, []xlsx.Series{series}), append(widths, w)
	}
	return rows, widths
}

func (p printer) legendLines(chart xlsx.Chart) int {
	rows, _ := p.legendRows(chart)
	return len(rows)
}

func (p printer) legend(chart xlsx.Chart, y float64) {
	rows, widths := p.legendRows(chart)
	for i, list := range rows {
		x := side + (width-widths[i]+legendGap)/2
		middle := y + chartLegend*(float64(i)+0.5)
		for _, series := range list {
			p.pen(series)
			if !series.Loose {
				p.Line(x, middle, x+legendMark, middle)
			}
			p.SetDashPattern(nil, 0)
			if series.Symbol != "" {
				p.mark(series.Symbol, x+legendMark/2, middle)
			}
			w := p.GetStringWidth(series.Name) + 2*padding
			p.SetXY(x+legendMark, middle-2)
			p.CellFormat(w, 4, series.Name, "", 0, "L", false, 0, "")
			x += legendMark + w + legendGap
		}
	}
}
