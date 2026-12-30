// Package seed loads the food module's reference data from the CSV files in
// data/ (embedded in the binary) and upserts it into the database for
// `cublyverse food seed`. It also parses the importer dictionaries (rubric,
// title and equipment words) that F2-x use; those are not database tables.
//
// File and column names follow the tables in docs/food/DESIGN.md §2; list
// cells are separated by "|".
package seed

import (
	"embed"
	"encoding/csv"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"slices"
	"strconv"
	"strings"

	"github.com/maksimkurb/cublyverse/internal/features/food/units"
)

//go:embed data/*.csv
var embedded embed.FS

// Data returns the embedded seed files rooted at their directory.
func Data() fs.FS {
	sub, err := fs.Sub(embedded, "data")
	if err != nil { // the pattern above guarantees the directory
		panic(err)
	}
	return sub
}

// Code lists mirrored from the CHECK constraints in the migrations
// (00025, 00027). A code added to a constraint is added here too.
var (
	ProteinKinds = []string{"chicken", "turkey", "duck", "goose", "beef", "pork", "lamb",
		"rabbit", "game", "fish", "legume", "dairy", "egg", "none"}
	Allergens = []string{"gluten", "crustaceans", "eggs", "fish", "peanuts", "soy", "milk", "nuts",
		"celery", "mustard", "sesame", "sulphites", "lupin", "molluscs"}
	DishTypes = []string{"soup", "stew", "main", "side", "salad", "porridge", "breakfast", "bake",
		"dessert", "drink", "snack", "other"}
	IngredientStatuses = []string{"approved", "draft"}
	KnownDishKinds     = []string{"liked", "avoid"}
)

// Source is a row of food_sources.csv.
type Source struct{ Code, Name, Attribution string }

// Named is a row of food_aisles.csv or food_equipment.csv.
type Named struct {
	Code, Name string
	Sort       int32
}

// Cuisine is a row of food_cuisines.csv.
type Cuisine struct {
	Code, Name string
	Familiar   bool
}

// Ingredient is a row of food_ingredients.csv. Nil numbers are unknown.
type Ingredient struct {
	Name        string
	Synonyms    []string
	Aisle       string
	ProteinKind string
	PieceGrams  *float64
	MlGrams     *float64
	// UnitGrams maps a unit code (pinch, bunch, can, ...) to the weight of one
	// such unit of this ingredient.
	UnitGrams        map[string]float64
	Staple, Spicy    bool
	Kcal, Protein    *float64
	Fat, Carbs       *float64
	Fiber            *float64
	Allergens        []string
	FdcID            *int32
	DefaultShelfDays *int32
	// SuggestUnit is the product's default unit, one of units.Basic: how it
	// is bought and asked for. Every approved product has one; a draft may
	// leave it to the derivation from the weights below. SuggestQty is the
	// quick amount of the add forms in that unit, nil when the product gets
	// none (spices).
	SuggestQty  *float64
	SuggestUnit *string
	Status      string
}

// KnownDish is a row of food_known_dishes.csv.
type KnownDish struct{ Title, Kind string }

// Set is everything `food seed` writes to the database.
type Set struct {
	Sources     []Source
	Aisles      []Named
	Equipment   []Named
	Cuisines    []Cuisine
	Ingredients []Ingredient
	KnownDishes []KnownDish
}

// Load reads and validates the database seed files from fsys.
func Load(fsys fs.FS) (*Set, error) {
	var s Set
	var err error
	if s.Sources, err = readTable(fsys, "food_sources.csv", []string{"code", "name", "attribution"},
		func(r row) (Source, error) {
			return Source{r.req("code"), r.req("name"), r.get("attribution")}, r.err()
		}); err != nil {
		return nil, err
	}
	named := func(r row) (Named, error) {
		return Named{r.req("code"), r.req("name"), int32(r.integer("sort"))}, r.err()
	}
	if s.Aisles, err = readTable(fsys, "food_aisles.csv", []string{"code", "name", "sort"}, named); err != nil {
		return nil, err
	}
	if s.Equipment, err = readTable(fsys, "food_equipment.csv", []string{"code", "name", "sort"}, named); err != nil {
		return nil, err
	}
	if s.Cuisines, err = readTable(fsys, "food_cuisines.csv", []string{"code", "name", "familiar"},
		func(r row) (Cuisine, error) {
			return Cuisine{r.req("code"), r.req("name"), r.boolean("familiar")}, r.err()
		}); err != nil {
		return nil, err
	}
	aisles := codeSet(s.Aisles, func(n Named) string { return n.Code })
	if s.Ingredients, err = readTable(fsys, "food_ingredients.csv", ingredientColumns,
		func(r row) (Ingredient, error) { return parseIngredient(r, aisles) }); err != nil {
		return nil, err
	}
	if s.KnownDishes, err = readTable(fsys, "food_known_dishes.csv", []string{"title", "kind"},
		func(r row) (KnownDish, error) {
			return KnownDish{r.req("title"), r.oneOf("kind", KnownDishKinds)}, r.err()
		}); err != nil {
		return nil, err
	}
	if err := checkUnique("food_sources.csv", s.Sources, func(v Source) string { return v.Code }); err != nil {
		return nil, err
	}
	if err := checkUnique("food_aisles.csv", s.Aisles, func(v Named) string { return v.Code }); err != nil {
		return nil, err
	}
	if err := checkUnique("food_equipment.csv", s.Equipment, func(v Named) string { return v.Code }); err != nil {
		return nil, err
	}
	if err := checkUnique("food_cuisines.csv", s.Cuisines, func(v Cuisine) string { return v.Code }); err != nil {
		return nil, err
	}
	if err := checkUnique("food_ingredients.csv", s.Ingredients, func(v Ingredient) string { return v.Name }); err != nil {
		return nil, err
	}
	return &s, nil
}

var ingredientColumns = []string{"name", "synonyms", "aisle", "protein_kind", "piece_grams", "ml_grams",
	"unit_grams", "staple", "spicy", "kcal", "protein", "fat", "carbs", "fiber", "allergens", "fdc_id",
	"default_shelf_days", "suggest_qty", "suggest_unit", "status"}

func parseIngredient(r row, aisles map[string]bool) (Ingredient, error) {
	in := Ingredient{
		Name:        r.req("name"),
		Synonyms:    r.list("synonyms"),
		Aisle:       r.req("aisle"),
		ProteinKind: r.oneOf("protein_kind", ProteinKinds),
		PieceGrams:  r.optFloat("piece_grams"),
		MlGrams:     r.optFloat("ml_grams"),
		UnitGrams:   r.unitGrams("unit_grams"),
		Staple:      r.boolean("staple"),
		Spicy:       r.boolean("spicy"),
		Kcal:        r.optFloat("kcal"),
		Protein:     r.optFloat("protein"),
		Fat:         r.optFloat("fat"),
		Carbs:       r.optFloat("carbs"),
		Fiber:       r.optFloat("fiber"),
		Allergens:   r.list("allergens"),
		FdcID:       r.optInt("fdc_id"),
		Status:      r.oneOf("status", IngredientStatuses),
	}
	in.DefaultShelfDays = r.optInt("default_shelf_days")
	in.SuggestQty, in.SuggestUnit = r.optQtyUnit("suggest_qty", "suggest_unit")
	if in.Status == "approved" && in.SuggestUnit == nil {
		r.fail("suggest_unit", fmt.Sprintf("an approved ingredient needs a default unit (%s)", strings.Join(units.Basic, ", ")))
	}
	if in.Aisle != "" && !aisles[in.Aisle] {
		r.fail("aisle", fmt.Sprintf("unknown aisle %q (not in food_aisles.csv)", in.Aisle))
	}
	for _, a := range in.Allergens {
		if !slices.Contains(Allergens, a) {
			r.fail("allergens", fmt.Sprintf("unknown allergen %q (allowed: %s)", a, strings.Join(Allergens, ", ")))
		}
	}
	if len(in.Synonyms) == 0 {
		r.fail("synonyms", "an ingredient needs at least one synonym")
	}
	for _, v := range []struct {
		name string
		p    *float64
	}{{"piece_grams", in.PieceGrams}, {"ml_grams", in.MlGrams}} {
		if v.p != nil && *v.p <= 0 {
			r.fail(v.name, "must be positive")
		}
	}
	if in.DefaultShelfDays != nil && *in.DefaultShelfDays <= 0 {
		r.fail("default_shelf_days", "must be positive")
	}
	return in, r.err()
}

// row is one CSV record with typed accessors; the first problem is kept.
type row struct {
	file   string
	line   int
	idx    map[string]int
	record []string
	failed error
}

func (r *row) fail(col, msg string) {
	if r.failed == nil {
		r.failed = fmt.Errorf("%s line %d, column %q: %s", r.file, r.line, col, msg)
	}
}

func (r *row) err() error { return r.failed }

func (r *row) get(col string) string { return strings.TrimSpace(r.record[r.idx[col]]) }

func (r *row) req(col string) string {
	v := r.get(col)
	if v == "" {
		r.fail(col, "must not be empty")
	}
	return v
}

func (r *row) oneOf(col string, allowed []string) string {
	v := r.get(col)
	if !slices.Contains(allowed, v) {
		r.fail(col, fmt.Sprintf("unknown code %q (allowed: %s)", v, strings.Join(allowed, ", ")))
	}
	return v
}

func (r *row) integer(col string) int {
	n, err := strconv.Atoi(r.get(col))
	if err != nil {
		r.fail(col, "not an integer: "+r.get(col))
	}
	return n
}

func (r *row) boolean(col string) bool {
	switch r.get(col) {
	case "true":
		return true
	case "false", "":
		return false
	}
	r.fail(col, `want "true" or "false", got `+strconv.Quote(r.get(col)))
	return false
}

func (r *row) optFloat(col string) *float64 {
	v := r.get(col)
	if v == "" {
		return nil
	}
	f, err := strconv.ParseFloat(v, 64)
	if err != nil || f < 0 {
		r.fail(col, "not a non-negative number: "+v)
		return nil
	}
	return &f
}

func (r *row) optInt(col string) *int32 {
	v := r.get(col)
	if v == "" {
		return nil
	}
	n, err := strconv.ParseInt(v, 10, 32)
	if err != nil {
		r.fail(col, "not an integer: "+v)
		return nil
	}
	n32 := int32(n)
	return &n32
}

// optQtyUnit reads the default unit and the quick amount («1|l», «10|pcs»,
// «|g» for a spice). The amount needs a unit; the unit must be one of
// units.Basic.
func (r *row) optQtyUnit(qcol, ucol string) (*float64, *string) {
	q, u := r.get(qcol), r.get(ucol)
	if u == "" {
		if q != "" {
			r.fail(qcol, "suggest_qty needs a suggest_unit")
		}
		return nil, nil
	}
	if !units.IsBasic(u) {
		r.fail(ucol, fmt.Sprintf("unknown default unit %q (allowed: %s)", u, strings.Join(units.Basic, ", ")))
		return nil, nil
	}
	if q == "" {
		return nil, &u
	}
	f, err := strconv.ParseFloat(q, 64)
	if err != nil || f <= 0 {
		r.fail(qcol, "not a positive number: "+q)
		return nil, nil
	}
	return &f, &u
}

// unitGrams reads «bunch:30|can:185»: a "|" separated list of unit code and
// weight; the unit must be one an ingredient may weigh (units.OverridableUnit).
func (r *row) unitGrams(col string) map[string]float64 {
	out := map[string]float64{}
	for _, p := range r.list(col) {
		code, val, ok := strings.Cut(p, ":")
		g, err := strconv.ParseFloat(val, 64)
		switch {
		case !ok || err != nil || g <= 0:
			r.fail(col, fmt.Sprintf("want unit:grams with positive grams, got %q", p))
		case code != units.ShopUnit && !units.OverridableUnit(code):
			r.fail(col, fmt.Sprintf("unit %q cannot have its own weight", code))
		case out[code] != 0:
			r.fail(col, fmt.Sprintf("unit %q is given twice", code))
		default:
			out[code] = g
		}
	}
	return out
}

// list splits a "|" separated cell; an empty cell is an empty, non-nil list.
func (r *row) list(col string) []string {
	out := []string{}
	for _, p := range strings.Split(r.get(col), "|") {
		if p = strings.TrimSpace(p); p != "" {
			out = append(out, p)
		}
	}
	return out
}

// readTable parses a CSV file whose header must contain the columns
// in want (in any order; extra columns are ignored), converting each record with conv.
func readTable[T any](fsys fs.FS, name string, want []string, conv func(row) (T, error)) ([]T, error) {
	f, err := fsys.Open(name)
	if err != nil {
		return nil, fmt.Errorf("open %s: %w", name, err)
	}
	defer f.Close()
	rd := csv.NewReader(f)
	header, err := rd.Read()
	if err != nil {
		return nil, fmt.Errorf("%s: read header: %w", name, err)
	}
	idx := make(map[string]int, len(header))
	for i, h := range header {
		idx[strings.TrimPrefix(strings.TrimSpace(h), "\ufeff")] = i
	}
	for _, c := range want {
		if _, ok := idx[c]; !ok {
			return nil, fmt.Errorf("%s: missing column %q (header: %s)", name, c, strings.Join(header, ","))
		}
	}
	var out []T
	for {
		rec, err := rd.Read()
		if errors.Is(err, io.EOF) {
			return out, nil
		}
		if err != nil {
			return nil, fmt.Errorf("%s: %w", name, err)
		}
		line, _ := rd.FieldPos(0)
		v, err := conv(row{file: name, line: line, idx: idx, record: rec})
		if err != nil {
			return nil, err
		}
		out = append(out, v)
	}
}

func codeSet[T any](items []T, key func(T) string) map[string]bool {
	m := make(map[string]bool, len(items))
	for _, it := range items {
		m[key(it)] = true
	}
	return m
}

func checkUnique[T any](file string, items []T, key func(T) string) error {
	seen := make(map[string]bool, len(items))
	for _, it := range items {
		k := key(it)
		if seen[k] {
			return fmt.Errorf("%s: duplicate key %q", file, k)
		}
		seen[k] = true
	}
	return nil
}
