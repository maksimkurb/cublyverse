// Package xlsx writes simple spreadsheets: sheets of a header and rows of
// text, numbers and dates. Text is always stored as text, so a value that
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

// Sheet is one tab. A cell is nil (empty), a string, an int, a float64, a Date
// or a Month.
type Sheet struct {
	Name    string
	Columns []Column
	Rows    [][]any
}

// Date is a cell with a date and a time, shown in the zone of the value.
type Date time.Time

// Month is a cell with a month and a year.
type Month time.Time

// Cell styles: indexes into cellXfs of the style sheet.
const (
	styleHeader = 1 + iota
	styleDate
	styleMonth
	styleDecimal
)

const (
	header = `<?xml version="1.0" encoding="UTF-8" standalone="yes"?>` + "\n"
	nsMain = `xmlns="http://schemas.openxmlformats.org/spreadsheetml/2006/main"`
	nsRel  = `xmlns:r="http://schemas.openxmlformats.org/officeDocument/2006/relationships"`
	relDoc = "http://schemas.openxmlformats.org/officeDocument/2006/relationships/"
	types  = "application/vnd.openxmlformats-officedocument.spreadsheetml."

	// MIMEType is the type of the file.
	MIMEType = "application/vnd.openxmlformats-officedocument.spreadsheetml.sheet"

	styles = header + `<styleSheet ` + nsMain + `>` +
		`<numFmts count="3"><numFmt numFmtId="164" formatCode="dd\.mm\.yyyy\ hh:mm"/><numFmt numFmtId="165" formatCode="mm\.yyyy"/><numFmt numFmtId="166" formatCode="0.0"/></numFmts>` +
		`<fonts count="2"><font><sz val="11"/><name val="Calibri"/></font><font><b/><sz val="11"/><name val="Calibri"/></font></fonts>` +
		`<fills count="2"><fill><patternFill patternType="none"/></fill><fill><patternFill patternType="gray125"/></fill></fills>` +
		`<borders count="1"><border><left/><right/><top/><bottom/><diagonal/></border></borders>` +
		`<cellStyleXfs count="1"><xf numFmtId="0" fontId="0" fillId="0" borderId="0"/></cellStyleXfs>` +
		`<cellXfs count="5">` +
		`<xf numFmtId="0" fontId="0" fillId="0" borderId="0" xfId="0"/>` +
		`<xf numFmtId="0" fontId="1" fillId="0" borderId="0" xfId="0" applyFont="1"/>` +
		`<xf numFmtId="164" fontId="0" fillId="0" borderId="0" xfId="0" applyNumberFormat="1"/>` +
		`<xf numFmtId="165" fontId="0" fillId="0" borderId="0" xfId="0" applyNumberFormat="1"/>` +
		`<xf numFmtId="166" fontId="0" fillId="0" borderId="0" xfId="0" applyNumberFormat="1"/>` +
		`</cellXfs></styleSheet>`
)

// Build returns the file.
func Build(sheets []Sheet) ([]byte, error) {
	var contentTypes, workbook, rels strings.Builder
	files := [][2]string{}
	for i, sheet := range sheets {
		n := i + 1
		body, err := sheetXML(sheet)
		if err != nil {
			return nil, fmt.Errorf("sheet %q: %w", sheet.Name, err)
		}
		files = append(files, [2]string{fmt.Sprintf("xl/worksheets/sheet%d.xml", n), body})
		fmt.Fprintf(&contentTypes, `<Override PartName="/xl/worksheets/sheet%d.xml" ContentType="%sworksheet+xml"/>`, n, types)
		fmt.Fprintf(&workbook, `<sheet name="%s" sheetId="%d" r:id="rId%d"/>`, escape(sheet.Name), n, n)
		fmt.Fprintf(&rels, `<Relationship Id="rId%d" Type="%sworksheet" Target="worksheets/sheet%d.xml"/>`, n, relDoc, n)
	}
	const nsPackage = "http://schemas.openxmlformats.org/package/2006/"
	files = append([][2]string{
		{"[Content_Types].xml", header + `<Types xmlns="` + nsPackage + `content-types">` +
			`<Default Extension="rels" ContentType="application/vnd.openxmlformats-package.relationships+xml"/>` +
			`<Default Extension="xml" ContentType="application/xml"/>` +
			`<Override PartName="/xl/workbook.xml" ContentType="` + types + `sheet.main+xml"/>` +
			`<Override PartName="/xl/styles.xml" ContentType="` + types + `styles+xml"/>` + contentTypes.String() + `</Types>`},
		{"_rels/.rels", header + `<Relationships xmlns="` + nsPackage + `relationships">` +
			`<Relationship Id="rId1" Type="` + relDoc + `officeDocument" Target="xl/workbook.xml"/></Relationships>`},
		{"xl/workbook.xml", header + `<workbook ` + nsMain + ` ` + nsRel + `><sheets>` + workbook.String() + `</sheets></workbook>`},
		{"xl/_rels/workbook.xml.rels", header + `<Relationships xmlns="` + nsPackage + `relationships">` + rels.String() +
			fmt.Sprintf(`<Relationship Id="rId%d" Type="%sstyles" Target="styles.xml"/>`, len(sheets)+1, relDoc) + `</Relationships>`},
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

func sheetXML(sheet Sheet) (string, error) {
	var out strings.Builder
	out.WriteString(header + `<worksheet ` + nsMain + `><sheetViews><sheetView workbookViewId="0">` +
		`<pane ySplit="1" topLeftCell="A2" activePane="bottomLeft" state="frozen"/></sheetView></sheetViews><cols>`)
	titles := make([]any, len(sheet.Columns))
	for i, column := range sheet.Columns {
		fmt.Fprintf(&out, `<col min="%d" max="%d" width="%g" customWidth="1"/>`, i+1, i+1, column.Width)
		titles[i] = column.Title
	}
	out.WriteString(`</cols><sheetData>`)
	for r, row := range append([][]any{titles}, sheet.Rows...) {
		fmt.Fprintf(&out, `<row r="%d">`, r+1)
		for c, cell := range row {
			style := 0
			if r == 0 {
				style = styleHeader
			}
			if err := writeCell(&out, fmt.Sprintf("%c%d", 'A'+c, r+1), cell, style); err != nil {
				return "", err
			}
		}
		out.WriteString(`</row>`)
	}
	out.WriteString(`</sheetData></worksheet>`)
	return out.String(), nil
}

func writeCell(out *strings.Builder, ref string, cell any, style int) error {
	number := func(value float64, style int) {
		fmt.Fprintf(out, `<c r="%s" s="%d"><v>%s</v></c>`, ref, style, strconv.FormatFloat(value, 'f', -1, 64))
	}
	switch v := cell.(type) {
	case nil:
	case string:
		if v != "" {
			fmt.Fprintf(out, `<c r="%s" s="%d" t="inlineStr"><is><t xml:space="preserve">%s</t></is></c>`, ref, style, escape(v))
		}
	case int:
		number(float64(v), 0)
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
