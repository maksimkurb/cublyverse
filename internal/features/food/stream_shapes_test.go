package food_test

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/maksimkurb/cublyverse/internal/features/food"
	"github.com/maksimkurb/cublyverse/internal/httpapi/gen"
	"github.com/maksimkurb/cublyverse/internal/store/db"
)

// TestStreamShapesMatchREST guards the F8-5 wire-format fix: every snapshot
// section must unmarshal into the same-named REST response type and use
// snake_case keys only, so the WebApp drops the sections straight into the
// react-query cache.
func TestStreamShapesMatchREST(t *testing.T) {
	plan := food.WeekPlan{
		Week: "2026-12-14",
		Entries: []food.PlanEntry{{
			ID: "entry-1", Day: "2026-12-14", Slot: "dinner",
			RecipeID: ptr("recipe-1"), Title: "Борщ", Servings: 4,
			CookMode: "cook", Status: "planned", Version: 3,
			UnsafeFor:        []food.UnsafeMember{{UserID: "user-2", DisplayName: "Аня"}},
			MissingEquipment: []string{"kazan"},
		}},
		Summary: food.PlanSummary{Total: 21, FiberHigh: 15, LowFat: 18},
	}
	spaceID := workspaceParseID(t, "11111111-1111-1111-1111-111111111111")
	pantry := []food.PantryItem{{
		FoodPantryItem: db.FoodPantryItem{
			ID:           workspaceParseID(t, "22222222-2222-2222-2222-222222222222"),
			WorkspaceID:  spaceID,
			IngredientID: uuidToPg(t, "33333333-3333-3333-3333-333333333333"),
			Name:         "Свёкла",
			Qty:          ptr(500.0),
			Unit:         ptr("г"),
			Level:        "have",
			Location:     "fridge",
			UpdatedAt:    time.Date(2026, 12, 14, 10, 0, 0, 0, time.UTC),
		},
		IngredientName: ptr("свёкла"),
		ExpiringSoon:   true,
	}}
	shopping := food.ShoppingList{
		Week: "2026-12-14",
		Lines: []food.ShoppingLine{{
			ProductKey: "ing:1", Name: "Свёкла", Aisle: "produce", AisleName: "Овощи",
			Qty: ptr(450.0), Unit: "г",
			Sources:   []food.ShoppingSource{{RecipeID: "recipe-1", Title: "Борщ", Day: "2026-12-14"}},
			Manual:    []food.ShoppingManualPart{{ID: "manual-1", Name: "Хлеб", AddedByName: "Аня", Origin: "manual"}},
			BoughtQty: ptr(450.0), BoughtUnit: "г",
		}},
	}
	comments := []food.PlanComment{{
		ID: "comment-1", Day: "2026-12-14", Slot: ptr("dinner"), Text: "побыстрее",
		Author:    food.CommentAuthor{UserID: "user-2", DisplayName: "Аня"},
		CreatedAt: time.Date(2026, 12, 14, 10, 0, 0, 0, time.UTC),
	}}
	prefs := food.Prefs{Timezone: "Europe/Moscow", Equipment: []string{"stove"}, Servings: 4}
	diets := []food.MemberDiet{{
		UserID: "user-2", DisplayName: "Аня",
		Allergens: []string{"milk"}, NeverIngredients: []string{"ing-9"},
		Never:   []food.IngredientRef{{ID: "ing-9", Name: "Арахис", Aisle: "grocery"}},
		Dislike: []food.IngredientRef{{ID: "ing-3", Name: "Кинза", Aisle: "produce"}},
	}}
	me := food.MemberPrefs{
		Allergens: []string{"soy"},
		Never:     []food.IngredientRef{{ID: "ing-9", Name: "Арахис", Aisle: "grocery"}},
		Notes:     []food.Note{{ID: "note-1", Text: "не люблю кинзу", Tags: []string{"ing:3"}, Source: "ui", At: "2026-12-14"}},
		Notify:    food.Notify{WeeklyAt: "sun 18:00", MorningAt: "08:00"},
	}

	sections := map[string]struct {
		raw     []byte
		rest    any
		refresh func() []byte
	}{
		"plan":     {rest: &gen.FoodPlan{}, refresh: func() []byte { return mustMarshal(t, food.WeekPlanToAPI(plan)) }},
		"pantry":   {rest: &gen.FoodPantryList{}, refresh: func() []byte { return mustMarshal(t, food.PantryListToAPI(pantry)) }},
		"shopping": {rest: &gen.FoodShoppingList{}, refresh: func() []byte { return mustMarshal(t, food.ShoppingListToAPI(shopping)) }},
		"comments": {rest: &gen.FoodPlanCommentList{}, refresh: func() []byte { return mustMarshal(t, food.PlanCommentsToAPI(comments)) }},
		"prefs":    {rest: &gen.FoodPrefs{}, refresh: func() []byte { return mustMarshal(t, food.FoodPrefsToAPI(prefs, diets)) }},
		"me":       {rest: &gen.FoodMemberPrefs{}, refresh: func() []byte { return mustMarshal(t, food.MemberPrefsToAPI(me)) }},
	}
	for name, section := range sections {
		raw := section.refresh()
		section.raw = raw
		if err := json.Unmarshal(raw, section.rest); err != nil {
			t.Errorf("%s: not a REST shape: %v\n%s", name, err, raw)
			continue
		}
		again := mustMarshal(t, section.rest)
		if string(again) != string(raw) {
			t.Errorf("%s: REST round trip differs:\nfirst:  %s\nsecond: %s", name, raw, again)
		}
		assertSnakeKeys(t, raw, name)
	}

	// Empty inputs encode lists as [] and not null, so the client maps without guards.
	emptyRaw := map[string][]byte{
		"plan":     mustMarshal(t, food.WeekPlanToAPI(food.WeekPlan{Week: "2026-12-14"})),
		"shopping": mustMarshal(t, food.ShoppingListToAPI(food.ShoppingList{Week: "2026-12-14"})),
		"comments": mustMarshal(t, food.PlanCommentsToAPI(nil)),
		"prefs":    mustMarshal(t, food.FoodPrefsToAPI(food.Prefs{}, nil)),
		"me":       mustMarshal(t, food.MemberPrefsToAPI(food.MemberPrefs{})),
	}
	for name, raw := range emptyRaw {
		var decoded map[string]any
		if err := json.Unmarshal(raw, &decoded); err != nil {
			t.Fatalf("%s: invalid JSON: %v", name, err)
		}
		for key, value := range decoded {
			if value == nil && key != "onboarded_at" && key != "expires_on" && key != "unit" && key != "fiber_goal_g" {
				t.Errorf("%s: key %q is null", name, key)
			}
		}
	}
	if got := string(mustMarshal(t, food.PantryListToAPI(nil))); got != `{"items":[]}` {
		t.Errorf("empty pantry = %s, want {\"items\":[]}", got)
	}

	// Units render as null when unknown (the REST optional-pointer style),
	// never as an empty string.
	line := food.ShoppingLineToAPI(food.ShoppingLine{ProductKey: "name:соль", Name: "соль"})
	if line.Unit != nil || line.BoughtUnit != nil {
		t.Errorf("unit pointers = %v, %v, want nil, nil", line.Unit, line.BoughtUnit)
	}
}

// assertSnakeKeys fails when any JSON object key of the payload holds an
// uppercase letter: REST names are snake_case throughout.
func assertSnakeKeys(t *testing.T, raw []byte, path string) {
	t.Helper()
	var value any
	if err := json.Unmarshal(raw, &value); err != nil {
		t.Fatalf("%s: invalid JSON: %v", path, err)
	}
	var walk func(node any, at string)
	walk = func(node any, at string) {
		switch typed := node.(type) {
		case map[string]any:
			for key, child := range typed {
				if strings.ContainsAny(key, "ABCDEFGHIJKLMNOPQRSTUVWXYZ") {
					t.Errorf("%s: key %q at %s is not snake_case", path, key, at)
				}
				walk(child, at+"."+key)
			}
		case []any:
			for i, child := range typed {
				_ = i
				walk(child, at)
			}
		}
	}
	walk(value, path)
}

func mustMarshal(t *testing.T, value any) []byte {
	t.Helper()
	raw, err := json.Marshal(value)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	return raw
}

// workspaceParseID parses a fixture UUID or fails the test.
func workspaceParseID(t *testing.T, value string) pgtype.UUID {
	t.Helper()
	parsed, err := uuid.Parse(value)
	if err != nil {
		t.Fatalf("parse uuid %q: %v", value, err)
	}
	var out pgtype.UUID
	copy(out.Bytes[:], parsed[:])
	out.Valid = true
	return out
}

// uuidToPg lifts a fixture UUID string into pgtype.UUID.
func uuidToPg(t *testing.T, value string) pgtype.UUID { return workspaceParseID(t, value) }
