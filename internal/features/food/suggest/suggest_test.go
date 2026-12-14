package suggest_test

import (
	"fmt"
	"testing"
	"time"

	"github.com/maksimkurb/cublyverse/internal/features/food/suggest"
)

func monday() time.Time { return time.Date(2026, 12, 14, 0, 0, 0, 0, time.UTC) }

func weekDays(meals []string) []suggest.MealDay {
	out := make([]suggest.MealDay, 0, 7)
	for i := 0; i < 7; i++ {
		out = append(out, suggest.MealDay{Day: monday().AddDate(0, 0, i), Meals: meals})
	}
	return out
}

func cand(id, dish, protein string) suggest.Candidate {
	return suggest.Candidate{
		ID: id, Group: "g-" + id, Title: "Блюдо " + id,
		DishType: dish, Protein: protein, Cuisine: "russian",
		RatingBayes: 4.5, Views: 100,
	}
}

func baseInput() suggest.Input {
	proteins := []string{"beef", "chicken", "pork", "fish", "legume", "none"}
	var cands []suggest.Candidate
	for i := 0; i < 12; i++ {
		c := cand(fmt.Sprintf("soup-%d", i), "soup", proteins[i%len(proteins)])
		c.RatingBayes = 4.0 + float64(i%5)*0.1
		c.Views = int64(100 + i)
		cands = append(cands, c)
	}
	for i := 0; i < 12; i++ {
		c := cand(fmt.Sprintf("main-%d", i), "main", proteins[(i+3)%len(proteins)])
		c.RatingBayes = 4.0 + float64(i%5)*0.1
		c.Views = int64(200 + i)
		cands = append(cands, c)
	}
	fish := cand("main-fish", "main", "fish")
	legume := cand("stew-legume", "stew", "legume")
	cands = append(cands, fish, legume)
	return suggest.Input{
		Days:          weekDays([]string{"lunch", "dinner"}),
		Today:         monday(),
		Servings:      2,
		WeekdayMaxMin: 45,
		WeekendMaxMin: 90,
		Candidates:    cands,
		Seed:          7,
	}
}

func filled(in suggest.Input) map[string]string {
	got := map[string]string{}
	for _, s := range suggest.Plan(in).Slots {
		if s.RecipeID != "" && !s.Leftover {
			got[s.Day.Format("2006-01-02")+" "+s.Meal] = s.RecipeID
		}
	}
	return got
}

func TestPlanFillsEverySlot(t *testing.T) {
	in := baseInput()
	out := suggest.Plan(in)
	seen := map[string]bool{}
	var mains, leftovers int
	for _, s := range out.Slots {
		key := s.Day.Format("2006-01-02") + " " + s.Meal
		if seen[key] {
			t.Fatalf("slot %s filled twice", key)
		}
		seen[key] = true
		if s.RecipeID == "" {
			t.Fatalf("slot %s left empty: %v", key, s.Reasons)
		}
		if s.Leftover {
			leftovers++
		} else {
			mains++
		}
	}
	if len(seen) != 14 {
		t.Fatalf("filled slots = %d, want 14", len(seen))
	}
	t.Logf("mains=%d leftovers=%d", mains, leftovers)
}

func TestPlanDeterministic(t *testing.T) {
	a, b := filled(baseInput()), filled(baseInput())
	for k, v := range a {
		if b[k] != v {
			t.Fatalf("same seed gave different weeks at %s: %q vs %q", k, v, b[k])
		}
	}
	in := baseInput()
	in.Seed = 8
	c := filled(in)
	same := true
	for k, v := range a {
		if c[k] != v {
			same = false
			break
		}
	}
	if same {
		t.Fatal("another seed gave the same week, want a different one")
	}
}

func TestPlanNoProteinTwiceInARow(t *testing.T) {
	in := baseInput()
	in.Candidates = []suggest.Candidate{
		cand("a-beef", "main", "beef"),
		cand("b-beef", "main", "beef"),
		cand("c-fish", "main", "fish"),
	}
	in.Days = weekDays([]string{"dinner"})
	out := suggest.Plan(in)
	prev := ""
	for _, s := range out.Slots {
		if s.RecipeID == "" || s.Leftover {
			continue
		}
		p := ""
		for _, c := range in.Candidates {
			if c.ID == s.RecipeID {
				p = c.Protein
			}
		}
		if p != "" && p != "none" && p == prev {
			t.Fatalf("protein %q twice in a row", p)
		}
		prev = p
	}
}

func TestPlanCookAhead(t *testing.T) {
	in := baseInput()
	in.Days = weekDays([]string{"lunch"})
	out := suggest.Plan(in)
	var cooks, leftovers int
	byDay := map[string]suggest.Assignment{}
	for _, s := range out.Slots {
		byDay[s.Day.Format("2006-01-02")] = s
		if s.Leftover {
			leftovers++
			if s.Servings != in.Servings {
				t.Errorf("leftover servings = %d, want %d", s.Servings, in.Servings)
			}
		}
		if s.Cook {
			cooks++
			if s.Servings != in.Servings*(1+2) && s.Servings < in.Servings*2 {
				t.Errorf("cook servings = %d, want %d or more", s.Servings, in.Servings*2)
			}
		}
	}
	if cooks == 0 || leftovers == 0 {
		t.Fatalf("want cook-ahead, got cooks=%d leftovers=%d", cooks, leftovers)
	}
	if leftovers > 2*cooks {
		t.Fatalf("leftovers=%d for cooks=%d, want at most two per cook", leftovers, cooks)
	}
	// Leftovers follow their cook and never cross into next Monday.
	mon := monday()
	seen := map[string]bool{}
	for _, s := range out.Slots {
		if !s.Leftover {
			continue
		}
		seen[s.Day.Format("2006-01-02")] = true
		if !s.LeftoverOf.Before(s.Day) {
			t.Errorf("leftover %v not after its cook %v", s.Day, s.LeftoverOf)
		}
		if s.Day.After(mon.AddDate(0, 0, 6)) {
			t.Errorf("leftover %v crossed the week", s.Day)
		}
	}
	if len(seen) != leftovers {
		t.Errorf("two leftovers share a day, want distinct days")
	}
}

func TestPlanFishAndLegumeFixup(t *testing.T) {
	in := baseInput()
	in.Candidates = []suggest.Candidate{
		cand("beef-1", "main", "beef"),
		cand("beef-2", "main", "beef"),
		cand("chicken-1", "main", "chicken"),
		cand("pork-1", "main", "pork"),
		cand("fish-1", "main", "fish"),
		cand("legume-1", "main", "legume"),
	}
	in.Days = weekDays([]string{"dinner"})
	got := filled(in)
	var fish, legume bool
	for _, id := range got {
		switch id {
		case "fish-1":
			fish = true
		case "legume-1":
			legume = true
		}
	}
	if !fish {
		t.Errorf("week has no fish: %v", got)
	}
	if !legume {
		t.Errorf("week has no legumes: %v", got)
	}
}

func TestPlanRepeatWindow(t *testing.T) {
	mk := func(recentDay time.Time) suggest.Input {
		in := baseInput()
		in.Days = []suggest.MealDay{{Day: monday(), Meals: []string{"dinner"}}}
		pork := cand("main-pork", "main", "pork")
		pork.RatingBayes = 5.0
		in.Candidates = []suggest.Candidate{pork}
		in.Recent = []suggest.Recent{{Group: "g-main-pork", Day: recentDay}}
		return in
	}
	// Yesterday's dish never returns, even in the narrowed window.
	got := suggest.Plan(mk(monday().AddDate(0, 0, -1))).Slots
	if len(got) != 1 || got[0].RecipeID != "" {
		t.Fatalf("yesterday's dish placed: %+v", got)
	}
	// A dish from 10 days ago returns in the narrowed window.
	got = suggest.Plan(mk(monday().AddDate(0, 0, -10))).Slots
	if len(got) != 1 || got[0].RecipeID != "main-pork" {
		t.Fatalf("dish from 10 days ago not placed in the narrowed window: %+v", got)
	}
}

func TestPlanFavoritesIgnoreRepeat(t *testing.T) {
	in := baseInput()
	in.Days = []suggest.MealDay{{Day: monday(), Meals: []string{"dinner"}}}
	in.Candidates = []suggest.Candidate{func() suggest.Candidate {
		c := cand("fav", "main", "beef")
		c.Favorite = true
		return c
	}()}
	in.Recent = []suggest.Recent{{Group: "g-fav", Day: monday().AddDate(0, 0, -1)}}
	got := filled(in)
	if got[monday().Format("2006-01-02")+" dinner"] != "fav" {
		t.Fatalf("favourite not placed despite the repeat: %v", got)
	}
}

func TestPlanTimeLimitAndRelax(t *testing.T) {
	in := baseInput()
	in.Days = []suggest.MealDay{{Day: monday(), Meals: []string{"dinner"}}}
	// A 90-minute dish fits neither the 45-minute limit nor the widened one
	// (+50% = 67): the slot stays empty with a reason.
	over := 90
	long := cand("long", "main", "beef")
	long.TotalMin = &over
	in.Candidates = []suggest.Candidate{long}
	got := suggest.Plan(in).Slots
	if len(got) != 1 || got[0].RecipeID != "" {
		t.Fatalf("90-minute dish placed in a 45-minute slot: %+v", got)
	}
	if len(got[0].Reasons) == 0 {
		t.Fatal("empty slot has no reason")
	}
	// A 60-minute dish fits the widened limit (+50% = 67).
	over2 := 60
	long2 := cand("long", "main", "beef")
	long2.TotalMin = &over2
	in.Candidates = []suggest.Candidate{long2}
	got = suggest.Plan(in).Slots
	if len(got) != 1 || got[0].RecipeID != "long" {
		t.Fatalf("60-minute dish not placed with the widened limit: %+v", got)
	}
	// Unknown time passes any limit.
	unknown := cand("unknown", "main", "beef")
	in.Candidates = []suggest.Candidate{unknown}
	got = suggest.Plan(in).Slots
	if len(got) != 1 || got[0].RecipeID != "unknown" {
		t.Fatalf("dish with unknown time not placed: %+v", got)
	}
}

func TestPlanPastDaysUntouched(t *testing.T) {
	in := baseInput()
	in.Today = monday().AddDate(0, 0, 3) // Thursday
	in.Seed = 7
	out := suggest.Plan(in)
	for _, s := range out.Slots {
		if s.Day.Before(in.Today) {
			t.Fatalf("past slot %v filled", s.Day)
		}
	}
	if len(out.Slots) == 0 {
		t.Fatal("no slots filled at all")
	}
}

func TestPlanEmptyModeKeepsPlanned(t *testing.T) {
	in := baseInput()
	in.Days = []suggest.MealDay{{Day: monday(), Meals: []string{"dinner"}}}
	in.Kept = []suggest.Kept{{
		Day: monday(), Meal: "dinner", Group: "g-kept", Protein: "beef",
		Status: "planned",
	}}
	in.ReplacePlanned = false
	out := suggest.Plan(in)
	if len(out.Slots) != 0 {
		t.Fatalf("mode empty touched a planned slot: %+v", out.Slots)
	}
	in.ReplacePlanned = true
	out = suggest.Plan(in)
	if len(out.Slots) != 1 || out.Slots[0].RecipeID == "" {
		t.Fatalf("mode all did not replace a planned slot: %+v", out.Slots)
	}
	if out.Slots[0].RecipeID == "kept" {
		t.Fatal("mode all kept the standing dish instead of replacing it")
	}
}

func TestPlanCookedSkippedUntouched(t *testing.T) {
	for _, status := range []string{"cooked", "skipped"} {
		in := baseInput()
		in.Days = []suggest.MealDay{{Day: monday(), Meals: []string{"dinner"}}}
		in.Kept = []suggest.Kept{{
			Day: monday(), Meal: "dinner", Group: "g-kept", Protein: "beef",
			Status: status,
		}}
		in.ReplacePlanned = true
		out := suggest.Plan(in)
		if len(out.Slots) != 0 {
			t.Fatalf("status %s touched: %+v", status, out.Slots)
		}
	}
}

func TestPlanLeftoverKeptWithPastCook(t *testing.T) {
	in := baseInput()
	in.Today = monday().AddDate(0, 0, 1) // Tuesday: Monday is past
	in.Days = []suggest.MealDay{
		{Day: monday(), Meals: []string{"lunch"}},
		{Day: monday().AddDate(0, 0, 1), Meals: []string{"lunch"}},
	}
	in.Kept = []suggest.Kept{
		{Day: monday(), Meal: "lunch", Group: "g-soup", Protein: "beef", Status: "planned"},
		{Day: monday().AddDate(0, 0, 1), Meal: "lunch", Group: "g-soup", Protein: "beef",
			Status: "planned", Leftover: true, CookDay: monday()},
	}
	in.ReplacePlanned = true
	out := suggest.Plan(in)
	if len(out.Slots) != 0 {
		t.Fatalf("leftover of a past cook touched: %+v", out.Slots)
	}
}

func TestPlanReasonsPresent(t *testing.T) {
	in := baseInput()
	out := suggest.Plan(in)
	for _, s := range out.Slots {
		if len(s.Reasons) == 0 || len(s.Reasons) > 2 {
			t.Fatalf("slot %v %s has %d reasons, want 1–2", s.Day, s.Meal, len(s.Reasons))
		}
	}
}

func TestPlanKnownAndPantryScoring(t *testing.T) {
	liked := cand("liked-soup", "soup", "beef")
	liked.Known = 1
	liked.RatingBayes = 3.0
	plain := cand("plain-soup", "soup", "beef")
	plain.RatingBayes = 4.9
	in := baseInput()
	in.Days = []suggest.MealDay{{Day: monday(), Meals: []string{"lunch"}}}
	in.Candidates = []suggest.Candidate{liked, plain}
	got := filled(in)
	if got[monday().Format("2006-01-02")+" lunch"] != "liked-soup" {
		t.Fatalf("liked dish did not beat a higher rating: %v", got)
	}

	withHome := cand("homely", "main", "pork")
	withHome.HaveShare = 1
	withHome.RatingBayes = 3.0
	lonely := cand("lonely", "main", "pork")
	lonely.RatingBayes = 5.0
	in.Candidates = []suggest.Candidate{withHome, lonely}
	in.Days = []suggest.MealDay{{Day: monday(), Meals: []string{"dinner"}}}
	got = filled(in)
	if got[monday().Format("2006-01-02")+" dinner"] != "homely" {
		t.Fatalf("pantry use did not win: %v", got)
	}
}

func TestPlanFreshUntilExpiry(t *testing.T) {
	tue := monday().AddDate(0, 0, 1)
	fresh := cand("fresh", "main", "pork")
	fresh.RatingBayes = 3.0
	fresh.FreshUntil = tue
	plain := cand("plain", "main", "beef")
	plain.RatingBayes = 4.5
	in := baseInput()
	in.Days = []suggest.MealDay{
		{Day: monday(), Meals: []string{"dinner"}},
		{Day: monday().AddDate(0, 0, 2), Meals: []string{"dinner"}},
	}
	in.Candidates = []suggest.Candidate{fresh, plain}
	out := suggest.Plan(in)
	if len(out.Slots) != 2 {
		t.Fatalf("slots = %+v", out.Slots)
	}
	// Monday is up to the best-before day: the fresh dish wins despite the
	// rating. Wednesday is past it: the rating wins.
	if out.Slots[0].RecipeID != "fresh" {
		t.Errorf("Monday = %q, want the fresh dish", out.Slots[0].RecipeID)
	}
	if out.Slots[1].RecipeID != "plain" {
		t.Errorf("Wednesday = %q, want the rated dish", out.Slots[1].RecipeID)
	}
}

func TestAlternativesDifferentProteins(t *testing.T) {
	in := baseInput()
	alts := suggest.Alternatives(
		in.Candidates, monday(), "dinner", in.WeekdayMaxMin,
		nil, map[string]bool{}, "",
		nil, nil, in.Seed,
	)
	if len(alts) != 3 {
		t.Fatalf("alternatives = %d, want 3", len(alts))
	}
	seen := map[string]bool{}
	for _, a := range alts {
		if a.Candidate.Protein != "" && a.Candidate.Protein != "none" {
			if seen[a.Candidate.Protein] {
				t.Fatalf("protein %q twice in alternatives", a.Candidate.Protein)
			}
			seen[a.Candidate.Protein] = true
		}
		if len(a.Reasons) == 0 || len(a.Reasons) > 2 {
			t.Fatalf("alternative %s has %d reasons, want 1–2", a.Candidate.ID, len(a.Reasons))
		}
	}
}

func TestAlternativesExcludeStanding(t *testing.T) {
	in := baseInput()
	alts := suggest.Alternatives(
		in.Candidates, monday(), "dinner", in.WeekdayMaxMin,
		nil, map[string]bool{}, "g-main-pork",
		nil, nil, in.Seed,
	)
	for _, a := range alts {
		if a.Candidate.Group == "g-main-pork" {
			t.Fatalf("standing dish offered as its own alternative")
		}
	}
}

// TestPlanMealPools pins the meal → dish-type pools: no выпечка at
// breakfast, no salads at lunch/dinner (a salad there is a snack, not a
// filling meal), and the snack dish type at breakfast narrowed to
// sandwiches. Unknown cooking time never reaches a breakfast but still
// passes for other meals, and the breakfast limit (default 20) never
// relaxes.
func TestPlanMealPools(t *testing.T) {
	minutes := func(n int) *int { return &n }
	cases := []struct {
		name       string
		meal       string
		cand       suggest.Candidate
		breakfast  int // BreakfastMaxMin of the input; 0 = default
		wantPlaced bool
	}{
		{"baguette bake is not a breakfast",
			"breakfast", func() suggest.Candidate {
				c := cand("baguette", "bake", "none")
				c.Title = "Багет французский"
				c.TotalMin = minutes(10)
				return c
			}(), 0, false},
		{"porridge within the default breakfast limit",
			"breakfast", func() suggest.Candidate {
				c := cand("porridge", "porridge", "none")
				c.Title = "Овсяная каша"
				c.TotalMin = minutes(15)
				return c
			}(), 0, true},
		{"porridge over the default breakfast limit does not relax in",
			"breakfast", func() suggest.Candidate {
				c := cand("porridge", "porridge", "none")
				c.Title = "Овсяная каша"
				c.TotalMin = minutes(25)
				return c
			}(), 0, false},
		{"custom breakfast limit admits the dish",
			"breakfast", func() suggest.Candidate {
				c := cand("porridge", "porridge", "none")
				c.Title = "Овсяная каша"
				c.TotalMin = minutes(25)
				return c
			}(), 30, true},
		{"unknown-time breakfast dish is never suggested",
			"breakfast", func() suggest.Candidate {
				c := cand("omlet", "breakfast", "egg")
				c.Title = "Омлет с сыром"
				return c
			}(), 0, false},
		{"unknown-time dish still passes at lunch",
			"lunch", func() suggest.Candidate {
				c := cand("main", "main", "beef")
				c.Title = "Жаркое"
				return c
			}(), 0, true},
		{"sandwich by title at breakfast",
			"breakfast", func() suggest.Candidate {
				c := cand("sandwich", "snack", "none")
				c.Title = "Бутерброды с сыром и помидором"
				c.TotalMin = minutes(10)
				return c
			}(), 0, true},
		{"sandwich by rubric at breakfast",
			"breakfast", func() suggest.Candidate {
				c := cand("toast", "snack", "none")
				c.Title = "Запечённый батон с сыром и чесноком"
				c.Rubrics = []string{"Закуски", "Бутерброды"}
				c.TotalMin = minutes(15)
				return c
			}(), 0, true},
		{"non-sandwich snack is not a breakfast",
			"breakfast", func() suggest.Candidate {
				c := cand("carrot", "snack", "none")
				c.Title = "Морковь по-корейски"
				c.TotalMin = minutes(10)
				return c
			}(), 0, false},
		{"salad is not a lunch",
			"lunch", func() suggest.Candidate {
				c := cand("salad", "salad", "none")
				c.Title = "Морковь по-корейски"
				c.TotalMin = minutes(10)
				return c
			}(), 0, false},
		{"salad is not a dinner",
			"dinner", func() suggest.Candidate {
				c := cand("salad", "salad", "none")
				c.Title = "Винегрет"
				c.TotalMin = minutes(10)
				return c
			}(), 0, false},
		{"salad is a snack",
			"snack", func() suggest.Candidate {
				c := cand("salad", "salad", "none")
				c.Title = "Винегрет"
				c.TotalMin = minutes(10)
				return c
			}(), 0, true},
		{"bake is a snack",
			"snack", func() suggest.Candidate {
				c := cand("baguette", "bake", "none")
				c.Title = "Багет французский"
				c.TotalMin = minutes(10)
				return c
			}(), 0, true},
		{"soup is a lunch",
			"lunch", func() suggest.Candidate {
				c := cand("soup", "soup", "beef")
				c.Title = "Борщ"
				c.TotalMin = minutes(40)
				return c
			}(), 0, true},
		{"stew is a dinner",
			"dinner", func() suggest.Candidate {
				c := cand("stew", "stew", "beef")
				c.Title = "Рагу с овощами"
				c.TotalMin = minutes(40)
				return c
			}(), 0, true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			in := baseInput()
			in.Days = []suggest.MealDay{{Day: monday(), Meals: []string{tc.meal}}}
			in.BreakfastMaxMin = tc.breakfast
			in.Candidates = []suggest.Candidate{tc.cand}
			slots := suggest.Plan(in).Slots
			var slot *suggest.Assignment
			for i := range slots {
				if slots[i].Day.Equal(monday()) && slots[i].Meal == tc.meal && !slots[i].Leftover {
					slot = &slots[i]
				}
			}
			if slot == nil {
				t.Fatalf("slots = %+v, want the %s slot", slots, tc.meal)
			}
			placed := slot.RecipeID == tc.cand.ID
			if placed != tc.wantPlaced {
				t.Fatalf("placed = %v (%+v), want %v", placed, *slot, tc.wantPlaced)
			}
		})
	}
}

func TestIsSandwich(t *testing.T) {
	cases := []struct {
		name    string
		title   string
		rubrics []string
		want    bool
	}{
		{"buterbrod", "Бутерброд с колбасой", nil, true},
		{"buterbrody plural", "Горячие бутерброды с сыром", nil, true},
		{"sendvich", "Сэндвич с яйцом и беконом", nil, true},
		{"brusketta", "Брускетта с томатами", nil, true},
		{"kanape", "Канапе с красной икрой", nil, true},
		{"rubric only", "Запечённый батон с чесноком", []string{"Закуски", "Бутерброды"}, true},
		{"plain snack", "Морковь по-корейски", []string{"Закуски"}, false},
		{"snack without rubrics", "Кабачковая икра", nil, false},
		{"uppercase", "БУТЕРБРОДЫ С СЫРОМ", nil, true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := suggest.IsSandwich(tc.title, tc.rubrics); got != tc.want {
				t.Fatalf("IsSandwich(%q, %v) = %v, want %v", tc.title, tc.rubrics, got, tc.want)
			}
		})
	}
}

func TestLeftoverTargetsStopAtMonday(t *testing.T) {
	sun := monday().AddDate(0, 0, 6)
	var got []time.Time
	_ = got
	in := baseInput()
	in.Days = []suggest.MealDay{{Day: sun, Meals: []string{"lunch"}}}
	out := suggest.Plan(in)
	for _, s := range out.Slots {
		if s.Leftover {
			t.Fatalf("Sunday cook placed leftovers across the week: %+v", s)
		}
	}
}
