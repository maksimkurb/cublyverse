package health

import (
	"fmt"
	"slices"
	"testing"
	"time"

	"github.com/maksimkurb/cublyverse/internal/features/health/norms"
	"github.com/maksimkurb/cublyverse/internal/xlsx"
)

// reportData is a diary of one pressure reading a day at 8:00, 130/80 with the
// pulse 70, for so many days up to 28.12.2026. The report covers the last ones.
func reportData(diary, report int) exportData {
	loc := time.FixedZone("", 4*3600)
	birth := time.Date(1950, 1, 1, 0, 0, 0, 0, time.UTC)
	last := time.Date(2026, 12, 28, 0, 0, 0, 0, loc)
	d := exportData{
		from: last.AddDate(0, 0, 1-report), last: last, title: "Дневник здоровья, Анна", now: last.Add(12 * time.Hour),
		person: norms.Person{BirthDate: &birth}, all: map[string][]Reading{},
	}
	for i := range diary {
		d.all[KindPressure] = append(d.all[KindPressure], Reading{
			Kind: KindPressure, MeasuredAt: last.AddDate(0, 0, i+1-diary).Add(8 * time.Hour), Systolic: 130, Diastolic: 80, Pulse: 70,
		})
	}
	d.readings = within(d.all, d.from, last.AddDate(0, 0, 1))
	return d
}

func sheetNames(sheets []xlsx.Sheet) (out []string) {
	for _, sheet := range sheets {
		out = append(out, sheet.Name)
	}
	return out
}

func TestReportSheets(t *testing.T) {
	d := reportData(100, 60)
	d.all[KindPressure][99].Systolic = 164
	d.readings = within(d.all, d.from, d.last.AddDate(0, 0, 1))
	sheets := d.sheets(d.from.Location())
	if got := sheetNames(sheets); !slices.Equal(got, []string{"Отчёт", "Графики", "По неделям", "По месяцам", "Давление"}) {
		t.Fatalf("sheets: %v", got)
	}
	var averages []string
	for _, row := range sheets[0].Rows {
		if len(row) == 7 && row[1] != nil {
			if name, ok := row[0].(string); ok {
				averages = append(averages, fmt.Sprint(name, " ", row[2:]))
			}
		}
	}
	want := []string{
		"Весь отчёт [60 131 80 70 1]", "7 дней [7 135 80 70 1]", "30 дней [30 131 80 70 1]", "3 месяца [91 130 80 70 1]", "6 месяцев [100 130 80 70 1]",
		"Утро [60 131 80 70 1]",
	}
	if len(averages) < len(want) || !slices.Equal(averages[:len(want)], want) {
		t.Errorf("averages:\n%q\nwant\n%q", averages, want)
	}
	charts := sheets[1].Charts
	if len(charts) != 2 || charts[0].Title != "Давление, мм рт. ст., среднее за день" || len(charts[0].Series) != 4 || charts[1].Series[0].Name != "Пульс" {
		t.Errorf("charts: %+v", charts)
	}
	if !sheets[1].OnePage || charts[0].Height+charts[1].Height > xlsx.PageHeightMM {
		t.Error("the charts do not fit a page")
	}
	if _, err := xlsx.Build(d.title, sheets); err != nil {
		t.Error(err)
	}

	// One week: no sheet of weeks or months with a single row.
	if got := sheetNames(reportData(1, 7).sheets(d.from.Location())); !slices.Equal(got, []string{"Отчёт", "Графики", "Давление"}) {
		t.Errorf("sheets of a short report: %v", got)
	}
}

func TestSummaryOfPressureHasPulse(t *testing.T) {
	d := reportData(2, 2)
	list := d.readings[KindPressure]
	list[0].Pulse = 0
	list[1].Pulse, list[1].PulseNote = 110, "выше 100"
	out := summarize(d.person, MetricPressure, list, d.now, d.from.Location())
	if len(out.Lines) != 3 || out.Lines[2].Line != norms.LinePulse || out.Lines[2].Average != 110 {
		t.Errorf("lines: %+v", out.Lines)
	}
	if got := out.Counters[len(out.Counters)-1]; got != (Counter{"пульс вне 60–100", 1}) {
		t.Errorf("counter: %+v", got)
	}
	// The reading without a pulse does not lower its average.
	if got := out.DayParts[0].Averages; got[norms.LinePulse] != 110 || got[norms.LineSystolic] != 130 {
		t.Errorf("parts of the day: %v", got)
	}
}

func TestChartScale(t *testing.T) {
	for _, tt := range [][5]float64{{60, 164, 60, 180, 20}, {78.4, 78.4, 78, 78.5, 0.5}, {5, 5, 5, 5.5, 0.5}} {
		if from, to, step := chartScale(tt[0], tt[1]); from != tt[2] || to != tt[3] || step != tt[4] {
			t.Errorf("chartScale(%v, %v) = %v, %v, %v", tt[0], tt[1], from, to, step)
		}
	}
}
