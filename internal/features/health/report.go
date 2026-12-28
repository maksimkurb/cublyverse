package health

import (
	"fmt"
	"math"
	"slices"
	"strings"
	"time"

	"github.com/maksimkurb/cublyverse/internal/features/health/norms"
	"github.com/maksimkurb/cublyverse/internal/xlsx"
)

// The XLSX export is a report to print on A4: averages first, then the charts
// on a page of their own, then the tables.

// lineLook is how a line is named in a table and drawn on a chart.
type lineLook struct{ name, column, color, symbol string }

var lineLooks = map[string]lineLook{
	norms.LineSystolic:  {"Верхнее давление", "Верхнее", "2F9E5B", xlsx.SymbolCircle},
	norms.LineDiastolic: {"Нижнее давление", "Нижнее", "257DE0", xlsx.SymbolSquare},
	norms.LinePulse:     {"Пульс", "Пульс", "C93A86", xlsx.SymbolDiamond},
	norms.Fasting:       {"Сахар натощак", "Сахар натощак", "257DE0", xlsx.SymbolCircle},
	norms.AfterMeal:     {"Сахар через 2 часа после еды", "Сахар после еды", "F47230", xlsx.SymbolSquare},
	norms.Other:         {"Сахар в другое время", "Сахар в другое время", "868AA3", xlsx.SymbolTriangle},
	norms.LineWeight:    {"Вес, кг", "Вес, кг", "257DE0", xlsx.SymbolCircle},
}

const thresholdColor = "E0A100"

// The pulse is a line of the pressure.
var reportMetrics = []string{MetricPressure, MetricGlucose, MetricWeight}

// windows are the periods of the averages, in days up to the end of the report.
var windows = []struct {
	name string
	days int
}{{"7 дней", 7}, {"30 дней", 30}, {"3 месяца", 91}, {"6 месяцев", 182}, {"Год", 365}}

const reportDate = "02.01.2006"

func head(text string) xlsx.Styled { return xlsx.Styled{Text: text, Style: xlsx.Head} }

func heading(text string) []any { return []any{xlsx.Styled{Text: text, Style: xlsx.Heading}} }

func note(text string) []any { return []any{xlsx.Styled{Text: text, Style: xlsx.Note}} }

// shown rounds a value the way the metric is measured.
func shown(metric string, value float64) any {
	if metric == MetricPressure {
		return int(math.Round(value))
	}
	return tenth(value)
}

// within keeps the readings from a moment (inclusive) to another (exclusive).
func within(readings map[string][]Reading, from, to time.Time) map[string][]Reading {
	out := map[string][]Reading{}
	for kind, list := range readings {
		for _, r := range list {
			if !r.MeasuredAt.Before(from) && r.MeasuredAt.Before(to) {
				out[kind] = append(out[kind], r)
			}
		}
	}
	return out
}

func countReadings(readings map[string][]Reading) (count int) {
	for _, list := range readings {
		count += len(list)
	}
	return count
}

// averageColumns are the columns shared by all tables of averages: only the
// lines with readings, so the page is not filled with empty columns.
type averageColumns struct {
	person norms.Person
	lines  [][2]string // metric and line
	above  bool
}

func newAverageColumns(d exportData) averageColumns {
	out := averageColumns{person: d.person}
	for _, metric := range reportMetrics {
		kind, _ := kindOf(metric) // the metric is from the list above
		for _, line := range lines(metric) {
			if slices.ContainsFunc(d.all[kind], func(r Reading) bool {
				parts, _ := values(d.person, metric, r)
				return slices.ContainsFunc(parts, func(part lineValue) bool { return part.line == line })
			}) {
				out.lines = append(out.lines, [2]string{metric, line})
			}
		}
	}
	out.above = d.person.Assessed(d.now) && len(d.all[KindPressure]) > 0
	return out
}

func (c averageColumns) heads(first ...string) []string {
	out := append(first, "Замеров")
	for _, line := range c.lines {
		out = append(out, lineLooks[line[1]].column)
	}
	if c.above {
		sys, dia := c.person.Goal()
		out = append(out, fmt.Sprintf("От %d/%d, раз", sys, dia))
	}
	return out
}

func (c averageColumns) row(readings map[string][]Reading, first ...any) []any {
	out := append(first, countReadings(readings))
	above := 0
	for _, line := range c.lines {
		kind, _ := kindOf(line[0])
		sum, count := 0.0, 0
		for _, r := range readings[kind] {
			parts, _ := values(c.person, line[0], r)
			for _, part := range parts {
				if part.line == line[1] {
					sum += part.value
					count++
				}
			}
		}
		if count == 0 {
			out = append(out, nil)
			continue
		}
		out = append(out, shown(line[0], sum/float64(count)))
	}
	if c.above {
		for _, r := range readings[KindPressure] {
			if norms.PressureAbove(c.person, r.MeasuredAt, r.Systolic, r.Diastolic) {
				above++
			}
		}
		out = append(out, above)
	}
	return out
}

func (d exportData) sheets(loc *time.Location) []xlsx.Sheet {
	columns := newAverageColumns(d)
	out := []xlsx.Sheet{d.reportSheet(columns), d.chartSheet(loc)}
	for _, bucket := range []string{BucketWeek, BucketMonth} {
		// A single row would repeat the first page.
		if sheet := d.bucketSheet(columns, bucket, loc); len(sheet.Rows) > 1 {
			out = append(out, sheet)
		}
	}
	return append(out, d.readingSheets()...)
}

func days(from, last time.Time) string {
	return from.Format(reportDate) + " – " + last.Format(reportDate)
}

// reportSheet is the first page: everything a doctor looks at first.
func (d exportData) reportSheet(columns averageColumns) xlsx.Sheet {
	sheet := xlsx.Sheet{Name: "Отчёт", Free: true, OnePage: true}
	table := func(heads []string) {
		row := []any{}
		for _, title := range heads {
			row = append(row, head(title))
		}
		sheet.Rows = append(sheet.Rows, row)
	}
	add := func(rows ...[]any) { sheet.Rows = append(sheet.Rows, rows...) }

	add([]any{xlsx.Styled{Text: d.title, Style: xlsx.Title}},
		note(fmt.Sprintf("Период отчёта: %s. Составлен %s.", days(d.from, d.last), d.now.Format(reportDate))), []any{},
		heading("Средние за разные периоды"))
	heads := columns.heads("Период", "Даты")
	table(heads)
	end := d.last.AddDate(0, 0, 1)
	add(columns.row(d.readings, "Весь отчёт", days(d.from, d.last)))
	total, before := countReadings(d.all), 0
	for _, window := range windows {
		from := end.AddDate(0, 0, -window.days)
		readings := within(d.all, from, end)
		// A longer period without older readings says nothing new.
		if count := countReadings(readings); count > before {
			add(columns.row(readings, window.name, days(from, d.last)))
			before = count
		}
	}
	if total > before {
		first := d.last
		for _, list := range d.all {
			if len(list) > 0 && list[0].MeasuredAt.Before(first) {
				first = list[0].MeasuredAt
			}
		}
		add(columns.row(d.all, "За всё время", days(first, d.last)))
	}
	add(note("Периоды отсчитаны назад от последнего дня отчёта, поэтому захватывают и более ранние замеры."), []any{},
		heading("По времени суток, за период отчёта"))

	table(columns.heads("Часть дня", "Время"))
	for _, part := range []struct {
		name, hours string
		from, to    int
	}{{"Утро", "до 12:00", 0, 12}, {"День", "12:00 – 18:00", 12, 18}, {"Вечер", "после 18:00", 18, 24}} {
		readings := map[string][]Reading{}
		for kind, list := range d.readings {
			for _, r := range list {
				if hour := r.MeasuredAt.Hour(); hour >= part.from && hour < part.to {
					readings[kind] = append(readings[kind], r)
				}
			}
		}
		if countReadings(readings) > 0 {
			add(columns.row(readings, part.name, part.hours))
		}
	}

	add([]any{}, heading("Подробно, за период отчёта"))
	table([]string{"Показатель", "Без крайних 10%", "Замеров", "Среднее", "Медиана", "Мини-\nмум", "Макси-\nмум"})
	counters := [][]any{}
	for _, metric := range reportMetrics {
		kind, _ := kindOf(metric)
		result := summarize(d.person, metric, d.readings[kind], d.now, d.from.Location())
		for _, line := range result.Lines {
			trimmed := any("меньше 20 замеров")
			if line.Trimmed != nil {
				trimmed = shown(metric, *line.Trimmed)
			}
			add([]any{lineLooks[line.Line].name, trimmed, line.Count, shown(metric, line.Average), shown(metric, line.Median), shown(metric, line.Min), shown(metric, line.Max)})
		}
		for _, counter := range result.Counters {
			name, label := metricNames[metric], counter.Label
			if rest, ok := strings.CutPrefix(label, "пульс "); ok {
				name, label = "Пульс", rest
			}
			counters = append(counters, []any{name, label, counter.Count})
		}
	}
	if len(counters) > 0 {
		add([]any{}, heading("Сколько раз"))
		table([]string{"Показатель", "Значение", "Замеров"})
		add(counters...)
	}
	add([]any{}, note("Давление в мм рт. ст., сахар в ммоль/л, пульс в ударах в минуту. Отчёт не заменяет заключение врача."))

	for i := range max(len(heads), 7) {
		width := 9.5
		switch i {
		case 0:
			width = 17
		case 1:
			width = 24
		}
		sheet.Columns = append(sheet.Columns, xlsx.Column{Width: width})
	}
	return sheet
}

// bucketSheet lists the averages by calendar weeks or months.
func (d exportData) bucketSheet(columns averageColumns, bucket string, loc *time.Location) xlsx.Sheet {
	sheet := xlsx.Sheet{Name: "По неделям"}
	first := "Неделя"
	if bucket == BucketMonth {
		sheet.Name, first = "По месяцам", "Месяц"
	}
	for i, title := range columns.heads(first) {
		width := 10.5
		if i == 0 {
			width = 24
		}
		sheet.Columns = append(sheet.Columns, xlsx.Column{Title: title, Width: width})
	}
	end := d.last.AddDate(0, 0, 1)
	for at := bucketStart(d.from, bucket, loc); at.Before(end); {
		next := at.AddDate(0, 0, 7)
		if bucket == BucketMonth {
			next = at.AddDate(0, 1, 0)
		}
		if readings := within(d.readings, at, next); countReadings(readings) > 0 {
			name := any(xlsx.Month(at))
			if bucket == BucketWeek {
				name = days(at, next.AddDate(0, 0, -1))
			}
			sheet.Rows = append(sheet.Rows, columns.row(readings, name))
		}
		at = next
	}
	return sheet
}

// chartBucket keeps the points of a printed chart apart.
func chartBucket(length time.Duration) (bucket, suffix string) {
	switch days := length.Hours() / 24; {
	case days <= 32:
		return BucketRaw, ""
	case days <= 122:
		return BucketDay, ", среднее за день"
	case days <= 732:
		return BucketWeek, ", среднее за неделю"
	}
	return BucketMonth, ", среднее за месяц"
}

// chartSheet draws the charts of the period, all on one page.
func (d exportData) chartSheet(loc *time.Location) xlsx.Sheet {
	sheet := xlsx.Sheet{Name: "Графики", Free: true, OnePage: true, Columns: slices.Repeat([]xlsx.Column{{Width: 12.2}}, 8)}
	sheet.Rows = [][]any{heading(d.title), note("Период: " + days(d.from, d.last))}
	end := d.last.AddDate(0, 0, 1)
	bucket, suffix := chartBucket(end.Sub(d.from))
	// The strip of the pulse stands right under the pressure and has its dates.
	weights := map[string]float64{MetricPressure: 1, MetricPulse: 0.5, MetricGlucose: 0.8, MetricWeight: 0.6}
	total, heights := 0.0, []float64{}
	for _, metric := range []string{MetricPressure, MetricPulse, MetricGlucose, MetricWeight} {
		kind, _ := kindOf(metric)
		list := points(d.person, metric, bucket, loc, d.readings[kind])
		if len(list) == 0 {
			continue
		}
		chart := xlsx.Chart{Title: chartNames[metric] + suffix, From: d.from, To: end}
		low, high := math.Inf(1), math.Inf(-1)
		for _, line := range lines(metric) {
			if metric == MetricPressure && line == norms.LinePulse {
				continue
			}
			look := lineLooks[line]
			series := xlsx.Series{Name: look.column, Color: look.color, Symbol: look.symbol, Loose: line == norms.Other}
			for _, point := range list {
				stat := point.Values[line]
				if stat == nil {
					continue
				}
				at := point.At
				if at.Before(d.from) { // the week or the month has begun earlier
					at = d.from
				}
				series.Points = append(series.Points, xlsx.Point{At: at, Value: tenth(stat.Avg)})
				low, high = min(low, stat.Avg), max(high, stat.Avg)
			}
			if len(series.Points) > 0 {
				chart.Series = append(chart.Series, series)
			}
		}
		for _, limit := range d.chartLimits(metric) {
			chart.Series = append(chart.Series, xlsx.Series{
				Name: limit.Label, Color: thresholdColor, Dashed: true,
				Points: []xlsx.Point{{At: d.from, Value: limit.Value}, {At: end, Value: limit.Value}},
			})
			low, high = min(low, limit.Value), max(high, limit.Value)
		}
		chart.Min, chart.Max, chart.Step = chartScale(low, high)
		sheet.Charts = append(sheet.Charts, chart)
		heights = append(heights, weights[metric])
		total += weights[metric]
	}
	const heads, gap, most = 12, 10, 140
	unit := min(most, (xlsx.PageHeightMM-heads-gap*float64(len(heights)))/total)
	for i, height := range heights {
		sheet.Charts[i].Height = unit * height
	}
	return sheet
}

// chartLimits are the dashed lines, the same as on the chart of the WebApp.
func (d exportData) chartLimits(metric string) []norms.Threshold {
	if metric == MetricPressure {
		out := []norms.Threshold{}
		for _, zone := range norms.PressureZones(d.person, d.now) {
			if zone.Level == norms.LevelRaised {
				out = append(out, norms.Threshold{Line: zone.Line, Value: float64(zone.From), Label: fmt.Sprintf("Порог %d", zone.From)})
			}
		}
		return out
	}
	if !d.person.Assessed(d.now) {
		return nil
	}
	out := slices.Clone(thresholds(d.person, metric))
	for i := range out {
		out[i].Label = "Порог " + out[i].Label
	}
	return out
}

// chartScale rounds the borders of a value axis to its step.
func chartScale(low, high float64) (from, to, step float64) {
	for _, step = range []float64{0.5, 1, 2, 5, 10, 20, 50} {
		if (high-low)/step <= 6 {
			break
		}
	}
	from, to = math.Floor(low/step)*step, math.Ceil(high/step)*step
	if from == to {
		to += step
	}
	return from, to, step
}

// readingSheets are the readings themselves, a sheet for each kind that has any.
func (d exportData) readingSheets() []xlsx.Sheet {
	at := xlsx.Column{Title: "Дата и время", Width: 16.5}
	assessment := xlsx.Column{Title: "Оценка", Width: 15}
	note := func(width float64) xlsx.Column { return xlsx.Column{Title: "Заметка", Width: width} }
	pressure := xlsx.Sheet{Name: "Давление", Columns: []xlsx.Column{at, {Title: "Верхнее", Width: 9.5}, {Title: "Нижнее", Width: 9.5}, {Title: "Пульс", Width: 8}, assessment, note(39)}}
	for _, r := range d.readings[KindPressure] {
		var pulse any
		if r.Pulse != 0 {
			pulse = r.Pulse
		}
		pressure.Rows = append(pressure.Rows, []any{xlsx.Date(r.MeasuredAt), r.Systolic, r.Diastolic, pulse, assessmentCell(r.Assessment), r.Note})
	}
	glucose := xlsx.Sheet{Name: "Сахар", Columns: []xlsx.Column{at, {Title: "Сахар, ммоль/л", Width: 10}, {Title: "Когда", Width: 24}, assessment, note(33)}}
	for _, r := range d.readings[KindGlucose] {
		glucose.Rows = append(glucose.Rows, []any{xlsx.Date(r.MeasuredAt), r.Glucose, whenNames[r.GlucoseWhen], assessmentCell(r.Assessment), r.Note})
	}
	weight := xlsx.Sheet{Name: "Вес", Columns: []xlsx.Column{at, {Title: "Вес, кг", Width: 10}, note(73)}}
	for _, r := range d.readings[KindWeight] {
		weight.Rows = append(weight.Rows, []any{xlsx.Date(r.MeasuredAt), r.WeightKg, r.Note})
	}
	return slices.DeleteFunc([]xlsx.Sheet{pressure, glucose, weight}, func(sheet xlsx.Sheet) bool { return len(sheet.Rows) == 0 })
}

// assessmentCell colours the name of the assessment; the words stay readable
// on a black and white print.
func assessmentCell(assessment norms.Assessment) any {
	switch assessment.Level {
	case norms.LevelElevated, norms.LevelRaised:
		return xlsx.Styled{Text: assessment.Title, Style: xlsx.Yellow}
	case norms.LevelHigh, norms.LevelUrgent:
		return xlsx.Styled{Text: assessment.Title, Style: xlsx.Red}
	case norms.LevelLow:
		return xlsx.Styled{Text: assessment.Title, Style: xlsx.Blue}
	}
	return assessment.Title
}

var (
	metricNames = map[string]string{MetricPressure: "Давление", MetricGlucose: "Сахар", MetricWeight: "Вес"}
	chartNames  = map[string]string{MetricPressure: "Давление, мм рт. ст.", MetricPulse: "Пульс, ударов в минуту", MetricGlucose: "Сахар, ммоль/л", MetricWeight: "Вес, кг"}
)
