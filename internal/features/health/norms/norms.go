// Package norms compares readings of the health diary with reference values.
// It is the only place that knows a threshold: the HTTP API, the charts, the
// export and MCP get ready answers from here. The functions are pure.
//
// The sources and the reasons are in docs/health/README.md, section 3.
package norms

import (
	"math"
	"time"
)

// Level tells how far a reading is from the norm.
type Level string

// Levels. LevelNone means the reading was not compared with anything.
const (
	LevelNone     Level = "none"
	LevelOK       Level = "ok"
	LevelLow      Level = "low"
	LevelElevated Level = "elevated"
	LevelRaised   Level = "raised"
	LevelHigh     Level = "high"
	LevelUrgent   Level = "urgent"
)

// Moments of a blood sugar reading.
const (
	Fasting   = "fasting"
	AfterMeal = "after_meal"
	Other     = "other"
)

// AdultAge is the age the reference values start from.
const AdultAge = 18

// Blood pressure thresholds, mmHg.
const (
	raisedSys, raisedDia     = 140, 90
	highSys, highDia         = 160, 100
	urgentSys, urgentDia     = 180, 120
	homeSys, homeDia         = 135, 85
	riskGoalSys, riskGoalDia = 130, 80
	lowSys, lowDia           = 90, 60
)

// Blood sugar thresholds, mmol/l.
const (
	glucoseUrgentLow       = 3.0
	glucoseLow             = 3.9
	fastingRaised          = 6.1
	fastingHigh            = 7.0
	afterMealRaised        = 7.8
	glucoseHigh            = 11.1
	pulseLow, pulseHigh    = 60, 100
	bmiThin                = 18.5
	bmiOver, bmiObese      = 25, 30
	sourceWHO              = "ВОЗ"
	sourceISH              = "ISH"
	sourceCommon           = "общепринятая граница"
	sourceIHSG             = "IHSG"
	textNoBirthDate        = "Укажите дату рождения, чтобы видеть нормы."
	textUnderAge           = "До 18 лет нормы другие: ориентируйтесь на врача."
	textGlucoseLow         = "Съешьте или выпейте сладкое и повторите замер через 15 минут."
	textGlucoseUrgentLow   = "Съешьте или выпейте сладкое, повторите замер через 15 минут. Если не проходит или путается сознание — звоните 112."
	textGlucoseNotAssessed = "В это время сахар с нормой не сравнивают: она есть для замеров натощак и через 2 часа после еды."
)

// Assessment is the answer about one reading: a level, a short name, what to
// do and who set the threshold. The texts are for the user.
type Assessment struct {
	Level  Level
	Title  string
	Text   string
	Source string
}

// Person is what the norms depend on.
type Person struct {
	BirthDate *time.Time
	// HighRisk lowers the blood pressure goal to 130/80.
	HighRisk bool
}

// Age returns the full years at a moment; ok is false without a birth date.
func (p Person) Age(at time.Time) (age int, ok bool) {
	if p.BirthDate == nil {
		return 0, false
	}
	birth := *p.BirthDate
	age = at.Year() - birth.Year()
	if at.Month() < birth.Month() || (at.Month() == birth.Month() && at.Day() < birth.Day()) {
		age--
	}
	return age, true
}

// Assessed reports whether readings of that moment are compared with the norms.
func (p Person) Assessed(at time.Time) bool {
	age, ok := p.Age(at)
	return ok && age >= AdultAge
}

func (p Person) notAssessed(at time.Time) (Assessment, bool) {
	age, ok := p.Age(at)
	switch {
	case !ok:
		return Assessment{Level: LevelNone, Text: textNoBirthDate}, true
	case age < AdultAge:
		return Assessment{Level: LevelNone, Text: textUnderAge}, true
	}
	return Assessment{}, false
}

// Goal returns the blood pressure to stay below.
func (p Person) Goal() (systolic, diastolic int) {
	if p.HighRisk {
		return riskGoalSys, riskGoalDia
	}
	return raisedSys, raisedDia
}

// Pressure assesses a blood pressure reading. The upper and the lower values
// are judged apart and the worse one wins; high beats low.
func Pressure(p Person, at time.Time, sys, dia int) Assessment {
	if out, skip := p.notAssessed(at); skip {
		return out
	}
	atLeast := func(s, d int) bool { return sys >= s || dia >= d }
	switch {
	case atLeast(urgentSys, urgentDia):
		return Assessment{LevelUrgent, "Очень высокое", "Посидите 5 минут и измерьте ещё раз. Если болит грудь, трудно дышать, немеет рука или лицо, нарушилась речь или зрение — звоните 112.", sourceWHO}
	case atLeast(highSys, highDia):
		return Assessment{LevelHigh, "Высокое", "Повторите замер. Если так повторяется, запишитесь к врачу.", sourceISH}
	case atLeast(raisedSys, raisedDia):
		return Assessment{LevelRaised, "Повышено", "Выше нормы ВОЗ 140/90.", sourceWHO}
	case p.HighRisk && atLeast(riskGoalSys, riskGoalDia):
		return Assessment{LevelElevated, "Выше цели", "Выше вашей цели 130/80.", sourceWHO}
	case atLeast(homeSys, homeDia):
		return Assessment{LevelElevated, "Чуть выше", "Выше порога для домашних замеров 135/85.", sourceISH}
	case sys < lowSys || dia < lowDia:
		return Assessment{LevelLow, "Низкое", "Ниже обычного. Если кружится голова, сядьте и сообщите врачу.", sourceCommon}
	}
	return Assessment{LevelOK, "В норме", "", sourceWHO}
}

// SystolicZone tells where a range of the upper blood pressure that starts at
// from stands: LevelOK, LevelRaised or LevelHigh, like the scale of a blood
// pressure monitor. It judges no reading, so an unknown age counts as an
// adult; before 18 the answer is LevelNone.
func SystolicZone(p Person, at time.Time, from int) Level {
	if age, ok := p.Age(at); ok && age < AdultAge {
		return LevelNone
	}
	out := LevelOK
	for _, zone := range PressureZones(p, at) {
		if zone.Line == LineSystolic && from >= zone.From {
			out = zone.Level
		}
	}
	return out
}

// Zone is a part of a line from a value up to the next zone.
type Zone struct {
	Line  string
	From  int
	Level Level
}

// PressureZones tells where the lines of the blood pressure chart become
// raised and high, lowest first for each line. Like SystolicZone it takes an
// unknown age for an adult; before 18 there are no zones.
func PressureZones(p Person, at time.Time) []Zone {
	if age, ok := p.Age(at); ok && age < AdultAge {
		return nil
	}
	sys, dia := p.Goal()
	return []Zone{
		{LineSystolic, sys, LevelRaised}, {LineSystolic, highSys, LevelHigh},
		{LineDiastolic, dia, LevelRaised}, {LineDiastolic, highDia, LevelHigh},
	}
}

// PressureAbove reports whether a reading is above the goal of the person.
func PressureAbove(p Person, at time.Time, sys, dia int) bool {
	goalSys, goalDia := p.Goal()
	return p.Assessed(at) && (sys >= goalSys || dia >= goalDia)
}

// PulseNote returns a calm remark about a pulse outside 60–100, or "".
func PulseNote(p Person, at time.Time, pulse int) string {
	switch {
	case !p.Assessed(at):
		return ""
	case pulse < pulseLow:
		return "Пульс ниже 60. У тренированных людей так бывает в норме."
	case pulse > pulseHigh:
		return "Пульс выше 100. Посидите 5 минут и измерьте ещё раз."
	}
	return ""
}

// Glucose assesses a blood sugar reading for its moment.
func Glucose(p Person, at time.Time, value float64, when string) Assessment {
	if out, skip := p.notAssessed(at); skip {
		return out
	}
	switch {
	case value < glucoseUrgentLow:
		return Assessment{LevelUrgent, "Очень низкий", textGlucoseUrgentLow, sourceIHSG}
	case value < glucoseLow:
		return Assessment{LevelLow, "Низкий", textGlucoseLow, sourceIHSG}
	}
	high, raised := glucoseHigh, 0.0
	switch when {
	case Fasting:
		high, raised = fastingHigh, fastingRaised
	case AfterMeal:
		raised = afterMealRaised
	}
	switch {
	case value >= high:
		return Assessment{LevelHigh, "Высокий", "Заметно выше ориентира ВОЗ. Если так повторяется, запишитесь к врачу.", sourceWHO}
	case raised == 0:
		return Assessment{Level: LevelNone, Text: textGlucoseNotAssessed}
	case value >= raised:
		return Assessment{LevelRaised, "Повышен", "Выше ориентира ВОЗ.", sourceWHO}
	}
	return Assessment{LevelOK, "В норме", "", sourceWHO}
}

// GlucoseAbove reports whether a reading is above the norm of its moment.
func GlucoseAbove(p Person, at time.Time, value float64, when string) bool {
	level := Glucose(p, at, value, when).Level
	return level == LevelRaised || level == LevelHigh
}

// Threshold is a dashed line of a chart.
type Threshold struct {
	Line  string
	Value float64
	Label string
}

// Keys of the lines a metric consists of.
const (
	LineSystolic  = "systolic"
	LineDiastolic = "diastolic"
	LinePulse     = "pulse"
	LineWeight    = "weight"
)

// PressureThresholds returns the lines of the blood pressure chart.
func PressureThresholds(p Person) []Threshold {
	if p.HighRisk {
		return []Threshold{{LineSystolic, riskGoalSys, "цель 130"}, {LineDiastolic, riskGoalDia, "цель 80"}}
	}
	return []Threshold{{LineSystolic, homeSys, "порог 135"}, {LineDiastolic, homeDia, "порог 85"}}
}

// PulseThresholds returns the lines of the pulse chart.
func PulseThresholds() []Threshold {
	return []Threshold{{LinePulse, pulseLow, "60"}, {LinePulse, pulseHigh, "100"}}
}

// GlucoseThresholds returns the lines of the blood sugar chart.
func GlucoseThresholds() []Threshold {
	return []Threshold{{Fasting, fastingRaised, "натощак 6,1"}, {AfterMeal, afterMealRaised, "после еды 7,8"}}
}

// PressureCount is a counter of high readings in a summary.
type PressureCount struct {
	Label    string
	Sys, Dia int
}

// PressureCounts lists the counters of the blood pressure summary.
var PressureCounts = []PressureCount{
	{"135/85 и выше", homeSys, homeDia},
	{"140/90 и выше", raisedSys, raisedDia},
	{"160/100 и выше", highSys, highDia},
}

// RepeatedlyHigh is the condition of the seven-day hint: one high reading says
// little, WHO looks at two different days.
func RepeatedlyHigh(sys, dia int) bool { return sys >= raisedSys || dia >= raisedDia }

// RepeatedDays is how many different days the hint needs.
const RepeatedDays = 2

// BMI returns the body mass index rounded to a tenth and its name for adults.
func BMI(p Person, at time.Time, weightKg, heightCm float64) (value float64, text string) {
	if heightCm <= 0 {
		return 0, ""
	}
	meters := heightCm / 100
	value = math.Round(weightKg/(meters*meters)*10) / 10
	if !p.Assessed(at) {
		return value, ""
	}
	switch {
	case value < bmiThin:
		return value, "Недостаточный вес"
	case value < bmiOver:
		return value, "Нормальный вес"
	case value < bmiObese:
		return value, "Избыточный вес"
	}
	return value, "Ожирение"
}

// Row is a line of a reference table.
type Row struct{ Range, Title string }

// Table is a reference table of the «О нормах» page.
type Table struct {
	Title     string
	Rows      []Row
	Note      string
	Source    string
	SourceURL string
}

const (
	urlWHOPressure = "https://www.who.int/news-room/fact-sheets/detail/hypertension"
	urlWHOGlucose  = "https://www.who.int/publications/i/item/definition-and-diagnosis-of-diabetes-mellitus-and-intermediate-hyperglycaemia"
	urlWHOWeight   = "https://www.who.int/news-room/fact-sheets/detail/obesity-and-overweight"
	urlAHAPulse    = "https://www.heart.org/en/health-topics/high-blood-pressure/the-facts-about-high-blood-pressure/all-about-heart-rate-pulse"
)

// Source names who set the thresholds of a metric.
func Source(metric string) string {
	switch metric {
	case "pressure":
		return "WHO: 140/90, 180/120 and the goal 130/80; ISH 2020: home threshold 135/85 and 160/100"
	case "glucose":
		return "WHO 2006 criteria for venous plasma, a reference for home meters; low values: International Hypoglycaemia Study Group"
	case "pulse":
		return "American Heart Association: 60-100 at rest"
	}
	return ""
}

// Tables returns what the assessments are based on, for people.
func Tables() []Table {
	return []Table{
		{
			Title: "Давление, мм рт. ст.",
			Rows: []Row{
				{"ниже 90 или ниже 60", "Низкое"},
				{"от 135/85", "Чуть выше: порог для домашних замеров"},
				{"от 140/90", "Повышено"},
				{"от 160/100", "Высокое"},
				{"от 180/120", "Очень высокое"},
			},
			Note:   "Верхнее и нижнее оцениваются отдельно, берётся худшее. С возрастом и весом норма взрослого не меняется. При болезнях сердца, сосудов или почек, диабете и высоком риске цель ниже: 130/80. Порог 135/85 даёт Международное общество гипертонии, а не ВОЗ; «низкое» — общепринятая граница.",
			Source: "ВОЗ", SourceURL: urlWHOPressure,
		},
		{
			Title: "Сахар натощак, ммоль/л",
			Rows: []Row{
				{"ниже 3,9", "Низкий"},
				{"3,9–6,0", "В норме"},
				{"6,1–6,9", "Повышен"},
				{"от 7,0", "Высокий"},
			},
			Note:   "Натощак — после 8 часов без еды. ВОЗ измеряет сахар в крови из вены, а домашний глюкометр — из пальца, поэтому это ориентир, а не анализ. Нижнюю границу даёт международная группа по гипогликемии.",
			Source: "ВОЗ, 2006", SourceURL: urlWHOGlucose,
		},
		{
			Title: "Сахар через 2 часа после еды, ммоль/л",
			Rows: []Row{
				{"ниже 3,9", "Низкий"},
				{"3,9–7,7", "В норме"},
				{"7,8–11,0", "Повышен"},
				{"от 11,1", "Высокий"},
			},
			Note:   "Эти границы ВОЗ установила для пробы с 75 г глюкозы, а не для обычной еды. В другое время отмечаются только низкий сахар и значения от 11,1.",
			Source: "ВОЗ, 2006", SourceURL: urlWHOGlucose,
		},
		{
			Title:  "Пульс в покое, ударов в минуту",
			Rows:   []Row{{"60–100", "Обычный"}},
			Note:   "У тренированных людей пульс ниже 60 бывает нормальным.",
			Source: "Американская кардиологическая ассоциация", SourceURL: urlAHAPulse,
		},
		{
			Title: "Индекс массы тела",
			Rows: []Row{
				{"ниже 18,5", "Недостаточный вес"},
				{"18,5–24,9", "Нормальный вес"},
				{"25–29,9", "Избыточный вес"},
				{"от 30", "Ожирение"},
			},
			Note:   "Вес в килограммах делят на квадрат роста в метрах. На нормы давления и сахара он не влияет.",
			Source: "ВОЗ", SourceURL: urlWHOWeight,
		},
	}
}
