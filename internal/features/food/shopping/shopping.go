// Package shopping computes the "Купить" list on read (DESIGN §5).
//
// The list is user-managed: only the explicit lines people added (manual,
// voice, agent or the «добавить всё для рецептов» button) become rows. The
// plan and the pantry never add or remove rows; they only annotate them:
// sources names the dishes of the current week plan that need the product and
// Have says how the line is covered by what is at home. Build is pure, so the
// same inputs always give the same lines and table tests cover the rules
// without a database.
package shopping

import (
	"math"
	"sort"
	"strings"

	"github.com/maksimkurb/cublyverse/internal/features/food/units"
)

// Levels of pantry rows (DESIGN §2).
const (
	LevelHave = "have"
	LevelLow  = "low"
	LevelOut  = "out"
)

// Statuses and cook modes of plan entries (DESIGN §2).
const (
	StatusPlanned = "planned"
	CookModeCook  = "cook"
)

// Annotation of how a shopping line is covered by what is at home.
const (
	HaveHave = "have"
	HaveLow  = "low"
	HaveNone = "none"
)

// epsilon treats tiny remainders as closed.
const epsilon = 1e-9

// roundSlack keeps a float error from asking for one more piece.
const roundSlack = 1e-6

// usedUpQty is the quantity below which a "есть" row holds nothing.
const usedUpQty = 0.001

// Product is what a product_key stands for: a reference ingredient
// ("ing:<id>") or a free-text name ("name:<normalized>"). Weights convert
// quantities in different units to grams the way the importer does.
type Product struct {
	Key        string
	Name       string
	Aisle      string
	Staple     bool
	PieceGrams float64
	MlGrams    float64
	UnitGrams  map[string]float64
	// Measure is the dictionary's default unit of the product (kg, g, l, ml
	// or pcs), "" when it has none. Merged amounts are shown in it.
	Measure string
}

// Dish is one recipe that needs products.
type Dish struct {
	RecipeID string
	Title    string
}

// Need is one ingredient line of a dish standing in the plan, already scaled
// to the portions of the entry. A nil Qty and nil Grams is a line without a
// number ("по вкусу", "пучок", bare text): it never sums and is shown next to
// the numeric line of the same product.
type Need struct {
	ProductKey string
	Qty        *float64
	Unit       string
	Grams      *float64
	Dish       Dish
}

// Entry is one dish standing in the plan week.
type Entry struct {
	Dish     Dish
	Day      string
	Status   string
	CookMode string
	Needs    []Need
}

// PantryRow is one "Дома" row of the product.
type PantryRow struct {
	ProductKey   string
	Qty          *float64
	Unit         string
	Level        string
	Expired      bool
	FromPurchase bool
	Recognised   bool
}

// Manual is one explicit line of the week (hand-added, voice, agent or
// recipe).
type Manual struct {
	ID          string
	ProductKey  string
	Name        string
	Qty         *float64
	Unit        string
	AddedBy     string
	AddedByName string
	Origin      string
}

// Override is a hand edit of a row: another total quantity or hidden.
type Override struct {
	Qty    *float64
	Unit   string
	Hidden bool
}

// Purchase marks the product as bought with the quantity of the purchase.
type Purchase struct {
	Qty  *float64
	Unit string
}

// Source is a dish that needs the line.
type Source struct {
	RecipeID string
	Title    string
	Day      string
}

// ManualPart is an explicit part of the row with its author.
type ManualPart struct {
	ID          string
	Name        string
	Qty         *float64
	Unit        string
	AddedBy     string
	AddedByName string
	Origin      string
}

// Amount is one quantity of a product that does not sum with the others.
type Amount struct {
	Qty  float64
	Unit string
}

// Line is one row of the shopping list: exactly one per product_key. Qty is
// the grams total (or the first unit that cannot be converted), More holds the
// other units («225 г + 2 пучка»). A line without a number ("по вкусу") is
// absorbed by the numbers; NoQty is set only when there are none.
type Line struct {
	ProductKey string
	Name       string
	Aisle      string
	Qty        *float64
	Unit       string
	More       []Amount
	NoQty      bool
	Sources    []Source
	Have       string
	Manual     []ManualPart
	Bought     bool
	BoughtQty  *float64
	BoughtUnit string
	Hidden     bool
	Edited     bool
}

// Needed is one product line a recipe plan asks for, grouped and summed like
// a shopping line would be but without any pantry subtraction. It is what the
// «добавить всё для рецептов» action turns into explicit shopping lines.
type Needed struct {
	ProductKey string
	Name       string
	Aisle      string
	Qty        *float64
	Unit       string
	NoQty      bool
}

// canonUnit maps a bare count to pcs so pantry and plan rows in "" and "pcs"
// subtract from each other.
func canonUnit(u string) string {
	if u == "" {
		return "pcs"
	}
	return u
}

// keepsOwnUnit reports whether a single-group line should keep its natural
// mass/volume unit instead of being converted to grams by product density.
func keepsOwnUnit(u string) bool {
	switch u {
	case "g", "kg", "ml", "l":
		return true
	default:
		return false
	}
}

// byUnitKey returns the only key of a one-element unit map.
func byUnitKey(m map[string]float64) string {
	for k := range m {
		return k
	}
	return ""
}

// grams converts qty of unit to grams with the product's own weights, the
// typical weight of the unit, or the piece weight — the same order the recipe
// importer uses (DESIGN §3).
func grams(p Product, qty float64, unit string) (float64, bool) {
	own := p.UnitGrams[unit]
	if own <= 0 {
		if g, ok := units.DefaultGrams(unit); ok {
			own = g
		} else {
			own = p.PieceGrams
		}
	}
	return units.Grams(qty, unit, own, p.MlGrams)
}

// originRecipe marks a line the server or a recipe card computed from recipes:
// a need, not something a person asked for.
const originRecipe = "recipe"

// shopPiece is the weight of one «шт» of the product in the list and «Дома».
func shopPiece(p Product) float64 {
	return units.ShopPieceGrams(p.Measure, p.PieceGrams, p.UnitGrams)
}

// stockGrams converts an amount of a list line, a purchase or a "Дома" row to
// grams. It differs from grams, which reads recipe amounts, in what one «шт»
// weighs: a head of garlic here, a clove there.
func stockGrams(p Product, qty float64, unit string) (float64, bool) {
	if canonUnit(unit) == "pcs" {
		if g := shopPiece(p); g > 0 {
			return qty * g, true
		}
		return 0, false
	}
	return grams(p, qty, unit)
}

// NormalizeName maps free text to the name: part of a product_key: lowercase,
// "ё" as "е", trimmed and single-spaced.
func NormalizeName(s string) string {
	s = strings.ToLower(s)
	s = strings.ReplaceAll(s, "ё", "е")
	s = strings.Join(strings.Fields(s), " ")
	return s
}

// KeyForIngredient is the product_key of a reference ingredient.
func KeyForIngredient(id string) string { return "ing:" + id }

// KeyForName is the product_key of free text.
func KeyForName(name string) string { return "name:" + NormalizeName(name) }

// productName prefers the catalogue name, falling back to the first raw text.
func productName(p Product, fallback string) string {
	if p.Name != "" {
		return p.Name
	}
	return fallback
}

// PlanNeeds groups the products a recipe plan asks for: grams-convertible
// needs sum in grams, the rest per unit and lines without a number stay a
// separate "по вкусу" row. Leftovers, cooked and skipped give nothing. The
// result follows the aisle order, then name.
func PlanNeeds(entries []Entry, products map[string]Product, aisleOrder []string) []Needed {
	type acc struct {
		grams  float64
		hasG   bool
		byUnit map[string]float64
		noQty  bool
	}
	accs := map[string]*acc{}
	for _, e := range entries {
		if e.Status != StatusPlanned || e.CookMode != CookModeCook {
			continue
		}
		for _, n := range e.Needs {
			a := accs[n.ProductKey]
			if a == nil {
				a = &acc{byUnit: map[string]float64{}}
				accs[n.ProductKey] = a
			}
			p := products[n.ProductKey]
			if n.Qty == nil && n.Grams == nil {
				a.noQty = true
				continue
			}
			if n.Grams != nil {
				a.grams += *n.Grams
				a.hasG = true
				continue
			}
			if g, ok := grams(p, *n.Qty, n.Unit); ok {
				a.grams += g
				a.hasG = true
				continue
			}
			a.byUnit[canonUnit(n.Unit)] += *n.Qty
		}
	}

	var out []Needed
	for key, a := range accs {
		p := products[key]
		name := productName(p, strings.TrimPrefix(key, "name:"))
		aisle := p.Aisle
		if aisle == "" {
			aisle = "other"
		}
		base := Needed{ProductKey: key, Name: name, Aisle: aisle}
		if a.hasG && a.grams >= epsilon {
			q := a.grams
			l := base
			l.Qty, l.Unit = &q, "g"
			out = append(out, l)
		}
		for _, u := range sortedUnitKeys(a.byUnit) {
			q := a.byUnit[u]
			if q < epsilon {
				continue
			}
			qq, uu := q, u
			if uu == "pcs" {
				uu = ""
			}
			l := base
			l.Qty, l.Unit = &qq, uu
			out = append(out, l)
		}
		if a.noQty {
			l := base
			l.NoQty = true
			out = append(out, l)
		}
	}
	sortNeeded(out, aisleOrder)
	return out
}

// Build computes the explicit shopping list of the week from its lines,
// overrides and purchases, annotating every row with the planned dishes that
// need the product and how it is covered at home. Only entries with status
// planned and cook_mode cook contribute annotations: leftovers, cooked and
// skipped contribute nothing. The result is ordered by the aisle order of the
// space, then by name.
func Build(entries []Entry, pantry map[string][]PantryRow, products map[string]Product,
	manual []Manual, overrides map[string]Override, purchases map[string]Purchase,
	aisleOrder []string) []Line {
	// Two annotations come from the plan: the dishes that need the product.
	sourcesByKey := map[string][]Source{}
	for _, e := range entries {
		if e.Status != StatusPlanned || e.CookMode != CookModeCook {
			continue
		}
		for _, n := range e.Needs {
			sourcesByKey[n.ProductKey] = append(sourcesByKey[n.ProductKey],
				Source{RecipeID: n.Dish.RecipeID, Title: n.Dish.Title, Day: e.Day})
		}
	}
	// The list itself is exactly the explicit lines grouped by product.
	var keyOrder []string
	byKey := map[string][]Manual{}
	for _, m := range manual {
		if _, ok := byKey[m.ProductKey]; !ok {
			keyOrder = append(keyOrder, m.ProductKey)
		}
		byKey[m.ProductKey] = append(byKey[m.ProductKey], m)
	}

	var out []Line
	for _, key := range keyOrder {
		ms := byKey[key]
		p := products[key]
		name := p.Name
		if name == "" {
			for _, m := range ms {
				if trimmed := strings.TrimSpace(m.Name); trimmed != "" {
					name = trimmed
					break
				}
			}
		}
		if name == "" {
			name = strings.TrimPrefix(key, "name:")
		}

		parts := make([]ManualPart, 0, len(ms))
		typed, needed := map[string]float64{}, map[string]float64{}
		hasNoQty := false
		for _, m := range ms {
			parts = append(parts, ManualPart{ID: m.ID, Name: m.Name, Qty: m.Qty, Unit: m.Unit,
				AddedBy: m.AddedBy, AddedByName: m.AddedByName, Origin: m.Origin})
			if m.Qty == nil {
				hasNoQty = true
				continue
			}
			if m.Origin == originRecipe {
				needed[canonUnit(m.Unit)] += *m.Qty
			} else {
				typed[canonUnit(m.Unit)] += *m.Qty
			}
		}
		byUnit, gramsTotal, hasG := merge(p, typed, needed)

		ov := overrides[key]
		edited := false
		if ov.Qty != nil {
			edited = true
			gramsTotal, hasG = 0, false
			byUnit = map[string]float64{}
			if ov.Unit != "" && canonUnit(ov.Unit) != "g" {
				byUnit[canonUnit(ov.Unit)] = *ov.Qty
			} else {
				gramsTotal, hasG = *ov.Qty, true
			}
		} else if ov.Unit != "" {
			edited = true
		}

		aisle := p.Aisle
		if aisle == "" {
			aisle = "other"
		}
		pur, bought := purchases[key]
		base := Line{ProductKey: key, Name: name, Aisle: aisle,
			Sources: dedupSources(sourcesByKey[key]), Manual: parts,
			Hidden: ov.Hidden, Edited: edited}
		if bought {
			base.Bought = true
			base.BoughtQty = pur.Qty
			base.BoughtUnit = pur.Unit
		}
		var amounts []Amount
		if hasG && gramsTotal >= epsilon {
			unit := "g"
			if ov.Qty != nil && ov.Unit != "" {
				unit = ov.Unit
			}
			amounts = append(amounts, Amount{Qty: gramsTotal, Unit: unit})
		}
		keys := sortedUnitKeys(byUnit)
		// The amount in the product's own measure is the main one.
		sort.SliceStable(keys, func(i, j int) bool { return inMeasure(p, keys[i]) && !inMeasure(p, keys[j]) })
		for _, u := range keys {
			q := byUnit[u]
			if q < epsilon {
				continue
			}
			if u == "pcs" {
				u = ""
			}
			amounts = append(amounts, Amount{Qty: q, Unit: u})
		}
		l := base
		switch {
		case len(amounts) > 0:
			q := amounts[0].Qty
			l.Qty, l.Unit, l.More = &q, amounts[0].Unit, amounts[1:]
		case hasNoQty:
			l.NoQty = true
		case !ov.Hidden && !bought:
			continue
		}
		// A hidden or bought product with nothing left still shows so it can
		// be restored or unbought.
		l.Have = haveStatus(p, pantry[key], l.Qty, l.Unit, l.NoQty)
		out = append(out, l)
	}

	sortLines(out, aisleOrder)
	return out
}

// merge sums the amounts of one product: typed are the ones people asked for,
// needed the ones computed from recipes. The result is the amounts per unit
// and, apart from them, a total in grams.
//
// A single mass or volume unit stays as entered: 500 ml of kefir stays 500 ml.
// Other amounts are shown in the product's own measure: pieces for a counted
// product, millilitres or litres for a liquid with a known density, grams
// otherwise. What does not convert stays beside the total in its own unit.
func merge(p Product, typed, needed map[string]float64) (map[string]float64, float64, bool) {
	byUnit := map[string]float64{}
	for _, m := range []map[string]float64{typed, needed} {
		for u, q := range m {
			byUnit[u] += q
		}
	}
	single := ""
	if len(byUnit) == 1 {
		single = byUnitKey(byUnit)
	}
	switch p.Measure {
	case "pcs":
		// Weights typed without any «шт» stay as typed.
		if piece := shopPiece(p); piece > 0 && (typed["pcs"] > 0 || len(typed) == 0 && len(needed) > 0) {
			return mergePieces(p, piece, typed, needed), 0, false
		}
	case "l", "ml":
		onlyNeeded := len(typed) == 0 && (single == "g" || single == "kg")
		keeps := single == "pcs" || keepsOwnUnit(single) && !onlyNeeded
		if p.MlGrams > 0 && len(byUnit) > 0 && !keeps {
			return mergeVolume(p, byUnit), 0, false
		}
	}
	// A «шт» of a product that is not weighed by the kilogram is what was
	// asked for («яйца 10», «сметана 2»).
	if single == "pcs" && p.Measure != "" && p.Measure != "kg" {
		return byUnit, 0, false
	}
	if len(byUnit) == 0 || keepsOwnUnit(single) {
		return byUnit, 0, false
	}
	var total float64
	hasG := false
	rest := map[string]float64{}
	for u, q := range byUnit {
		if g, ok := stockGrams(p, q, u); ok {
			total += g
			hasG = true
			continue
		}
		rest[u] = q
	}
	return rest, total, hasG
}

// mergePieces is merge for a counted product. Where a «шт» is the piece a
// recipe counts (eggs) everything adds up. Where it is a head, a bunch or a
// jar, the pieces asked for cover the recipes: one head of garlic on the list
// is enough for three cloves. Amounts converted from a weight round up to whole
// pieces.
func mergePieces(p Product, piece float64, typed, needed map[string]float64) map[string]float64 {
	rest := map[string]float64{}
	count := func(m map[string]float64) (pieces float64, converted bool) {
		for u, q := range m {
			if u == "pcs" {
				pieces += q
				continue
			}
			g, ok := stockGrams(p, q, u)
			if !ok {
				rest[u] += q
				continue
			}
			pieces += g / piece
			converted = true
		}
		return pieces, converted
	}
	whole := func(v float64) float64 { return math.Ceil(v - roundSlack) }
	asked, askedConverted := count(typed)
	need, needConverted := count(needed)
	total := asked + need
	switch {
	case piece != p.PieceGrams:
		if askedConverted {
			asked = whole(asked)
		}
		total = math.Max(asked, whole(need))
	case askedConverted || needConverted:
		total = whole(total)
	}
	if total > 0 {
		rest["pcs"] = total
	}
	return rest
}

// mergeVolume is merge for a liquid: one amount in millilitres, shown in litres
// from one litre on.
func mergeVolume(p Product, byUnit map[string]float64) map[string]float64 {
	rest := map[string]float64{}
	var ml, weight float64
	for u, q := range byUnit {
		if v, ok := units.Millilitres(q, u); ok {
			ml += v
			continue
		}
		if g, ok := stockGrams(p, q, u); ok {
			weight += g
			continue
		}
		rest[u] = q
	}
	ml += math.Round(weight/p.MlGrams*10) / 10
	switch {
	case ml >= 1000:
		rest["l"] = math.Round(ml) / 1000
	case ml > 0:
		rest["ml"] = ml
	}
	return rest
}

// inMeasure reports whether unit counts in the product's own measure, for the
// products whose merged amounts are not a weight.
func inMeasure(p Product, unit string) bool {
	switch p.Measure {
	case "pcs":
		return unit == "pcs"
	case "l", "ml":
		return unit == "l" || unit == "ml"
	}
	return false
}

// haveStatus tells how the products at home cover the line: «have» (covered
// or a bare "есть" row), «low» (only part is there or a low mark) or «none».
// Only rows of "Дома" count: a staple with no row is not claimed to be at
// home, whatever the planner assumes. Expired, unrecognised and used-up rows
// are ignored. It is an annotation only and never changes the line.
func haveStatus(p Product, rows []PantryRow, qty *float64, unit string, noQty bool) string {
	live := make([]PantryRow, 0, len(rows))
	for _, r := range rows {
		// A remainder like 0,0000008 g is nothing.
		usedUp := r.Level == LevelHave && r.Qty != nil && *r.Qty < usedUpQty
		if r.Expired || !r.Recognised || usedUp {
			continue
		}
		live = append(live, r)
	}
	if p.Staple {
		have, low := false, false
		for _, r := range live {
			switch r.Level {
			case LevelHave:
				have = true
			case LevelLow:
				low = true
			}
		}
		switch {
		case have:
			return HaveHave
		case low:
			return HaveLow
		default:
			return HaveNone
		}
	}
	anyHave, anyLow := false, false
	var sumG float64
	haveG := false
	unitSum := map[string]float64{}
	for _, r := range live {
		switch r.Level {
		case LevelLow:
			anyLow = true
		case LevelHave:
			anyHave = true
			if r.Qty == nil {
				return HaveHave
			}
			if g, ok := stockGrams(p, *r.Qty, r.Unit); ok {
				sumG += g
				haveG = true
			}
			unitSum[canonUnit(r.Unit)] += *r.Qty
		}
	}
	if !anyHave {
		if anyLow {
			return HaveLow
		}
		return HaveNone
	}
	if noQty || qty == nil {
		return HaveHave
	}
	if targetG, ok := stockGrams(p, *qty, unit); ok && haveG {
		switch {
		case sumG >= targetG-epsilon:
			return HaveHave
		case sumG > epsilon:
			return HaveLow
		}
	}
	if have := unitSum[canonUnit(unit)]; have > epsilon {
		if have >= *qty-epsilon {
			return HaveHave
		}
		return HaveLow
	}
	if anyLow || haveG && sumG > epsilon {
		return HaveLow
	}
	return HaveNone
}

func sortedUnitKeys(byUnit map[string]float64) []string {
	keys := make([]string, 0, len(byUnit))
	for u := range byUnit {
		keys = append(keys, u)
	}
	sort.Strings(keys)
	return keys
}

func sortLines(lines []Line, aisleOrder []string) {
	order := map[string]int{}
	for i, code := range aisleOrder {
		order[code] = i
	}
	sort.Slice(lines, func(i, j int) bool {
		a, b := lines[i], lines[j]
		if lessAisle(a.Aisle, b.Aisle, order) {
			return true
		}
		if lessAisle(b.Aisle, a.Aisle, order) {
			return false
		}
		if a.Name != b.Name {
			return strings.ToLower(a.Name) < strings.ToLower(b.Name)
		}
		if a.ProductKey != b.ProductKey {
			return a.ProductKey < b.ProductKey
		}
		if a.Unit != b.Unit {
			return a.Unit < b.Unit
		}
		return a.NoQty && !b.NoQty
	})
}

func sortNeeded(needed []Needed, aisleOrder []string) {
	order := map[string]int{}
	for i, code := range aisleOrder {
		order[code] = i
	}
	sort.Slice(needed, func(i, j int) bool {
		a, b := needed[i], needed[j]
		if lessAisle(a.Aisle, b.Aisle, order) {
			return true
		}
		if lessAisle(b.Aisle, a.Aisle, order) {
			return false
		}
		if a.Name != b.Name {
			return strings.ToLower(a.Name) < strings.ToLower(b.Name)
		}
		if a.ProductKey != b.ProductKey {
			return a.ProductKey < b.ProductKey
		}
		if a.Unit != b.Unit {
			return a.Unit < b.Unit
		}
		return a.NoQty && !b.NoQty
	})
}

// lessAisle orders aisle codes by the space order, with unknown codes after
// the known ones in alphabetical order.
func lessAisle(a, b string, order map[string]int) bool {
	oa, okA := order[a]
	ob, okB := order[b]
	if okA != okB {
		return okA
	}
	if okA && oa != ob {
		return oa < ob
	}
	return a < b
}

// dedupSources merges source lists without repeats, keeping the order.
func dedupSources(lists ...[]Source) []Source {
	seen := map[string]bool{}
	var out []Source
	for _, l := range lists {
		for _, s := range l {
			k := s.RecipeID + "\x00" + s.Title + "\x00" + s.Day
			if seen[k] {
				continue
			}
			seen[k] = true
			out = append(out, s)
		}
	}
	if out == nil {
		return []Source{}
	}
	return out
}
