package health_test

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"math"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/maksimkurb/cublyverse/internal/assistant"
	"github.com/maksimkurb/cublyverse/internal/auth"
	"github.com/maksimkurb/cublyverse/internal/features/food"
	"github.com/maksimkurb/cublyverse/internal/features/health"
	"github.com/maksimkurb/cublyverse/internal/features/health/norms"
	"github.com/maksimkurb/cublyverse/internal/httpapi"
	"github.com/maksimkurb/cublyverse/internal/mcpserver"
	"github.com/maksimkurb/cublyverse/internal/outbox/outboxtest"
	"github.com/maksimkurb/cublyverse/internal/store"
	"github.com/maksimkurb/cublyverse/internal/store/db"
	"github.com/maksimkurb/cublyverse/internal/store/testdb"
	"github.com/maksimkurb/cublyverse/internal/workspace"
	unibot "github.com/maksimkurb/cublyverse/unibot"
)

const zone = "Europe/Moscow"

type fakeDelivery struct {
	messages  map[string][]unibot.Message
	documents map[string][]unibot.Document
	err       error
}

func (f *fakeDelivery) Send(_ context.Context, principalID string, message unibot.Message) ([]unibot.SentMessage, error) {
	f.messages[principalID] = append(f.messages[principalID], message)
	return []unibot.SentMessage{{}}, f.err
}

func (f *fakeDelivery) SendDocument(_ context.Context, principalID string, document unibot.Document) error {
	if f.err != nil {
		return f.err
	}
	f.documents[principalID] = append(f.documents[principalID], document)
	return document.Validate()
}

type env struct {
	*health.Service
	delivery                *fakeDelivery
	owner, viewer, stranger string
	log                     *bytes.Buffer
}

func newEnv(t *testing.T) env {
	t.Helper()
	ctx := context.Background()
	log := &bytes.Buffer{}
	// No timestamps: tests look for readings in the log, and 19:35:06.325 holds «6.3».
	logger := slog.New(slog.NewTextHandler(log, &slog.HandlerOptions{ReplaceAttr: func(_ []string, a slog.Attr) slog.Attr {
		if a.Key == slog.TimeKey {
			return slog.Attr{}
		}
		return a
	}}))
	databaseURL := testdb.StartMigrated(t)
	if err := store.Migrate(ctx, databaseURL, slog.New(slog.NewTextHandler(io.Discard, nil))); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	st, err := store.Open(ctx, databaseURL)
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	t.Cleanup(st.Close)
	user := func(name string) string {
		email := name + "@example.com"
		row, err := st.Queries().CreateUser(ctx, db.CreateUserParams{
			OidcIssuer: "https://idp.example.com", OidcSubject: name, Email: &email, DisplayName: &name,
		})
		if err != nil {
			t.Fatalf("create user: %v", err)
		}
		return workspace.FormatID(row.ID)
	}
	delivery := &fakeDelivery{messages: map[string][]unibot.Message{}, documents: map[string][]unibot.Document{}}
	e := env{
		Service: health.New(st, outboxtest.New(delivery), delivery, "https://example.com/app/", logger), delivery: delivery,
		owner: user("<Иван>"), viewer: user("Анна"), stranger: user("Боб"), log: log,
	}
	e.SetNow(func() time.Time { return at(t, "2026-12-27T14:00:00+03:00") })
	return e
}

func at(t *testing.T, value string) time.Time {
	t.Helper()
	out, err := time.Parse(time.RFC3339, value)
	if err != nil {
		t.Fatal(err)
	}
	return out
}

func ptr[T any](value T) *T { return &value }

func must[T any](t *testing.T) func(T, error) T {
	return func(value T, err error) T {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
		return value
	}
}

func (e env) adult(t *testing.T, highRisk bool) {
	t.Helper()
	must[health.Profile](t)(e.SaveProfile(context.Background(), e.owner, health.ProfileInput{
		BirthDate: ptr(at(t, "1961-04-12T00:00:00Z")), HeightCm: ptr(172.0), HighRisk: highRisk,
	}))
}

func (e env) pressure(t *testing.T, when string, sys, dia int) health.Reading {
	t.Helper()
	return must[health.Reading](t)(e.Create(context.Background(), e.owner, health.Input{
		Kind: health.KindPressure, MeasuredAt: ptr(at(t, when)), Systolic: &sys, Diastolic: &dia, Pulse: ptr(70),
	}))
}

func TestReadings(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()

	in := health.Input{ClientID: "1d0e6b9a-3c55-4d3e-8a57-0f6a1b2c3d4e", Kind: health.KindPressure, Systolic: ptr(146), Diastolic: ptr(88), Pulse: ptr(72)}
	first := must[health.Reading](t)(e.Create(ctx, e.owner, in))
	if first.Assessment.Level != norms.LevelNone || !strings.Contains(first.Assessment.Text, "дату рождения") {
		t.Errorf("without a birth date: %+v", first.Assessment)
	}
	if !first.MeasuredAt.Equal(at(t, "2026-12-27T14:00:00+03:00")) {
		t.Errorf("the time is not now: %v", first.MeasuredAt)
	}
	if again := must[health.Reading](t)(e.Create(ctx, e.owner, in)); again.ID != first.ID {
		t.Error("a repeated request made a second reading")
	}
	// Another person may use the same client id.
	if other := must[health.Reading](t)(e.Create(ctx, e.viewer, in)); other.ID == first.ID {
		t.Error("the client id is shared between people")
	}

	e.adult(t, false)
	page := must[health.Page](t)(e.Readings(ctx, e.owner, e.owner, health.Filter{}))
	if len(page.Items) != 1 || page.Items[0].Assessment.Level != norms.LevelRaised {
		t.Fatalf("the old reading is assessed after the birth date appears: %+v", page.Items)
	}

	replaced := must[health.Reading](t)(e.Replace(ctx, e.owner, first.ID, health.Input{Kind: health.KindPressure, Systolic: ptr(120), Diastolic: ptr(80), Note: ptr(" после прогулки ")}))
	if replaced.Pulse != 0 || replaced.Note != "после прогулки" || !replaced.MeasuredAt.Equal(first.MeasuredAt) || replaced.Assessment.Level != norms.LevelOK {
		t.Errorf("replaced: %+v", replaced)
	}
	patched := must[health.Reading](t)(e.Patch(ctx, e.owner, first.ID, health.Input{Systolic: ptr(121)}))
	if patched.Systolic != 121 || patched.Diastolic != 80 || patched.Note != "после прогулки" {
		t.Errorf("patched: %+v", patched)
	}

	later := at(t, "2026-12-27T14:06:00+03:00")
	for name, bad := range map[string]health.Input{
		"no lower":       {Kind: health.KindPressure, Systolic: ptr(120)},
		"swapped":        {Kind: health.KindPressure, Systolic: ptr(80), Diastolic: ptr(120)},
		"too high":       {Kind: health.KindPressure, Systolic: ptr(301), Diastolic: ptr(120)},
		"no moment":      {Kind: health.KindGlucose, Glucose: ptr(5.6)},
		"wrong moment":   {Kind: health.KindGlucose, Glucose: ptr(5.6), GlucoseWhen: ptr("обед")},
		"not a number":   {Kind: health.KindWeight, WeightKg: ptr(math.NaN())},
		"foreign fields": {Kind: health.KindWeight, WeightKg: ptr(80.0), Pulse: ptr(70)},
		"unknown kind":   {Kind: "mood"},
		"future":         {Kind: health.KindWeight, WeightKg: ptr(80.0), MeasuredAt: &later},
		"long note":      {Kind: health.KindWeight, WeightKg: ptr(80.0), Note: ptr(strings.Repeat("я", 201))},
		"bad client id":  {Kind: health.KindWeight, WeightKg: ptr(80.0), ClientID: "x"},
	} {
		var invalid *health.ValidationError
		if _, err := e.Create(ctx, e.owner, bad); !errors.As(err, &invalid) {
			t.Errorf("%s: err = %v, want a validation error", name, err)
		}
	}

	if err := e.Delete(ctx, e.owner, first.ID); err != nil {
		t.Fatal(err)
	}
	if err := e.Delete(ctx, e.owner, first.ID); !errors.Is(err, health.ErrNotFound) {
		t.Errorf("second delete: %v", err)
	}
}

func TestPaging(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	// The same minute for all of them: the cursor must not lose any.
	for range 120 {
		e.pressure(t, "2026-12-01T08:00:00+03:00", 120, 80)
	}
	seen := map[string]bool{}
	filter := health.Filter{Kind: health.KindPressure}
	for range 3 {
		page := must[health.Page](t)(e.Readings(ctx, e.owner, e.owner, filter))
		for _, reading := range page.Items {
			seen[reading.ID] = true
		}
		filter.Cursor = page.Next
	}
	if len(seen) != 120 || filter.Cursor != "" {
		t.Errorf("read %d readings, cursor %q", len(seen), filter.Cursor)
	}
	var invalid *health.ValidationError
	if _, err := e.Readings(ctx, e.owner, e.owner, health.Filter{Cursor: "???"}); !errors.As(err, &invalid) {
		t.Errorf("bad cursor: %v", err)
	}
}

func TestSeriesAndSummary(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	e.adult(t, false)
	// 23:30 of the last day in Moscow is 20:30 UTC and belongs to November;
	// 00:30 of the next day is still November in UTC and belongs to December.
	e.pressure(t, "2026-11-10T09:00:00+03:00", 130, 80)
	e.pressure(t, "2026-11-30T23:30:00+03:00", 150, 90)
	e.pressure(t, "2026-12-01T00:30:00+03:00", 120, 70)
	e.pressure(t, "2026-12-26T13:00:00+03:00", 141, 85)
	e.pressure(t, "2026-12-27T08:00:00+03:00", 135, 95)

	months := must[health.Series](t)(e.Series(ctx, e.owner, e.owner, health.SeriesQuery{Metric: health.MetricPressure, Bucket: health.BucketMonth, Timezone: zone}))
	if len(months.Points) != 2 {
		t.Fatalf("months: %+v", months.Points)
	}
	november, december := months.Points[0], months.Points[1]
	if sys := november.Values["systolic"]; november.Count != 2 || sys.Avg != 140 || sys.Min != 130 || sys.Max != 150 || november.Above != 1 {
		t.Errorf("november: %+v %+v", november, sys)
	}
	if sys := december.Values["systolic"]; december.Count != 3 || sys.Avg != 132 || december.Above != 2 {
		t.Errorf("december: %+v %+v", december, sys)
	}
	if !months.FirstAt.Equal(at(t, "2026-11-10T09:00:00+03:00")) || !months.LastAt.Equal(at(t, "2026-12-27T08:00:00+03:00")) {
		t.Errorf("bounds: %v – %v", months.FirstAt, months.LastAt)
	}
	if len(months.Thresholds) != 2 || months.Thresholds[0].Value != 135 {
		t.Errorf("thresholds: %+v", months.Thresholds)
	}
	if pulse := december.Values["pulse"]; pulse == nil || pulse.Count != 3 || pulse.Avg != 70 {
		t.Errorf("the pulse goes along with the pressure: %+v", pulse)
	}
	if len(months.Zones) != 4 || months.Zones[0].From != 140 {
		t.Errorf("zones: %+v", months.Zones)
	}
	weeks := must[health.Series](t)(e.Series(ctx, e.owner, e.owner, health.SeriesQuery{Metric: health.MetricPulse, Bucket: health.BucketWeek, Timezone: zone}))
	if got := weeks.Points[len(weeks.Points)-1]; got.At.Format(time.DateOnly) != "2026-12-21" || got.Count != 2 {
		t.Errorf("last week: %+v", got)
	}
	raw := must[health.Series](t)(e.Series(ctx, e.owner, e.owner, health.SeriesQuery{
		Metric: health.MetricPressure, Bucket: health.BucketRaw, Timezone: zone, From: ptr(at(t, "2026-12-01T00:00:00+03:00")), To: ptr(at(t, "2026-12-27T08:00:00+03:00")),
	}))
	if len(raw.Points) != 2 || raw.Points[0].Reading == nil {
		t.Errorf("the end of the period is exclusive: %+v", raw.Points)
	}
	for name, q := range map[string]health.SeriesQuery{
		"raw without a period": {Metric: health.MetricPressure, Bucket: health.BucketRaw, Timezone: zone},
		"no zone":              {Metric: health.MetricPressure, Bucket: health.BucketDay},
		"bucket":               {Metric: health.MetricPressure, Bucket: "hour", Timezone: zone},
		"metric":               {Metric: "mood", Bucket: health.BucketDay, Timezone: zone},
	} {
		var invalid *health.ValidationError
		if _, err := e.Series(ctx, e.owner, e.owner, q); !errors.As(err, &invalid) {
			t.Errorf("%s: %v", name, err)
		}
	}

	summary := must[health.Summary](t)(e.Summary(ctx, e.owner, e.owner, health.MetricPressure, zone, nil, nil))
	sys := summary.Lines[0]
	if summary.Count != 5 || sys.Average != 135.2 || sys.Median != 135 || sys.Min != 120 || sys.Max != 150 || sys.Trimmed != nil {
		t.Errorf("summary: %+v", summary)
	}
	counts := []int{}
	for _, counter := range summary.Counters {
		counts = append(counts, counter.Count)
	}
	for _, bar := range summary.Histogram {
		counts = append(counts, bar.Count)
	}
	// ≥135/85: 150/90, 141/85, 135/95; ≥140/90 the same; ≥160/100 none; then the pulse outside 60–100.
	if want := []int{3, 3, 0, 0, 0, 0, 1, 2, 1, 1, 0}; !equal(counts, want) {
		t.Errorf("counters and histogram = %v, want %v", counts, want)
	}
	parts := summary.DayParts
	if len(parts) != 3 || parts[0].Count != 3 || parts[1].Averages["systolic"] != 141 || parts[2].Averages["diastolic"] != 90 {
		t.Errorf("parts of the day: %+v", parts)
	}

	diaries := must[[]health.Diary](t)(e.Diaries(ctx, e.owner, zone))
	if len(diaries) != 1 || !strings.Contains(diaries[0].Hint, "в 2 разных дня") || diaries[0].Latest.Systolic != 135 {
		t.Errorf("diaries: %+v", diaries)
	}
}

func equal(a, b []int) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

func TestTrimmedMean(t *testing.T) {
	e := newEnv(t)
	for i := range 19 {
		e.pressure(t, time.Date(2026, 12, 1+i, 9, 0, 0, 0, time.UTC).Format(time.RFC3339), 120, 80)
	}
	e.pressure(t, "2026-12-21T09:00:00Z", 220, 80)
	got := must[health.Summary](t)(e.Summary(context.Background(), e.owner, e.owner, health.MetricPressure, zone, nil, nil)).Lines[0]
	if got.Average != 125 || got.Trimmed == nil || *got.Trimmed != 120 {
		t.Errorf("average %v, trimmed %v", got.Average, got.Trimmed)
	}
}

// TestAccess walks through everything that takes an id: a reader changes
// nothing, a stranger sees nothing.
func TestAccess(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	e.adult(t, true)
	reading := e.pressure(t, "2026-12-27T08:00:00+03:00", 132, 78)
	reads := map[string]func(user string) error{
		"readings": func(user string) error {
			_, err := e.Readings(ctx, user, e.owner, health.Filter{})
			return err
		},
		"series": func(user string) error {
			_, err := e.Series(ctx, user, e.owner, health.SeriesQuery{Metric: health.MetricPressure, Bucket: health.BucketDay, Timezone: zone})
			return err
		},
		"summary": func(user string) error {
			_, err := e.Summary(ctx, user, e.owner, health.MetricPressure, zone, nil, nil)
			return err
		},
		"export": func(user string) error {
			request := export(t, health.FormatJSON)
			request.OwnerID = e.owner
			return e.Export(ctx, user, request)
		},
	}
	checkReads := func(user string, want error) {
		t.Helper()
		for name, read := range reads {
			if err := read(user); !errors.Is(err, want) {
				t.Errorf("%s: err = %v, want %v", name, err, want)
			}
		}
	}
	checkReads(e.viewer, health.ErrNotFound)

	people := must[[]workspace.Candidate](t)(e.Share(ctx, e.owner, []string{e.viewer, e.viewer, e.owner}))
	if len(people) != 1 || people[0].UserID != e.viewer {
		t.Fatalf("readers: %+v", people)
	}
	checkReads(e.viewer, nil)
	checkReads(e.stranger, health.ErrNotFound)
	// The file goes to the reader, never to the owner, and says whose it is.
	if files := e.delivery.documents[e.viewer]; len(files) != 1 || !strings.Contains(string(files[0].Data), "132") || !strings.Contains(files[0].Caption, "Иван") {
		t.Errorf("files of the reader: %+v", files)
	}
	if len(e.delivery.documents[e.owner]) != 0 || len(e.delivery.documents[e.stranger]) != 0 {
		t.Error("the file reached somebody else")
	}
	message := e.delivery.messages[e.viewer]
	if len(message) != 1 || !strings.Contains(message[0].HTML, "&lt;Иван&gt;") || strings.Contains(message[0].Text, "132") {
		t.Errorf("message to the reader: %+v", message)
	}
	must[[]workspace.Candidate](t)(e.Share(ctx, e.owner, []string{e.viewer}))
	if len(e.delivery.messages[e.viewer]) != 1 {
		t.Error("the reader is told about the diary twice")
	}

	// The reader writes only to their own diary, whatever id they pass.
	if _, err := e.Replace(ctx, e.viewer, reading.ID, health.Input{Kind: health.KindPressure, Systolic: ptr(120), Diastolic: ptr(80)}); !errors.Is(err, health.ErrNotFound) {
		t.Errorf("replace: %v", err)
	}
	if _, err := e.Patch(ctx, e.viewer, reading.ID, health.Input{Systolic: ptr(120)}); !errors.Is(err, health.ErrNotFound) {
		t.Errorf("patch: %v", err)
	}
	if err := e.Delete(ctx, e.viewer, reading.ID); !errors.Is(err, health.ErrNotFound) {
		t.Errorf("delete: %v", err)
	}
	if err := e.Export(ctx, e.viewer, export(t, health.FormatJSON)); !errors.Is(err, health.ErrNoReadings) {
		t.Errorf("without an owner the export takes the own diary: %v", err)
	}
	if profile := must[health.Profile](t)(e.Profile(ctx, e.viewer)); profile.BirthDate != nil || profile.HighRisk {
		t.Errorf("the reader sees the parameters of the owner: %+v", profile)
	}
	diaries := must[[]health.Diary](t)(e.Diaries(ctx, e.viewer, zone))
	if len(diaries) != 2 || !diaries[0].Mine || diaries[1].OwnerID != e.owner || diaries[1].GoalSys != 130 ||
		diaries[1].Latest.Assessment.Level != norms.LevelElevated {
		t.Errorf("diaries of the reader: %+v", diaries)
	}

	if err := e.Leave(ctx, e.viewer, e.owner); err != nil {
		t.Fatal(err)
	}
	checkReads(e.viewer, health.ErrNotFound)
	must[[]workspace.Candidate](t)(e.Share(ctx, e.owner, []string{e.viewer}))
	must[[]workspace.Candidate](t)(e.Share(ctx, e.owner, nil))
	checkReads(e.viewer, health.ErrNotFound)
	var invalid *health.ValidationError
	if _, err := e.Share(ctx, e.owner, []string{"6f1c0a3e-5b9d-4a1f-9c2b-7e8d0f1a2b3c"}); !errors.As(err, &invalid) {
		t.Errorf("share with an unknown user: %v", err)
	}
}

func export(t *testing.T, format string) health.ExportRequest {
	return health.ExportRequest{Format: format, From: at(t, "2026-12-01T00:00:00Z"), To: at(t, "2026-12-27T00:00:00Z"), Timezone: zone}
}

func TestExport(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	e.adult(t, true)
	if err := e.Export(ctx, e.owner, export(t, health.FormatXLSX)); !errors.Is(err, health.ErrNoReadings) {
		t.Fatalf("empty period: %v", err)
	}
	e.pressure(t, "2026-11-30T23:59:00+03:00", 199, 99)
	e.pressure(t, "2026-12-01T00:00:00+03:00", 146, 88)
	must[health.Reading](t)(e.Create(ctx, e.owner, health.Input{
		Kind: health.KindGlucose, MeasuredAt: ptr(at(t, "2026-12-27T07:15:00+03:00")), Glucose: ptr(6.3), GlucoseWhen: ptr(norms.Fasting), Note: ptr("=1+1"),
	}))
	for _, format := range []string{health.FormatJSON, health.FormatXLSX, health.FormatPDF} {
		if err := e.Export(ctx, e.owner, export(t, format)); err != nil {
			t.Fatalf("%s: %v", format, err)
		}
	}
	files := e.delivery.documents[e.owner]
	if files[0].FileName != "health-2026-12-01_2026-12-27.json" || files[0].Caption != "Дневник здоровья: 01.12.2026–27.12.2026" {
		t.Errorf("file %q, caption %q", files[0].FileName, files[0].Caption)
	}
	var doc struct {
		SchemaVersion int `json:"schema_version"`
		Readings      []map[string]any
	}
	if err := json.Unmarshal(files[0].Data, &doc); err != nil {
		t.Fatal(err)
	}
	if doc.SchemaVersion != 1 || len(doc.Readings) != 2 || doc.Readings[0]["measured_at"] != "2026-12-01T00:00:00+03:00" || doc.Readings[1]["glucose"] != 6.3 {
		t.Errorf("json: %s", files[0].Data)
	}
	if text := string(files[0].Data); strings.Contains(text, "1961") || strings.Contains(text, "172") || strings.Contains(text, "risk") {
		t.Errorf("the file tells about the person: %s", text)
	}
	if files[2].FileName != "health-2026-12-01_2026-12-27.pdf" || files[2].MIMEType != "application/pdf" || !bytes.HasPrefix(files[2].Data, []byte("%PDF-")) {
		t.Errorf("pdf: %q, %s", files[2].FileName, files[2].MIMEType)
	}
	archive, err := zip.NewReader(bytes.NewReader(files[1].Data), int64(len(files[1].Data)))
	if err != nil {
		t.Fatal(err)
	}
	reader, err := archive.Open("xl/worksheets/sheet1.xml")
	if err != nil {
		t.Fatal(err)
	}
	sheet, _ := io.ReadAll(reader)
	if !strings.Contains(string(sheet), "<v>146</v>") || strings.Contains(string(sheet), "<v>199</v>") {
		t.Errorf("the border of the period: %s", sheet)
	}

	for cause, want := range map[error]error{health.ErrNoMessenger: health.ErrNoMessenger, errors.New("boom"): health.ErrDelivery} {
		e.delivery.err = cause
		if err := e.Export(ctx, e.owner, export(t, health.FormatXLSX)); !errors.Is(err, want) {
			t.Errorf("delivery error %v: %v, want %v", cause, err, want)
		}
	}
	if log := e.log.String(); strings.Contains(log, "146") || strings.Contains(log, "6.3") {
		t.Errorf("readings in the log: %s", log)
	}
}

func TestMCP(t *testing.T) {
	e := newEnv(t)
	e.adult(t, false)
	server := mcpserver.New(mcpserver.Deps{Version: "test"})
	health.NewFeature(e.Service).RegisterMCP(server)
	call := func(user, scopes, tool, args string) (string, bool) {
		t.Helper()
		ctx := mcpserver.WithPrincipal(context.Background(), mcpserver.Principal{ID: user, Scopes: strings.Fields(scopes)})
		clientSide, serverSide := mcp.NewInMemoryTransports()
		serverSession, err := server.SDK().Connect(ctx, serverSide, nil)
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = serverSession.Close() }()
		session, err := mcp.NewClient(&mcp.Implementation{Name: "test"}, nil).Connect(ctx, clientSide, nil)
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = session.Close() }()
		result, err := session.CallTool(ctx, &mcp.CallToolParams{Name: tool, Arguments: json.RawMessage(args)})
		if err != nil {
			t.Fatalf("%s: %v", tool, err)
		}
		text := result.Content[0].(*mcp.TextContent).Text
		return text, !result.IsError
	}
	const all = auth.ScopeHealthRead + " " + auth.ScopeHealthWrite
	const oldToken = "profile:read reminders:read reminders:write craft:read craft:write food:read food:propose"

	const add = `{"kind":"pressure","systolic":146,"diastolic":88,"client_id":"1d0e6b9a-3c55-4d3e-8a57-0f6a1b2c3d4e"}`
	text, ok := call(e.owner, all, "health_reading_add", add)
	if !ok || !strings.Contains(text, `"level":"raised"`) {
		t.Fatalf("add: %s", text)
	}
	var reading struct{ ID string }
	if err := json.Unmarshal([]byte(text), &reading); err != nil {
		t.Fatal(err)
	}
	if again, _ := call(e.owner, all, "health_reading_add", add); !strings.Contains(again, reading.ID) {
		t.Errorf("a repeated call: %s", again)
	}
	if text, ok := call(e.owner, all, "health_reading_add", `{"kind":"glucose","glucose":6.3}`); ok || !strings.Contains(text, "когда измерен сахар") {
		t.Errorf("glucose without a moment: %s", text)
	}
	if text, ok := call(e.owner, all, "health_reading_update", `{"id":"`+reading.ID+`","diastolic":84}`); !ok || !strings.Contains(text, `"diastolic":84`) {
		t.Errorf("update: %s", text)
	}
	if text, ok := call(e.owner, auth.ScopeHealthRead, "health_summary", `{"metric":"pressure","by_month":true}`); !ok ||
		!strings.Contains(text, `"month":"2026-12"`) || !strings.Contains(text, `"pressure_goal":"140/90"`) {
		t.Errorf("summary: %s", text)
	}
	for tool, args := range map[string]string{
		"health_readings_list": `{}`, "health_summary": `{"metric":"pressure"}`, "health_reading_add": add,
		"health_reading_update": `{"id":"` + reading.ID + `"}`, "health_reading_delete": `{"id":"` + reading.ID + `"}`,
	} {
		if text, ok := call(e.owner, oldToken, tool, args); ok || !strings.Contains(text, "insufficient scope") {
			t.Errorf("%s with an old token: %s", tool, text)
		}
	}
	if text, ok := call(e.owner, auth.ScopeHealthRead, "health_reading_delete", `{"id":"`+reading.ID+`"}`); ok || !strings.Contains(text, "insufficient scope") {
		t.Errorf("delete with the read scope: %s", text)
	}

	// A diary opened to a person is not opened to their AI client.
	must[[]workspace.Candidate](t)(e.Share(context.Background(), e.owner, []string{e.viewer}))
	if text, _ := call(e.viewer, all, "health_readings_list", `{}`); strings.Contains(text, reading.ID) {
		t.Errorf("MCP shows a diary of somebody else: %s", text)
	}
	if text, ok := call(e.owner, all, "health_reading_delete", `{"id":"`+reading.ID+`"}`); !ok {
		t.Errorf("delete: %s", text)
	}
}

// TestAssistantDoesNotSeeTheDiary: the chat of the WebApp sends what it reads
// to an outside model, so it must neither list nor run the tools.
func TestAssistantDoesNotSeeTheDiary(t *testing.T) {
	server := mcpserver.New(mcpserver.Deps{Version: "test"})
	health.NewFeature(nil).RegisterMCP(server)
	kubi := assistant.New(server, nil, nil)
	ctx := context.Background()
	for _, screen := range []string{food.VoiceScreenReminders, food.VoiceScreenCraft, food.VoiceScreenProfile} {
		tools, err := kubi.ToolsFor(ctx, screen, assistant.Modules)
		if err != nil {
			t.Fatal(err)
		}
		for _, tool := range tools {
			if strings.HasPrefix(tool.Name, "health_") {
				t.Errorf("%s offers %s", screen, tool.Name)
			}
		}
		if _, err := kubi.Run(ctx, "user", "", screen, "health_readings_list", json.RawMessage(`{}`)); err == nil {
			t.Errorf("%s runs a health tool", screen)
		}
	}
}

// tokenAuth takes the bearer token for the user id.
type tokenAuth struct{ httpapi.AuthService }

func (tokenAuth) ResolveSession(_ context.Context, r *http.Request) (auth.Session, bool) {
	id := auth.BearerToken(r)
	return auth.Session{PrincipalID: id}, id != ""
}

func TestHTTP(t *testing.T) {
	e := newEnv(t)
	e.adult(t, false)
	server := httptest.NewServer(httpapi.New(httpapi.Deps{
		Logger: slog.New(slog.NewTextHandler(io.Discard, nil)), Auth: tokenAuth{}, Health: e.Service,
	}))
	defer server.Close()
	call := func(user, method, path, body string, want int) string {
		t.Helper()
		request, err := http.NewRequest(method, server.URL+"/api/v1/health-diary"+path, strings.NewReader(body))
		if err != nil {
			t.Fatal(err)
		}
		request.Header.Set("Content-Type", "application/json")
		if user != "" {
			request.Header.Set("Authorization", "Bearer "+user)
		}
		response, err := http.DefaultClient.Do(request)
		if err != nil {
			t.Fatal(err)
		}
		defer response.Body.Close()
		data, _ := io.ReadAll(response.Body)
		if response.StatusCode != want {
			t.Errorf("%s %s = %d, want %d: %s", method, path, response.StatusCode, want, data)
		}
		return string(data)
	}
	own := "/diaries/" + e.owner
	const period = "metric=pressure&timezone=Europe/Moscow"

	call("", "GET", "/diaries?timezone="+zone, "", 401)
	created := call(e.owner, "POST", "/readings", `{"kind":"pressure","systolic":146,"diastolic":88}`, 201)
	var reading struct{ ID string }
	if err := json.Unmarshal([]byte(created), &reading); err != nil || !strings.Contains(created, `"level":"raised"`) || strings.Contains(created, "pulse") {
		t.Fatalf("created: %s %v", created, err)
	}
	call(e.owner, "POST", "/readings", `{"kind":"glucose","glucose":5}`, 400)
	call(e.owner, "PUT", "/readings/"+reading.ID, `{"kind":"pressure","systolic":130,"diastolic":80,"pulse":59}`, 200)
	call(e.owner, "GET", "/diaries?timezone="+zone, "", 200)
	call(e.owner, "GET", "/diaries?timezone=Mars", "", 400)
	call(e.owner, "GET", own+"/readings?kind=pressure&from=2026-12-01T00:00:00%2B03:00", "", 200)
	call(e.owner, "GET", own+"/series?bucket=month&"+period, "", 200)
	call(e.owner, "GET", own+"/series?bucket=raw&"+period, "", 400)
	call(e.owner, "GET", own+"/summary?"+period, "", 200)
	call(e.viewer, "GET", own+"/readings", "", 404)
	call(e.viewer, "GET", own+"/series?bucket=month&"+period, "", 404)
	call(e.viewer, "GET", own+"/summary?"+period, "", 404)
	call(e.viewer, "DELETE", own+"/access", "", 404)
	shared := `{"format":"xlsx","from":"2026-12-01","to":"2026-12-27","timezone":"Europe/Moscow","owner_id":"` + e.owner + `"}`
	call(e.viewer, "POST", "/export", shared, 404)
	call(e.viewer, "PUT", "/readings/"+reading.ID, `{"kind":"pressure","systolic":130,"diastolic":80}`, 404)
	call(e.viewer, "DELETE", "/readings/"+reading.ID, "", 404)
	if got := call(e.owner, "PUT", "/profile", `{"birth_date":"1961-04-12","height_cm":172,"high_risk":true}`, 200); !strings.Contains(got, `"birth_date":"1961-04-12"`) || !strings.Contains(got, `"systolic":130`) {
		t.Errorf("profile: %s", got)
	}
	call(e.owner, "PUT", "/profile", `{"birth_date":"2030-04-12","high_risk":true}`, 400)
	call(e.owner, "GET", "/profile", "", 200)
	call(e.owner, "GET", "/people?query=анна", "", 200)
	call(e.owner, "PUT", "/shares", `{"user_ids":["`+e.viewer+`"]}`, 200)
	call(e.owner, "GET", "/shares", "", 200)
	call(e.viewer, "GET", own+"/readings", "", 200)
	call(e.viewer, "POST", "/export", shared, 204)
	call(e.viewer, "DELETE", own+"/access", "", 204)
	call(e.owner, "GET", "/norms", "", 200)
	call(e.owner, "POST", "/export", `{"format":"xlsx","from":"2026-12-01","to":"2026-12-27","timezone":"Europe/Moscow"}`, 204)
	call(e.owner, "POST", "/export", `{"format":"json","from":"2025-12-01","to":"2025-12-27","timezone":"Europe/Moscow"}`, 409)
	call(e.owner, "DELETE", "/readings/"+reading.ID, "", 204)
}
