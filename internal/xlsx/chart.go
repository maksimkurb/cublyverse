package xlsx

import (
	"fmt"
	"strconv"
	"strings"
	"time"
)

// Chart is a chart of values over time, as wide as the page.
type Chart struct {
	Title string
	// Height on paper, millimetres.
	Height float64
	// From and To are the borders of the time axis.
	From, To time.Time
	// Min, Max and Step are the value axis.
	Min, Max, Step float64
	Series         []Series
}

// Symbols of the points. They differ in shape, so a black and white print is
// still readable.
const (
	SymbolCircle   = "circle"
	SymbolSquare   = "square"
	SymbolDiamond  = "diamond"
	SymbolTriangle = "triangle"
)

// Series is a line of a chart.
type Series struct {
	Name string
	// Color is RRGGBB.
	Color string
	// Symbol is empty for a line without points.
	Symbol string
	// Dashed is for a threshold.
	Dashed bool
	// Loose points are not joined with a line.
	Loose  bool
	Points []Point
}

// Point is a value at a moment, taken by its wall clock.
type Point struct {
	At    time.Time
	Value float64
}

const (
	nsChart   = `xmlns:c="http://schemas.openxmlformats.org/drawingml/2006/chart"`
	nsDrawing = `xmlns:a="http://schemas.openxmlformats.org/drawingml/2006/main"`
	nsAnchor  = `xmlns:xdr="http://schemas.openxmlformats.org/drawingml/2006/spreadsheetDrawing"`

	// rowMM is the height of a row of 15 points.
	rowMM = 15 * 25.4 / 72
)

// chartRows is how many rows a chart takes with the gap after it.
func chartRows(chart Chart) int { return int(chart.Height/rowMM) + 2 }

// chartData returns the values of the charts as rows of cells: two columns,
// the time and the value, for each series.
func chartData(charts []Chart) [][]any {
	rows := [][]any{{}}
	column := 0
	for _, chart := range charts {
		for _, series := range chart.Series {
			put := func(row, column int, value any) {
				for len(rows) <= row {
					rows = append(rows, nil)
				}
				for len(rows[row]) <= column {
					rows[row] = append(rows[row], nil)
				}
				rows[row][column] = value
			}
			put(0, column, chart.Title)
			put(0, column+1, series.Name)
			for i, point := range series.Points {
				put(i+1, column, Date(point.At))
				put(i+1, column+1, point.Value)
			}
			column += 2
		}
	}
	return rows
}

// drawingXML places the charts one under another from the row first, over the
// given number of columns. Tied to cells, they are exactly as wide as the page
// even where a missing font makes the columns wider.
func drawingXML(charts []Chart, first, columns int) string {
	var out strings.Builder
	out.WriteString(header + `<xdr:wsDr ` + nsAnchor + ` ` + nsDrawing + `>`)
	row := first
	for i, chart := range charts {
		fmt.Fprintf(&out, `<xdr:twoCellAnchor><xdr:from><xdr:col>0</xdr:col><xdr:colOff>0</xdr:colOff><xdr:row>%d</xdr:row><xdr:rowOff>0</xdr:rowOff></xdr:from>`+
			`<xdr:to><xdr:col>%d</xdr:col><xdr:colOff>0</xdr:colOff><xdr:row>%d</xdr:row><xdr:rowOff>0</xdr:rowOff></xdr:to><xdr:graphicFrame macro=""><xdr:nvGraphicFramePr><xdr:cNvPr id="%d" name="%s"/><xdr:cNvGraphicFramePr/></xdr:nvGraphicFramePr>`+
			`<xdr:xfrm><a:off x="0" y="0"/><a:ext cx="0" cy="0"/></xdr:xfrm><a:graphic><a:graphicData uri="http://schemas.openxmlformats.org/drawingml/2006/chart">`+
			`<c:chart %s %s r:id="rId%d"/></a:graphicData></a:graphic></xdr:graphicFrame><xdr:clientData/></xdr:twoCellAnchor>`,
			row, columns, row+chartRows(chart)-1, i+2, escape(chart.Title), nsChart, nsRel, i+1)
		row += chartRows(chart)
	}
	out.WriteString(`</xdr:wsDr>`)
	return out.String()
}

// chartXML draws a chart whose values start at the column first of the sheet.
func chartXML(chart Chart, sheet string, first int) string {
	var out strings.Builder
	text := func(size int, bold int) string {
		return fmt.Sprintf(`<a:bodyPr/><a:lstStyle/><a:p><a:pPr><a:defRPr sz="%d" b="%d"/></a:pPr>`, size, bold)
	}
	out.WriteString(header + `<c:chartSpace ` + nsChart + ` ` + nsDrawing + ` ` + nsRel + `><c:roundedCorners val="0"/><c:chart><c:title><c:tx><c:rich>` +
		text(1200, 1) + `<a:r><a:rPr lang="ru-RU" sz="1200" b="1"/><a:t>` + escape(chart.Title) + `</a:t></a:r></a:p></c:rich></c:tx><c:overlay val="0"/></c:title>` +
		`<c:autoTitleDeleted val="0"/><c:plotArea><c:layout/><c:scatterChart><c:scatterStyle val="lineMarker"/><c:varyColors val="0"/>`)
	for i, series := range chart.Series {
		column := first + i*2
		quoted := "'" + strings.ReplaceAll(sheet, "'", "''") + "'"
		values := func(tag string, column int, format string, value func(Point) float64) {
			name := columnName(column)
			fmt.Fprintf(&out, `<c:%s><c:numRef><c:f>%s!$%s$2:$%s$%d</c:f><c:numCache><c:formatCode>%s</c:formatCode><c:ptCount val="%d"/>`,
				tag, escape(quoted), name, name, len(series.Points)+1, format, len(series.Points))
			for n, point := range series.Points {
				fmt.Fprintf(&out, `<c:pt idx="%d"><c:v>%s</c:v></c:pt>`, n, decimal(value(point)))
			}
			fmt.Fprintf(&out, `</c:numCache></c:numRef></c:%s>`, tag)
		}
		fmt.Fprintf(&out, `<c:ser><c:idx val="%d"/><c:order val="%d"/><c:tx><c:strRef><c:f>%s!$%s$1</c:f><c:strCache><c:ptCount val="1"/><c:pt idx="0"><c:v>%s</c:v></c:pt></c:strCache></c:strRef></c:tx>`,
			i, i, escape(quoted), columnName(column+1), escape(series.Name))
		fill := `<a:solidFill><a:srgbClr val="` + series.Color + `"/></a:solidFill>`
		switch {
		case series.Loose:
			out.WriteString(`<c:spPr><a:ln w="19050"><a:noFill/></a:ln></c:spPr>`)
		case series.Dashed:
			out.WriteString(`<c:spPr><a:ln w="12700">` + fill + `<a:prstDash val="dash"/></a:ln></c:spPr>`)
		default:
			out.WriteString(`<c:spPr><a:ln w="19050">` + fill + `<a:round/></a:ln></c:spPr>`)
		}
		if series.Symbol == "" {
			out.WriteString(`<c:marker><c:symbol val="none"/></c:marker>`)
		} else {
			out.WriteString(`<c:marker><c:symbol val="` + series.Symbol + `"/><c:size val="6"/><c:spPr>` + fill + `<a:ln w="6350"><a:solidFill><a:srgbClr val="FFFFFF"/></a:solidFill></a:ln></c:spPr></c:marker>`)
		}
		values("xVal", column, "dd\\.mm\\.yyyy", func(p Point) float64 { return serial(p.At) })
		values("yVal", column+1, "General", func(p Point) float64 { return p.Value })
		out.WriteString(`<c:smooth val="0"/></c:ser>`)
	}
	from, to := serial(chart.From), serial(chart.To)
	step, months := TimeStep(to - from)
	format := `dd\.mm`
	if months {
		format = `mm\.yyyy`
	}
	grid := `<c:majorGridlines><c:spPr><a:ln w="6350"><a:solidFill><a:srgbClr val="D9D9D9"/></a:solidFill></a:ln></c:spPr></c:majorGridlines>`
	axis := func(id, cross int, position string, low, high, step float64, format string) {
		fmt.Fprintf(&out, `<c:valAx><c:axId val="%d"/><c:scaling><c:orientation val="minMax"/><c:max val="%s"/><c:min val="%s"/></c:scaling><c:delete val="0"/><c:axPos val="%s"/>%s`+
			`<c:numFmt formatCode="%s" sourceLinked="0"/><c:majorTickMark val="out"/><c:minorTickMark val="none"/><c:tickLblPos val="low"/>`+
			`<c:spPr><a:ln w="9525"><a:solidFill><a:srgbClr val="7F7F7F"/></a:solidFill></a:ln></c:spPr><c:txPr>%s<a:endParaRPr lang="ru-RU"/></a:p></c:txPr>`+
			`<c:crossAx val="%d"/><c:crosses val="min"/><c:crossBetween val="midCat"/><c:majorUnit val="%s"/></c:valAx>`,
			id, decimal(high), decimal(low), position, grid, format, text(900, 0), cross, decimal(step))
	}
	out.WriteString(`<c:axId val="1"/><c:axId val="2"/></c:scatterChart>`)
	axis(1, 2, "b", from, to, step, format)
	axis(2, 1, "l", chart.Min, chart.Max, chart.Step, "General")
	out.WriteString(`</c:plotArea><c:legend><c:legendPos val="b"/><c:overlay val="0"/><c:txPr>` + text(900, 0) + `<a:endParaRPr lang="ru-RU"/></a:p></c:txPr></c:legend>` +
		`<c:plotVisOnly val="0"/><c:dispBlanksAs val="gap"/></c:chart><c:spPr><a:solidFill><a:srgbClr val="FFFFFF"/></a:solidFill><a:ln><a:noFill/></a:ln></c:spPr></c:chartSpace>`)
	return out.String()
}

// TimeStep returns the distance in days between the dates of an axis so many
// days long, at most ten of them, and whether to name the months only.
func TimeStep(days float64) (step float64, months bool) {
	for _, step := range []float64{1, 2, 3, 7, 14, 30, 61, 91, 182} {
		if days/step <= 10 {
			return step, step >= 30
		}
	}
	return 365, true
}

func decimal(value float64) string { return strconv.FormatFloat(value, 'f', -1, 64) }
