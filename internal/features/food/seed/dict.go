package seed

import (
	"fmt"
	"io/fs"
	"slices"
)

// RubricRule maps a povarenok rubric path to dish type, cuisine and equipment
// (rubric_map.csv). Empty Cuisine/EquipmentCodes mean "no opinion".
type RubricRule struct {
	Rubric         string
	Level          int
	Recipes        int
	DishType       string
	Cuisine        string
	EquipmentCodes []string
}

// TitleWord maps a title word to dish type and cuisine (title_words.csv).
// Match is "prefix" (the title word starts with Stem) or "word" (equals it).
type TitleWord struct {
	Stem, Match, DishType, Cuisine, Note string
}

// EquipmentWord maps a step-text stem to equipment (equipment_words.csv).
// Strength is "hard" (required) or "soft" (a hint).
// Match is "prefix" (a word starts with Stem) or "word" (equals it, e.g. «вок»).
type EquipmentWord struct {
	Stem, EquipmentCode, Strength, Note, Match string
}

// OptionalMarker is a word that makes an ingredient optional
// (equipment_optional_markers.csv).
type OptionalMarker struct{ Marker, Match string }

// Dictionaries are the importer dictionaries; they live in memory only.
type Dictionaries struct {
	Rubrics         []RubricRule
	TitleWords      []TitleWord
	EquipmentWords  []EquipmentWord
	OptionalMarkers []OptionalMarker
}

var (
	matchKinds     = []string{"prefix", "word"}
	strengthLevels = []string{"hard", "soft"}
)

// LoadDictionaries reads and validates the importer dictionaries. Cuisine and
// equipment codes must exist in the same seed set (set), so a dictionary
// cannot point at a code the database will not have.
func LoadDictionaries(fsys fs.FS, set *Set) (*Dictionaries, error) {
	cuisines := codeSet(set.Cuisines, func(c Cuisine) string { return c.Code })
	equipment := codeSet(set.Equipment, func(n Named) string { return n.Code })
	cuisine := func(r *row, col string) string {
		v := r.get(col)
		if v != "" && !cuisines[v] {
			r.fail(col, fmt.Sprintf("unknown cuisine %q (not in food_cuisines.csv)", v))
		}
		return v
	}
	var d Dictionaries
	var err error
	if d.Rubrics, err = readTable(fsys, "rubric_map.csv",
		[]string{"rubric", "level", "recipes", "dish_type", "cuisine", "equipment"},
		func(r row) (RubricRule, error) {
			rule := RubricRule{
				Rubric: r.req("rubric"), Level: r.integer("level"), Recipes: r.integer("recipes"),
				DishType: r.oneOf("dish_type", DishTypes), Cuisine: cuisine(&r, "cuisine"),
				EquipmentCodes: r.list("equipment"),
			}
			for _, e := range rule.EquipmentCodes {
				if !equipment[e] {
					r.fail("equipment", fmt.Sprintf("unknown equipment %q (not in food_equipment.csv)", e))
				}
			}
			return rule, r.err()
		}); err != nil {
		return nil, err
	}
	if d.TitleWords, err = readTable(fsys, "title_words.csv",
		[]string{"stem", "match", "dish_type", "cuisine", "note"},
		func(r row) (TitleWord, error) {
			return TitleWord{r.req("stem"), r.oneOf("match", matchKinds), r.oneOf("dish_type", DishTypes),
				cuisine(&r, "cuisine"), r.get("note")}, r.err()
		}); err != nil {
		return nil, err
	}
	if d.EquipmentWords, err = readTable(fsys, "equipment_words.csv",
		[]string{"stem", "equipment_code", "strength", "note", "match"},
		func(r row) (EquipmentWord, error) {
			w := EquipmentWord{r.req("stem"), r.req("equipment_code"), r.oneOf("strength", strengthLevels), r.get("note"), r.oneOf("match", matchKinds)}
			if w.EquipmentCode != "" && !equipment[w.EquipmentCode] {
				r.fail("equipment_code", fmt.Sprintf("unknown equipment %q (not in food_equipment.csv)", w.EquipmentCode))
			}
			return w, r.err()
		}); err != nil {
		return nil, err
	}
	if d.OptionalMarkers, err = readTable(fsys, "equipment_optional_markers.csv",
		[]string{"marker", "match"},
		func(r row) (OptionalMarker, error) {
			return OptionalMarker{r.req("marker"), r.oneOf("match", matchKinds)}, r.err()
		}); err != nil {
		return nil, err
	}
	return &d, nil
}

// EquipmentCodes returns the sorted distinct equipment codes the dictionaries use.
func (d *Dictionaries) EquipmentCodes() []string {
	var out []string
	for _, w := range d.EquipmentWords {
		out = append(out, w.EquipmentCode)
	}
	for _, r := range d.Rubrics {
		out = append(out, r.EquipmentCodes...)
	}
	slices.Sort(out)
	return slices.Compact(out)
}
