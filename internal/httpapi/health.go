package httpapi

import (
	"context"
	"errors"

	openapi_types "github.com/oapi-codegen/runtime/types"

	"github.com/maksimkurb/cublyverse/internal/features/health"
	"github.com/maksimkurb/cublyverse/internal/features/health/norms"
	"github.com/maksimkurb/cublyverse/internal/httpapi/gen"
	"github.com/maksimkurb/cublyverse/internal/workspace"
)

// User-facing messages of the health diary endpoints.
const (
	msgHealthNotFound    = "Запись или дневник не найдены"
	msgHealthNoReadings  = "За эти дни замеров нет."
	msgHealthNoMessenger = "Сначала привяжите Telegram или Matrix в профиле: файл приходит в чат с ботом."
	msgHealthDelivery    = "Мессенджер не принял файл. Откройте чат с ботом и попробуйте ещё раз."
)

func healthUnauthorized() gen.UnauthorizedJSONResponse {
	return gen.UnauthorizedJSONResponse(errorPayload(codeUnauthorized, msgLoginRequired))
}

func healthNotFound() gen.NotFoundJSONResponse {
	return gen.NotFoundJSONResponse(errorPayload(codeNotFound, msgHealthNotFound))
}

// healthInvalid returns the 400 payload of a client mistake.
func healthInvalid(err error) (gen.Error, bool) {
	var invalid *health.ValidationError
	if errors.As(err, &invalid) {
		return errorPayload(codeBadRequest, invalid.Message), true
	}
	return gen.Error{}, false
}

// ListHealthDiaries implements GET /api/v1/health-diary/diaries.
func (h *handlers) ListHealthDiaries(ctx context.Context, request gen.ListHealthDiariesRequestObject) (gen.ListHealthDiariesResponseObject, error) {
	principal, ok := h.principalID(ctx)
	if !ok {
		return gen.ListHealthDiaries401JSONResponse{UnauthorizedJSONResponse: healthUnauthorized()}, nil
	}
	diaries, err := h.deps.Health.Diaries(ctx, principal, request.Params.Timezone)
	if payload, bad := healthInvalid(err); bad {
		return gen.ListHealthDiaries400JSONResponse(payload), nil
	}
	if err != nil {
		return nil, err
	}
	out := make(gen.ListHealthDiaries200JSONResponse, 0, len(diaries))
	for _, diary := range diaries {
		item := gen.HealthDiary{
			OwnerId: diary.OwnerID, DisplayName: diary.Name, AvatarUrl: diary.AvatarURL, Mine: diary.Mine, Assessed: diary.Assessed,
			Hint: nonZero(diary.Hint),
		}
		// Without an assessment the goal means nothing.
		if diary.Assessed {
			item.Goal = &gen.HealthGoal{Systolic: diary.GoalSys, Diastolic: diary.GoalDia}
		}
		if diary.Latest != nil {
			latest := healthReadingToAPI(*diary.Latest)
			item.Latest = &latest
		}
		out = append(out, item)
	}
	return out, nil
}

// ListHealthReadings implements GET /api/v1/health-diary/diaries/{owner_id}/readings.
func (h *handlers) ListHealthReadings(ctx context.Context, request gen.ListHealthReadingsRequestObject) (gen.ListHealthReadingsResponseObject, error) {
	principal, ok := h.principalID(ctx)
	if !ok {
		return gen.ListHealthReadings401JSONResponse{UnauthorizedJSONResponse: healthUnauthorized()}, nil
	}
	filter := health.Filter{From: request.Params.From, To: request.Params.To}
	if request.Params.Kind != nil {
		filter.Kind = string(*request.Params.Kind)
	}
	if request.Params.Cursor != nil {
		filter.Cursor = *request.Params.Cursor
	}
	page, err := h.deps.Health.Readings(ctx, principal, request.OwnerId, filter)
	if payload, bad := healthInvalid(err); bad {
		return gen.ListHealthReadings400JSONResponse(payload), nil
	}
	switch {
	case errors.Is(err, health.ErrNotFound):
		return gen.ListHealthReadings404JSONResponse{NotFoundJSONResponse: healthNotFound()}, nil
	case err != nil:
		return nil, err
	}
	out := gen.ListHealthReadings200JSONResponse{Items: make([]gen.HealthReading, len(page.Items)), NextCursor: nonZero(page.Next)}
	for i, reading := range page.Items {
		out.Items[i] = healthReadingToAPI(reading)
	}
	return out, nil
}

// GetHealthSeries implements GET /api/v1/health-diary/diaries/{owner_id}/series.
func (h *handlers) GetHealthSeries(ctx context.Context, request gen.GetHealthSeriesRequestObject) (gen.GetHealthSeriesResponseObject, error) {
	principal, ok := h.principalID(ctx)
	if !ok {
		return gen.GetHealthSeries401JSONResponse{UnauthorizedJSONResponse: healthUnauthorized()}, nil
	}
	series, err := h.deps.Health.Series(ctx, principal, request.OwnerId, health.SeriesQuery{
		Metric: string(request.Params.Metric), Bucket: string(request.Params.Bucket), Timezone: request.Params.Timezone,
		From: request.Params.From, To: request.Params.To,
	})
	if payload, bad := healthInvalid(err); bad {
		return gen.GetHealthSeries400JSONResponse(payload), nil
	}
	switch {
	case errors.Is(err, health.ErrNotFound):
		return gen.GetHealthSeries404JSONResponse{NotFoundJSONResponse: healthNotFound()}, nil
	case err != nil:
		return nil, err
	}
	out := gen.GetHealthSeries200JSONResponse{
		Metric: gen.HealthMetric(series.Metric), Bucket: gen.HealthBucket(series.Bucket), Assessed: series.Assessed,
		Points: make([]gen.HealthPoint, len(series.Points)), Thresholds: make([]gen.HealthThreshold, len(series.Thresholds)),
		Zones: make([]gen.HealthLineZone, len(series.Zones)), FirstAt: series.FirstAt, LastAt: series.LastAt,
	}
	for i, zone := range series.Zones {
		out.Zones[i] = gen.HealthLineZone{Line: zone.Line, From: float64(zone.From), Zone: healthZone(zone.Level)}
	}
	for i, threshold := range series.Thresholds {
		out.Thresholds[i] = gen.HealthThreshold{Line: threshold.Line, Value: threshold.Value, Label: threshold.Label}
	}
	for i, point := range series.Points {
		row := gen.HealthPoint{At: point.At, Count: point.Count, Above: point.Above, Values: make(map[string]gen.HealthStat, len(point.Values))}
		for line, stat := range point.Values {
			row.Values[line] = gen.HealthStat{Avg: stat.Avg, Min: stat.Min, Max: stat.Max, Count: stat.Count, Above: stat.Above}
		}
		if point.Reading != nil {
			reading := healthReadingToAPI(*point.Reading)
			row.Reading = &reading
		}
		out.Points[i] = row
	}
	return out, nil
}

// GetHealthSummary implements GET /api/v1/health-diary/diaries/{owner_id}/summary.
func (h *handlers) GetHealthSummary(ctx context.Context, request gen.GetHealthSummaryRequestObject) (gen.GetHealthSummaryResponseObject, error) {
	principal, ok := h.principalID(ctx)
	if !ok {
		return gen.GetHealthSummary401JSONResponse{UnauthorizedJSONResponse: healthUnauthorized()}, nil
	}
	summary, err := h.deps.Health.Summary(ctx, principal, request.OwnerId, string(request.Params.Metric), request.Params.Timezone, request.Params.From, request.Params.To)
	if payload, bad := healthInvalid(err); bad {
		return gen.GetHealthSummary400JSONResponse(payload), nil
	}
	switch {
	case errors.Is(err, health.ErrNotFound):
		return gen.GetHealthSummary404JSONResponse{NotFoundJSONResponse: healthNotFound()}, nil
	case err != nil:
		return nil, err
	}
	out := gen.GetHealthSummary200JSONResponse{
		Metric: gen.HealthMetric(summary.Metric), Count: summary.Count, Lines: make([]gen.HealthLineSummary, len(summary.Lines)),
		Counters: healthCounters(summary.Counters), Histogram: make([]gen.HealthHistogramBar, len(summary.Histogram)), DayParts: make([]gen.HealthDayPart, len(summary.DayParts)),
	}
	for i, bar := range summary.Histogram {
		out.Histogram[i] = gen.HealthHistogramBar{Label: bar.Label, Count: bar.Count, Zone: healthZone(bar.Zone)}
	}
	for i, part := range summary.DayParts {
		out.DayParts[i] = gen.HealthDayPart{Label: part.Label, Count: part.Count, Averages: part.Averages}
	}
	for i, line := range summary.Lines {
		out.Lines[i] = gen.HealthLineSummary{
			Line: line.Line, Count: line.Count, Average: line.Average, Median: line.Median, Min: line.Min, Max: line.Max, Trimmed: line.Trimmed,
		}
	}
	return out, nil
}

// LeaveHealthDiary implements DELETE /api/v1/health-diary/diaries/{owner_id}/access.
func (h *handlers) LeaveHealthDiary(ctx context.Context, request gen.LeaveHealthDiaryRequestObject) (gen.LeaveHealthDiaryResponseObject, error) {
	principal, ok := h.principalID(ctx)
	if !ok {
		return gen.LeaveHealthDiary401JSONResponse{UnauthorizedJSONResponse: healthUnauthorized()}, nil
	}
	err := h.deps.Health.Leave(ctx, principal, request.OwnerId)
	switch {
	case errors.Is(err, health.ErrNotFound):
		return gen.LeaveHealthDiary404JSONResponse{NotFoundJSONResponse: healthNotFound()}, nil
	case err != nil:
		return nil, err
	}
	return gen.LeaveHealthDiary204Response{}, nil
}

// CreateHealthReading implements POST /api/v1/health-diary/readings.
func (h *handlers) CreateHealthReading(ctx context.Context, request gen.CreateHealthReadingRequestObject) (gen.CreateHealthReadingResponseObject, error) {
	principal, ok := h.principalID(ctx)
	if !ok {
		return gen.CreateHealthReading401JSONResponse{UnauthorizedJSONResponse: healthUnauthorized()}, nil
	}
	if request.Body == nil {
		return gen.CreateHealthReading400JSONResponse(errorPayload(codeBadRequest, msgBadRequest)), nil
	}
	reading, err := h.deps.Health.Create(ctx, principal, healthInput(*request.Body))
	if payload, bad := healthInvalid(err); bad {
		return gen.CreateHealthReading400JSONResponse(payload), nil
	}
	if err != nil {
		return nil, err
	}
	return gen.CreateHealthReading201JSONResponse(healthReadingToAPI(reading)), nil
}

// ReplaceHealthReading implements PUT /api/v1/health-diary/readings/{id}.
func (h *handlers) ReplaceHealthReading(ctx context.Context, request gen.ReplaceHealthReadingRequestObject) (gen.ReplaceHealthReadingResponseObject, error) {
	principal, ok := h.principalID(ctx)
	if !ok {
		return gen.ReplaceHealthReading401JSONResponse{UnauthorizedJSONResponse: healthUnauthorized()}, nil
	}
	if request.Body == nil {
		return gen.ReplaceHealthReading400JSONResponse(errorPayload(codeBadRequest, msgBadRequest)), nil
	}
	reading, err := h.deps.Health.Replace(ctx, principal, request.Id, healthInput(*request.Body))
	if payload, bad := healthInvalid(err); bad {
		return gen.ReplaceHealthReading400JSONResponse(payload), nil
	}
	switch {
	case errors.Is(err, health.ErrNotFound):
		return gen.ReplaceHealthReading404JSONResponse{NotFoundJSONResponse: healthNotFound()}, nil
	case err != nil:
		return nil, err
	}
	return gen.ReplaceHealthReading200JSONResponse(healthReadingToAPI(reading)), nil
}

// DeleteHealthReading implements DELETE /api/v1/health-diary/readings/{id}.
func (h *handlers) DeleteHealthReading(ctx context.Context, request gen.DeleteHealthReadingRequestObject) (gen.DeleteHealthReadingResponseObject, error) {
	principal, ok := h.principalID(ctx)
	if !ok {
		return gen.DeleteHealthReading401JSONResponse{UnauthorizedJSONResponse: healthUnauthorized()}, nil
	}
	err := h.deps.Health.Delete(ctx, principal, request.Id)
	switch {
	case errors.Is(err, health.ErrNotFound):
		return gen.DeleteHealthReading404JSONResponse{NotFoundJSONResponse: healthNotFound()}, nil
	case err != nil:
		return nil, err
	}
	return gen.DeleteHealthReading204Response{}, nil
}

// GetHealthProfile implements GET /api/v1/health-diary/profile.
func (h *handlers) GetHealthProfile(ctx context.Context, _ gen.GetHealthProfileRequestObject) (gen.GetHealthProfileResponseObject, error) {
	principal, ok := h.principalID(ctx)
	if !ok {
		return gen.GetHealthProfile401JSONResponse{UnauthorizedJSONResponse: healthUnauthorized()}, nil
	}
	profile, err := h.deps.Health.Profile(ctx, principal)
	if err != nil {
		return nil, err
	}
	return gen.GetHealthProfile200JSONResponse(healthProfileToAPI(profile)), nil
}

// UpdateHealthProfile implements PUT /api/v1/health-diary/profile.
func (h *handlers) UpdateHealthProfile(ctx context.Context, request gen.UpdateHealthProfileRequestObject) (gen.UpdateHealthProfileResponseObject, error) {
	principal, ok := h.principalID(ctx)
	if !ok {
		return gen.UpdateHealthProfile401JSONResponse{UnauthorizedJSONResponse: healthUnauthorized()}, nil
	}
	if request.Body == nil {
		return gen.UpdateHealthProfile400JSONResponse(errorPayload(codeBadRequest, msgBadRequest)), nil
	}
	input := health.ProfileInput{HeightCm: request.Body.HeightCm, HighRisk: request.Body.HighRisk}
	if request.Body.BirthDate != nil {
		input.BirthDate = &request.Body.BirthDate.Time
	}
	profile, err := h.deps.Health.SaveProfile(ctx, principal, input)
	if payload, bad := healthInvalid(err); bad {
		return gen.UpdateHealthProfile400JSONResponse(payload), nil
	}
	if err != nil {
		return nil, err
	}
	return gen.UpdateHealthProfile200JSONResponse(healthProfileToAPI(profile)), nil
}

// ListHealthViewers implements GET /api/v1/health-diary/shares.
func (h *handlers) ListHealthViewers(ctx context.Context, _ gen.ListHealthViewersRequestObject) (gen.ListHealthViewersResponseObject, error) {
	principal, ok := h.principalID(ctx)
	if !ok {
		return gen.ListHealthViewers401JSONResponse{UnauthorizedJSONResponse: healthUnauthorized()}, nil
	}
	people, err := h.deps.Health.Viewers(ctx, principal)
	if err != nil {
		return nil, err
	}
	return gen.ListHealthViewers200JSONResponse(candidatesToAPI(people)), nil
}

// ShareHealthDiary implements PUT /api/v1/health-diary/shares.
func (h *handlers) ShareHealthDiary(ctx context.Context, request gen.ShareHealthDiaryRequestObject) (gen.ShareHealthDiaryResponseObject, error) {
	principal, ok := h.principalID(ctx)
	if !ok {
		return gen.ShareHealthDiary401JSONResponse{UnauthorizedJSONResponse: healthUnauthorized()}, nil
	}
	if request.Body == nil {
		return gen.ShareHealthDiary400JSONResponse(errorPayload(codeBadRequest, msgBadRequest)), nil
	}
	people, err := h.deps.Health.Share(ctx, principal, request.Body.UserIds)
	if payload, bad := healthInvalid(err); bad {
		return gen.ShareHealthDiary400JSONResponse(payload), nil
	}
	if err != nil {
		return nil, err
	}
	return gen.ShareHealthDiary200JSONResponse(candidatesToAPI(people)), nil
}

// ListHealthPeople implements GET /api/v1/health-diary/people.
func (h *handlers) ListHealthPeople(ctx context.Context, request gen.ListHealthPeopleRequestObject) (gen.ListHealthPeopleResponseObject, error) {
	principal, ok := h.principalID(ctx)
	if !ok {
		return gen.ListHealthPeople401JSONResponse{UnauthorizedJSONResponse: healthUnauthorized()}, nil
	}
	query := ""
	if request.Params.Query != nil {
		query = *request.Params.Query
	}
	people, err := h.deps.Health.People(ctx, principal, query)
	if err != nil {
		return nil, err
	}
	return gen.ListHealthPeople200JSONResponse(candidatesToAPI(people)), nil
}

// GetHealthNorms implements GET /api/v1/health-diary/norms.
func (h *handlers) GetHealthNorms(ctx context.Context, _ gen.GetHealthNormsRequestObject) (gen.GetHealthNormsResponseObject, error) {
	if _, ok := h.principalID(ctx); !ok {
		return gen.GetHealthNorms401JSONResponse{UnauthorizedJSONResponse: healthUnauthorized()}, nil
	}
	out := gen.GetHealthNorms200JSONResponse{}
	for _, table := range norms.Tables() {
		item := gen.HealthNorm{Title: table.Title, Note: table.Note, Source: table.Source, SourceUrl: table.SourceURL}
		for _, row := range table.Rows {
			item.Rows = append(item.Rows, struct {
				Range string `json:"range"`
				Title string `json:"title"`
			}(row))
		}
		out = append(out, item)
	}
	return out, nil
}

// ExportHealthDiary implements POST /api/v1/health-diary/export.
func (h *handlers) ExportHealthDiary(ctx context.Context, request gen.ExportHealthDiaryRequestObject) (gen.ExportHealthDiaryResponseObject, error) {
	principal, ok := h.principalID(ctx)
	if !ok {
		return gen.ExportHealthDiary401JSONResponse{UnauthorizedJSONResponse: healthUnauthorized()}, nil
	}
	if request.Body == nil {
		return gen.ExportHealthDiary400JSONResponse(errorPayload(codeBadRequest, msgBadRequest)), nil
	}
	export := health.ExportRequest{
		Format: string(request.Body.Format), From: request.Body.From.Time, To: request.Body.To.Time, Timezone: request.Body.Timezone,
	}
	if request.Body.OwnerId != nil {
		export.OwnerID = *request.Body.OwnerId
	}
	err := h.deps.Health.Export(ctx, principal, export)
	if payload, bad := healthInvalid(err); bad {
		return gen.ExportHealthDiary400JSONResponse(payload), nil
	}
	switch {
	case errors.Is(err, health.ErrNotFound):
		return gen.ExportHealthDiary404JSONResponse{NotFoundJSONResponse: healthNotFound()}, nil
	case errors.Is(err, health.ErrNoReadings):
		return gen.ExportHealthDiary409JSONResponse(errorPayload(codeConflict, msgHealthNoReadings)), nil
	case errors.Is(err, health.ErrNoMessenger):
		return gen.ExportHealthDiary409JSONResponse(errorPayload(codeConflict, msgHealthNoMessenger)), nil
	case errors.Is(err, health.ErrDelivery):
		return gen.ExportHealthDiary503JSONResponse(errorPayload(codeUnavailable, msgHealthDelivery)), nil
	case err != nil:
		return nil, err
	}
	return gen.ExportHealthDiary204Response{}, nil
}

func healthInput(body gen.HealthReadingInput) health.Input {
	in := health.Input{
		Kind: string(body.Kind), MeasuredAt: body.MeasuredAt, Systolic: body.Systolic, Diastolic: body.Diastolic, Pulse: body.Pulse,
		Glucose: body.Glucose, WeightKg: body.WeightKg, Note: body.Note,
	}
	if body.ClientId != nil {
		in.ClientID = *body.ClientId
	}
	if body.GlucoseWhen != nil {
		when := string(*body.GlucoseWhen)
		in.GlucoseWhen = &when
	}
	return in
}

func healthReadingToAPI(r health.Reading) gen.HealthReading {
	return gen.HealthReading{
		Id: r.ID, Kind: gen.HealthKind(r.Kind), MeasuredAt: r.MeasuredAt, Note: r.Note,
		Systolic: nonZero(r.Systolic), Diastolic: nonZero(r.Diastolic), Pulse: nonZero(r.Pulse), PulseNote: nonZero(r.PulseNote),
		Glucose: nonZero(r.Glucose), GlucoseWhen: nonZero(gen.HealthGlucoseWhen(r.GlucoseWhen)), WeightKg: nonZero(r.WeightKg),
		Assessment: gen.HealthAssessment{
			Level: gen.HealthAssessmentLevel(r.Assessment.Level), Title: r.Assessment.Title, Text: r.Assessment.Text, Source: r.Assessment.Source,
		},
	}
}

func healthProfileToAPI(p health.Profile) gen.HealthProfile {
	out := gen.HealthProfile{
		Age: p.Age, HeightCm: p.HeightCm, HighRisk: p.HighRisk, Assessed: p.Assessed,
		Goal: gen.HealthGoal{Systolic: p.GoalSys, Diastolic: p.GoalDia}, WeightKg: p.WeightKg, Bmi: p.BMI, BmiText: nonZero(p.BMIText),
	}
	if p.BirthDate != nil {
		out.BirthDate = &openapi_types.Date{Time: *p.BirthDate}
	}
	return out
}

// healthZone names the colour of a range of the blood pressure.
func healthZone(level norms.Level) gen.HealthZone {
	switch level {
	case norms.LevelOK:
		return gen.Green
	case norms.LevelRaised:
		return gen.Yellow
	case norms.LevelHigh:
		return gen.Red
	}
	return gen.Uncoloured
}

func healthCounters(list []health.Counter) []gen.HealthCounter {
	out := make([]gen.HealthCounter, len(list))
	for i, counter := range list {
		out[i] = gen.HealthCounter{Label: counter.Label, Count: counter.Count}
	}
	return out
}

func candidatesToAPI(people []workspace.Candidate) []gen.WorkspaceCandidate {
	out := make([]gen.WorkspaceCandidate, len(people))
	for i, person := range people {
		out[i] = candidateToAPI(person)
	}
	return out
}

// nonZero turns a zero value into a missing field.
func nonZero[T comparable](value T) *T {
	var zero T
	if value == zero {
		return nil
	}
	return &value
}
