package health

import (
	"context"
	"fmt"
	"math"
	"slices"
	"time"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/maksimkurb/cublyverse/internal/features/health/norms"
	"github.com/maksimkurb/cublyverse/internal/store/db"
)

// Metrics of charts and summaries. The pulse is stored with the pressure.
const (
	MetricPressure = KindPressure
	MetricPulse    = "pulse"
	MetricGlucose  = KindGlucose
	MetricWeight   = KindWeight
)

// Buckets of a chart.
const (
	BucketRaw   = "raw"
	BucketDay   = "day"
	BucketWeek  = "week"
	BucketMonth = "month"
)

const (
	// maxRawDays bounds a chart with a point per reading.
	maxRawDays = 100
	// trimmedFrom is the count from which dropping 5% on each side drops
	// anything at all.
	trimmedFrom = 20
)

// Stat is the values of one line in one point.
type Stat struct {
	Avg, Min, Max float64
	Count, Above  int
	sum           float64
}

// Point is one reading or one bucket of a chart.
type Point struct {
	At     time.Time
	Count  int
	Above  int
	Values map[string]*Stat
	// Reading is set in a chart without grouping.
	Reading *Reading
}

// SeriesQuery selects the points of a chart.
type SeriesQuery struct {
	Metric, Bucket, Timezone string
	From, To                 *time.Time
}

// Series is a chart with everything needed to draw it.
type Series struct {
	Metric, Bucket string
	Points         []Point
	Thresholds     []norms.Threshold
	// Zones are set for the blood pressure.
	Zones           []norms.Zone
	Assessed        bool
	FirstAt, LastAt *time.Time
}

// LineSummary is the statistics of one line.
type LineSummary struct {
	Line                      string
	Count                     int
	Average, Median, Min, Max float64
	// Trimmed is nil for fewer than 20 readings.
	Trimmed *float64
}

// Counter is a number of readings under a condition.
type Counter struct {
	Label string
	Count int
}

// Bar is a range of the distribution with its zone (norms.SystolicZone).
type Bar struct {
	Label string
	Count int
	Zone  norms.Level
}

// Summary is the statistics of a period.
type Summary struct {
	Metric    string
	Count     int
	Lines     []LineSummary
	Counters  []Counter
	Histogram []Bar
	DayParts  []DayPart
}

// DayPart is the averages of the readings of a part of the day.
type DayPart struct {
	Label    string
	Count    int
	Averages map[string]float64
}

// lineValue is one value of a reading on a chart.
type lineValue struct {
	line  string
	value float64
	above bool
}

// values splits a reading into the lines of a metric; above says whether the
// reading as a whole is over the norm.
func values(person norms.Person, metric string, r Reading) (out []lineValue, above bool) {
	switch metric {
	case MetricPressure:
		goalSys, goalDia := person.Goal()
		assessed := person.Assessed(r.MeasuredAt)
		out = []lineValue{
			{norms.LineSystolic, float64(r.Systolic), assessed && r.Systolic >= goalSys},
			{norms.LineDiastolic, float64(r.Diastolic), assessed && r.Diastolic >= goalDia},
		}
		// The pulse is measured together with the pressure and is shown with it.
		if r.Pulse != 0 {
			out = append(out, lineValue{norms.LinePulse, float64(r.Pulse), r.PulseNote != ""})
		}
		return out, norms.PressureAbove(person, r.MeasuredAt, r.Systolic, r.Diastolic)
	case MetricPulse:
		if r.Pulse == 0 {
			return nil, false
		}
		above = r.PulseNote != ""
		return []lineValue{{norms.LinePulse, float64(r.Pulse), above}}, above
	case MetricGlucose:
		above = norms.GlucoseAbove(person, r.MeasuredAt, r.Glucose, r.GlucoseWhen)
		return []lineValue{{r.GlucoseWhen, r.Glucose, above}}, above
	}
	return []lineValue{{norms.LineWeight, r.WeightKg, false}}, false
}

func lines(metric string) []string {
	switch metric {
	case MetricPressure:
		return []string{norms.LineSystolic, norms.LineDiastolic, norms.LinePulse}
	case MetricPulse:
		return []string{norms.LinePulse}
	case MetricGlucose:
		return []string{norms.Fasting, norms.AfterMeal, norms.Other}
	}
	return []string{norms.LineWeight}
}

func kindOf(metric string) (string, error) {
	switch metric {
	case MetricPressure, MetricPulse:
		return KindPressure, nil
	case MetricGlucose, MetricWeight:
		return metric, nil
	}
	return "", invalid("Неизвестный показатель.")
}

func thresholds(person norms.Person, metric string) []norms.Threshold {
	switch metric {
	case MetricPressure:
		return norms.PressureThresholds(person)
	case MetricPulse:
		return norms.PulseThresholds()
	case MetricGlucose:
		return norms.GlucoseThresholds()
	}
	return nil
}

func location(name string) (*time.Location, error) {
	// LoadLocation takes "" and "Local" for the zone of the server.
	loc, err := time.LoadLocation(name)
	if err != nil || name == "" || name == "Local" {
		return nil, invalid("Неизвестный часовой пояс.")
	}
	return loc, nil
}

func bucketStart(at time.Time, bucket string, loc *time.Location) time.Time {
	at = at.In(loc)
	day := time.Date(at.Year(), at.Month(), at.Day(), 0, 0, 0, 0, loc)
	switch bucket {
	case BucketWeek:
		return day.AddDate(0, 0, -(int(at.Weekday())+6)%7)
	case BucketMonth:
		return time.Date(at.Year(), at.Month(), 1, 0, 0, 0, 0, loc)
	}
	return day
}

func checkPeriod(from, to *time.Time) error {
	if from != nil && to != nil && !from.Before(*to) {
		return invalid("Начало периода должно быть раньше конца.")
	}
	return nil
}

// Series returns the points of a chart of a diary the viewer can read.
func (s *Service) Series(ctx context.Context, viewerID, ownerID string, q SeriesQuery) (Series, error) {
	owner, err := s.requireRead(ctx, viewerID, ownerID)
	if err != nil {
		return Series{}, err
	}
	kind, err := kindOf(q.Metric)
	if err != nil {
		return Series{}, err
	}
	loc, err := location(q.Timezone)
	if err != nil {
		return Series{}, err
	}
	if err := checkPeriod(q.From, q.To); err != nil {
		return Series{}, err
	}
	switch q.Bucket {
	case BucketDay, BucketWeek, BucketMonth:
	case BucketRaw:
		if q.From == nil || q.To == nil || q.To.Sub(*q.From) > maxRawDays*24*time.Hour {
			return Series{}, invalid("Для отдельных замеров выберите период до %d дней.", maxRawDays)
		}
	default:
		return Series{}, invalid("Неизвестная группировка.")
	}

	person, err := s.person(ctx, owner)
	if err != nil {
		return Series{}, err
	}
	out := Series{Metric: q.Metric, Bucket: q.Bucket, Points: []Point{}, Assessed: person.Assessed(s.now())}
	if out.Assessed {
		out.Thresholds = thresholds(person, q.Metric)
	}
	if q.Metric == MetricPressure {
		out.Zones = norms.PressureZones(person, s.now())
	}
	bounds, err := s.st.Queries().GetHealthBounds(ctx, db.GetHealthBoundsParams{UserID: owner, Kind: kind, WithPulse: q.Metric == MetricPulse})
	if err != nil {
		return Series{}, fmt.Errorf("get diary bounds: %w", err)
	}
	if len(bounds) > 0 {
		firstAt, lastAt := bounds[0].FirstAt.In(loc), bounds[0].LastAt.In(loc)
		out.FirstAt, out.LastAt = &firstAt, &lastAt
	}
	readings, err := s.period(ctx, owner, person, kind, q.From, q.To)
	if err != nil {
		return Series{}, err
	}
	out.Points = points(person, q.Metric, q.Bucket, loc, readings)
	return out, nil
}

// points groups readings that come oldest first.
func points(person norms.Person, metric, bucket string, loc *time.Location, readings []Reading) []Point {
	out := []Point{}
	for i := range readings {
		reading := &readings[i]
		parts, above := values(person, metric, *reading)
		if len(parts) == 0 {
			continue
		}
		at := reading.MeasuredAt.In(loc)
		if bucket != BucketRaw {
			at = bucketStart(at, bucket, loc)
		}
		if n := len(out); n == 0 || bucket == BucketRaw || !out[n-1].At.Equal(at) {
			point := Point{At: at, Values: map[string]*Stat{}}
			if bucket == BucketRaw {
				point.Reading = reading
			}
			out = append(out, point)
		}
		point := &out[len(out)-1]
		point.Count++
		if above {
			point.Above++
		}
		for _, part := range parts {
			stat := point.Values[part.line]
			if stat == nil {
				stat = &Stat{Min: part.value, Max: part.value}
				point.Values[part.line] = stat
			}
			stat.Count++
			stat.sum += part.value
			stat.Avg = stat.sum / float64(stat.Count)
			stat.Min, stat.Max = min(stat.Min, part.value), max(stat.Max, part.value)
			if part.above {
				stat.Above++
			}
		}
	}
	return out
}

func (s *Service) period(ctx context.Context, owner pgtype.UUID, person norms.Person, kind string, from, to *time.Time) ([]Reading, error) {
	rows, err := s.st.Queries().ListHealthReadings(ctx, db.ListHealthReadingsParams{
		UserID: owner, Kind: kind, FromAt: timeArg(from), ToAt: timeArg(to),
	})
	if err != nil {
		return nil, fmt.Errorf("list readings: %w", err)
	}
	out := make([]Reading, len(rows))
	for i, row := range rows {
		out[i] = readingFromRow(person, row)
	}
	return out, nil
}

// Summary returns the statistics of a period of a diary the viewer can read.
func (s *Service) Summary(ctx context.Context, viewerID, ownerID, metric, timezone string, from, to *time.Time) (Summary, error) {
	owner, err := s.requireRead(ctx, viewerID, ownerID)
	if err != nil {
		return Summary{}, err
	}
	kind, err := kindOf(metric)
	if err != nil {
		return Summary{}, err
	}
	loc, err := location(timezone)
	if err != nil {
		return Summary{}, err
	}
	if err := checkPeriod(from, to); err != nil {
		return Summary{}, err
	}
	person, err := s.person(ctx, owner)
	if err != nil {
		return Summary{}, err
	}
	readings, err := s.period(ctx, owner, person, kind, from, to)
	if err != nil {
		return Summary{}, err
	}
	return summarize(person, metric, readings, s.now(), loc), nil
}

func summarize(person norms.Person, metric string, readings []Reading, now time.Time, loc *time.Location) Summary {
	out := Summary{Metric: metric, Lines: []LineSummary{}, Counters: []Counter{}, Histogram: []Bar{}, DayParts: dayParts(person, metric, readings, loc)}
	byLine := map[string][]float64{}
	aboveCount := 0
	for _, reading := range readings {
		parts, above := values(person, metric, reading)
		if len(parts) == 0 {
			continue
		}
		out.Count++
		if above {
			aboveCount++
		}
		for _, part := range parts {
			byLine[part.line] = append(byLine[part.line], part.value)
		}
	}
	for _, line := range lines(metric) {
		if list := byLine[line]; len(list) > 0 {
			out.Lines = append(out.Lines, summarizeLine(line, list))
		}
	}
	if out.Count == 0 {
		return out
	}
	if metric == MetricPressure {
		out.Histogram = histogram(person, now, byLine[norms.LineSystolic])
	}
	if !person.Assessed(now) {
		return out
	}
	switch metric {
	case MetricPressure:
		for _, limit := range norms.PressureCounts {
			counter := Counter{Label: limit.Label}
			for _, r := range readings {
				if r.Systolic >= limit.Sys || r.Diastolic >= limit.Dia {
					counter.Count++
				}
			}
			out.Counters = append(out.Counters, counter)
		}
		if len(byLine[norms.LinePulse]) > 0 {
			counter := Counter{Label: "пульс вне 60–100"}
			for _, r := range readings {
				if r.PulseNote != "" {
					counter.Count++
				}
			}
			out.Counters = append(out.Counters, counter)
		}
	case MetricPulse:
		out.Counters = append(out.Counters, Counter{"вне 60–100", aboveCount})
	case MetricGlucose:
		low := 0
		for _, r := range readings {
			if level := r.Assessment.Level; level == norms.LevelLow || level == norms.LevelUrgent {
				low++
			}
		}
		out.Counters = append(out.Counters, Counter{"выше ориентира", aboveCount}, Counter{"низкий", low})
	}
	return out
}

// dayParts averages the pressure or the pulse of the morning, the day and the
// evening apart: they differ within a day even when nothing is wrong.
func dayParts(person norms.Person, metric string, readings []Reading, loc *time.Location) []DayPart {
	out := []DayPart{}
	if metric != MetricPressure && metric != MetricPulse {
		return out
	}
	const noon, evening = 12, 18
	parts := []DayPart{{Label: "Утро, до 12"}, {Label: "День, 12–18"}, {Label: "Вечер, после 18"}}
	counts := make([]map[string]int, len(parts)) // a reading may have no pulse
	for _, reading := range readings {
		lines, _ := values(person, metric, reading)
		if len(lines) == 0 {
			continue
		}
		index := 0
		if hour := reading.MeasuredAt.In(loc).Hour(); hour >= evening {
			index = 2
		} else if hour >= noon {
			index = 1
		}
		part := &parts[index]
		if part.Averages == nil {
			part.Averages, counts[index] = map[string]float64{}, map[string]int{}
		}
		part.Count++
		for _, line := range lines {
			part.Averages[line.line] += line.value
			counts[index][line.line]++
		}
	}
	for i, part := range parts {
		if part.Count == 0 {
			continue
		}
		for line := range part.Averages {
			part.Averages[line] /= float64(counts[i][line])
		}
		out = append(out, part)
	}
	return out
}

func summarizeLine(line string, list []float64) LineSummary {
	sorted := slices.Sorted(slices.Values(list))
	n := len(sorted)
	out := LineSummary{Line: line, Count: n, Average: mean(sorted), Median: sorted[n/2], Min: sorted[0], Max: sorted[n-1]}
	if n%2 == 0 {
		out.Median = (sorted[n/2-1] + sorted[n/2]) / 2
	}
	if n >= trimmedFrom {
		// The same as TRIMMEAN(…; 0,1): 10% of the readings, half on each side.
		cut := n / 20
		trimmed := mean(sorted[cut : n-cut])
		out.Trimmed = &trimmed
	}
	return out
}

func mean(list []float64) float64 {
	sum := 0.0
	for _, v := range list {
		sum += v
	}
	return sum / float64(len(list))
}

// histogram counts the upper blood pressure by tens: below 110, 110–119, …,
// 150–159, 160 and above.
func histogram(person norms.Person, now time.Time, list []float64) []Bar {
	const low, high = 110, 160
	out := []Bar{{Label: "до 110", Zone: norms.SystolicZone(person, now, 0)}}
	for from := low; from < high; from += 10 {
		out = append(out, Bar{Label: fmt.Sprintf("%d–%d", from, from+9), Zone: norms.SystolicZone(person, now, from)})
	}
	out = append(out, Bar{Label: "160 и выше", Zone: norms.SystolicZone(person, now, high)})
	for _, v := range list {
		index := int(math.Floor((v-low)/10)) + 1
		out[min(max(index, 0), len(out)-1)].Count++
	}
	return out
}
