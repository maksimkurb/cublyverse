package norms

import (
	"slices"
	"testing"
	"time"
)

var now = time.Date(2026, 12, 27, 12, 0, 0, 0, time.UTC)

func born(year int, month time.Month, day int) Person {
	date := time.Date(year, month, day, 0, 0, 0, 0, time.UTC)
	return Person{BirthDate: &date}
}

func TestPressure(t *testing.T) {
	adult := born(1961, 4, 12)
	risky := adult
	risky.HighRisk = true
	for _, tt := range []struct {
		person   Person
		sys, dia int
		want     Level
	}{
		{adult, 134, 84, LevelOK},
		{adult, 135, 84, LevelElevated},
		{adult, 134, 85, LevelElevated},
		{adult, 139, 89, LevelElevated},
		{adult, 140, 80, LevelRaised},
		{adult, 120, 90, LevelRaised},
		{adult, 159, 99, LevelRaised},
		{adult, 160, 80, LevelHigh},
		{adult, 130, 100, LevelHigh},
		{adult, 179, 119, LevelHigh},
		{adult, 180, 80, LevelUrgent},
		{adult, 150, 120, LevelUrgent},
		{adult, 90, 60, LevelOK},
		{adult, 89, 60, LevelLow},
		{adult, 100, 59, LevelLow},
		// High beats low.
		{adult, 150, 55, LevelRaised},
		{risky, 129, 79, LevelOK},
		{risky, 130, 70, LevelElevated},
		{risky, 120, 80, LevelElevated},
		{risky, 140, 80, LevelRaised},
		{Person{}, 200, 130, LevelNone},
		{born(2010, 1, 1), 200, 130, LevelNone},
	} {
		if got := Pressure(tt.person, now, tt.sys, tt.dia); got.Level != tt.want {
			t.Errorf("Pressure(%d/%d, risk %v) = %s, want %s", tt.sys, tt.dia, tt.person.HighRisk, got.Level, tt.want)
		}
	}
	if !PressureAbove(risky, now, 130, 70) || PressureAbove(adult, now, 139, 89) || !PressureAbove(adult, now, 139, 90) {
		t.Error("PressureAbove does not follow the goal")
	}
}

func TestSystolicZone(t *testing.T) {
	adult := born(1961, 4, 12)
	risky := adult
	risky.HighRisk = true
	for _, tt := range []struct {
		name   string
		person Person
		from   int
		want   Level
	}{
		{"below the goal", adult, 130, LevelOK},
		{"from the goal", adult, 140, LevelRaised},
		{"below high", adult, 150, LevelRaised},
		{"high", adult, 160, LevelHigh},
		{"below the stricter goal", risky, 120, LevelOK},
		{"from the stricter goal", risky, 130, LevelRaised},
		{"high at risk", risky, 160, LevelHigh},
		{"no birth date", Person{}, 140, LevelRaised},
		{"a child", born(2015, 1, 1), 160, LevelNone},
	} {
		t.Run(tt.name, func(t *testing.T) {
			if got := SystolicZone(tt.person, now, tt.from); got != tt.want {
				t.Errorf("got %q, want %q", got, tt.want)
			}
		})
	}
}

func TestPressureZones(t *testing.T) {
	risky := born(1961, 4, 12)
	risky.HighRisk = true
	for _, tt := range []struct {
		name   string
		person Person
		want   []int
	}{
		{"an adult", born(1961, 4, 12), []int{140, 160, 90, 100}},
		{"the stricter goal", risky, []int{130, 160, 80, 100}},
		{"no birth date", Person{}, []int{140, 160, 90, 100}},
		{"a child", born(2015, 1, 1), nil},
	} {
		t.Run(tt.name, func(t *testing.T) {
			var got []int
			for _, zone := range PressureZones(tt.person, now) {
				got = append(got, zone.From)
			}
			if !slices.Equal(got, tt.want) {
				t.Errorf("got %v, want %v", got, tt.want)
			}
		})
	}
}

func TestGlucose(t *testing.T) {
	adult := born(1961, 4, 12)
	for _, tt := range []struct {
		value float64
		when  string
		want  Level
	}{
		{2.9, Fasting, LevelUrgent}, {3.0, Fasting, LevelLow}, {3.8, Other, LevelLow}, {3.9, Fasting, LevelOK},
		{6.0, Fasting, LevelOK}, {6.1, Fasting, LevelRaised}, {6.9, Fasting, LevelRaised}, {7.0, Fasting, LevelHigh},
		{7.7, AfterMeal, LevelOK}, {7.8, AfterMeal, LevelRaised}, {11.0, AfterMeal, LevelRaised}, {11.1, AfterMeal, LevelHigh},
		{3.9, Other, LevelNone}, {11.0, Other, LevelNone}, {11.1, Other, LevelHigh},
	} {
		if got := Glucose(adult, now, tt.value, tt.when); got.Level != tt.want {
			t.Errorf("Glucose(%.1f, %s) = %s, want %s", tt.value, tt.when, got.Level, tt.want)
		}
	}
	if got := Glucose(Person{}, now, 20, Fasting); got.Level != LevelNone || got.Text == "" {
		t.Errorf("without a birth date: %+v", got)
	}
}

func TestAgeAtTheReading(t *testing.T) {
	person := born(2008, 12, 27)
	if !person.Assessed(now) {
		t.Error("the 18th birthday is already adult")
	}
	if person.Assessed(now.AddDate(0, 0, -1)) {
		t.Error("a reading of the day before is not assessed")
	}
}

func TestPulseAndBMI(t *testing.T) {
	adult := born(1961, 4, 12)
	for pulse, noted := range map[int]bool{59: true, 60: false, 100: false, 101: true} {
		if got := PulseNote(adult, now, pulse) != ""; got != noted {
			t.Errorf("PulseNote(%d) noted = %v, want %v", pulse, got, noted)
		}
	}
	for _, tt := range []struct {
		weight float64
		want   string
	}{{18.4, "Недостаточный вес"}, {18.5, "Нормальный вес"}, {24.9, "Нормальный вес"}, {25, "Избыточный вес"}, {29.9, "Избыточный вес"}, {30, "Ожирение"}} {
		if value, text := BMI(adult, now, tt.weight, 100); value != tt.weight || text != tt.want {
			t.Errorf("BMI(%.1f) = %.1f %q, want %q", tt.weight, value, text, tt.want)
		}
	}
}
