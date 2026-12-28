package health

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"strings"
	"time"

	"github.com/maksimkurb/cublyverse/internal/features/health/norms"
	"github.com/maksimkurb/cublyverse/internal/pdf"
	"github.com/maksimkurb/cublyverse/internal/workspace"
	"github.com/maksimkurb/cublyverse/internal/xlsx"
	unibot "github.com/maksimkurb/cublyverse/unibot"
)

// Formats of an exported file.
const (
	FormatPDF  = "pdf"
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
	// title is the name of the document with the owner of the diary.
	title  string
	person norms.Person
	now    time.Time
	// readings of the period by kind, oldest first, in the zone of the export.
	readings map[string][]Reading
	// all adds what was before the period, for the averages of longer ones.
	all map[string][]Reading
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
	data := exportData{from: day(req.From, 0), last: day(req.To, 0), zone: req.Timezone, all: map[string][]Reading{}}
	end := day(req.To, 1)
	if data.last.Before(data.from) {
		return invalid("Начало периода должно быть не позже конца.")
	}
	if !slices.Contains([]string{FormatPDF, FormatXLSX, FormatJSON}, req.Format) {
		return invalid("Неизвестный формат файла.")
	}
	if data.person, err = s.person(ctx, owner); err != nil {
		return err
	}
	data.now = s.now().In(loc)
	for _, kind := range []string{KindPressure, KindGlucose, KindWeight} {
		readings, err := s.period(ctx, owner, data.person, kind, nil, &end)
		if err != nil {
			return err
		}
		for i := range readings {
			readings[i].MeasuredAt = readings[i].MeasuredAt.In(loc)
		}
		data.all[kind] = readings
	}
	data.readings = within(data.all, data.from, end)
	if countReadings(data.readings) == 0 {
		return ErrNoReadings
	}

	row, err := s.st.Queries().GetUserByID(ctx, owner)
	if err != nil {
		return fmt.Errorf("get the owner of the diary: %w", err)
	}
	title := "Дневник здоровья"
	data.title = title
	if name := strings.TrimSpace(value(row.DisplayName)); name != "" {
		data.title += ", " + name
	}
	if workspace.FormatID(owner) != userID {
		// The reader may follow several people: the chat must tell the files apart.
		title += ", " + personName(row.DisplayName, row.Email)
	}
	document := unibot.Document{
		FileName: fmt.Sprintf("health-%s_%s.%s", data.from.Format(time.DateOnly), data.last.Format(time.DateOnly), req.Format),
		// Shown in the notification, so there are no values in it.
		Caption: fmt.Sprintf("%s: %s–%s", title, data.from.Format("02.01.2006"), data.last.Format("02.01.2006")),
	}
	heading := data.title + ", " + days(data.from, data.last)
	switch req.Format {
	case FormatPDF:
		document.MIMEType = pdf.MIMEType
		document.Data, err = pdf.Build(heading, data.sheets(loc))
	case FormatXLSX:
		document.MIMEType = xlsx.MIMEType
		document.Data, err = xlsx.Build(heading, data.sheets(loc))
	default:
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
