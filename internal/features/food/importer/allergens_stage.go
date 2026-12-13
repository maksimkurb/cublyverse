package importer

import (
	"context"
	"encoding/json"
	"fmt"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/maksimkurb/cublyverse/internal/features/food/nutrition"
	"github.com/maksimkurb/cublyverse/internal/store/db"
)

// AllergensStageName is the name of the allergen stage for `food recompute`.
const AllergensStageName = "allergens"

// AllergensStage is the stage of F2-8. It runs after the ingredient stage and
// stores on every recipe allergens (the union of the matched ingredients'
// allergens and those the text of every line points to) and all_matched
// (every line is matched to an approved ingredient). A recipe that is not
// all_matched is unknown for the safety check (DESIGN §4).
//
// Both values are derived only from the recipe's own lines and the reference
// data, so the stage is a pure recompute: it is what `food recompute
// allergens` runs after the dictionary of nutrition/allergens.go, an
// ingredient's allergens or an ingredient status changed.
func AllergensStage() Stage {
	return Stage{Name: AllergensStageName, Run: runAllergens}
}

func runAllergens(ctx context.Context, q *db.Queries, ids []pgtype.UUID) error {
	if ids != nil {
		for start := 0; start < len(ids); start += ingredientsPage {
			if err := allergensPageRun(ctx, q, ids[start:min(start+ingredientsPage, len(ids))]); err != nil {
				return err
			}
		}
		return nil
	}
	var after pgtype.UUID
	after.Valid = true // the zero uuid sorts before every id
	for {
		page, err := q.FoodCatalogueRecipeIDsAfter(ctx, db.FoodCatalogueRecipeIDsAfterParams{After: after, PageSize: ingredientsPage})
		if err != nil {
			return fmt.Errorf("list recipes: %w", err)
		}
		if len(page) == 0 {
			return nil
		}
		if err := allergensPageRun(ctx, q, page); err != nil {
			return err
		}
		after = page[len(page)-1]
	}
}

type allergenResultJSON struct {
	RecipeID   string   `json:"recipe_id"`
	Allergens  []string `json:"allergens"`
	AllMatched bool     `json:"all_matched"`
}

func allergensPageRun(ctx context.Context, q *db.Queries, recipes []pgtype.UUID) error {
	rows, err := q.FoodRecipeAllergenLines(ctx, recipes)
	if err != nil {
		return fmt.Errorf("read ingredient lines: %w", err)
	}
	lines := make(map[pgtype.UUID][]nutrition.AllergenLine, len(recipes))
	for _, r := range rows {
		lines[r.RecipeID] = append(lines[r.RecipeID], nutrition.AllergenLine{Raw: r.Raw, Known: r.Known, Allergens: r.Allergens})
	}
	out := make([]allergenResultJSON, len(recipes))
	for i, id := range recipes {
		res := nutrition.Recipe(lines[id])
		out[i] = allergenResultJSON{RecipeID: uuid.UUID(id.Bytes).String(), Allergens: res.Allergens, AllMatched: res.AllMatched}
	}
	body, err := json.Marshal(out)
	if err != nil {
		return err
	}
	if err := q.FoodApplyAllergens(ctx, body); err != nil {
		return fmt.Errorf("write allergens: %w", err)
	}
	return nil
}

// AllergenStatus is the report of the allergen stage over the catalogue.
type AllergenStatus struct {
	// Recipes is the number of catalogue recipes, Unknown those that are not
	// all_matched. ByAllergen counts recipes per allergen code.
	Recipes, Unknown int64
	ByAllergen       map[string]int64
}

// ReadAllergenStatus reads the report.
func ReadAllergenStatus(ctx context.Context, q *db.Queries) (AllergenStatus, error) {
	rows, err := q.FoodAllergenTotals(ctx)
	if err != nil {
		return AllergenStatus{}, fmt.Errorf("count allergens: %w", err)
	}
	s := AllergenStatus{ByAllergen: map[string]int64{}}
	for _, r := range rows {
		switch r.Allergen {
		case "total":
			s.Recipes = r.Recipes
		case "unknown":
			s.Unknown = r.Recipes
		default:
			s.ByAllergen[r.Allergen] = r.Recipes
		}
	}
	return s, nil
}
