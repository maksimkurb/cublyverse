package food

import (
	"context"
	"encoding/json"
	"fmt"
	"sort"
	"strings"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/maksimkurb/cublyverse/internal/features/food/nutrition"
	"github.com/maksimkurb/cublyverse/internal/store/db"
	"github.com/maksimkurb/cublyverse/internal/workspace"
)

// IngredientSuggestion is one quick quantity chip of the «Дома» and
// «Купить» add forms.
type IngredientSuggestion struct {
	Qty  float64
	Unit string
}

// IngredientRef is one approved ingredient of the dictionary. DefaultQty and
// DefaultUnit preselect the quick amount of the add forms (nil together means
// no suggestion, e.g. spices); Suggestions carries the chips, default first.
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
	out := make([]IngredientRef, 0, len(rows))
	for _, row := range rows {
		ref := IngredientRef{
			ID:    workspace.FormatID(row.ID),
			Name:  row.Name,
			Aisle: row.Aisle,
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
		if qty != nil {
			ref.DefaultQty = qty
			ref.DefaultUnit = unit
			ref.Suggestions = suggestVariants(*qty, *unit)
		} else {
			ref.Suggestions = []IngredientSuggestion{}
		}
		out = append(out, ref)
	}
	return out, nil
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

// suggestDefault derives the preselected quick amount of the «Дома» and
// «Купить» add forms from the dictionary, not from a hard-coded list: a seed
// pin wins (milk 1 l, butter 1 pack), then one counted pack unit, then the
// piece weight (a whole piece, a kilo of produce, a rounded count), then the
// density (a kilo of dry goods). Spices get no suggestion; unknown products
// get none either.
func suggestDefault(in suggestInput) (*float64, *string) {
	if in.Spicy {
		return nil, nil
	}
	if in.SuggestQty != nil && in.SuggestUnit != nil && *in.SuggestQty > 0 && *in.SuggestUnit != "" {
		return in.SuggestQty, in.SuggestUnit
	}
	if len(in.UnitGrams) > 0 {
		var weights map[string]float64
		if err := json.Unmarshal(in.UnitGrams, &weights); err == nil && len(weights) > 0 {
			names := make([]string, 0, len(weights))
			for name := range weights {
				names = append(names, name)
			}
			sort.Strings(names)
			one := 1.0
			first := names[0]
			return &one, &first
		}
	}
	piece := 0.0
	if in.PieceGrams != nil {
		piece = *in.PieceGrams
	}
	ml := 0.0
	if in.MlGrams != nil {
		ml = *in.MlGrams
	}
	if piece > 0 {
		pcs := "pcs"
		switch {
		case in.Aisle == "bread":
			one := 1.0
			return &one, &pcs
		case in.Aisle == "produce" && piece >= 50 && piece <= 300:
			one := 1.0
			kg := "kg"
			return &one, &kg
		case in.Aisle == "produce" && piece < 50:
			five := 500.0
			g := "g"
			return &five, &g
		case in.Aisle == "meat_fish" && piece >= 250:
			one := 1.0
			return &one, &pcs
		case in.Aisle == "meat_fish":
			five := 500.0
			g := "g"
			return &five, &g
		default:
			qty := niceCount(500 / piece)
			return &qty, &pcs
		}
	}
	if ml > 0 {
		if in.Aisle == "dairy" {
			five := 500.0
			g := "g"
			return &five, &g
		}
		one := 1.0
		kg := "kg"
		return &one, &kg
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
