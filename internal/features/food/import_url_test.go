package food

import (
	"encoding/json"
	"testing"
)

func TestValidateRecipeDraftBounds(t *testing.T) {
	// Unknown fields are rejected (nothing invented sneaks in).
	if _, err := validateRecipeDraft(json.RawMessage(`{"title":"X","bogus":1,"ingredients":[{"name":"a","amount":""}],"steps":[]}`)); err == nil {
		t.Error("unknown field accepted")
	}
	// Out-of-range scalars drop to unknown instead of failing the draft.
	d, err := validateRecipeDraft(json.RawMessage(`{"title":"Каша","description":"","servings":999,"total_min":-3,"ingredients":[{"name":"мука","amount":""}],"steps":["Сварить."]}`))
	if err != nil {
		t.Fatal(err)
	}
	if d.Servings != nil || d.TotalMin != nil {
		t.Errorf("scalars = %v/%v, want dropped", d.Servings, d.TotalMin)
	}
	// No quantity means an empty field: the line is the bare name.
	if len(d.Ingredients) != 1 || d.Ingredients[0] != "мука" {
		t.Errorf("ingredients = %v", d.Ingredients)
	}
	// Empty title / no ingredients are refused.
	if _, err := validateRecipeDraft(json.RawMessage(`{"title":"","ingredients":[{"name":"a","amount":""}],"steps":[]}`)); err == nil {
		t.Error("empty title accepted")
	}
	if _, err := validateRecipeDraft(json.RawMessage(`{"title":"X","ingredients":[],"steps":[]}`)); err == nil {
		t.Error("no ingredients accepted")
	}
	// A quantity rides along with the name.
	d, err = validateRecipeDraft(json.RawMessage(`{"title":"Суп","ingredients":[{"name":"соль","amount":"по вкусу"}],"steps":[]}`))
	if err != nil || len(d.Ingredients) != 1 || d.Ingredients[0] != "соль по вкусу" {
		t.Errorf("draft = %+v err=%v", d, err)
	}
}
