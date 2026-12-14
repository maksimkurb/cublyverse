package food_test

import (
	"context"
	"errors"
	"slices"
	"sync"
	"testing"

	"github.com/maksimkurb/cublyverse/internal/features/food"
	"github.com/maksimkurb/cublyverse/internal/workspace"
)

// recorder is a Notifier that remembers what it was told.
type recorder struct {
	mu    sync.Mutex
	kinds []string
}

func (r *recorder) Notify(_ context.Context, _, kind string) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.kinds = append(r.kinds, kind)
	return nil
}

func (r *recorder) count() int {
	r.mu.Lock()
	defer r.mu.Unlock()
	return len(r.kinds)
}

func strs(v ...string) *[]string { return &v }
func ptr[T any](v T) *T          { return &v }

// prefsFixture is a food space of two members with the reference rows seeded.
type prefsFixture struct {
	*env
	svc      *food.Service
	notifier *recorder
	owner    string
	friend   string
	space    string
}

func newPrefsFixture(t *testing.T) *prefsFixture {
	t.Helper()
	e := newEnv(t)
	e.seedReference(t)
	e.exec(t, `INSERT INTO food_equipment (code, name, sort) VALUES ('stove', 'Плита', 1), ('oven', 'Духовка', 2), ('blender', 'Блендер', 3), ('mixer', 'Миксер', 4), ('grill', 'Гриль', 5)`)
	e.exec(t, `INSERT INTO food_cuisines (code, name, familiar) VALUES ('other', 'Другая', false) ON CONFLICT DO NOTHING`)
	rec := &recorder{}
	f := &prefsFixture{env: e, notifier: rec}
	f.svc = food.New(e.st, e.workspaces, food.WithNotifier(rec))
	f.owner = e.user(t, "owner")
	f.friend = e.user(t, "friend")
	space, err := e.workspaces.Create(context.Background(), f.owner, workspace.AppFood, "Семья")
	if err != nil {
		t.Fatal(err)
	}
	f.space = space.ID
	if err := e.workspaces.AddMember(context.Background(), f.owner, f.space, f.friend); err != nil {
		t.Fatal(err)
	}
	return f
}

func (f *prefsFixture) ingredient(t *testing.T, name, status string) string {
	t.Helper()
	var id string
	if err := f.st.Pool().QueryRow(context.Background(),
		`INSERT INTO food_ingredients (name, status) VALUES ($1, $2) RETURNING id::text`, name, status).Scan(&id); err != nil {
		t.Fatalf("insert ingredient: %v", err)
	}
	return id
}

func isValidation(err error) bool {
	var v *food.ValidationError
	return errors.As(err, &v)
}

func TestUpdatePrefsPatchesFieldwise(t *testing.T) {
	f := newPrefsFixture(t)
	ctx := context.Background()

	// The first write creates the row with the defaults; untouched fields keep them.
	prefs, err := f.svc.UpdatePrefs(ctx, f.owner, f.space, food.PrefsPatch{WeekdayMaxMin: ptr(30)})
	if err != nil {
		t.Fatalf("UpdatePrefs: %v", err)
	}
	if prefs.WeekdayMaxMin != 30 || prefs.WeekendMaxMin != 90 || prefs.BreakfastMaxMin != 20 || prefs.Timezone != "Europe/Moscow" ||
		!slices.Equal(prefs.Equipment, []string{"stove", "oven", "blender", "mixer"}) || prefs.OnboardedAt != nil {
		t.Fatalf("prefs = %+v, want only weekday_max_min changed", prefs)
	}
	if prefs.Servings != 2 || !prefs.ServingsAuto {
		t.Errorf("servings = %d (auto %v), want 2 (auto)", prefs.Servings, prefs.ServingsAuto)
	}

	// Two patches of different fields do not overwrite each other, whoever sends them.
	if _, err = f.svc.UpdatePrefs(ctx, f.friend, f.space, food.PrefsPatch{Timezone: ptr("Asia/Almaty")}); err != nil {
		t.Fatal(err)
	}
	weekDays := [][]string{{"lunch"}, {"lunch"}, {"lunch"}, {"lunch"}, {"lunch"}, {"breakfast", "dinner"}, {"breakfast", "dinner"}}
	if _, err = f.svc.UpdatePrefs(ctx, f.owner, f.space, food.PrefsPatch{
		Equipment: strs("stove", "grill", "stove"),
		Meals:     &food.MealsPatch{Days: &weekDays},
	}); err != nil {
		t.Fatal(err)
	}
	if prefs, err = f.svc.Prefs(ctx, f.owner, f.space); err != nil {
		t.Fatal(err)
	}
	if prefs.WeekdayMaxMin != 30 || prefs.Timezone != "Asia/Almaty" || !slices.Equal(prefs.Equipment, []string{"stove", "grill"}) {
		t.Errorf("prefs = %+v, want all three earlier patches kept", prefs)
	}
	if len(prefs.Meals.Days) != 7 || !slices.Equal(prefs.Meals.Days[0], []string{"lunch"}) || !slices.Equal(prefs.Meals.Days[5], []string{"breakfast", "dinner"}) || !slices.Equal(prefs.Meals.Days[6], []string{"breakfast", "dinner"}) {
		t.Errorf("meals = %+v, want the per-day schedule saved", prefs.Meals)
	}
	// A later meals patch replaces the whole schedule; other fields stay.
	lunchDays := [][]string{{"lunch"}, {"lunch"}, {"lunch"}, {"lunch"}, {"lunch"}, {"lunch"}, {"lunch"}}
	if prefs, err = f.svc.UpdatePrefs(ctx, f.owner, f.space, food.PrefsPatch{Meals: &food.MealsPatch{Days: &lunchDays}}); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(prefs.Meals.Days[5], []string{"lunch"}) || prefs.WeekdayMaxMin != 30 {
		t.Errorf("meals = %+v, want the whole schedule replaced", prefs.Meals)
	}

	// The same field: the last write wins.
	for _, n := range []int{5, 6} {
		if prefs, err = f.svc.UpdatePrefs(ctx, f.owner, f.space, food.PrefsPatch{Servings: ptr(n)}); err != nil {
			t.Fatal(err)
		}
	}
	if prefs.Servings != 6 || prefs.ServingsAuto {
		t.Errorf("servings = %d (auto %v), want 6 fixed", prefs.Servings, prefs.ServingsAuto)
	}
	if prefs, err = f.svc.UpdatePrefs(ctx, f.owner, f.space, food.PrefsPatch{ServingsAuto: true}); err != nil || prefs.Servings != 2 || !prefs.ServingsAuto {
		t.Errorf("after servings_auto: %+v (%v), want 2 (auto)", prefs, err)
	}
}

func TestUpdatePrefsConcurrentPatchesKeepEveryField(t *testing.T) {
	f := newPrefsFixture(t)
	ctx := context.Background()
	patches := []food.PrefsPatch{
		{WeekdayMaxMin: ptr(20)},
		{WeekendMaxMin: ptr(120)},
		{BreakfastMaxMin: ptr(15)},
		{Timezone: ptr("Europe/Berlin")},
		{Servings: ptr(4)},
		{Equipment: strs("stove")},
		{AisleOrder: strs("dairy", "produce")},
	}
	var wg sync.WaitGroup
	for _, p := range patches {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if _, err := f.svc.UpdatePrefs(ctx, f.owner, f.space, p); err != nil {
				t.Errorf("UpdatePrefs: %v", err)
			}
		}()
	}
	wg.Wait()
	prefs, err := f.svc.Prefs(ctx, f.owner, f.space)
	if err != nil {
		t.Fatal(err)
	}
	if prefs.WeekdayMaxMin != 20 || prefs.WeekendMaxMin != 120 || prefs.BreakfastMaxMin != 15 || prefs.Timezone != "Europe/Berlin" || prefs.Servings != 4 ||
		!slices.Equal(prefs.Equipment, []string{"stove"}) || !slices.Equal(prefs.AisleOrder, []string{"dairy", "produce"}) {
		t.Errorf("prefs = %+v, a concurrent patch was lost", prefs)
	}
}

func TestUpdatePrefsValidatesCodes(t *testing.T) {
	f := newPrefsFixture(t)
	ctx := context.Background()
	bad := map[string]food.PrefsPatch{
		"unknown equipment":    {Equipment: strs("stove", "laser")},
		"unknown cuisine":      {CuisinesPrefer: strs("martian")},
		"neutral in prefer":    {CuisinesPrefer: strs("other")},
		"neutral in avoid":     {CuisinesAvoid: strs("other")},
		"unknown aisle":        {AisleOrder: strs("nowhere")},
		"unknown meal":         {Meals: &food.MealsPatch{Days: &[][]string{{"brunch"}, {}, {}, {}, {}, {}, {}}}},
		"snack in schedule":    {Meals: &food.MealsPatch{Days: &[][]string{{"snack"}, {}, {}, {}, {}, {}, {}}}},
		"six day lists":        {Meals: &food.MealsPatch{Days: &[][]string{{}, {}, {}, {}, {}, {}}}},
		"eight day lists":      {Meals: &food.MealsPatch{Days: &[][]string{{}, {}, {}, {}, {}, {}, {}, {}}}},
		"unknown time zone":    {Timezone: ptr("Mars/Base")},
		"empty time zone":      {Timezone: ptr("")},
		"zero servings":        {Servings: ptr(0)},
		"huge servings":        {Servings: ptr(1000)},
		"zero limit":           {WeekdayMaxMin: ptr(0)},
		"zero breakfast limit": {BreakfastMaxMin: ptr(0)},
		"servings both ways":   {Servings: ptr(3), ServingsAuto: true},
		"zero fiber goal":      {FiberGoalG: ptr(0)},
		"huge fiber goal":      {FiberGoalG: ptr(201)},
		"fiber both ways":      {FiberGoalG: ptr(10), FiberGoalClear: true},
		"prefer and avoid":     {CuisinesPrefer: strs("russian"), CuisinesAvoid: strs("russian")},
	}
	for name, patch := range bad {
		before := f.notifier.count()
		if _, err := f.svc.UpdatePrefs(ctx, f.owner, f.space, patch); !isValidation(err) {
			t.Errorf("%s: err = %v, want a ValidationError", name, err)
		}
		if f.notifier.count() != before {
			t.Errorf("%s: a refused change was announced", name)
		}
	}
	if n := f.count(t, "food_prefs"); n != 0 {
		t.Errorf("food_prefs has %d rows after refused patches, want none", n)
	}
}

func TestUpdatePrefsFiberGoal(t *testing.T) {
	f := newPrefsFixture(t)
	ctx := context.Background()
	prefs, err := f.svc.Prefs(ctx, f.owner, f.space)
	if err != nil {
		t.Fatal(err)
	}
	if prefs.FiberGoalG != nil {
		t.Fatalf("default fiber goal = %v, want nil (no goal)", *prefs.FiberGoalG)
	}
	prefs, err = f.svc.UpdatePrefs(ctx, f.owner, f.space, food.PrefsPatch{FiberGoalG: ptr(25)})
	if err != nil {
		t.Fatal(err)
	}
	if prefs.FiberGoalG == nil || *prefs.FiberGoalG != 25 {
		t.Fatalf("fiber goal = %v, want 25", prefs.FiberGoalG)
	}
	// An unrelated patch keeps the goal.
	prefs, err = f.svc.UpdatePrefs(ctx, f.owner, f.space, food.PrefsPatch{WeekdayMaxMin: ptr(30)})
	if err != nil {
		t.Fatal(err)
	}
	if prefs.FiberGoalG == nil || *prefs.FiberGoalG != 25 {
		t.Fatalf("fiber goal after unrelated patch = %v, want 25", prefs.FiberGoalG)
	}
	prefs, err = f.svc.UpdatePrefs(ctx, f.owner, f.space, food.PrefsPatch{FiberGoalClear: true})
	if err != nil {
		t.Fatal(err)
	}
	if prefs.FiberGoalG != nil {
		t.Fatalf("fiber goal after clear = %v, want nil", *prefs.FiberGoalG)
	}
}

func TestUpdatePrefsCuisinesExcludeEachOther(t *testing.T) {
	f := newPrefsFixture(t)
	ctx := context.Background()
	f.exec(t, `INSERT INTO food_cuisines (code, name, familiar) VALUES ('italian', 'Итальянская', true)`)

	// Avoiding a familiar cuisine takes it out of the default "prefer" list.
	prefs, err := f.svc.UpdatePrefs(ctx, f.owner, f.space, food.PrefsPatch{CuisinesAvoid: strs("russian")})
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(prefs.CuisinesAvoid, []string{"russian"}) || !slices.Equal(prefs.CuisinesPrefer, []string{"italian", "kazakh"}) {
		t.Errorf("avoid = %v, prefer = %v", prefs.CuisinesAvoid, prefs.CuisinesPrefer)
	}
	// Preferring it again takes it out of "avoid".
	if prefs, err = f.svc.UpdatePrefs(ctx, f.owner, f.space, food.PrefsPatch{CuisinesPrefer: strs("russian", "asian")}); err != nil {
		t.Fatal(err)
	}
	if len(prefs.CuisinesAvoid) != 0 || !slices.Equal(prefs.CuisinesPrefer, []string{"russian", "asian"}) {
		t.Errorf("avoid = %v, prefer = %v", prefs.CuisinesAvoid, prefs.CuisinesPrefer)
	}
}

func TestUpdatePrefsOnboardedAtIsSetOnce(t *testing.T) {
	f := newPrefsFixture(t)
	ctx := context.Background()
	first, err := f.svc.UpdatePrefs(ctx, f.owner, f.space, food.PrefsPatch{Onboarded: true})
	if err != nil || first.OnboardedAt == nil {
		t.Fatalf("after the questionnaire: %+v (%v), want onboarded_at set", first, err)
	}
	// The personal part is separate: it is still open.
	if mine, err := f.svc.MemberPrefs(ctx, f.owner, f.space); err != nil || mine.OnboardedAt != nil {
		t.Errorf("member onboarded_at = %v (%v), want nil", mine.OnboardedAt, err)
	}
	second, err := f.svc.UpdatePrefs(ctx, f.friend, f.space, food.PrefsPatch{Onboarded: true, WeekdayMaxMin: ptr(20)})
	if err != nil || !second.OnboardedAt.Equal(*first.OnboardedAt) {
		t.Errorf("onboarded_at moved from %v to %v (%v)", first.OnboardedAt, second.OnboardedAt, err)
	}
}

func TestUpdateMemberPrefs(t *testing.T) {
	f := newPrefsFixture(t)
	ctx := context.Background()
	milk := f.ingredient(t, "молоко", "approved")
	nuts := f.ingredient(t, "орехи", "approved")
	draft := f.ingredient(t, "нечто", "draft")

	mine, err := f.svc.UpdateMemberPrefs(ctx, f.friend, f.space, food.MemberPrefsPatch{
		Allergens:        strs("milk", "nuts", "milk"),
		NeverIngredients: strs(milk, milk),
	})
	if err != nil {
		t.Fatalf("UpdateMemberPrefs: %v", err)
	}
	if !slices.Equal(mine.Allergens, []string{"milk", "nuts"}) || !slices.Equal(mine.NeverIngredients, []string{milk}) || mine.Notify.Weekly {
		t.Fatalf("prefs = %+v", mine)
	}
	// Other fields stay when one is patched; notify sub-fields merge.
	mine, err = f.svc.UpdateMemberPrefs(ctx, f.friend, f.space, food.MemberPrefsPatch{
		DislikeIngredients: strs(nuts),
		Notify:             &food.NotifyPatch{Weekly: ptr(true), WeeklyAt: ptr("sat 10:30")},
		Onboarded:          true,
	})
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(mine.Allergens, []string{"milk", "nuts"}) || !slices.Equal(mine.NeverIngredients, []string{milk}) ||
		!slices.Equal(mine.DislikeIngredients, []string{nuts}) || mine.OnboardedAt == nil {
		t.Errorf("prefs = %+v, want the first patch kept", mine)
	}
	if want := (food.Notify{Weekly: true, WeeklyAt: "sat 10:30", Morning: false, MorningAt: "08:00"}); mine.Notify != want {
		t.Errorf("notify = %+v, want %+v", mine.Notify, want)
	}
	if mine, err = f.svc.UpdateMemberPrefs(ctx, f.friend, f.space, food.MemberPrefsPatch{Notify: &food.NotifyPatch{Morning: ptr(true), MorningAt: ptr("07:15")}}); err != nil ||
		!mine.Notify.Weekly || !mine.Notify.Morning || mine.Notify.MorningAt != "07:15" || mine.Notify.WeeklyAt != "sat 10:30" {
		t.Errorf("notify = %+v (%v), want both kinds on", mine.Notify, err)
	}
	// An empty list clears a field.
	if mine, err = f.svc.UpdateMemberPrefs(ctx, f.friend, f.space, food.MemberPrefsPatch{Allergens: strs()}); err != nil || len(mine.Allergens) != 0 {
		t.Errorf("allergens = %v (%v), want cleared", mine.Allergens, err)
	}

	bad := map[string]food.MemberPrefsPatch{
		"unknown allergen":     {Allergens: strs("dust")},
		"unknown ingredient":   {NeverIngredients: strs("5b1f9d9e-0000-4000-8000-000000000000")},
		"not an id":            {DislikeIngredients: strs("milk")},
		"draft ingredient":     {NeverIngredients: strs(draft)},
		"bad weekly time":      {Notify: &food.NotifyPatch{WeeklyAt: ptr("18:00")}},
		"bad weekly day":       {Notify: &food.NotifyPatch{WeeklyAt: ptr("xyz 18:00")}},
		"bad morning time":     {Notify: &food.NotifyPatch{MorningAt: ptr("25:00")}},
		"morning with weekday": {Notify: &food.NotifyPatch{MorningAt: ptr("sun 08:00")}},
	}
	for name, patch := range bad {
		if _, err := f.svc.UpdateMemberPrefs(ctx, f.friend, f.space, patch); !isValidation(err) {
			t.Errorf("%s: err = %v, want a ValidationError", name, err)
		}
	}
}

func TestMemberPrefsAreOnlyTheCallers(t *testing.T) {
	f := newPrefsFixture(t)
	ctx := context.Background()
	if _, err := f.svc.UpdateMemberPrefs(ctx, f.friend, f.space, food.MemberPrefsPatch{Allergens: strs("fish")}); err != nil {
		t.Fatal(err)
	}
	// The service has no method that names another member: a patch always lands
	// on the caller's row.
	if _, err := f.svc.UpdateMemberPrefs(ctx, f.owner, f.space, food.MemberPrefsPatch{Allergens: strs("soy")}); err != nil {
		t.Fatal(err)
	}
	friend, _ := f.svc.MemberPrefs(ctx, f.friend, f.space)
	owner, _ := f.svc.MemberPrefs(ctx, f.owner, f.space)
	if !slices.Equal(friend.Allergens, []string{"fish"}) || !slices.Equal(owner.Allergens, []string{"soy"}) {
		t.Errorf("friend = %v, owner = %v, want each their own", friend.Allergens, owner.Allergens)
	}
}

func TestNotesAreListedAndDeleted(t *testing.T) {
	f := newPrefsFixture(t)
	ctx := context.Background()
	f.exec(t, `INSERT INTO food_member_prefs (workspace_id, user_id, notes) VALUES
		($1, $2, '[{"id":"n1","text":"без лука","tags":[],"source":"voice","at":"2026-12-13"},{"id":"n2","text":"жирно","recipe_id":"r","tags":["fatty"],"source":"ui","at":"2026-12-13"}]')`,
		f.space, f.friend)
	f.exec(t, `INSERT INTO food_member_prefs (workspace_id, user_id, notes) VALUES
		($1, $2, '[{"id":"n9","text":"чужая","tags":[],"source":"ui","at":"2026-12-13"}]')`, f.space, f.owner)

	mine, err := f.svc.MemberPrefs(ctx, f.friend, f.space)
	if err != nil || len(mine.Notes) != 2 || mine.Notes[0].Text != "без лука" || mine.Notes[1].Tags[0] != "fatty" {
		t.Fatalf("notes = %+v (%v)", mine.Notes, err)
	}
	before := f.notifier.count()
	if err := f.svc.DeleteNote(ctx, f.friend, f.space, "n1"); err != nil {
		t.Fatalf("DeleteNote: %v", err)
	}
	if f.notifier.count() != before+1 {
		t.Error("deleting a note was not announced")
	}
	if mine, _ = f.svc.MemberPrefs(ctx, f.friend, f.space); len(mine.Notes) != 1 || mine.Notes[0].ID != "n2" {
		t.Errorf("notes = %+v, want only n2", mine.Notes)
	}
	// Gone, unknown, or somebody else's: all the same, and nothing changes.
	for _, id := range []string{"n1", "nope", "n9"} {
		if err := f.svc.DeleteNote(ctx, f.friend, f.space, id); !errors.Is(err, food.ErrNoteNotFound) {
			t.Errorf("DeleteNote(%q) = %v, want ErrNoteNotFound", id, err)
		}
	}
	if owner, _ := f.svc.MemberPrefs(ctx, f.owner, f.space); len(owner.Notes) != 1 {
		t.Errorf("owner notes = %+v, want the note kept", owner.Notes)
	}
	// A member with no row at all has no notes.
	stranger := f.user(t, "newcomer")
	if err := f.workspaces.AddMember(ctx, f.owner, f.space, stranger); err != nil {
		t.Fatal(err)
	}
	if err := f.svc.DeleteNote(ctx, stranger, f.space, "n1"); !errors.Is(err, food.ErrNoteNotFound) {
		t.Errorf("DeleteNote without a row = %v, want ErrNoteNotFound", err)
	}
}

func TestMemberDietsShowEveryoneButNotNotesOrNotify(t *testing.T) {
	f := newPrefsFixture(t)
	ctx := context.Background()
	f.exec(t, `INSERT INTO food_member_prefs (workspace_id, user_id, allergens, notes, notify) VALUES
		($1, $2, '{milk}', '[{"id":"n1","text":"секрет","tags":[],"source":"ui","at":"x"}]', '{"weekly": true, "weekly_at": "mon 09:00", "morning": false, "morning_at": "08:00"}')`,
		f.space, f.friend)
	beet := f.ingredient(t, "свёкла", "approved")
	if _, err := f.svc.UpdateMemberPrefs(ctx, f.owner, f.space, food.MemberPrefsPatch{Allergens: strs("eggs"), NeverIngredients: strs(beet)}); err != nil {
		t.Fatal(err)
	}

	diets, err := f.svc.MemberDiets(ctx, f.owner, f.space)
	if err != nil || len(diets) != 2 {
		t.Fatalf("diets = %+v (%v), want both members", diets, err)
	}
	byUser := map[string]food.MemberDiet{}
	for _, d := range diets {
		byUser[d.UserID] = d
	}
	if !slices.Equal(byUser[f.friend].Allergens, []string{"milk"}) || !slices.Equal(byUser[f.owner].Allergens, []string{"eggs"}) ||
		!slices.Equal(byUser[f.owner].NeverIngredients, []string{beet}) || byUser[f.friend].DisplayName != "friend" {
		t.Errorf("diets = %+v", byUser)
	}
	// MemberDiet has no notes or notify field; the personal read stays personal.
	if mine, _ := f.svc.MemberPrefs(ctx, f.owner, f.space); len(mine.Notes) != 0 || mine.Notify.Weekly {
		t.Errorf("owner reads %+v, want their own empty notes and notify", mine)
	}
	// The friend sees the owner's allergies as a member too.
	if diets, err = f.svc.MemberDiets(ctx, f.friend, f.space); err != nil || len(diets) != 2 {
		t.Errorf("friend diets = %+v (%v)", diets, err)
	}
}

func TestLeavingMemberStopsApplying(t *testing.T) {
	f := newPrefsFixture(t)
	ctx := context.Background()
	recipeID, entryID := f.planFixture(t, f.space, f.friend)
	f.exec(t, `UPDATE food_recipe_feedback SET never_suggest = true WHERE user_id = $1`, f.friend)
	f.exec(t, `INSERT INTO food_recipe_feedback (workspace_id, recipe_id, user_id, stars) VALUES ($1, $2, $3, 4)`, f.space, recipeID, f.owner)
	if _, err := f.svc.UpdateMemberPrefs(ctx, f.friend, f.space, food.MemberPrefsPatch{Allergens: strs("milk")}); err != nil {
		t.Fatal(err)
	}
	if _, err := f.svc.UpdateMemberPrefs(ctx, f.owner, f.space, food.MemberPrefsPatch{Allergens: strs("eggs")}); err != nil {
		t.Fatal(err)
	}

	if err := f.workspaces.RemoveMember(ctx, f.friend, f.space, f.friend); err != nil {
		t.Fatalf("leave: %v", err)
	}

	var prefsRows, feedbackRows, ownerFeedback int
	pool := f.st.Pool()
	_ = pool.QueryRow(ctx, `SELECT count(*) FROM food_member_prefs WHERE user_id = $1`, f.friend).Scan(&prefsRows)
	_ = pool.QueryRow(ctx, `SELECT count(*) FROM food_recipe_feedback WHERE user_id = $1`, f.friend).Scan(&feedbackRows)
	_ = pool.QueryRow(ctx, `SELECT count(*) FROM food_recipe_feedback WHERE user_id = $1`, f.owner).Scan(&ownerFeedback)
	if prefsRows != 0 || feedbackRows != 0 {
		t.Errorf("the leaver keeps %d settings and %d feedback rows", prefsRows, feedbackRows)
	}
	if ownerFeedback != 1 || f.count(t, "food_member_prefs") != 1 {
		t.Errorf("the remaining member lost data: feedback %d, settings %d", ownerFeedback, f.count(t, "food_member_prefs"))
	}
	// What the space owns stays.
	for table, want := range map[string]int{"food_plan_entries": 1, "food_plan_comments": 1, "food_favorites": 1, "food_pantry_items": 1} {
		if got := f.count(t, table); got != want {
			t.Errorf("%s has %d rows, want %d kept", table, got, want)
		}
	}
	_ = entryID

	// Their allergies no longer show up.
	diets, err := f.svc.MemberDiets(ctx, f.owner, f.space)
	if err != nil || len(diets) != 1 || diets[0].UserID != f.owner || !slices.Equal(diets[0].Allergens, []string{"eggs"}) {
		t.Errorf("diets = %+v (%v), want only the remaining member", diets, err)
	}
	// And they no longer reach the space.
	if _, err := f.svc.MemberPrefs(ctx, f.friend, f.space); !errors.Is(err, workspace.ErrNotFound) {
		t.Errorf("MemberPrefs after leaving = %v, want ErrNotFound", err)
	}
	// Coming back starts from the defaults.
	if err := f.workspaces.AddMember(ctx, f.owner, f.space, f.friend); err != nil {
		t.Fatal(err)
	}
	if back, err := f.svc.MemberPrefs(ctx, f.friend, f.space); err != nil || len(back.Allergens) != 0 || back.OnboardedAt != nil {
		t.Errorf("after rejoining: %+v (%v), want the defaults", back, err)
	}
}

func TestRemovingAnotherMemberRunsTheHookToo(t *testing.T) {
	f := newPrefsFixture(t)
	ctx := context.Background()
	if _, err := f.svc.UpdateMemberPrefs(ctx, f.friend, f.space, food.MemberPrefsPatch{Allergens: strs("milk")}); err != nil {
		t.Fatal(err)
	}
	if err := f.workspaces.RemoveMember(ctx, f.owner, f.space, f.friend); err != nil {
		t.Fatal(err)
	}
	if n := f.count(t, "food_member_prefs"); n != 0 {
		t.Errorf("%d settings rows left after the member was removed", n)
	}
}

func TestPrefsMethodsHideForeignAndOtherAppSpaces(t *testing.T) {
	f := newPrefsFixture(t)
	ctx := context.Background()
	stranger := f.user(t, "stranger")
	warehouse, err := f.workspaces.Create(ctx, f.owner, workspace.AppWarehouse, "Склад")
	if err != nil {
		t.Fatal(err)
	}
	cases := map[string]struct{ user, space string }{
		"foreign space":    {stranger, f.space},
		"warehouse space":  {f.owner, warehouse.ID},
		"unknown space id": {f.owner, "5b1f9d9e-0000-4000-8000-000000000000"},
		"malformed id":     {f.owner, "nope"},
	}
	for name, c := range cases {
		calls := map[string]error{
			"Prefs": func() error { _, err := f.svc.Prefs(ctx, c.user, c.space); return err }(),
			"UpdatePrefs": func() error {
				_, err := f.svc.UpdatePrefs(ctx, c.user, c.space, food.PrefsPatch{Servings: ptr(3)})
				return err
			}(),
			"MemberDiets": func() error { _, err := f.svc.MemberDiets(ctx, c.user, c.space); return err }(),
			"MemberPrefs": func() error { _, err := f.svc.MemberPrefs(ctx, c.user, c.space); return err }(),
			"UpdateMemberPrefs": func() error {
				_, err := f.svc.UpdateMemberPrefs(ctx, c.user, c.space, food.MemberPrefsPatch{Allergens: strs("milk")})
				return err
			}(),
			"DeleteNote": f.svc.DeleteNote(ctx, c.user, c.space, "n1"),
		}
		for method, err := range calls {
			if !errors.Is(err, workspace.ErrNotFound) {
				t.Errorf("%s / %s = %v, want ErrNotFound", name, method, err)
			}
		}
	}
	if n := f.count(t, "food_prefs") + f.count(t, "food_member_prefs"); n != 0 {
		t.Errorf("%d settings rows were written through a space the caller cannot reach", n)
	}
}

func TestEveryChangeIsAnnounced(t *testing.T) {
	f := newPrefsFixture(t)
	ctx := context.Background()
	steps := []func() error{
		func() error {
			_, err := f.svc.UpdatePrefs(ctx, f.owner, f.space, food.PrefsPatch{Servings: ptr(3)})
			return err
		},
		func() error {
			_, err := f.svc.UpdateMemberPrefs(ctx, f.owner, f.space, food.MemberPrefsPatch{Allergens: strs("soy")})
			return err
		},
	}
	for i, step := range steps {
		before := f.notifier.count()
		if err := step(); err != nil {
			t.Fatal(err)
		}
		if f.notifier.count() != before+1 {
			t.Errorf("step %d: notifier calls = %d, want %d", i, f.notifier.count(), before+1)
		}
	}
}
