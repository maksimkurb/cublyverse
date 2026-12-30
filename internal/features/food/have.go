package food

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/maksimkurb/cublyverse/internal/features/food/units"
	"github.com/maksimkurb/cublyverse/internal/store/db"
	"github.com/maksimkurb/cublyverse/internal/workspace"
)

// Have is how well one ingredient line of a recipe is covered by what is at
// home (DESIGN §5, "Есть ли дома").
type Have string

const (
	// HaveYes: enough is at home.
	HaveYes Have = "have"
	// HaveLow: something is at home but not enough, or its amount cannot be
	// compared.
	HaveLow Have = "low"
	// HaveNone: nothing usable is at home.
	HaveNone Have = "none"
)

const haveEpsilon = 1e-9

// weights are an ingredient's own weights, used to put amounts in different
// units on the same scale. piece is the piece a recipe counts, shop the «шт»
// of the shopping list and «Дома» (0 = unknown).
type weights struct {
	piece, ml, shop float64
	unit            map[string]float64
}

// newWeights reads the weights of an ingredient; measure is its default unit in
// the dictionary, nil when it has none.
func newWeights(piece, ml *float64, unitGrams []byte, measure *string) weights {
	w := weights{}
	if piece != nil {
		w.piece = *piece
	}
	if ml != nil {
		w.ml = *ml
	}
	if len(unitGrams) > 0 {
		_ = json.Unmarshal(unitGrams, &w.unit)
	}
	m := ""
	if measure != nil {
		m = *measure
	}
	w.shop = units.ShopPieceGrams(m, w.piece, w.unit)
	return w
}

// stockGrams is grams for an amount of «Дома»: one «шт» is what was bought (a
// head of garlic), not what a recipe counts (a clove).
func (w weights) stockGrams(qty float64, unit string) (float64, bool) {
	if canonUnit(unit) == "pcs" {
		return qty * w.shop, w.shop > 0
	}
	return w.grams(qty, unit)
}

// grams converts qty of unit to grams the way the recipe importer does: the
// ingredient's own weight for the unit, else the typical weight of a unit that
// has one, else the weight of a piece.
func (w weights) grams(qty float64, unit string) (float64, bool) {
	piece := w.unit[unit]
	if piece <= 0 {
		if g, ok := units.DefaultGrams(unit); ok {
			piece = g
		} else {
			piece = w.piece
		}
	}
	return units.Grams(qty, unit, piece, w.ml)
}

// HaveNeed is the amount a recipe line asks for, already scaled to the
// portions.
type HaveNeed struct {
	// Staple is true for a basic product (salt, oil, spices).
	Staple bool
	// Qty and Unit are the amount as written; Grams its weight when known. A
	// line with neither ("to taste") is satisfied by any "have" row.
	Qty   *float64
	Unit  string
	Grams *float64
	w     weights
}

// HaveRow is one pantry row of the ingredient.
type HaveRow struct {
	Qty       *float64
	Unit      string
	Level     string
	ExpiresOn pgtype.Date
}

func canonUnit(u string) string {
	if u == "" {
		return "pcs"
	}
	return u
}

// HaveState decides whether the rows of one ingredient cover the need today.
//
// A staple is present until a row marks it out (a live "have" row overrides
// that). Otherwise expired rows are ignored; a "have" row without a quantity,
// or "have" rows that add up (in grams, or in the same unit) to at least the
// need, give HaveYes; less, an amount that cannot be converted, or only "low"
// rows give HaveLow; no rows or only "out" ones give HaveNone.
func HaveState(need HaveNeed, rows []HaveRow, today time.Time) Have {
	live := func(r HaveRow) bool {
		_, expired := Expiry(r.ExpiresOn, today)
		return !expired
	}
	if need.Staple {
		out, have := false, false
		for _, r := range rows {
			switch {
			case r.Level == LevelOut:
				out = true
			case r.Level == LevelHave && live(r):
				have = true
			}
		}
		if out && !have {
			return HaveNone
		}
		return HaveYes
	}
	needGrams := need.Grams
	if needGrams == nil && need.Qty != nil {
		if g, ok := need.w.grams(*need.Qty, need.Unit); ok {
			needGrams = &g
		}
	}
	var (
		anyHave, anyLow bool
		sumGrams        float64
		sumSame         float64
	)
	for _, r := range rows {
		if !live(r) {
			continue
		}
		switch r.Level {
		case LevelLow:
			anyLow = true
		case LevelHave:
			if r.Qty == nil {
				return HaveYes
			}
			anyHave = true
			if g, ok := need.w.stockGrams(*r.Qty, r.Unit); ok {
				sumGrams += g
			}
			if canonUnit(r.Unit) == canonUnit(need.Unit) {
				sumSame += *r.Qty
			}
		}
	}
	if !anyHave {
		if anyLow {
			return HaveLow
		}
		return HaveNone
	}
	if need.Qty == nil && needGrams == nil {
		return HaveYes
	}
	if needGrams != nil && sumGrams+haveEpsilon >= *needGrams {
		return HaveYes
	}
	if need.Qty != nil && sumSame+haveEpsilon >= *need.Qty {
		return HaveYes
	}
	return HaveLow
}

// HaveRequest asks about one recipe; Servings 0 means the portions of the
// recipe itself.
type HaveRequest struct {
	RecipeID string
	Servings int
}

// RecipeHave counts how the ingredient lines of a recipe are covered.
type RecipeHave struct {
	Have, Low, None, Total int
	// Share is Have / Total, 0 for a recipe without ingredient lines.
	Share float64
}

// HaveAtHome computes, for each recipe visible to the space, how many of its
// ingredient lines are at home. A line whose ingredient is not recognised
// counts as none, and so do pantry rows that are not recognised: only rows
// with an ingredient_id are looked at. Recipes that are not in the catalogue
// or the space are left out of the result.
func (s *Service) HaveAtHome(ctx context.Context, userID, workspaceID string, reqs []HaveRequest) (map[string]RecipeHave, error) {
	ws, today, err := s.spaceToday(ctx, userID, workspaceID)
	if err != nil {
		return nil, err
	}
	out := map[string]RecipeHave{}
	byID := map[pgtype.UUID]HaveRequest{}
	var ids []pgtype.UUID
	for _, r := range reqs {
		id, err := workspace.ParseID(r.RecipeID)
		if err != nil {
			continue
		}
		if _, dup := byID[id]; !dup {
			ids = append(ids, id)
		}
		byID[id] = r
	}
	if len(ids) == 0 {
		return out, nil
	}
	q := s.st.Queries()
	recipes, err := q.FoodVisibleRecipeServings(ctx, db.FoodVisibleRecipeServingsParams{Ids: ids, WorkspaceID: ws})
	if err != nil {
		return nil, fmt.Errorf("read recipes: %w", err)
	}
	servings := map[pgtype.UUID]int32{}
	for _, r := range recipes {
		if r.Servings != nil {
			servings[r.ID] = *r.Servings
		}
		out[workspace.FormatID(r.ID)] = RecipeHave{}
	}
	lines, err := q.FoodRecipeHaveLines(ctx, db.FoodRecipeHaveLinesParams{Ids: ids, WorkspaceID: ws})
	if err != nil {
		return nil, fmt.Errorf("read recipe lines: %w", err)
	}
	pantry, err := q.ListFoodPantryItems(ctx, ws)
	if err != nil {
		return nil, fmt.Errorf("list pantry: %w", err)
	}
	rows := map[pgtype.UUID][]HaveRow{}
	for _, p := range pantry {
		if !p.IngredientID.Valid {
			continue
		}
		r := HaveRow{Qty: p.Qty, Level: p.Level, ExpiresOn: p.ExpiresOn}
		if p.Unit != nil {
			r.Unit = *p.Unit
		}
		rows[p.IngredientID] = append(rows[p.IngredientID], r)
	}
	for _, l := range lines {
		factor := 1.0
		if want := byID[l.RecipeID].Servings; want > 0 && servings[l.RecipeID] > 0 {
			factor = float64(want) / float64(servings[l.RecipeID])
		}
		state := HaveNone
		if l.IngredientID.Valid {
			need := HaveNeed{Staple: l.Staple, w: newWeights(l.PieceGrams, l.MlGrams, l.UnitGrams, l.SuggestUnit)}
			if l.Qty != nil {
				v := *l.Qty * factor
				need.Qty = &v
			}
			if l.Unit != nil {
				need.Unit = *l.Unit
			}
			if l.Grams != nil {
				v := *l.Grams * factor
				need.Grams = &v
			}
			state = HaveState(need, rows[l.IngredientID], today)
		}
		key := workspace.FormatID(l.RecipeID)
		res := out[key]
		res.Total++
		switch state {
		case HaveYes:
			res.Have++
		case HaveLow:
			res.Low++
		default:
			res.None++
		}
		res.Share = float64(res.Have) / float64(res.Total)
		out[key] = res
	}
	return out, nil
}
