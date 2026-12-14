package food

import (
	"errors"
	"reflect"
	"testing"
	"time"
)

// TestCheckMealsDays covers the per-day schedule validation of DESIGN §2:
// exactly seven lists, only breakfast/lunch/dinner (snack is invalid in
// the plan prefs), duplicates normalized to canonical order, an empty day
// allowed.
func TestCheckMealsDays(t *testing.T) {
	full := []string{"breakfast", "lunch", "dinner"}
	cases := []struct {
		name string
		days [][]string
		want [][]string
		err  bool
	}{
		{name: "six lists", days: [][]string{full, full, full, full, full, full}, err: true},
		{name: "eight lists", days: [][]string{full, full, full, full, full, full, full, full}, err: true},
		{name: "no lists", days: nil, err: true},
		{name: "snack rejected", days: [][]string{{"snack"}, {}, {}, {}, {}, {}, {}}, err: true},
		{name: "unknown rejected", days: [][]string{{"brunch"}, {}, {}, {}, {}, {}, {}}, err: true},
		{
			name: "duplicates and order normalized",
			days: [][]string{{"dinner", "breakfast", "dinner", "lunch", "breakfast"}, {}, {}, {}, {}, {}, {}},
			want: [][]string{{"breakfast", "lunch", "dinner"}, {}, {}, {}, {}, {}, {}},
		},
		{
			name: "empty day off allowed",
			days: [][]string{full, full, full, full, full, {}, {}},
			want: [][]string{full, full, full, full, full, {}, {}},
		},
		{
			name: "nil day reads as empty",
			days: [][]string{full, nil, full, full, full, full, full},
			want: [][]string{full, {}, full, full, full, full, full},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := checkMealsDays(tc.days)
			if tc.err {
				var ve *ValidationError
				if !errors.As(err, &ve) {
					t.Fatalf("err = %v, want a ValidationError", err)
				}
				return
			}
			if err != nil {
				t.Fatalf("err = %v, want nil", err)
			}
			if !reflect.DeepEqual(got, tc.want) {
				t.Errorf("days = %v, want %v", got, tc.want)
			}
		})
	}
}

// TestMealsOfDayMapping checks the Monday..Sunday positional indexing:
// (weekday+6)%7 with Go's Sunday=0.
func TestMealsOfDayMapping(t *testing.T) {
	prefs := Prefs{Meals: Meals{Days: [][]string{
		{"breakfast"},                 // Monday
		{"lunch"},                     // Tuesday
		{"dinner"},                    // Wednesday
		{"breakfast", "dinner"},       // Thursday
		{"lunch", "dinner"},           // Friday
		{"breakfast", "lunch"},        // Saturday
		{},                            // Sunday: day off
	}}}
	// 2026-12-14 is a Monday.
	cases := []struct {
		offset int
		want   []string
	}{
		{0, []string{"breakfast"}},
		{1, []string{"lunch"}},
		{2, []string{"dinner"}},
		{3, []string{"breakfast", "dinner"}},
		{4, []string{"lunch", "dinner"}},
		{5, []string{"breakfast", "lunch"}},
		{6, []string{}},
	}
	monday := time.Date(2026, 12, 14, 0, 0, 0, 0, time.UTC)
	for _, tc := range cases {
		day := monday.AddDate(0, 0, tc.offset)
		if got := mealsOfDay(prefs, day); !reflect.DeepEqual(got, tc.want) {
			t.Errorf("%s (%s) = %v, want %v", day.Format("2006-01-02"), day.Weekday(), got, tc.want)
		}
	}
	// A missing schedule yields no meals instead of panicking.
	if got := mealsOfDay(Prefs{}, monday); len(got) != 0 {
		t.Errorf("empty prefs meals = %v, want none", got)
	}
}

// TestSuggestMealsDistinct checks the planner pool meals: distinct over
// all days, snack never included.
func TestSuggestMealsDistinct(t *testing.T) {
	prefs := Prefs{Meals: Meals{Days: [][]string{
		{"dinner"}, {"lunch"}, {"dinner", "breakfast"}, {}, {}, {"lunch"}, {},
	}}}
	if got, want := suggestMeals(prefs), []string{"dinner", "lunch", "breakfast"}; !reflect.DeepEqual(got, want) {
		t.Errorf("suggestMeals = %v, want %v", got, want)
	}
	withSnack := Prefs{Meals: Meals{Days: [][]string{{"snack", "dinner"}, {}, {}, {}, {}, {}, {}}}}
	if got, want := suggestMeals(withSnack), []string{"dinner"}; !reflect.DeepEqual(got, want) {
		t.Errorf("suggestMeals with a stored snack = %v, want %v", got, want)
	}
}

// TestDecodeMealsLegacy checks that a pre-00041 stored row still reads:
// weekday to Monday..Friday, weekend to Saturday/Sunday, snack dropped.
func TestDecodeMealsLegacy(t *testing.T) {
	m, err := decodeMeals([]byte(`{"weekday":["dinner","snack","breakfast"],"weekend":[]}`))
	if err != nil {
		t.Fatal(err)
	}
	want := [][]string{
		{"breakfast", "dinner"}, {"breakfast", "dinner"}, {"breakfast", "dinner"},
		{"breakfast", "dinner"}, {"breakfast", "dinner"}, {}, {},
	}
	if !reflect.DeepEqual(m.Days, want) {
		t.Errorf("legacy days = %v, want %v", m.Days, want)
	}
	m, err = decodeMeals([]byte(`{"days":[["lunch"],[],[],[],[],[],[]]}`))
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(m.Days[0], []string{"lunch"}) || !reflect.DeepEqual(m.Days[1], []string{}) {
		t.Errorf("days = %v", m.Days)
	}
}
