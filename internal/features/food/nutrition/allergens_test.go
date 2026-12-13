package nutrition

import (
	"encoding/json"
	"os"
	"slices"
	"testing"
)

func TestFromTextVectors(t *testing.T) {
	data, err := os.ReadFile("testdata/allergens.json")
	if err != nil {
		t.Fatal(err)
	}
	var vectors []struct {
		Name string   `json:"name"`
		Raw  string   `json:"raw"`
		Want []string `json:"want"`
	}
	if err := json.Unmarshal(data, &vectors); err != nil {
		t.Fatal(err)
	}
	for _, v := range vectors {
		t.Run(v.Name, func(t *testing.T) {
			got := FromText(v.Raw)
			want := slices.Clone(v.Want)
			slices.SortFunc(want, func(a, b string) int { return slices.Index(AllergenCodes, a) - slices.Index(AllergenCodes, b) })
			if !slices.Equal(got, want) && !(len(got) == 0 && len(want) == 0) {
				t.Errorf("FromText(%q) = %v, want %v", v.Raw, got, want)
			}
		})
	}
}

func TestRecipe(t *testing.T) {
	tests := []struct {
		name  string
		lines []Line
		want  Result
	}{
		{"all known, union of ingredient and text", []Line{
			{Raw: "яйцо - 2 шт.", Known: true, Allergens: []string{Eggs}},
			{Raw: "соль, перец по вкусу", Known: true},
			{Raw: "сливочное масло", Known: true},
		}, Result{Allergens: []string{Eggs, Milk}, AllMatched: true}},
		{"unmatched line", []Line{{Raw: "кора дуба", Known: false}, {Raw: "вода", Known: true}}, Result{Allergens: []string{}, AllMatched: false}},
		{"unmatched line still scanned as text", []Line{{Raw: "какой-то сыр", Known: false}}, Result{Allergens: []string{Milk}, AllMatched: false}},
		{"no lines", nil, Result{Allergens: []string{}, AllMatched: false}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := Recipe(tt.lines)
			if !slices.Equal(got.Allergens, tt.want.Allergens) || got.AllMatched != tt.want.AllMatched {
				t.Errorf("Recipe = %+v, want %+v", got, tt.want)
			}
		})
	}
}

func TestUnsafe(t *testing.T) {
	safe := Result{Allergens: []string{Milk}, AllMatched: true}
	unknown := Result{Allergens: []string{}, AllMatched: false}
	tests := []struct {
		name      string
		r         Result
		allergies []string
		want      bool
	}{
		{"no allergy, unknown ingredient", unknown, nil, false},
		{"allergy hit", safe, []string{Milk}, true},
		{"allergy miss", safe, []string{Nuts}, false},
		{"allergy, unknown ingredient", unknown, []string{Nuts}, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := Unsafe(tt.r, tt.allergies); got != tt.want {
				t.Errorf("Unsafe = %v, want %v", got, tt.want)
			}
		})
	}
}
