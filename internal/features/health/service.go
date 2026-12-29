// Package health is the diary of blood pressure, blood sugar and weight.
//
// Everybody has exactly one diary. The methods that write never take an owner:
// they always work with the diary of the caller, so read-only access of other
// people does not depend on a check. The methods that read take an owner and go
// through requireRead, where an unknown and a closed diary look the same.
//
// Readings are medical data: they never appear in logs or error texts.
package health

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"math"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/maksimkurb/cublyverse/internal/features/health/norms"
	"github.com/maksimkurb/cublyverse/internal/outbox"
	"github.com/maksimkurb/cublyverse/internal/store"
	"github.com/maksimkurb/cublyverse/internal/store/db"
	"github.com/maksimkurb/cublyverse/internal/workspace"
	unibot "github.com/maksimkurb/cublyverse/unibot"
)

// Kinds of readings.
const (
	KindPressure = "pressure"
	KindGlucose  = "glucose"
	KindWeight   = "weight"
)

const (
	maxNoteRunes = 200
	maxViewers   = 50
	pageSize     = 50
	// maxAhead forgives a clock that runs fast.
	maxAhead = 5 * time.Minute
	// hintDays is how far back the repeated-pressure hint looks.
	hintDays      = 7
	notifyTimeout = 30 * time.Second
	noName        = "Без имени"
)

var (
	// ErrNotFound means the reading or the diary does not exist or is not
	// open to the caller.
	ErrNotFound = errors.New("health: not found")
	// ErrNoReadings means there is nothing to export in the period.
	ErrNoReadings = errors.New("health: no readings in the period")
	// ErrNoMessenger means the user has no linked messenger.
	ErrNoMessenger = errors.New("health: no linked messenger")
	// ErrDelivery means the messenger did not accept the file.
	ErrDelivery = errors.New("health: delivery failed")
)

// ValidationError is a client mistake with a message fit for the user.
type ValidationError struct{ Message string }

func (e *ValidationError) Error() string { return e.Message }

func invalid(format string, args ...any) error {
	return &ValidationError{Message: fmt.Sprintf(format, args...)}
}

// Reading is one stored reading with its assessment.
type Reading struct {
	ID         string
	Kind       string
	MeasuredAt time.Time
	Systolic   int
	Diastolic  int
	// Pulse is 0 when it was not measured.
	Pulse       int
	PulseNote   string
	Glucose     float64
	GlucoseWhen string
	WeightKg    float64
	Note        string
	Assessment  norms.Assessment
}

// Input is a reading to store. A nil field was not given.
type Input struct {
	// ClientID makes a repeated request return the stored reading. Empty
	// means a new one.
	ClientID    string
	Kind        string
	MeasuredAt  *time.Time
	Systolic    *int
	Diastolic   *int
	Pulse       *int
	Glucose     *float64
	GlucoseWhen *string
	WeightKg    *float64
	Note        *string
}

// Filter selects readings of a list; zero fields do not limit it.
type Filter struct {
	Kind   string
	From   *time.Time
	To     *time.Time
	Cursor string
}

// Page is a part of a list, newest first.
type Page struct {
	Items []Reading
	Next  string
}

// Profile is what the norms depend on, for the owner only.
type Profile struct {
	BirthDate *time.Time
	Age       *int
	HeightCm  *float64
	HighRisk  bool
	Assessed  bool
	GoalSys   int
	GoalDia   int
	WeightKg  *float64
	BMI       *float64
	BMIText   string
}

// ProfileInput replaces the profile; nil clears a value.
type ProfileInput struct {
	BirthDate *time.Time
	HeightCm  *float64
	HighRisk  bool
}

// Files sends files to a user the way they chose, right away: the user waits
// for the answer, and readings are not stored in the message queue. It returns
// ErrNoMessenger when the user has nowhere to receive a file.
type Files interface {
	SendDocument(ctx context.Context, principalID string, document unibot.Document) error
}

// Service is the diary business logic.
type Service struct {
	st        *store.Store
	queue     outbox.Queue
	files     Files
	webAppURL string
	logger    *slog.Logger
	now       func() time.Time
}

// New returns the service. webAppURL is the WebApp root ("https://host/app/");
// without it the messages carry no button.
func New(st *store.Store, queue outbox.Queue, files Files, webAppURL string, logger *slog.Logger) *Service {
	if logger == nil {
		logger = slog.Default()
	}
	return &Service{st: st, queue: queue, files: files, webAppURL: webAppURL, logger: logger, now: time.Now}
}

// requireRead returns the owner's id when the viewer may read the diary.
func (s *Service) requireRead(ctx context.Context, viewerID, ownerID string) (pgtype.UUID, error) {
	viewer, err := workspace.ParseID(viewerID)
	if err != nil {
		return pgtype.UUID{}, ErrNotFound
	}
	owner, err := workspace.ParseID(ownerID)
	if err != nil {
		return pgtype.UUID{}, ErrNotFound
	}
	if owner == viewer {
		return owner, nil
	}
	allowed, err := s.st.Queries().CanReadHealthDiary(ctx, db.CanReadHealthDiaryParams{OwnerID: owner, ViewerID: viewer})
	if err != nil {
		return pgtype.UUID{}, fmt.Errorf("check diary access: %w", err)
	}
	if !allowed {
		return pgtype.UUID{}, ErrNotFound
	}
	return owner, nil
}

func (s *Service) person(ctx context.Context, owner pgtype.UUID) (norms.Person, error) {
	row, err := s.profileRow(ctx, owner)
	if err != nil {
		return norms.Person{}, err
	}
	return personFromRow(row), nil
}

func personFromRow(row db.HealthProfile) norms.Person {
	person := norms.Person{HighRisk: row.HighRisk}
	if row.BirthDate.Valid {
		birth := row.BirthDate.Time
		person.BirthDate = &birth
	}
	return person
}

func (s *Service) profileRow(ctx context.Context, owner pgtype.UUID) (db.HealthProfile, error) {
	row, err := s.st.Queries().GetHealthProfile(ctx, owner)
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return db.HealthProfile{}, fmt.Errorf("get health profile: %w", err)
	}
	return row, nil
}

// Create stores a reading in the caller's diary.
func (s *Service) Create(ctx context.Context, userID string, in Input) (Reading, error) {
	user, err := workspace.ParseID(userID)
	if err != nil {
		return Reading{}, ErrNotFound
	}
	client := pgtype.UUID{Valid: true}
	if in.ClientID == "" {
		_, _ = rand.Read(client.Bytes[:]) // never fails
	} else if client, err = workspace.ParseID(in.ClientID); err != nil {
		return Reading{}, invalid("Поле client_id должно быть UUID.")
	}
	row := db.HealthReading{MeasuredAt: s.now()}
	if err := s.apply(&row, in); err != nil {
		return Reading{}, err
	}
	saved, err := s.st.Queries().CreateHealthReading(ctx, db.CreateHealthReadingParams{
		UserID: user, ClientID: client, Kind: row.Kind, MeasuredAt: row.MeasuredAt,
		Systolic: row.Systolic, Diastolic: row.Diastolic, Pulse: row.Pulse,
		Glucose: row.Glucose, GlucoseWhen: row.GlucoseWhen, WeightKg: row.WeightKg, Note: row.Note,
	})
	if errors.Is(err, pgx.ErrNoRows) {
		saved, err = s.st.Queries().GetHealthReadingByClientID(ctx, db.GetHealthReadingByClientIDParams{UserID: user, ClientID: client})
	}
	if err != nil {
		return Reading{}, fmt.Errorf("store reading: %w", err)
	}
	return s.assessed(ctx, user, saved)
}

// Replace corrects a reading of the caller's diary; the kind cannot change.
func (s *Service) Replace(ctx context.Context, userID, id string, in Input) (Reading, error) {
	return s.change(ctx, userID, id, func(row *db.HealthReading) error {
		if in.Kind != row.Kind {
			return invalid("Вид замера изменить нельзя: удалите его и запишите заново.")
		}
		*row = db.HealthReading{ID: row.ID, UserID: row.UserID, MeasuredAt: row.MeasuredAt}
		return s.apply(row, in)
	})
}

// Patch corrects only the given fields of a reading of the caller's diary.
func (s *Service) Patch(ctx context.Context, userID, id string, in Input) (Reading, error) {
	return s.change(ctx, userID, id, func(row *db.HealthReading) error {
		in.Kind = row.Kind
		if in.Systolic == nil {
			in.Systolic = widen(row.Systolic)
		}
		if in.Diastolic == nil {
			in.Diastolic = widen(row.Diastolic)
		}
		if in.Pulse == nil {
			in.Pulse = widen(row.Pulse)
		}
		if in.Glucose == nil {
			in.Glucose = row.Glucose
		}
		if in.GlucoseWhen == nil {
			in.GlucoseWhen = row.GlucoseWhen
		}
		if in.WeightKg == nil {
			in.WeightKg = row.WeightKg
		}
		if in.Note == nil {
			// A copy: apply clears the field of the row first.
			note := row.Note
			in.Note = &note
		}
		return s.apply(row, in)
	})
}

func (s *Service) change(ctx context.Context, userID, id string, fn func(*db.HealthReading) error) (Reading, error) {
	user, reading, err := parseIDs(userID, id)
	if err != nil {
		return Reading{}, err
	}
	var saved db.HealthReading
	err = s.st.InTx(ctx, func(q *db.Queries) error {
		row, err := q.GetHealthReading(ctx, db.GetHealthReadingParams{ID: reading, UserID: user})
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrNotFound
		}
		if err != nil {
			return fmt.Errorf("get reading: %w", err)
		}
		if err := fn(&row); err != nil {
			return err
		}
		saved, err = q.UpdateHealthReading(ctx, db.UpdateHealthReadingParams{
			ID: reading, UserID: user, MeasuredAt: row.MeasuredAt,
			Systolic: row.Systolic, Diastolic: row.Diastolic, Pulse: row.Pulse,
			Glucose: row.Glucose, GlucoseWhen: row.GlucoseWhen, WeightKg: row.WeightKg, Note: row.Note,
		})
		if err != nil {
			return fmt.Errorf("update reading: %w", err)
		}
		return nil
	})
	if err != nil {
		return Reading{}, err
	}
	return s.assessed(ctx, user, saved)
}

// Delete removes a reading of the caller's diary.
func (s *Service) Delete(ctx context.Context, userID, id string) error {
	user, reading, err := parseIDs(userID, id)
	if err != nil {
		return err
	}
	rows, err := s.st.Queries().DeleteHealthReading(ctx, db.DeleteHealthReadingParams{ID: reading, UserID: user})
	if err != nil {
		return fmt.Errorf("delete reading: %w", err)
	}
	if rows == 0 {
		return ErrNotFound
	}
	return nil
}

// apply validates the input and writes it into the row.
func (s *Service) apply(row *db.HealthReading, in Input) error {
	if in.MeasuredAt != nil {
		row.MeasuredAt = *in.MeasuredAt
	}
	if row.MeasuredAt.After(s.now().Add(maxAhead)) {
		return invalid("Время замера ещё не наступило.")
	}
	if row.MeasuredAt.Year() < 1950 {
		return invalid("Проверьте дату замера.")
	}
	row.Note = ""
	if in.Note != nil {
		row.Note = strings.TrimSpace(*in.Note)
	}
	if utf8.RuneCountInString(row.Note) > maxNoteRunes {
		return invalid("Заметка длиннее %d символов.", maxNoteRunes)
	}

	hasPressure := in.Systolic != nil || in.Diastolic != nil || in.Pulse != nil
	hasGlucose := in.Glucose != nil || in.GlucoseWhen != nil
	row.Kind = in.Kind
	switch in.Kind {
	case KindPressure:
		if hasGlucose || in.WeightKg != nil {
			return errForeignFields
		}
		if in.Systolic == nil || in.Diastolic == nil {
			return invalid("Укажите верхнее и нижнее давление.")
		}
		if err := between(*in.Systolic, 50, 300, "Верхнее давление"); err != nil {
			return err
		}
		if err := between(*in.Diastolic, 30, 200, "Нижнее давление"); err != nil {
			return err
		}
		if *in.Systolic <= *in.Diastolic {
			return invalid("Верхнее давление должно быть больше нижнего.")
		}
		row.Systolic, row.Diastolic, row.Pulse = narrow(in.Systolic), narrow(in.Diastolic), nil
		if in.Pulse != nil {
			if err := between(*in.Pulse, 30, 250, "Пульс"); err != nil {
				return err
			}
			row.Pulse = narrow(in.Pulse)
		}
	case KindGlucose:
		if hasPressure || in.WeightKg != nil {
			return errForeignFields
		}
		if in.Glucose == nil {
			return invalid("Укажите сахар.")
		}
		if in.GlucoseWhen == nil {
			return invalid("Укажите, когда измерен сахар: натощак, через 2 часа после еды или в другое время. От этого зависит норма.")
		}
		switch *in.GlucoseWhen {
		case norms.Fasting, norms.AfterMeal, norms.Other:
		default:
			return invalid("Неизвестный момент замера сахара.")
		}
		value := tenth(*in.Glucose)
		if err := between(value, 1, 40, "Сахар"); err != nil {
			return err
		}
		row.Glucose, row.GlucoseWhen = &value, in.GlucoseWhen
	case KindWeight:
		if hasPressure || hasGlucose {
			return errForeignFields
		}
		if in.WeightKg == nil {
			return invalid("Укажите вес.")
		}
		value := tenth(*in.WeightKg)
		if err := between(value, 20, 400, "Вес"); err != nil {
			return err
		}
		row.WeightKg = &value
	default:
		return invalid("Неизвестный вид замера.")
	}
	return nil
}

var errForeignFields = invalid("В замере есть показатели другого вида.")

func between[T int | float64](value, low, high T, name string) error {
	// Written so that NaN fails too.
	if !(value >= low && value <= high) {
		return invalid("%s: допустимы значения от %v до %v.", name, low, high)
	}
	return nil
}

// Readings returns a page of a diary the viewer can read.
func (s *Service) Readings(ctx context.Context, viewerID, ownerID string, filter Filter) (Page, error) {
	owner, err := s.requireRead(ctx, viewerID, ownerID)
	if err != nil {
		return Page{}, err
	}
	params := db.PageHealthReadingsParams{
		UserID: owner, FromAt: timeArg(filter.From), ToAt: timeArg(filter.To), PageSize: pageSize + 1,
	}
	switch filter.Kind {
	case "":
	case KindPressure, KindGlucose, KindWeight:
		params.Kind = &filter.Kind
	default:
		return Page{}, invalid("Неизвестный вид замера.")
	}
	if filter.Cursor != "" {
		at, id, err := decodeCursor(filter.Cursor)
		if err != nil {
			return Page{}, invalid("Некорректная страница списка.")
		}
		params.CursorAt, params.CursorID = timeArg(&at), id
	}
	person, err := s.person(ctx, owner)
	if err != nil {
		return Page{}, err
	}
	rows, err := s.st.Queries().PageHealthReadings(ctx, params)
	if err != nil {
		return Page{}, fmt.Errorf("list readings: %w", err)
	}
	var page Page
	if len(rows) > pageSize {
		rows = rows[:pageSize]
		last := rows[pageSize-1]
		page.Next = encodeCursor(last.MeasuredAt, last.ID)
	}
	page.Items = make([]Reading, len(rows))
	for i, row := range rows {
		page.Items[i] = readingFromRow(person, row)
	}
	return page, nil
}

type cursor struct {
	At time.Time `json:"at"`
	ID string    `json:"id"`
}

func encodeCursor(at time.Time, id pgtype.UUID) string {
	raw, _ := json.Marshal(cursor{At: at, ID: workspace.FormatID(id)})
	return base64.RawURLEncoding.EncodeToString(raw)
}

func decodeCursor(value string) (time.Time, pgtype.UUID, error) {
	raw, err := base64.RawURLEncoding.DecodeString(value)
	if err != nil {
		return time.Time{}, pgtype.UUID{}, err
	}
	var c cursor
	if err := json.Unmarshal(raw, &c); err != nil {
		return time.Time{}, pgtype.UUID{}, err
	}
	id, err := workspace.ParseID(c.ID)
	return c.At, id, err
}

// Profile returns the caller's parameters.
func (s *Service) Profile(ctx context.Context, userID string) (Profile, error) {
	user, err := workspace.ParseID(userID)
	if err != nil {
		return Profile{}, ErrNotFound
	}
	row, err := s.profileRow(ctx, user)
	if err != nil {
		return Profile{}, err
	}
	return s.profile(ctx, user, row)
}

// SaveProfile replaces the caller's parameters.
func (s *Service) SaveProfile(ctx context.Context, userID string, in ProfileInput) (Profile, error) {
	user, err := workspace.ParseID(userID)
	if err != nil {
		return Profile{}, ErrNotFound
	}
	params := db.UpsertHealthProfileParams{UserID: user, HighRisk: in.HighRisk}
	if in.BirthDate != nil {
		if in.BirthDate.After(s.now()) || in.BirthDate.Year() < 1900 {
			return Profile{}, invalid("Проверьте дату рождения.")
		}
		params.BirthDate = pgtype.Date{Time: *in.BirthDate, Valid: true}
	}
	if in.HeightCm != nil {
		height := tenth(*in.HeightCm)
		if err := between(height, 50, 250, "Рост в сантиметрах"); err != nil {
			return Profile{}, err
		}
		params.HeightCm = &height
	}
	row, err := s.st.Queries().UpsertHealthProfile(ctx, params)
	if err != nil {
		return Profile{}, fmt.Errorf("save health profile: %w", err)
	}
	return s.profile(ctx, user, row)
}

func (s *Service) profile(ctx context.Context, user pgtype.UUID, row db.HealthProfile) (Profile, error) {
	person, now := personFromRow(row), s.now()
	out := Profile{BirthDate: person.BirthDate, HeightCm: row.HeightCm, HighRisk: row.HighRisk, Assessed: person.Assessed(now)}
	out.GoalSys, out.GoalDia = person.Goal()
	if age, ok := person.Age(now); ok {
		out.Age = &age
	}
	weight := KindWeight
	last, err := s.st.Queries().PageHealthReadings(ctx, db.PageHealthReadingsParams{UserID: user, Kind: &weight, PageSize: 1})
	if err != nil {
		return Profile{}, fmt.Errorf("get weight: %w", err)
	}
	if len(last) > 0 {
		out.WeightKg = last[0].WeightKg
		if row.HeightCm != nil {
			value, text := norms.BMI(person, now, *last[0].WeightKg, *row.HeightCm)
			out.BMI, out.BMIText = &value, text
		}
	}
	return out, nil
}

func (s *Service) assessed(ctx context.Context, user pgtype.UUID, row db.HealthReading) (Reading, error) {
	person, err := s.person(ctx, user)
	if err != nil {
		return Reading{}, err
	}
	return readingFromRow(person, row), nil
}

func readingFromRow(person norms.Person, row db.HealthReading) Reading {
	out := Reading{ID: workspace.FormatID(row.ID), Kind: row.Kind, MeasuredAt: row.MeasuredAt, Note: row.Note}
	switch row.Kind {
	case KindPressure:
		out.Systolic, out.Diastolic = int(value(row.Systolic)), int(value(row.Diastolic))
		out.Assessment = norms.Pressure(person, row.MeasuredAt, out.Systolic, out.Diastolic)
		if row.Pulse != nil {
			out.Pulse = int(*row.Pulse)
			out.PulseNote = norms.PulseNote(person, row.MeasuredAt, out.Pulse)
		}
	case KindGlucose:
		out.Glucose, out.GlucoseWhen = value(row.Glucose), value(row.GlucoseWhen)
		out.Assessment = norms.Glucose(person, row.MeasuredAt, out.Glucose, out.GlucoseWhen)
	default:
		out.WeightKg = value(row.WeightKg)
		out.Assessment = norms.Assessment{Level: norms.LevelNone}
	}
	return out
}

func parseIDs(userID, id string) (pgtype.UUID, pgtype.UUID, error) {
	user, err := workspace.ParseID(userID)
	if err != nil {
		return pgtype.UUID{}, pgtype.UUID{}, ErrNotFound
	}
	object, err := workspace.ParseID(id)
	if err != nil {
		return pgtype.UUID{}, pgtype.UUID{}, ErrNotFound
	}
	return user, object, nil
}

func timeArg(at *time.Time) pgtype.Timestamptz {
	if at == nil {
		return pgtype.Timestamptz{}
	}
	return pgtype.Timestamptz{Time: *at, Valid: true}
}

func tenth(v float64) float64 { return math.Round(v*10) / 10 }

func value[T any](p *T) T {
	if p == nil {
		var zero T
		return zero
	}
	return *p
}

func narrow(p *int) *int16 {
	v := int16(*p) //nolint:gosec // the range is checked before
	return &v
}

func widen(p *int16) *int {
	if p == nil {
		return nil
	}
	v := int(*p)
	return &v
}
