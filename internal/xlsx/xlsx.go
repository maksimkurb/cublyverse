// Package xlsx writes simple spreadsheets for reading and for printing on A4:
// tables of text, numbers and dates, and charts over time. Every sheet is
// portrait A4 and never wider than the page. Text is always stored as text, so a value that
// starts with "=" never becomes a formula.
package xlsx

import (
	"archive/zip"
	"bytes"
	"encoding/xml"
	"fmt"
	"strconv"
	"strings"
	"time"
)

// Column is a column with its header and width in characters.
type Column struct {
	Title string
	Width float64
}

// Sheet is one tab. A cell is nil (empty), a string, an int, a float64, a Date,
// a Month or a Styled text.
type Sheet struct {
	Name    string
	Columns []Column
	Rows    [][]any
	// Free sheets have no header of their own: the rows bring titles and
	// several tables. The widths of the columns still count.
	Free bool
	// OnePage shrinks the sheet to a single page.
	OnePage bool
	// Charts stand under the rows. Their values are kept in the columns to the
	// right of the page and are not printed.
	Charts []Chart
}

// The printed area of a page is 190 mm wide.
const (
	PageHeightMM = 262
	marginSide   = "0.393701" // 10 mm
	marginTop    = "0.669291" // 17 mm
	paperA4      = 9
)

// Style is the look of a text cell.
type Style int

// Styles of a text cell.
const (
	// Title is the name of the document, Heading of a table, Note is small text.
	// They stand outside the tables and run over the cells to the right.
	Title Style = iota
	Heading
	Note
	// Head is a cell of the header of a table.
	Head
	// Yellow, Red and Blue are cells of a table with a pale background.
	Yellow
	Red
	Blue
)

// Styled is a text cell with a look of its own.
type Styled struct {
	Text  string
	Style Style
}

// Date is a cell with a date and a time, shown in the zone of the value.
type Date time.Time

// Month is a cell with a month and a year.
type Month time.Time

// Cell styles: indexes into cellXfs of the style sheet.
const (
	styleText = 1 + iota
	styleHeader
	styleDate
	styleMonth
	styleDecimal
	styleInt
	styleTitle
	styleHeading
	styleNote
	styleYellow
	styleRed
	styleBlue
)

var styleOf = map[Style]int{
	Title: styleTitle, Heading: styleHeading, Note: styleNote, Head: styleHeader,
	Yellow: styleYellow, Red: styleRed, Blue: styleBlue,
}

const (
	header    = `<?xml version="1.0" encoding="UTF-8" standalone="yes"?>` + "\n"
	nsMain    = `xmlns="http://schemas.openxmlformats.org/spreadsheetml/2006/main"`
	nsRel     = `xmlns:r="http://schemas.openxmlformats.org/officeDocument/2006/relationships"`
	nsPackage = "http://schemas.openxmlformats.org/package/2006/"
	relDoc    = "http://schemas.openxmlformats.org/officeDocument/2006/relationships/"
	types     = "application/vnd.openxmlformats-officedocument.spreadsheetml."

	// MIMEType is the type of the file.
	MIMEType = "application/vnd.openxmlformats-officedocument.spreadsheetml.sheet"

	xf         = `<xf xfId="0" applyNumberFormat="1" applyFont="1" applyFill="1" applyBorder="1" applyAlignment="1" `
	wrapped    = `<alignment vertical="top" wrapText="1"/></xf>`
	centred    = `<alignment horizontal="center" vertical="top"/></xf>`
	fillGrey   = `<fill><patternFill patternType="solid"><fgColor rgb="FFE7E6E6"/><bgColor indexed="64"/></patternFill></fill>`
	fillYellow = `<fill><patternFill patternType="solid"><fgColor rgb="FFFFF2CC"/><bgColor indexed="64"/></patternFill></fill>`
	fillRed    = `<fill><patternFill patternType="solid"><fgColor rgb="FFF8CBAD"/><bgColor indexed="64"/></patternFill></fill>`
	fillBlue   = `<fill><patternFill patternType="solid"><fgColor rgb="FFDDEBF7"/><bgColor indexed="64"/></patternFill></fill>`

	styles = header + `<styleSheet ` + nsMain + `>` +
		`<numFmts count="3"><numFmt numFmtId="164" formatCode="dd\.mm\.yyyy\ hh:mm"/><numFmt numFmtId="165" formatCode="mm\.yyyy"/><numFmt numFmtId="166" formatCode="0.0"/></numFmts>` +
		`<fonts count="5"><font><sz val="11"/><name val="Calibri"/></font><font><b/><sz val="11"/><name val="Calibri"/></font>` +
		`<font><b/><sz val="18"/><name val="Calibri"/></font><font><b/><sz val="13"/><name val="Calibri"/></font>` +
		`<font><sz val="9"/><color rgb="FF595959"/><name val="Calibri"/></font></fonts>` +
		`<fills count="6"><fill><patternFill patternType="none"/></fill><fill><patternFill patternType="gray125"/></fill>` +
		fillGrey + fillYellow + fillRed + fillBlue + `</fills>` +
		`<borders count="2"><border><left/><right/><top/><bottom/><diagonal/></border>` +
		`<border><left style="thin"><color rgb="FFA6A6A6"/></left><right style="thin"><color rgb="FFA6A6A6"/></right>` +
		`<top style="thin"><color rgb="FFA6A6A6"/></top><bottom style="thin"><color rgb="FFA6A6A6"/></bottom><diagonal/></border></borders>` +
		`<cellStyleXfs count="1"><xf numFmtId="0" fontId="0" fillId="0" borderId="0"/></cellStyleXfs>` +
		`<cellXfs count="13">` +
		`<xf numFmtId="0" fontId="0" fillId="0" borderId="0" xfId="0"/>` +
		xf + `numFmtId="0" fontId="0" fillId="0" borderId="1">` + wrapped +
		xf + `numFmtId="0" fontId="1" fillId="2" borderId="1"><alignment horizontal="center" vertical="center" wrapText="1"/></xf>` +
		xf + `numFmtId="164" fontId="0" fillId="0" borderId="1">` + centred +
		xf + `numFmtId="165" fontId="0" fillId="0" borderId="1">` + centred +
		xf + `numFmtId="166" fontId="0" fillId="0" borderId="1">` + centred +
		xf + `numFmtId="0" fontId="0" fillId="0" borderId="1">` + centred +
		xf + `numFmtId="0" fontId="2" fillId="0" borderId="0"/>` +
		xf + `numFmtId="0" fontId="3" fillId="0" borderId="0"/>` +
		xf + `numFmtId="0" fontId="4" fillId="0" borderId="0"/>` +
		xf + `numFmtId="0" fontId="0" fillId="3" borderId="1">` + wrapped +
		xf + `numFmtId="0" fontId="0" fillId="4" borderId="1">` + wrapped +
		xf + `numFmtId="0" fontId="0" fillId="5" borderId="1">` + wrapped +
		`</cellXfs></styleSheet>`
)

// Build returns the file. The caption is printed at the top of every page.
func Build(caption string, sheets []Sheet) ([]byte, error) {
	var contentTypes, workbook, rels, names strings.Builder
	charts := 0
	files := [][2]string{}
	for i, sheet := range sheets {
		n := i + 1
		body, err := sheetXML(caption, sheet)
		if err != nil {
			return nil, fmt.Errorf("sheet %q: %w", sheet.Name, err)
		}
		files = append(files, [2]string{fmt.Sprintf("xl/worksheets/sheet%d.xml", n), body})
		fmt.Fprintf(&contentTypes, `<Override PartName="/xl/worksheets/sheet%d.xml" ContentType="%sworksheet+xml"/>`, n, types)
		fmt.Fprintf(&workbook, `<sheet name="%s" sheetId="%d" r:id="rId%d"/>`, escape(sheet.Name), n, n)
		fmt.Fprintf(&rels, `<Relationship Id="rId%d" Type="%sworksheet" Target="worksheets/sheet%d.xml"/>`, n, relDoc, n)
		quoted := escape("'" + strings.ReplaceAll(sheet.Name, "'", "''") + "'")
		fmt.Fprintf(&names, `<definedName name="_xlnm.Print_Area" localSheetId="%d">%s!$A$1:$%s$%d</definedName>`, i, quoted, columnName(max(len(sheet.Columns), 1)-1), max(sheet.lastRow(), 1))
		if !sheet.Free {
			fmt.Fprintf(&names, `<definedName name="_xlnm.Print_Titles" localSheetId="%d">%s!$1:$1</definedName>`, i, quoted)
		}
		if len(sheet.Charts) == 0 {
			continue
		}
		files = append(files,
			[2]string{fmt.Sprintf("xl/worksheets/_rels/sheet%d.xml.rels", n), relationships(fmt.Sprintf(`<Relationship Id="rId1" Type="%sdrawing" Target="../drawings/drawing%d.xml"/>`, relDoc, n))},
			[2]string{fmt.Sprintf("xl/drawings/drawing%d.xml", n), drawingXML(sheet.Charts, len(sheet.Rows), max(len(sheet.Columns), 1))})
		fmt.Fprintf(&contentTypes, `<Override PartName="/xl/drawings/drawing%d.xml" ContentType="application/vnd.openxmlformats-officedocument.drawing+xml"/>`, n)
		column := sheet.dataColumn()
		var chartRels strings.Builder
		for k, chart := range sheet.Charts {
			charts++
			files = append(files, [2]string{fmt.Sprintf("xl/charts/chart%d.xml", charts), chartXML(chart, sheet.Name, column)})
			fmt.Fprintf(&contentTypes, `<Override PartName="/xl/charts/chart%d.xml" ContentType="application/vnd.openxmlformats-officedocument.drawingml.chart+xml"/>`, charts)
			fmt.Fprintf(&chartRels, `<Relationship Id="rId%d" Type="%schart" Target="../charts/chart%d.xml"/>`, k+1, relDoc, charts)
			column += 2 * len(chart.Series)
		}
		files = append(files, [2]string{fmt.Sprintf("xl/drawings/_rels/drawing%d.xml.rels", n), relationships(chartRels.String())})
	}
	files = append([][2]string{
		{"[Content_Types].xml", header + `<Types xmlns="` + nsPackage + `content-types">` +
			`<Default Extension="rels" ContentType="application/vnd.openxmlformats-package.relationships+xml"/>` +
			`<Default Extension="xml" ContentType="application/xml"/>` +
			`<Override PartName="/xl/workbook.xml" ContentType="` + types + `sheet.main+xml"/>` +
			`<Override PartName="/xl/styles.xml" ContentType="` + types + `styles+xml"/>` + contentTypes.String() + `</Types>`},
		{"_rels/.rels", relationships(`<Relationship Id="rId1" Type="` + relDoc + `officeDocument" Target="xl/workbook.xml"/>`)},
		{"xl/workbook.xml", header + `<workbook ` + nsMain + ` ` + nsRel + `><sheets>` + workbook.String() + `</sheets><definedNames>` + names.String() + `</definedNames></workbook>`},
		{"xl/_rels/workbook.xml.rels", relationships(rels.String() +
			fmt.Sprintf(`<Relationship Id="rId%d" Type="%sstyles" Target="styles.xml"/>`, len(sheets)+1, relDoc))},
		{"xl/styles.xml", styles},
	}, files...)

	var out bytes.Buffer
	archive := zip.NewWriter(&out)
	for _, file := range files {
		w, err := archive.Create(file[0])
		if err != nil {
			return nil, fmt.Errorf("create %s: %w", file[0], err)
		}
		if _, err := w.Write([]byte(file[1])); err != nil {
			return nil, fmt.Errorf("write %s: %w", file[0], err)
		}
	}
	if err := archive.Close(); err != nil {
		return nil, fmt.Errorf("close the file: %w", err)
	}
	return out.Bytes(), nil
}

func relationships(list string) string {
	return header + `<Relationships xmlns="` + nsPackage + `relationships">` + list + `</Relationships>`
}

// lastRow is the last row of the page.
func (s Sheet) lastRow() int {
	rows := len(s.Rows)
	if !s.Free {
		rows++
	}
	for _, chart := range s.Charts {
		rows += chartRows(chart)
	}
	return rows
}

// dataColumn is where the values of the charts start: past the page.
func (s Sheet) dataColumn() int { return len(s.Columns) + 1 }

func sheetXML(caption string, sheet Sheet) (string, error) {
	rows := sheet.Rows
	if !sheet.Free {
		titles := make([]any, len(sheet.Columns))
		for i, column := range sheet.Columns {
			titles[i] = Styled{column.Title, Head}
		}
		rows = append([][]any{titles}, rows...)
	}
	var data [][]any
	if len(sheet.Charts) > 0 {
		data = chartData(sheet.Charts)
	}

	var out strings.Builder
	out.WriteString(header + `<worksheet ` + nsMain + ` ` + nsRel + `><sheetPr><pageSetUpPr fitToPage="1"/></sheetPr><sheetViews>`)
	if sheet.Free {
		out.WriteString(`<sheetView showGridLines="0" workbookViewId="0"/>`)
	} else {
		out.WriteString(`<sheetView workbookViewId="0"><pane ySplit="1" topLeftCell="A2" activePane="bottomLeft" state="frozen"/></sheetView>`)
	}
	out.WriteString(`</sheetViews><sheetFormatPr defaultRowHeight="15"/><cols>`)
	for i, column := range sheet.Columns {
		fmt.Fprintf(&out, `<col min="%d" max="%d" width="%g" customWidth="1"/>`, i+1, i+1, column.Width)
	}
	if len(data) > 0 {
		first := sheet.dataColumn() + 1
		fmt.Fprintf(&out, `<col min="%d" max="%d" width="16" customWidth="1"/>`, first, first+len(data[0])-1)
	}
	out.WriteString(`</cols><sheetData>`)
	for r := range max(len(rows), len(data)) {
		fmt.Fprintf(&out, `<row r="%d">`, r+1)
		if r < len(rows) {
			for c, cell := range rows[r] {
				if err := writeCell(&out, columnName(c)+strconv.Itoa(r+1), cell); err != nil {
					return "", err
				}
			}
		}
		if r < len(data) {
			for c, cell := range data[r] {
				if cell == nil {
					continue
				}
				if err := writeCell(&out, columnName(sheet.dataColumn()+c)+strconv.Itoa(r+1), cell); err != nil {
					return "", err
				}
			}
		}
		out.WriteString(`</row>`)
	}
	pages := 0 // as many as needed
	if sheet.OnePage {
		pages = 1
	}
	fmt.Fprintf(&out, `</sheetData><pageMargins left="%s" right="%s" top="%s" bottom="%s" header="0.3" footer="0.3"/>`, marginSide, marginSide, marginTop, marginTop)
	fmt.Fprintf(&out, `<pageSetup paperSize="%d" orientation="portrait" fitToWidth="1" fitToHeight="%d"/>`, paperA4, pages)
	// An ampersand starts a code in a header; a doubled one is the character.
	fmt.Fprintf(&out, `<headerFooter><oddHeader>%s</oddHeader><oddFooter>%s</oddFooter></headerFooter>`,
		escape("&L&9 "+strings.ReplaceAll(caption, "&", "&&")), escape("&L&9 &A&R&9 Страница &P из &N"))
	if len(sheet.Charts) > 0 {
		out.WriteString(`<drawing r:id="rId1"/>`)
	}
	out.WriteString(`</worksheet>`)
	return out.String(), nil
}

func writeCell(out *strings.Builder, ref string, cell any) error {
	number := func(value float64, style int) {
		fmt.Fprintf(out, `<c r="%s" s="%d"><v>%s</v></c>`, ref, style, decimal(value))
	}
	text := func(value string, style int) {
		if value == "" {
			// The border of a table goes around empty cells too.
			fmt.Fprintf(out, `<c r="%s" s="%d"/>`, ref, style)
			return
		}
		fmt.Fprintf(out, `<c r="%s" s="%d" t="inlineStr"><is><t xml:space="preserve">%s</t></is></c>`, ref, style, escape(value))
	}
	switch v := cell.(type) {
	case nil:
		text("", styleText)
	case string:
		text(v, styleText)
	case Styled:
		text(v.Text, styleOf[v.Style])
	case int:
		number(float64(v), styleInt)
	case float64:
		number(v, styleDecimal)
	case Date:
		number(serial(time.Time(v)), styleDate)
	case Month:
		number(serial(time.Time(v)), styleMonth)
	default:
		return fmt.Errorf("cell %s has an unsupported type %T", ref, cell)
	}
	return nil
}

// columnName is A for 0, Z for 25 and AA for 26.
func columnName(index int) string {
	name := ""
	for index++; index > 0; index = (index - 1) / 26 {
		name = string(rune('A'+(index-1)%26)) + name
	}
	return name
}

// serial is the wall clock as days since 30.12.1899, the epoch of spreadsheets.
func serial(at time.Time) float64 {
	wall := time.Date(at.Year(), at.Month(), at.Day(), at.Hour(), at.Minute(), at.Second(), 0, time.UTC)
	return wall.Sub(time.Date(1899, 12, 30, 0, 0, 0, 0, time.UTC)).Seconds() / 86400
}

func escape(value string) string {
	var out bytes.Buffer
	_ = xml.EscapeText(&out, []byte(value)) // a buffer never fails
	return out.String()
}
