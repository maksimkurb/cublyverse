package suggest_test

import (
	"fmt"
	"math"
	"strings"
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

// TestPlanNeverPlacesUnscheduledSlots: with a per-day schedule (Wednesday
// lunch is off), no assignment — including cook-ahead leftovers, which
// probe future days — may land outside the scheduled slots.
func TestPlanNeverPlacesUnscheduledSlots(t *testing.T) {
	in := baseInput()
	mon := monday()
	in.Days = []suggest.MealDay{
		{Day: mon, Meals: []string{"lunch"}},
		{Day: mon.AddDate(0, 0, 1), Meals: []string{"lunch"}},
		{Day: mon.AddDate(0, 0, 2), Meals: []string{"dinner"}}, // Wednesday lunch off
		{Day: mon.AddDate(0, 0, 3), Meals: []string{"lunch"}},
		{Day: mon.AddDate(0, 0, 4), Meals: []string{"lunch"}},
		{Day: mon.AddDate(0, 0, 5), Meals: []string{"lunch"}},
		{Day: mon.AddDate(0, 0, 6), Meals: []string{"lunch"}},
	}
	out := suggest.Plan(in)
	scheduled := map[string]bool{}
	for _, d := range in.Days {
		for _, m := range d.Meals {
			scheduled[d.Day.Format("2006-01-02")+" "+m] = true
		}
	}
	cookAhead := false
	for _, s := range out.Slots {
		if s.RecipeID == "" {
			continue
		}
		if !scheduled[s.Day.Format("2006-01-02")+" "+s.Meal] {
			t.Errorf("assignment outside the schedule: %s %s leftover=%v", s.Day.Format("2006-01-02"), s.Meal, s.Leftover)
		}
		if s.Leftover {
			cookAhead = true
		}
	}
	if !cookAhead {
		t.Fatal("no cook-ahead leftover in the output, want the probe exercised")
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
		nil, nil, 0, "", in.Seed,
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

func TestAlternativesNCount(t *testing.T) {
	in := baseInput()
	alts := suggest.AlternativesN(
		in.Candidates, monday(), "dinner", in.WeekdayMaxMin,
		nil, map[string]bool{}, "",
		nil, nil, 0, "", in.Seed, 8,
	)
	if len(alts) != 8 {
		t.Fatalf("alternatives = %d, want 8", len(alts))
	}
	seenIDs := map[string]bool{}
	seenProteins := map[string]bool{}
	for i, a := range alts {
		if seenIDs[a.Candidate.ID] {
			t.Fatalf("candidate %q twice in alternatives", a.Candidate.ID)
		}
		seenIDs[a.Candidate.ID] = true
		// Different proteins come first: the head of the list never repeats
		// a protein before every protein was offered once.
		if i < 6 {
			if seenProteins[a.Candidate.Protein] {
				t.Fatalf("protein %q twice in the head of alternatives", a.Candidate.Protein)
			}
			seenProteins[a.Candidate.Protein] = true
		}
	}
}

func TestAlternativesExcludeStanding(t *testing.T) {
	in := baseInput()
	alts := suggest.Alternatives(
		in.Candidates, monday(), "dinner", in.WeekdayMaxMin,
		nil, map[string]bool{}, "g-main-pork",
		nil, nil, 0, "", in.Seed,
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
// sandwiches. Unknown cooking time reaches a breakfast only for favourites
// and known-liked dishes but still passes for other meals, and the
// breakfast limit (default 20) never relaxes.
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
		{"unknown-time breakfast dish is not suggested",
			"breakfast", func() suggest.Candidate {
				c := cand("omlet", "breakfast", "egg")
				c.Title = "Омлет с сыром"
				return c
			}(), 0, false},
		{"unknown-time favourite breakfast dish is suggested",
			"breakfast", func() suggest.Candidate {
				c := cand("omlet", "breakfast", "egg")
				c.Title = "Омлет с сыром"
				c.Favorite = true
				return c
			}(), 0, true},
		{"unknown-time known-liked breakfast dish is suggested",
			"breakfast", func() suggest.Candidate {
				c := cand("omlet", "breakfast", "egg")
				c.Title = "Омлет с сыром"
				c.Known = 1
				return c
			}(), 0, true},
		{"favourite does not rescue bake at breakfast",
			"breakfast", func() suggest.Candidate {
				c := cand("baguette", "bake", "none")
				c.Title = "Багет французский"
				c.Favorite = true
				return c
			}(), 0, false},
		{"favourite does not rescue a salad at lunch",
			"lunch", func() suggest.Candidate {
				c := cand("salad", "salad", "none")
				c.Title = "Винегрет"
				c.Favorite = true
				c.TotalMin = minutes(10)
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

// TestPlanBreakfastUnknownTimeReasons pins the explanation of a breakfast
// pick with unknown cooking time: only a favourite or a known-liked dish
// reaches the slot, and its reasons say why the unknown time passed.
func TestPlanBreakfastUnknownTimeReasons(t *testing.T) {
	cases := []struct {
		name string
		cand suggest.Candidate
		want string
	}{
		{"favourite", func() suggest.Candidate {
			c := cand("fav-omlet", "breakfast", "egg")
			c.Title = "Омлет с сыром"
			c.Favorite = true
			return c
		}(), "избранное блюдо без известного времени"},
		{"known liked", func() suggest.Candidate {
			c := cand("liked-omlet", "breakfast", "egg")
			c.Title = "Омлет с сыром"
			c.Known = 1
			return c
		}(), "любимое блюдо без известного времени"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			in := baseInput()
			in.Days = []suggest.MealDay{{Day: monday(), Meals: []string{"breakfast"}}}
			in.Candidates = []suggest.Candidate{tc.cand}
			slots := suggest.Plan(in).Slots
			if len(slots) != 1 || slots[0].RecipeID != tc.cand.ID {
				t.Fatalf("slots = %+v, want the %s dish placed", slots, tc.cand.ID)
			}
			found := false
			for _, r := range slots[0].Reasons {
				if r == tc.want {
					found = true
				}
			}
			if !found {
				t.Fatalf("reasons = %v, want %q explained", slots[0].Reasons, tc.want)
			}
			// The same explanation rides on the alternatives ranking.
			alts := suggest.Alternatives(in.Candidates, monday(), "breakfast", 20, nil, map[string]bool{}, "", nil, nil, 0, "", 7)
			if len(alts) != 1 || alts[0].Candidate.ID != tc.cand.ID {
				t.Fatalf("alternatives = %+v, want the %s dish", alts, tc.cand.ID)
			}
			found = false
			for _, r := range alts[0].Reasons {
				if r == tc.want {
					found = true
				}
			}
			if !found {
				t.Fatalf("alternative reasons = %v, want %q explained", alts[0].Reasons, tc.want)
			}
		})
	}
}

// TestRankCandidatesBreakfastUnknownTime pins the agent-batch ranking: a
// breakfast-only pool drops unknown-time dishes unless they are favourites
// or known-liked.
func TestRankCandidatesBreakfastUnknownTime(t *testing.T) {
	plain := cand("plain", "breakfast", "egg")
	plain.Title = "Омлет"
	fav := cand("fav", "breakfast", "egg")
	fav.Title = "Омлет домашний"
	fav.Favorite = true
	liked := cand("liked", "porridge", "none")
	liked.Known = 1
	known := cand("known", "porridge", "none")
	known.TotalMin = func() *int { v := 10; return &v }()
	got := suggest.RankCandidates([]suggest.Candidate{plain, fav, liked, known},
		monday(), []string{"breakfast"}, 20, nil, map[string]bool{}, nil, nil, 0, "", 7)
	ids := map[string]bool{}
	for _, c := range got {
		ids[c.ID] = true
	}
	if ids["plain"] {
		t.Fatalf("plain unknown-time dish ranked for breakfast: %v", ids)
	}
	for _, id := range []string{"fav", "liked", "known"} {
		if !ids[id] {
			t.Fatalf("%s dish missing from the breakfast ranking: %v", id, ids)
		}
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

// titled builds a candidate with an explicit title/rating/time for the
// weekly-balance tests.
func titled(id, title, dish string, rating float64, rubrics ...string) suggest.Candidate {
	c := cand(id, dish, "none")
	c.Title = title
	c.RatingBayes = rating
	c.Rubrics = rubrics
	min := 10
	c.TotalMin = &min
	return c
}

func placedByID(in suggest.Input) map[string]suggest.Candidate {
	byID := map[string]suggest.Candidate{}
	for _, c := range in.Candidates {
		byID[c.ID] = c
	}
	return byID
}

func TestIsDoughComponent(t *testing.T) {
	cases := []struct {
		title string
		want  bool
	}{
		{"Постное тесто для вареников и лапши", true},
		{"Заварное тесто на пельмени", true},
		{"Тонкое тесто для пиццы", true},
		{"Просто тесто", true},
		{"Тесто для пиццы на сковороде", true},
		{"Слоёное тесто", true},
		{"Тесто", true},
		{"Креветки под слоёным тестом", false},
		{"Жареное куриное филе с тестом", false},
		{"Мясной суп с тестом", false},
		{"Вареники с творогом", false},
		{"Пицца на тонком тесте", false},
	}
	for _, tc := range cases {
		if got := suggest.IsDoughComponent(tc.title); got != tc.want {
			t.Errorf("IsDoughComponent(%q) = %v, want %v", tc.title, got, tc.want)
		}
	}
}

func TestFamilyKeysCollideAcrossHeadPosition(t *testing.T) {
	a := titled("a", "Оладьи на пиве", "breakfast", 4.5, "Завтраки", "Оладьи")
	b := titled("b", "Кабачковые оладьи", "breakfast", 4.5, "Завтраки", "Овощные оладьи")
	keysA := map[string]bool{}
	for _, k := range suggest.FamilyKeys(a) {
		keysA[k] = true
	}
	shared := false
	for _, k := range suggest.FamilyKeys(b) {
		if keysA[k] {
			shared = true
		}
	}
	if !shared {
		t.Fatalf("оладьи variants share no family key: %v vs %v", suggest.FamilyKeys(a), suggest.FamilyKeys(b))
	}
	// Generic dish-type heads are not dish identities: two «Суп …» titles
	// must not collapse into one family.
	generic := titled("g", "Суп с фрикадельками", "soup", 4.5)
	if keys := suggest.FamilyKeys(generic); len(keys) != 0 {
		t.Fatalf("generic soup head yielded family keys: %v", keys)
	}
}

func TestIsFloury(t *testing.T) {
	cases := []struct {
		name string
		cand suggest.Candidate
		want bool
	}{
		{"rubric мучные блюда", titled("a", "Блины с творогом", "main", 4.5, "Горячие блюда", "Мучные блюда", "Блины"), true},
		{"head пельмени", titled("b", "Пельмени с говядиной", "main", 4.5), true},
		{"adjective then вареники", titled("c", "Ленивые вареники", "main", 4.5), true},
		{"head паста", titled("d", "Паста с курицей", "main", 4.5), true},
		{"leaf rubric пельмени", titled("e", "Кундюмы с грибами", "main", 4.5, "Горячие блюда", "Пельмени, манты, хинкали"), true},
		{"soup with noodles is a soup", titled("f", "Суп с лапшой", "soup", 4.5), false},
		{"plain main", titled("g", "Котлеты куриные", "main", 4.5, "Горячие блюда", "Котлеты"), false},
	}
	for _, tc := range cases {
		if got := suggest.IsFloury(tc.cand); got != tc.want {
			t.Errorf("%s: IsFloury(%q) = %v, want %v", tc.name, tc.cand.Title, got, tc.want)
		}
	}
}

func TestPlanDoughNeverAssignedAndLegitDishPlaced(t *testing.T) {
	dough := titled("dough", "Постное тесто для вареников и лапши", "main", 5.0,
		"Горячие блюда", "Мучные блюда", "Вареники")
	legit := titled("shrimp", "Креветки под слоёным тестом", "main", 4.0)
	in := baseInput()
	in.Days = []suggest.MealDay{{Day: monday(), Meals: []string{"dinner"}}}
	in.Candidates = []suggest.Candidate{dough, legit}
	got := filled(in)
	if got[monday().Format("2006-01-02")+" dinner"] != "shrimp" {
		t.Fatalf("dough component placed or legit dish missed: %v", got)
	}
	// Dough alone leaves the slot empty rather than filling it with a component.
	in.Candidates = []suggest.Candidate{dough}
	if slots := suggest.Plan(in).Slots; len(slots) != 1 || slots[0].RecipeID != "" {
		t.Fatalf("dough-only pool filled the slot: %+v", slots)
	}
	// Alternatives exclude dough too, but keep the legit dish.
	legit2 := titled("roast", "Жаркое с овощами", "main", 4.2)
	legit2.Protein = "beef"
	alts := suggest.Alternatives(
		[]suggest.Candidate{dough, legit, legit2}, monday(), "dinner", 45,
		nil, map[string]bool{}, "", nil, nil, 0, "", 7)
	for _, a := range alts {
		if a.Candidate.ID == "dough" {
			t.Fatalf("dough component offered as alternative")
		}
	}
}

func TestPlanBreakfastFamilyDiversity(t *testing.T) {
	var cands []suggest.Candidate
	oladya := []string{
		"Оладьи на кефире", "Кабачковые оладьи", "Оладьи на пиве",
		"Творожные оладьи", "Яблочные оладьи", "Оладьи с бананом",
	}
	for i, title := range oladya {
		cands = append(cands, titled(fmt.Sprintf("ol-%d", i), title, "breakfast", 4.9,
			"Завтраки", "Оладьи"))
	}
	others := []struct{ title, dish string }{
		{"Овсяная каша с ягодами", "porridge"},
		{"Сырники из творога", "breakfast"},
		{"Омлет с сыром и зеленью", "breakfast"},
		{"Блины на кефире", "breakfast"},
		{"Яичница с помидорами", "breakfast"},
		{"Сэндвич с яйцом", "snack"},
		{"Мюсли с йогуртом", "breakfast"},
	}
	for i, o := range others {
		cands = append(cands, titled(fmt.Sprintf("other-%d", i), o.title, o.dish, 4.2))
	}
	in := baseInput()
	in.Days = weekDays([]string{"breakfast"})
	in.Candidates = cands
	out := suggest.Plan(in)
	byID := placedByID(in)
	var oladyaCount, filledCount int
	for _, s := range out.Slots {
		if s.RecipeID == "" {
			t.Fatalf("breakfast slot left empty: %+v", s)
		}
		filledCount++
		if strings.Contains(strings.ToLower(byID[s.RecipeID].Title), "оладь") {
			oladyaCount++
		}
	}
	if filledCount != 7 {
		t.Fatalf("filled breakfasts = %d, want 7", filledCount)
	}
	if oladyaCount > 1 {
		t.Fatalf("оладьи family repeated in primary week: %d times", oladyaCount)
	}
}

func TestPlanBreakfastFillsFromSingleFamilyPool(t *testing.T) {
	var cands []suggest.Candidate
	for i := 0; i < 7; i++ {
		cands = append(cands, titled(fmt.Sprintf("ol-%d", i),
			fmt.Sprintf("Оладьи вариант %d", i+1), "breakfast", 4.9, "Завтраки", "Оладьи"))
	}
	in := baseInput()
	in.Days = weekDays([]string{"breakfast"})
	in.Candidates = cands
	for _, s := range suggest.Plan(in).Slots {
		if s.RecipeID == "" {
			t.Fatalf("single-family pool left a slot empty (caps must relax): %+v", s)
		}
	}
}

func TestPlanFavoriteExemptFromFamilyCap(t *testing.T) {
	favA := titled("fav-a", "Оладьи на кефире", "breakfast", 4.9, "Завтраки", "Оладьи")
	favA.Favorite = true
	favB := titled("fav-b", "Кабачковые оладьи", "breakfast", 4.8, "Завтраки", "Оладьи")
	favB.Favorite = true
	kasha := titled("kasha", "Овсяная каша", "porridge", 4.0)
	in := baseInput()
	in.Days = []suggest.MealDay{
		{Day: monday(), Meals: []string{"breakfast"}},
		{Day: monday().AddDate(0, 0, 1), Meals: []string{"breakfast"}},
	}
	in.Candidates = []suggest.Candidate{favA, favB, kasha}
	got := filled(in)
	// Day 2 must stay in the favourite оладьи family (the same favourite may
	// repeat under the pre-existing favourite bypass), not fall back to каша.
	day2 := got[monday().AddDate(0, 0, 1).Format("2006-01-02")+" breakfast"]
	if day2 != "fav-a" && day2 != "fav-b" {
		t.Fatalf("favourite оладьи blocked by family cap on day 2: %v", got)
	}
}

func TestPlanSameFamilyLunchBlocksDinner(t *testing.T) {
	varenikiA := titled("var-a", "Вареники с творогом", "main", 4.9,
		"Горячие блюда", "Мучные блюда", "Вареники")
	varenikiB := titled("var-b", "Ленивые вареники", "main", 4.8,
		"Горячие блюда", "Мучные блюда", "Вареники")
	roast := titled("roast", "Жаркое с овощами", "main", 4.0)
	in := baseInput()
	in.Days = []suggest.MealDay{{Day: monday(), Meals: []string{"lunch", "dinner"}}}
	in.Candidates = []suggest.Candidate{varenikiA, varenikiB, roast}
	got := filled(in)
	day := monday().Format("2006-01-02")
	if got[day+" lunch"] != "var-a" {
		t.Fatalf("lunch = %v, want var-a", got)
	}
	if got[day+" dinner"] == "var-b" || got[day+" dinner"] == "var-a" {
		t.Fatalf("dinner repeated вареники family in primary stage: %v", got)
	}
	if got[day+" dinner"] != "roast" {
		t.Fatalf("dinner = %v, want roast", got)
	}
}

func TestPlanFlourCapAndSoupPresence(t *testing.T) {
	var cands []suggest.Candidate
	floury := []string{
		"Пельмени с говядиной", "Вареники с картофелем",
		"Паста с курицей", "Пельмени домашние", "Вареники с вишней",
	}
	for i, title := range floury {
		cands = append(cands, titled(fmt.Sprintf("flour-%d", i), title, "main", 4.9))
	}
	mains := []string{
		"Котлеты куриные", "Жаркое с овощами", "Рагу с говядиной", "Курица в сметане",
		"Гуляш из говядины", "Плов с бараниной", "Бефстроганов с гречкой",
		"Тефтели в соусе", "Рыба запечённая с лимоном",
	}
	for i, title := range mains {
		c := titled(fmt.Sprintf("main-%d", i), title, "main", 4.4)
		c.DishType = "main"
		cands = append(cands, c)
	}
	soups := []string{"Борщ классический", "Щи из свежей капусты", "Солянка мясная", "Рассольник с перловкой"}
	for i, title := range soups {
		cands = append(cands, titled(fmt.Sprintf("soup-%d", i), title, "soup", 4.3))
	}
	in := baseInput()
	in.Days = weekDays([]string{"lunch", "dinner"})
	in.Candidates = cands
	out := suggest.Plan(in)
	byID := placedByID(in)
	flouryCooks, soupCooks := 0, 0
	seenCook := map[string]bool{}
	for _, s := range out.Slots {
		if s.RecipeID == "" {
			t.Fatalf("slot left empty: %+v", s)
		}
		if s.Leftover || seenCook[s.RecipeID] {
			continue
		}
		seenCook[s.RecipeID] = true
		c := byID[s.RecipeID]
		if (s.Meal == "lunch" || s.Meal == "dinner") && suggest.IsFloury(c) {
			flouryCooks++
		}
		if s.Meal == "lunch" && c.DishType == "soup" {
			soupCooks++
		}
	}
	if flouryCooks > 2 {
		t.Fatalf("floury lunch+dinner mains = %d, want at most 2 in primary week", flouryCooks)
	}
	if soupCooks < 2 {
		t.Fatalf("lunch soups = %d, want at least 2", soupCooks)
	}
}

func TestPlanSoupGuaranteeReplacesOnlyPlainLunch(t *testing.T) {
	// Soups rate far below mains, so the in-loop bonus alone cannot win a
	// lunch; the post-pass must still land two soups, and never by replacing
	// the favourite lunch.
	fav := titled("fav-main", "Котлеты домашние", "main", 5.0)
	fav.Favorite = true
	cands := []suggest.Candidate{fav}
	mains := []string{"Жаркое с овощами", "Рагу с говядиной", "Курица в сметане", "Гуляш из говядины"}
	for i, title := range mains {
		cands = append(cands, titled(fmt.Sprintf("main-%d", i), title, "main", 5.0))
	}
	soups := []string{"Борщ классический", "Щи из свежей капусты", "Солянка мясная"}
	for i, title := range soups {
		cands = append(cands, titled(fmt.Sprintf("soup-%d", i), title, "soup", 2.0))
	}
	in := baseInput()
	in.Days = weekDays([]string{"lunch"})
	in.Candidates = cands
	out := suggest.Plan(in)
	byID := placedByID(in)
	soupCooks := 0
	favKept := false
	for _, s := range out.Slots {
		if s.RecipeID == "fav-main" && !s.Leftover {
			favKept = true
		}
		if !s.Leftover && byID[s.RecipeID].DishType == "soup" {
			soupCooks++
		}
	}
	if soupCooks < 2 {
		t.Fatalf("lunch soups = %d, want at least 2 via post-pass", soupCooks)
	}
	if !favKept {
		t.Fatalf("favourite lunch was replaced by a soup: %+v", out.Slots)
	}
}

func fiberPtr(v float64) *float64 { return &v }

// TestFiberGoalBreakfast: with a daily fiber goal the high-fiber porridge
// beats the higher-rated оладьи; without a goal the rating decides.
func TestFiberGoalBreakfast(t *testing.T) {
	porridge := cand("porridge", "porridge", "none")
	porridge.Title = "Каша овсяная"
	porridge.RatingBayes = 4.0
	ten := 10
	porridge.TotalMin = &ten
	porridge.Fiber = fiberPtr(12)
	oladya := cand("oladya", "breakfast", "none")
	oladya.Title = "Оладьи на молоке"
	oladya.RatingBayes = 5.0
	oladya.TotalMin = &ten
	oladya.Fiber = fiberPtr(0.5)

	base := suggest.Input{
		Days:          []suggest.MealDay{{Day: monday(), Meals: []string{"breakfast"}}},
		Today:         monday(),
		Servings:      2,
		WeekdayMaxMin: 45, WeekendMaxMin: 90,
		Candidates: []suggest.Candidate{porridge, oladya},
		Seed:       7,
	}
	withGoal := base
	withGoal.FiberGoalG = 12
	out := suggest.Plan(withGoal)
	if len(out.Slots) != 1 || out.Slots[0].RecipeID != "porridge" {
		t.Fatalf("with goal slots = %+v, want the porridge", out.Slots)
	}
	found := false
	for _, r := range out.Slots[0].Reasons {
		if strings.Contains(r, "клетчатка 12 г") {
			found = true
		}
	}
	if !found {
		t.Fatalf("reasons = %v, want a клетчатка reason", out.Slots[0].Reasons)
	}

	without := suggest.Plan(base)
	if len(without.Slots) != 1 || without.Slots[0].RecipeID != "oladya" {
		t.Fatalf("without goal slots = %+v, want the higher-rated оладьи", without.Slots)
	}
}

// TestFiberGoalUnknownNoPenalty: a dish with unknown fiber scores no bonus
// but is not punished against a known low-fiber dish at equal rating.
func TestFiberGoalUnknownNoPenalty(t *testing.T) {
	known := cand("known", "porridge", "none")
	known.Title = "Каша гречневая"
	known.RatingBayes = 4.5
	ten := 10
	known.TotalMin = &ten
	known.Fiber = fiberPtr(0.5)
	unknown := cand("unknown", "breakfast", "none")
	unknown.Title = "Сырники"
	unknown.RatingBayes = 4.5
	unknown.TotalMin = &ten
	in := suggest.Input{
		Days:          []suggest.MealDay{{Day: monday(), Meals: []string{"breakfast"}}},
		Today:         monday(),
		Servings:      2,
		WeekdayMaxMin: 45, WeekendMaxMin: 90,
		Candidates: []suggest.Candidate{known, unknown},
		Seed:       7,
		FiberGoalG: 30,
	}
	alts := suggest.Alternatives(in.Candidates, monday(), "breakfast", 20, nil, map[string]bool{}, "", nil, nil, 30, "", 7)
	if len(alts) != 2 {
		t.Fatalf("alternatives = %+v, want both", alts)
	}
	// known earns 2*(0.5/30) ≈ 0.03 over unknown; nothing more.
	if alts[0].Score-alts[1].Score > 0.1 {
		t.Fatalf("unknown fiber penalised: scores %v vs %v", alts[0].Score, alts[1].Score)
	}
}

// TestBalanceProteinBreakfast: under the protein preset the high-protein
// dish beats the higher-rated one; without a preset the rating decides.
func TestBalanceProteinBreakfast(t *testing.T) {
	ten := 10
	rich := cand("rich", "porridge", "none")
	rich.Title = "Каша с орехами"
	rich.RatingBayes = 4.0
	rich.TotalMin = &ten
	rich.ProteinG = fiberPtr(40)
	plain := cand("plain", "breakfast", "none")
	plain.Title = "Оладьи на молоке"
	plain.RatingBayes = 5.0
	plain.TotalMin = &ten
	plain.ProteinG = fiberPtr(2)

	base := suggest.Input{
		Days:          []suggest.MealDay{{Day: monday(), Meals: []string{"breakfast"}}},
		Today:         monday(),
		Servings:      2,
		WeekdayMaxMin: 45, WeekendMaxMin: 90,
		Candidates: []suggest.Candidate{rich, plain},
		Seed:       7,
	}
	withPreset := base
	withPreset.Balance = suggest.BalanceProtein
	out := suggest.Plan(withPreset)
	if len(out.Slots) != 1 || out.Slots[0].RecipeID != "rich" {
		t.Fatalf("protein preset slots = %+v, want the high-protein dish", out.Slots)
	}
	found := false
	for _, r := range out.Slots[0].Reasons {
		if strings.Contains(r, "белок 40 г") {
			found = true
		}
	}
	if !found {
		t.Fatalf("reasons = %v, want a белок reason", out.Slots[0].Reasons)
	}
	if without := suggest.Plan(base); len(without.Slots) != 1 || without.Slots[0].RecipeID != "plain" {
		t.Fatalf("without preset slots = %+v, want the higher-rated dish", without.Slots)
	}
}

// TestBalanceLightBreakfast: under the light preset the calorie-heavy
// higher-rated dish loses to the lighter one; unknown kcal is not penalised.
func TestBalanceLightBreakfast(t *testing.T) {
	ten := 10
	heavy := cand("heavy", "porridge", "none")
	heavy.Title = "Каша на сливках"
	heavy.RatingBayes = 5.0
	heavy.TotalMin = &ten
	heavy.Kcal = fiberPtr(800)
	light := cand("light", "breakfast", "none")
	light.Title = "Овсянка на воде"
	light.RatingBayes = 4.0
	light.TotalMin = &ten
	light.Kcal = fiberPtr(300)

	base := suggest.Input{
		Days:          []suggest.MealDay{{Day: monday(), Meals: []string{"breakfast"}}},
		Today:         monday(),
		Servings:      2,
		WeekdayMaxMin: 45, WeekendMaxMin: 90,
		Candidates: []suggest.Candidate{heavy, light},
		Seed:       7,
	}
	withPreset := base
	withPreset.Balance = suggest.BalanceLight
	out := suggest.Plan(withPreset)
	if len(out.Slots) != 1 || out.Slots[0].RecipeID != "light" {
		t.Fatalf("light preset slots = %+v, want the lighter dish", out.Slots)
	}
	if without := suggest.Plan(base); len(without.Slots) != 1 || without.Slots[0].RecipeID != "heavy" {
		t.Fatalf("without preset slots = %+v, want the higher-rated dish", without.Slots)
	}

	// Unknown kcal scores like the plain run: no penalty against a known
	// light dish at equal rating.
	unknown := light
	unknown.ID, unknown.Group = "unknown", "g-unknown"
	unknown.Kcal = nil
	unknown.Title = "Сырники"
	alts := suggest.Alternatives([]suggest.Candidate{light, unknown}, monday(), "breakfast", 20, nil, map[string]bool{}, "", nil, nil, 0, suggest.BalanceLight, 7)
	if len(alts) != 2 {
		t.Fatalf("alternatives = %+v, want both", alts)
	}
	if math.Abs(alts[0].Score-alts[1].Score) > 0.7 {
		t.Fatalf("unknown kcal penalised: scores %v vs %v", alts[0].Score, alts[1].Score)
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

// TestPlanDinnerToLunch: with the pref on, a cooked dinner leaves one portion
// of leftovers for the next day's lunch, never across Monday, never over a
// lunch another cook-ahead already took.
func TestPlanDinnerToLunch(t *testing.T) {
	in := baseInput()
	in.DinnerToLunch = true
	out := suggest.Plan(in)

	carried := 0
	for _, s := range out.Slots {
		if !s.Leftover || s.CookMeal != "dinner" {
			continue
		}
		carried++
		if s.Meal != "lunch" {
			t.Errorf("dinner leftover on %s, want lunch", s.Meal)
		}
		if !s.Day.Equal(s.LeftoverOf.AddDate(0, 0, 1)) {
			t.Errorf("leftover day %v is not the day after its dinner %v", s.Day, s.LeftoverOf)
		}
		if s.Day.Weekday() == time.Monday {
			t.Errorf("leftover crossed into the next week: %v", s.Day)
		}
		if s.Servings != in.Servings {
			t.Errorf("leftover servings = %d, want %d", s.Servings, in.Servings)
		}
	}
	if carried == 0 {
		t.Fatal("no dinner leftovers with dinner_to_lunch on")
	}
	// Every dinner cook that has a carryover cooks the portions of two days.
	cooks := map[string]suggest.Assignment{}
	for _, s := range out.Slots {
		if !s.Leftover && s.Meal == "dinner" && s.Cook {
			cooks[s.Day.Format("2006-01-02")] = s
		}
	}
	for _, s := range out.Slots {
		if s.Leftover && s.CookMeal == "dinner" {
			c, ok := cooks[s.LeftoverOf.Format("2006-01-02")]
			if !ok || c.RecipeID != s.RecipeID || c.Servings != in.Servings*2 {
				t.Errorf("leftover %v has no matching dinner cook (%+v)", s.Day, c)
			}
		}
	}
	// One slot is never assigned twice.
	seen := map[string]bool{}
	for _, s := range out.Slots {
		k := s.Day.Format("2006-01-02") + " " + s.Meal
		if seen[k] {
			t.Errorf("slot %s assigned twice", k)
		}
		seen[k] = true
	}

	// Off by default.
	in.DinnerToLunch = false
	for _, s := range suggest.Plan(in).Slots {
		if s.Leftover && s.CookMeal == "dinner" {
			t.Fatal("dinner leftover with the pref off")
		}
	}
}
