// Package shopping computes the "Купить" list on read (DESIGN §5).
//
// The list is never stored: only the facts are (plan entries, pantry rows,
// manual lines, overrides and purchases). Build is pure, so the same inputs
// always give the same lines and table tests cover the rules without a
// database.
package shopping

import (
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

// epsilon treats tiny remainders as closed.
const epsilon = 1e-9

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
	Dish       Dish
	Status     string
	CookMode   string
	Needs      []Need
}

// PantryRow is one "Дома" row of the product.
type PantryRow struct {
	ProductKey  string
	Qty         *float64
	Unit        string
	Level       string
	Expired     bool
	FromPurchase bool
	Recognised  bool
}

// Manual is one hand-added line of the week.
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

// Override is a hand edit of a computed row: another quantity or hidden.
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
}

// ManualPart is a hand-added part of the line with its author.
type ManualPart struct {
	ID          string
	Name        string
	Qty         *float64
	Unit        string
	AddedBy     string
	AddedByName string
	Origin      string
}

// Line is one row of the computed list. One product_key may give several
// lines: the grams total, one line per unit that cannot be converted, and one
// line without a quantity for "по вкусу". All of them share the product key,
// sources and hand-added parts; an override or a purchase applies to all of
// them.
type Line struct {
	ProductKey string
	Name       string
	Aisle      string
	Qty        *float64
	Unit       string
	NoQty      bool
	Sources    []Source
	Manual     []ManualPart
	Bought     bool
	BoughtQty  *float64
	BoughtUnit string
	Hidden     bool
	Edited     bool
}

// canonUnit maps a bare count to pcs so pantry and plan rows in "" and "pcs"
// subtract from each other.
func canonUnit(u string) string {
	if u == "" {
		return "pcs"
	}
	return u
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

// acc sums one product: the grams-convertible needs in grams, the rest per
// unit, and the dishes behind each part.
type acc struct {
	grams   float64
	hasG    bool
	byUnit  map[string]float64
	sources []Source
	gsrc    []Source
	usrc    map[string][]Source
	noQty   []Source
	name    string
}

func newAcc() *acc { return &acc{byUnit: map[string]float64{}, usrc: map[string][]Source{}} }

// addNeed folds one scaled need into the accumulator.
func (a *acc) addNeed(p Product, n Need) {
	if n.Qty == nil && n.Grams == nil {
		a.noQty = append(a.noQty, Source{RecipeID: n.Dish.RecipeID, Title: n.Dish.Title})
		return
	}
	src := Source{RecipeID: n.Dish.RecipeID, Title: n.Dish.Title}
	if n.Grams != nil {
		a.grams += *n.Grams
		a.hasG = true
		a.gsrc = append(a.gsrc, src)
		a.sources = append(a.sources, src)
		return
	}
	qty := *n.Qty
	if g, ok := grams(p, qty, n.Unit); ok {
		a.grams += g
		a.hasG = true
		a.gsrc = append(a.gsrc, src)
		a.sources = append(a.sources, src)
		return
	}
	u := canonUnit(n.Unit)
	a.byUnit[u] += qty
	a.usrc[u] = append(a.usrc[u], src)
	a.sources = append(a.sources, src)
}

// subtractPantry removes what is at home from the accumulator. It reports
// whether a "have" row without a quantity closed the product. Rows from the
// purchases of this week, expired rows and unrecognised rows never subtract
// (DESIGN §5); "low" and "out" never close.
func (a *acc) subtractPantry(p Product, rows []PantryRow) (closed bool) {
	if p.Staple {
		out, have := false, false
		for _, r := range rows {
			switch {
			case r.Expired:
				continue
			case r.Level == LevelOut:
				out = true
			case r.Level == LevelHave && r.Recognised && !r.FromPurchase:
				have = true
			}
		}
		// A staple is present until marked out (F6-1 rule): no "out" row
		// closes the product, "out" alone opens the full need, "out" with a
		// live "have" stays closed.
		if !out || have {
			return true
		}
		return false
	}
	var sumG float64
	var sumUnit = map[string]float64{}
	for _, r := range rows {
		if r.Expired || r.FromPurchase || !r.Recognised {
			continue
		}
		if r.Level != LevelHave {
			continue
		}
		if r.Qty == nil {
			return true
		}
		if g, ok := grams(p, *r.Qty, r.Unit); ok {
			sumG += g
		}
		sumUnit[canonUnit(r.Unit)] += *r.Qty
	}
	if a.hasG {
		a.grams -= sumG
		if a.grams < epsilon {
			a.grams = 0
			a.hasG = false
			a.gsrc = nil
		}
	}
	for u, want := range a.byUnit {
		want -= sumUnit[u]
		if want < epsilon {
			delete(a.byUnit, u)
			delete(a.usrc, u)
		} else {
			a.byUnit[u] = want
		}
	}
	return false
}

// addManual folds one hand-added line into the accumulator, after the pantry
// was subtracted and overrides were applied. Lines without a quantity never
// join the totals; the caller emits a separate "no quantity" row for them when
// any plan or manual part needs it.
func (a *acc) addManual(p Product, m Manual) ManualPart {
	part := ManualPart{ID: m.ID, Name: m.Name, Qty: m.Qty, Unit: m.Unit,
		AddedBy: m.AddedBy, AddedByName: m.AddedByName, Origin: m.Origin}
	if m.Qty == nil {
		return part
	}
	if g, ok := grams(p, *m.Qty, m.Unit); ok {
		a.grams += g
		a.hasG = true
		return part
	}
	u := canonUnit(m.Unit)
	a.byUnit[u] += *m.Qty
	return part
}

// Build computes the shopping list from the plan, pantry, purchases, manual
// lines and overrides (DESIGN §5). Only entries with status planned and
// cook_mode cook give products: leftovers, cooked and skipped give nothing.
// The result is ordered by the aisle order of the space, then by name.
func Build(entries []Entry, pantry map[string][]PantryRow, products map[string]Product,
	manual []Manual, overrides map[string]Override, purchases map[string]Purchase,
	aisleOrder []string) []Line {
	accs := map[string]*acc{}
	dishOf := map[string]Dish{}
	for _, e := range entries {
		if e.Status != StatusPlanned || e.CookMode != CookModeCook {
			continue
		}
		dishOf[e.Dish.RecipeID] = e.Dish
		for _, n := range e.Needs {
			a := accs[n.ProductKey]
			if a == nil {
				a, accs[n.ProductKey] = newAcc(), newAcc()
				a = accs[n.ProductKey]
			}
			p := products[n.ProductKey]
			if a.name == "" {
				if p.Name != "" {
					a.name = p.Name
				} else {
					a.name = strings.TrimSpace(n.Dish.Title)
				}
			}
			a.addNeed(p, n)
		}
	}
	// Manual-only products have no accumulator yet; their display name is the
	// hand-written text.
	for _, m := range manual {
		a := accs[m.ProductKey]
		if a == nil {
			a, accs[m.ProductKey] = newAcc(), newAcc()
			a = accs[m.ProductKey]
		}
		if a.name == "" {
			if p := products[m.ProductKey]; p.Name != "" {
				a.name = p.Name
			} else {
				a.name = strings.TrimSpace(m.Name)
			}
		}
	}

	order := map[string]int{}
	for i, code := range aisleOrder {
		order[code] = i
	}

	var out []Line
	for key, a := range accs {
		p := products[key]
		name := a.name
		if name == "" {
			name = productName(p, key)
		}
		// Pantry subtraction, except for manual-only products without a
		// catalogue entry (nothing to subtract from).
		closed := false
		if rows, ok := pantry[key]; ok && (a.hasG || len(a.byUnit) > 0 || len(a.noQty) > 0) {
			closed = a.subtractPantry(p, rows)
		} else if p.Staple && len(rowsOf(pantry, key)) == 0 {
			// No "out" row: a staple is present (DESIGN §5).
			if a.hasG || len(a.byUnit) > 0 {
				closed = true
			}
		}
		if closed {
			continue
		}

		ov := overrides[key]
		edited := false
		if ov.Qty != nil {
			a.grams, a.hasG = *ov.Qty, true
			if ov.Unit != "" {
				// An override in its own unit replaces the computed total.
				if canonUnit(ov.Unit) != "g" {
					a.byUnit = map[string]float64{canonUnit(ov.Unit): *ov.Qty}
					a.hasG = false
					a.grams = 0
				}
			} else {
				a.byUnit = map[string]float64{}
			}
			edited = true
		} else if ov.Unit != "" {
			edited = true
		}

		var parts []ManualPart
		hasManualNoQty := false
		for _, m := range manual {
			if m.ProductKey != key {
				continue
			}
			if m.Qty == nil {
				hasManualNoQty = true
			}
			parts = append(parts, a.addManual(p, m))
		}
		// An override quantity replaces the computed total but manual lines
		// are added after it, so they survive (DESIGN §5 order).
		if ov.Qty != nil && len(parts) == 0 {
			// Nothing more to do: the single total stands.
		}

		pur, bought := purchases[key]
		aisle := p.Aisle
		if aisle == "" {
			aisle = "other"
		}
		base := Line{ProductKey: key, Name: name, Aisle: aisle,
			Sources: dedupSources(a.sources),
			Manual:  parts, Hidden: ov.Hidden, Edited: edited}
		if bought {
			base.Bought = true
			base.BoughtQty = pur.Qty
			base.BoughtUnit = pur.Unit
		}
		if ov.Hidden {
			// Hidden lines are still returned so the client can restore
			// them; they carry the computed quantity.
			base.Hidden = true
		}
		emitted := false
		if a.hasG && a.grams >= epsilon {
			q := a.grams
			unit := "g"
			if ov.Qty != nil && ov.Unit != "" {
				unit = ov.Unit
			}
			l := base
			l.Qty, l.Unit = &q, unit
			l.Sources = dedupSources(a.gsrc)
			out = append(out, l)
			emitted = true
		}
		for u, q := range a.byUnit {
			if q < epsilon {
				continue
			}
			l := base
			qq := q
			uu := u
			if uu == "pcs" {
				uu = ""
			}
			// An override in its own unit already collapsed the totals.
			l.Qty, l.Unit = &qq, uu
			l.Sources = append([]Source{}, a.usrc[u]...)
			out = append(out, l)
			emitted = true
		}
		if len(a.noQty) > 0 || hasManualNoQty {
			l := base
			l.NoQty = true
			l.Sources = append([]Source{}, a.noQty...)
			out = append(out, l)
			emitted = true
		}
		if !emitted && (ov.Hidden || bought) {
			// A hidden or bought product with nothing left still shows so
			// it can be restored or unbought.
			out = append(out, base)
		}
		_ = dishOf
	}

	sort.Slice(out, func(i, j int) bool {
		oi, okI := order[out[i].Aisle]
		oj, okJ := order[out[j].Aisle]
		if okI && okJ && oi != oj {
			return oi < oj
		}
		if okI != okJ {
			return okI
		}
		if out[i].Aisle != out[j].Aisle {
			return out[i].Aisle < out[j].Aisle
		}
		if out[i].Name != out[j].Name {
			return strings.ToLower(out[i].Name) < strings.ToLower(out[j].Name)
		}
		return out[i].ProductKey < out[j].ProductKey
	})
	return out
}

func rowsOf(pantry map[string][]PantryRow, key string) []PantryRow { return pantry[key] }

// dedupSources merges source lists without repeats, keeping the order.
func dedupSources(lists ...[]Source) []Source {
	seen := map[string]bool{}
	var out []Source
	for _, l := range lists {
		for _, s := range l {
			k := s.RecipeID + "\x00" + s.Title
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
