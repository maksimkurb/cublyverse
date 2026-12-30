package food

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/maksimkurb/cublyverse/internal/features/food/nutrition"
	"github.com/maksimkurb/cublyverse/internal/features/food/units"
	"github.com/maksimkurb/cublyverse/internal/store/db"
	"github.com/maksimkurb/cublyverse/internal/workspace"
)

// IngredientSuggestion is one quick quantity chip of the «Дома» and
// «Купить» add forms.
type IngredientSuggestion struct {
	Qty  float64
	Unit string
}

// IngredientRef is one approved ingredient of the dictionary. DefaultUnit is
// the product's default unit (nil only when nothing is known about it) and
// DefaultQty the quick amount in it, nil when there is none (spices);
// Suggestions carries the chips, default first.
type IngredientRef struct {
	ID          string
	Name        string
	Aisle       string
	DefaultQty  *float64
	DefaultUnit *string
	Suggestions []IngredientSuggestion
}

// SearchIngredients looks up the approved ingredient dictionary by a prefix
// over the folded name and synonyms (DESIGN §3 «Разбор ингредиентов»,
// F2-4). The query is folded like the catalogue index (lower case, «ё» as
// «е»): «свек», «свёкла» and «буряк» all find свекла. An empty query returns
// an empty list without touching the reference table.
func (s *Service) SearchIngredients(ctx context.Context, userID, workspaceID, query string, limit int) ([]IngredientRef, error) {
	if _, err := s.Space(ctx, userID, workspaceID); err != nil {
		return nil, err
	}
	folded := strings.TrimSpace(nutrition.Normalize(query))
	if folded == "" {
		return []IngredientRef{}, nil
	}
	if limit < 1 || limit > 50 {
		limit = 20
	}
	rows, err := s.st.Queries().SearchFoodIngredients(ctx, db.SearchFoodIngredientsParams{
		Query:    folded,
		RowLimit: int32(limit),
	})
	if err != nil {
		return nil, fmt.Errorf("search ingredients: %w", err)
	}
	ws, err := workspace.ParseID(workspaceID)
	if err != nil {
		return nil, workspace.ErrNotFound
	}
	ids := make([]pgtype.UUID, len(rows))
	for i, row := range rows {
		ids[i] = row.ID
	}
	household, err := s.householdUnits(ctx, ws, ids)
	if err != nil {
		return nil, err
	}
	out := make([]IngredientRef, 0, len(rows))
	for _, row := range rows {
		ref := IngredientRef{
			ID:          workspace.FormatID(row.ID),
			Name:        row.Name,
			Aisle:       row.Aisle,
			Suggestions: []IngredientSuggestion{},
		}
		qty, unit := suggestDefault(suggestInput{
			Aisle:       row.Aisle,
			PieceGrams:  row.PieceGrams,
			MlGrams:     row.MlGrams,
			UnitGrams:   row.UnitGrams,
			Spicy:       row.Spicy,
			SuggestQty:  row.SuggestQty,
			SuggestUnit: row.SuggestUnit,
		})
		if own := household[row.ID]; own != "" {
			qty, unit = inUnit(qty, unit, own), &own
		}
		ref.DefaultQty, ref.DefaultUnit = qty, unit
		if qty != nil {
			ref.Suggestions = suggestVariants(*qty, *unit)
		}
		out = append(out, ref)
	}
	return out, nil
}

// inUnit moves the quick amount into the household's unit. Only the same
// measure converts (kg and g, l and ml); else there is no amount, since «1 кг»
// says nothing about how many pieces to offer.
func inUnit(qty *float64, from *string, to string) *float64 {
	if qty == nil || from == nil {
		return nil
	}
	if *from == to {
		return qty
	}
	var factor float64
	switch {
	case *from == "kg" && to == "g", *from == "l" && to == "ml":
		factor = 1000
	case *from == "g" && to == "kg", *from == "ml" && to == "l":
		factor = 0.001
	default:
		return nil
	}
	v := *qty * factor
	return &v
}

// suggestInput is everything the quick-amount hint derives from: the seed
// pin (suggest_qty/suggest_unit) and the dictionary weights.
type suggestInput struct {
	Aisle       string
	PieceGrams  *float64
	MlGrams     *float64
	UnitGrams   []byte
	Spicy       bool
	SuggestQty  *float64
	SuggestUnit *string
}

// suggestDefault is the default unit of a product and the quick amount of the
// add forms in it. The reviewed pin of the seed wins (milk 1 l, butter 200 g);
// a product added later without one is derived from the dictionary weights,
// then from the aisle, and always gets one of units.Basic where they allow it.
// The amount is nil for spices and when only the aisle speaks.
func suggestDefault(in suggestInput) (*float64, *string) {
	of := func(qty float64, unit string) (*float64, *string) { return &qty, &unit }
	only := func(unit string) (*float64, *string) { return nil, &unit }
	if in.SuggestUnit != nil && units.IsBasic(*in.SuggestUnit) {
		if in.SuggestQty != nil && *in.SuggestQty > 0 {
			return in.SuggestQty, in.SuggestUnit
		}
		return nil, in.SuggestUnit
	}
	if in.Spicy {
		return only("g")
	}
	// A product with its own pack weight (a can, a box) is counted.
	if len(in.UnitGrams) > 0 {
		var weights map[string]float64
		if err := json.Unmarshal(in.UnitGrams, &weights); err == nil && len(weights) > 0 {
			return of(1, "pcs")
		}
	}
	piece := 0.0
	if in.PieceGrams != nil {
		piece = *in.PieceGrams
	}
	if piece > 0 {
		switch {
		case in.Aisle == "bread":
			return of(1, "pcs")
		case in.Aisle == "produce" && piece >= 50 && piece <= 300:
			return of(1, "kg")
		case in.Aisle == "produce" && piece < 50:
			return of(500, "g")
		case in.Aisle == "meat_fish" && piece >= 250:
			return of(1, "pcs")
		case in.Aisle == "meat_fish":
			return of(500, "g")
		default:
			return of(niceCount(500/piece), "pcs")
		}
	}
	if in.MlGrams != nil && *in.MlGrams > 0 {
		switch in.Aisle {
		case "dairy":
			return of(500, "g")
		case "other":
			return of(1, "l")
		default:
			return of(1, "kg")
		}
	}
	switch in.Aisle {
	case "produce", "meat_fish":
		return only("kg")
	case "dairy", "grocery", "frozen":
		return only("g")
	case "bread":
		return only("pcs")
	}
	return nil, nil
}

// niceCount rounds a piece count to a pack-like number (10 eggs, 30 tea bags).
func niceCount(n float64) float64 {
	for _, step := range []float64{1, 2, 3, 4, 5, 6, 10, 20, 30} {
		if n <= step*1.2 {
			return step
		}
	}
	return 30
}

// suggestVariants expands the preselected amount into the quick chips:
// the default first, then half and double when they stay positive.
func suggestVariants(qty float64, unit string) []IngredientSuggestion {
	out := []IngredientSuggestion{{Qty: qty, Unit: unit}}
	if half := qty / 2; half >= 1 && half != qty {
		out = append(out, IngredientSuggestion{Qty: half, Unit: unit})
	}
	if len(out) < 3 {
		out = append(out, IngredientSuggestion{Qty: qty * 2, Unit: unit})
	}
	return out
}

// ingredientRefs resolves ingredient ids to names and aisles for display. A
// missing row (deleted since) is skipped; drafts are shown: the member picked
// them when they were approved.
func (s *Service) ingredientRefs(ctx context.Context, ids []pgtype.UUID) ([]IngredientRef, error) {
	if len(ids) == 0 {
		return []IngredientRef{}, nil
	}
	rows, err := s.st.Queries().ListFoodIngredientRefs(ctx, ids)
	if err != nil {
		return nil, fmt.Errorf("list ingredient refs: %w", err)
	}
	byID := make(map[string]IngredientRef, len(rows))
	for _, row := range rows {
		byID[workspace.FormatID(row.ID)] = IngredientRef{
			ID:    workspace.FormatID(row.ID),
			Name:  row.Name,
			Aisle: row.Aisle,
			DefaultUnit: unitOrNil(catalogueUnit(suggestInput{
				Aisle: row.Aisle, PieceGrams: row.PieceGrams, MlGrams: row.MlGrams, UnitGrams: row.UnitGrams,
				Spicy: row.Spicy, SuggestQty: row.SuggestQty, SuggestUnit: row.SuggestUnit,
			})),
			Suggestions: []IngredientSuggestion{},
		}
	}
	out := make([]IngredientRef, 0, len(ids))
	for _, id := range ids {
		if ref, ok := byID[workspace.FormatID(id)]; ok {
			out = append(out, ref)
		}
	}
	return out, nil
}
