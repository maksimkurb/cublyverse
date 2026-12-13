package llm

import (
	"encoding/json"
	"strings"
	"testing"
)

// scope is the validation scope of the tests: two asked names, one approved
// ingredient, the names the dictionary holds and two aisles.
func testScope() Scope {
	return Scope{
		Sent:     map[string]bool{"luk": true, "curcuma": true},
		Approved: map[string]bool{"11111111-1111-1111-1111-111111111111": true},
		Taken:    map[string]bool{"luk": true, "лук репчатый": true},
		Aisles:   map[string]bool{"produce": true, "other": true},
	}
}

// answer builds an Answer from decisions.
func answer(t *testing.T, decisions ...map[string]any) Answer {
	t.Helper()
	out, err := json.Marshal(map[string]any{"decisions": decisions})
	if err != nil {
		t.Fatal(err)
	}
	ans, err := Parse(string(out))
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	return ans
}

func TestSchemaIsJSON(t *testing.T) {
	if err := SchemaValid(); err != nil {
		t.Fatal(err)
	}
}

func TestValidateMappingOK(t *testing.T) {
	ans := answer(t, map[string]any{
		"name": "luk", "ingredient_id": "11111111-1111-1111-1111-111111111111",
	})
	plan, err := Validate(ans, testScope())
	if err != nil {
		t.Fatalf("validate: %v", err)
	}
	if len(plan.Mappings) != 1 || plan.Mappings[0].Name != "luk" || len(plan.Drafts) != 0 {
		t.Fatalf("plan = %+v", plan)
	}
}

func TestValidateDraftOK(t *testing.T) {
	ans := answer(t, map[string]any{
		"name": "curcuma",
		"new_ingredient": map[string]any{
			"name": "Куркума", "synonyms": []string{"куркума молотая"},
			"aisle": "other", "protein_kind": "none",
			"allergens": []string{"mustard"}, "piece_grams": 5.0, "default_shelf_days": 365.0,
		},
	})
	plan, err := Validate(ans, testScope())
	if err != nil {
		t.Fatalf("validate: %v", err)
	}
	if len(plan.Drafts) != 1 || len(plan.Mappings) != 0 {
		t.Fatalf("plan = %+v", plan)
	}
	d := plan.Drafts[0]
	if d.Name != "Куркума" || d.Aisle != "other" || d.ProteinKind != "none" {
		t.Fatalf("draft = %+v", d)
	}
	if d.PieceGrams == nil || *d.PieceGrams != 5 || d.DefaultShelfDays == nil || *d.DefaultShelfDays != 365 {
		t.Fatalf("draft weights = %+v", d)
	}
	// An empty protein kind reads as none; missing lists stay empty.
	ans = answer(t, map[string]any{
		"name":           "curcuma",
		"new_ingredient": map[string]any{"name": "Куркума корневая", "aisle": "produce"},
	})
	plan, err = Validate(ans, testScope())
	if err != nil {
		t.Fatalf("validate minimal: %v", err)
	}
	if plan.Drafts[0].ProteinKind != "none" || len(plan.Drafts[0].Synonyms) != 0 {
		t.Fatalf("minimal draft = %+v", plan.Drafts[0])
	}
}

func TestValidateRejects(t *testing.T) {
	good := map[string]any{
		"name": "luk", "ingredient_id": "11111111-1111-1111-1111-111111111111",
	}
	goodDraft := func() map[string]any {
		return map[string]any{
			"name":           "curcuma",
			"new_ingredient": map[string]any{"name": "Куркума", "aisle": "other"},
		}
	}
	cases := map[string][]map[string]any{
		"empty decisions": {},
		"not json":        nil, // handled below
		"unknown name":    {{"name": "kartoska", "ingredient_id": "11111111-1111-1111-1111-111111111111"}},
		"empty name":      {{}},
		"duplicate names": {good, good},
		"neither set":     {{"name": "luk"}},
		"both set": {{"name": "luk", "ingredient_id": "11111111-1111-1111-1111-111111111111",
			"new_ingredient": map[string]any{"name": "Лук", "aisle": "produce"}}},
		"bad id":            {{"name": "luk", "ingredient_id": "nope"}},
		"unknown id":        {{"name": "luk", "ingredient_id": "22222222-2222-2222-2222-222222222222"}},
		"draft empty name":  {{"name": "curcuma", "new_ingredient": map[string]any{"name": "  ", "aisle": "other"}}},
		"draft taken":       {{"name": "luk", "new_ingredient": map[string]any{"name": "Лук репчатый", "aisle": "produce"}}},
		"draft bad aisle":   {{"name": "curcuma", "new_ingredient": map[string]any{"name": "Куркума", "aisle": "cellar"}}},
		"draft bad protein": {{"name": "curcuma", "new_ingredient": map[string]any{"name": "Куркума", "aisle": "other", "protein_kind": "tofu"}}},
		"draft bad allergen": {{"name": "curcuma",
			"new_ingredient": map[string]any{"name": "Куркума", "aisle": "other", "allergens": []string{"dust"}}}},
		"draft empty synonym": {{"name": "curcuma",
			"new_ingredient": map[string]any{"name": "Куркума", "aisle": "other", "synonyms": []string{" "}}}},
		"draft bad grams": {{"name": "curcuma",
			"new_ingredient": map[string]any{"name": "Куркума", "aisle": "other", "piece_grams": -1.0}}},
		"draft bad shelf": {{"name": "curcuma",
			"new_ingredient": map[string]any{"name": "Куркума", "aisle": "other", "default_shelf_days": 1.5}}},
		"extra field": nil, // handled below: Parse itself rejects it
	}
	extra := map[string]any{"name": "luk", "ingredient_id": "11111111-1111-1111-1111-111111111111", "why": "because"}
	raw, err := json.Marshal(map[string]any{"decisions": []any{extra}})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := Parse(string(raw)); err == nil {
		t.Fatal("Parse accepted an unknown field")
	}
	delete(cases, "extra field")
	for name, decisions := range cases {
		t.Run(name, func(t *testing.T) {
			if name == "not json" {
				if _, err := Parse(`{"decisions": [`); err == nil {
					t.Fatal("Parse accepted a truncated object")
				}
				return
			}
			ans := answer(t, decisions...)
			if _, err := Validate(ans, testScope()); err == nil {
				t.Fatalf("Validate accepted %v", decisions)
			}
		})
	}
	// Two decisions proposing the same draft name collide.
	ans := answer(t, goodDraft(), goodDraft())
	if _, err := Validate(ans, testScope()); err == nil {
		t.Fatal("Validate accepted two drafts of one name")
	}
	// The prompt names the requested aisles and the schema.
	req := Request([]Name{{RawNorm: "luk", Example: "Лук", Seen: 3}},
		[]Ingredient{{ID: "id", Name: "Лук", Synonyms: []string{"лучок"}}})
	if !req.JSONMode || len(req.Messages) != 2 {
		t.Fatalf("request = %+v, want a JSON system+user call", req)
	}
	if !strings.Contains(req.Messages[1].Content, "produce") || !strings.Contains(req.Messages[1].Content, `"decisions"`) {
		t.Errorf("prompt does not carry the aisles and the schema")
	}
}
