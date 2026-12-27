package health

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"time"

	"github.com/maksimkurb/cublyverse/internal/features/health/norms"
	"github.com/maksimkurb/cublyverse/internal/workspace"
	"github.com/maksimkurb/cublyverse/internal/xlsx"
	unibot "github.com/maksimkurb/cublyverse/unibot"
)

// Formats of an exported file.
const (
	FormatXLSX = "xlsx"
	FormatJSON = "json"
)

// exportSchemaVersion changes when a reader of the JSON file must change too.
const exportSchemaVersion = 1

// ExportRequest selects what to send. From and To are calendar days, both
// inclusive; only their dates matter.
type ExportRequest struct {
	Format   string
	From, To time.Time
	Timezone string
	// OwnerID names the diary; empty means the caller's own.
	OwnerID string
}

type exportData struct {
	from, last time.Time
	zone       string
	person     norms.Person
	now        time.Time
	// readings by kind, oldest first, in the zone of the export.
	readings map[string][]Reading
}

var whenNames = map[string]string{
	norms.Fasting: "натощак", norms.AfterMeal: "через 2 часа после еды", norms.Other: "в другое время",
}

// Export sends the readings of a period to the caller's own chat. The diary
// is the caller's or one they can read.
func (s *Service) Export(ctx context.Context, userID string, req ExportRequest) error {
	if req.OwnerID == "" {
		req.OwnerID = userID
	}
	owner, err := s.requireRead(ctx, userID, req.OwnerID)
	if err != nil {
		return err
	}
	loc, err := location(req.Timezone)
	if err != nil {
		return err
	}
	day := func(at time.Time, shift int) time.Time {
		return time.Date(at.Year(), at.Month(), at.Day()+shift, 0, 0, 0, 0, loc)
	}
	data := exportData{from: day(req.From, 0), last: day(req.To, 0), zone: req.Timezone, readings: map[string][]Reading{}}
	end := day(req.To, 1)
	if data.last.Before(data.from) {
		return invalid("Начало периода должно быть не позже конца.")
	}
	if req.Format != FormatXLSX && req.Format != FormatJSON {
		return invalid("Неизвестный формат файла.")
	}
	if data.person, err = s.person(ctx, owner); err != nil {
		return err
	}
	data.now = s.now()
	total := 0
	for _, kind := range []string{KindPressure, KindGlucose, KindWeight} {
		readings, err := s.period(ctx, owner, data.person, kind, &data.from, &end)
		if err != nil {
			return err
		}
		for i := range readings {
			readings[i].MeasuredAt = readings[i].MeasuredAt.In(loc)
		}
		data.readings[kind] = readings
		total += len(readings)
	}
	if total == 0 {
		return ErrNoReadings
	}

	title := "Дневник здоровья"
	if workspace.FormatID(owner) != userID {
		// The reader may follow several people: the chat must tell the files apart.
		row, err := s.st.Queries().GetUserByID(ctx, owner)
		if err != nil {
			return fmt.Errorf("get the owner of the diary: %w", err)
		}
		title += ", " + personName(row.DisplayName, row.Email)
	}
	document := unibot.Document{
		FileName: fmt.Sprintf("health-%s_%s.%s", data.from.Format(time.DateOnly), data.last.Format(time.DateOnly), req.Format),
		// Shown in the notification, so there are no values in it.
		Caption: fmt.Sprintf("%s: %s–%s", title, data.from.Format("02.01.2006"), data.last.Format("02.01.2006")),
	}
	if req.Format == FormatXLSX {
		document.MIMEType = xlsx.MIMEType
		document.Data, err = xlsx.Build(data.sheets(loc))
	} else {
		document.MIMEType = "application/json"
		document.Data, err = data.json()
	}
	if err != nil {
		return fmt.Errorf("build the export: %w", err)
	}
	if s.delivery == nil {
		return ErrNoMessenger
	}
	if err := s.delivery.SendDocument(ctx, userID, document); err != nil {
		if errors.Is(err, ErrNoMessenger) {
			return ErrNoMessenger
		}
		s.logger.WarnContext(ctx, "health export was not delivered", slog.String("error", err.Error()))
		return ErrDelivery
	}
	return nil
}

func (d exportData) sheets(loc *time.Location) []xlsx.Sheet {
	at := xlsx.Column{Title: "Дата и время", Width: 17}
	assessment := xlsx.Column{Title: "Оценка", Width: 16}
	note := xlsx.Column{Title: "Заметка", Width: 40}
	pressure := xlsx.Sheet{Name: "Давление", Columns: []xlsx.Column{at, {Title: "Верхнее", Width: 10}, {Title: "Нижнее", Width: 10}, {Title: "Пульс", Width: 8}, assessment, note}}
	for _, r := range d.readings[KindPressure] {
		var pulse any
		if r.Pulse != 0 {
			pulse = r.Pulse
		}
		pressure.Rows = append(pressure.Rows, []any{xlsx.Date(r.MeasuredAt), r.Systolic, r.Diastolic, pulse, r.Assessment.Title, r.Note})
	}
	glucose := xlsx.Sheet{Name: "Сахар", Columns: []xlsx.Column{at, {Title: "Сахар, ммоль/л", Width: 15}, {Title: "Когда", Width: 24}, assessment, note}}
	for _, r := range d.readings[KindGlucose] {
		glucose.Rows = append(glucose.Rows, []any{xlsx.Date(r.MeasuredAt), r.Glucose, whenNames[r.GlucoseWhen], r.Assessment.Title, r.Note})
	}
	weight := xlsx.Sheet{Name: "Вес", Columns: []xlsx.Column{at, {Title: "Вес, кг", Width: 10}, note}}
	for _, r := range d.readings[KindWeight] {
		weight.Rows = append(weight.Rows, []any{xlsx.Date(r.MeasuredAt), r.WeightKg, r.Note})
	}

	name := xlsx.Column{Title: "Показатель", Width: 30}
	number := func(title string) xlsx.Column { return xlsx.Column{Title: title, Width: 13} }
	months := xlsx.Sheet{Name: "По месяцам", Columns: []xlsx.Column{{Title: "Месяц", Width: 10}, name, number("Среднее"), number("Минимум"), number("Максимум"), number("Замеров"), number("Выше нормы")}}
	summary := xlsx.Sheet{Name: "Сводка", Columns: []xlsx.Column{name, number("Замеров"), number("Среднее"), number("Медиана"), number("Минимум"), number("Максимум"), {Title: "Без крайних 10%", Width: 16}}}
	counters := [][]any{}
	for _, metric := range []string{MetricPressure, MetricPulse, MetricGlucose, MetricWeight} {
		kind, _ := kindOf(metric) // the metric is from the list above
		for _, point := range points(d.person, metric, BucketMonth, loc, d.readings[kind]) {
			for _, line := range lines(metric) {
				stat := point.Values[line]
				if stat == nil {
					continue
				}
				var above any
				if d.person.Assessed(d.now) && metric != MetricWeight {
					above = stat.Above
				}
				months.Rows = append(months.Rows, []any{xlsx.Month(point.At), lineNames[line], tenth(stat.Avg), stat.Min, stat.Max, stat.Count, above})
			}
		}
		result := summarize(d.person, metric, d.readings[kind], d.now, loc)
		for _, line := range result.Lines {
			var trimmed any
			if line.Trimmed != nil {
				trimmed = tenth(*line.Trimmed)
			}
			summary.Rows = append(summary.Rows, []any{lineNames[line.Line], line.Count, tenth(line.Average), tenth(line.Median), line.Min, line.Max, trimmed})
		}
		for _, part := range result.DayParts {
			for _, line := range lines(metric) {
				counters = append(counters, []any{lineNames[line] + ": " + part.Label, part.Count, tenth(part.Averages[line])})
			}
		}
		for _, counter := range result.Counters {
			counters = append(counters, []any{metricNames[metric] + ": " + counter.Label, counter.Count})
		}
	}
	slices.SortStableFunc(months.Rows, func(a, b []any) int {
		return time.Time(a[0].(xlsx.Month)).Compare(time.Time(b[0].(xlsx.Month)))
	})
	summary.Rows = append(append(summary.Rows, []any{}), counters...)
	return []xlsx.Sheet{pressure, glucose, weight, months, summary}
}

var (
	metricNames = map[string]string{MetricPressure: "Давление", MetricPulse: "Пульс", MetricGlucose: "Сахар", MetricWeight: "Вес"}
	lineNames   = map[string]string{
		norms.LineSystolic: "Верхнее давление", norms.LineDiastolic: "Нижнее давление", norms.LinePulse: "Пульс", norms.LineWeight: "Вес, кг",
		norms.Fasting: "Сахар натощак", norms.AfterMeal: "Сахар через 2 часа после еды", norms.Other: "Сахар в другое время",
	}
)

type jsonReading struct {
	Kind        string          `json:"kind"`
	MeasuredAt  time.Time       `json:"measured_at"`
	Systolic    int             `json:"systolic,omitempty"`
	Diastolic   int             `json:"diastolic,omitempty"`
	Pulse       int             `json:"pulse,omitempty"`
	Glucose     float64         `json:"glucose,omitempty"`
	GlucoseWhen string          `json:"glucose_when,omitempty"`
	WeightKg    float64         `json:"weight_kg,omitempty"`
	Note        string          `json:"note,omitempty"`
	Assessment  *jsonAssessment `json:"assessment,omitempty"`
}

type jsonAssessment struct {
	Level norms.Level `json:"level"`
	Title string      `json:"title"`
}

func (d exportData) json() ([]byte, error) {
	readings := []jsonReading{}
	for _, kind := range []string{KindPressure, KindGlucose, KindWeight} {
		for _, r := range d.readings[kind] {
			row := jsonReading{
				Kind: r.Kind, MeasuredAt: r.MeasuredAt, Systolic: r.Systolic, Diastolic: r.Diastolic, Pulse: r.Pulse,
				Glucose: r.Glucose, GlucoseWhen: r.GlucoseWhen, WeightKg: r.WeightKg, Note: r.Note,
			}
			if r.Assessment.Level != norms.LevelNone {
				row.Assessment = &jsonAssessment{Level: r.Assessment.Level, Title: r.Assessment.Title}
			}
			readings = append(readings, row)
		}
	}
	slices.SortStableFunc(readings, func(a, b jsonReading) int { return a.MeasuredAt.Compare(b.MeasuredAt) })
	return json.MarshalIndent(map[string]any{
		"schema_version": exportSchemaVersion,
		"period":         map[string]string{"from": d.from.Format(time.DateOnly), "to": d.last.Format(time.DateOnly), "timezone": d.zone},
		"units":          map[string]string{"pressure": "mmHg", "pulse": "bpm", "glucose": "mmol/l", "weight": "kg"},
		"readings":       readings,
	}, "", "  ")
}
