package importer

import (
	"context"
	"encoding/json"
	"fmt"
	"sort"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/maksimkurb/cublyverse/internal/store/db"
)

// IngredientsStageName is the name of the ingredient stage for
// `food recompute`.
const IngredientsStageName = "ingredients"

// ingredientsPage is the number of recipes (about nine lines each) one query
// reads and one update writes.
const ingredientsPage = 2000

// IngredientsStage is the stage of F2-4: it splits every stored raw line into
// name and amount, matches the name to food_ingredients, parses the amount and
// writes ingredient_id, qty, qty_max, unit, grams and optional. Names it does
// not know are counted in food_ingredient_unmatched.
//
// With ids (an import batch) the unknown names are added to the counts; with
// nil ids (a recompute) every catalogue recipe is read and the counts are set
// to the totals, dropping names no line has any more. So a recompute is also
// what repairs the counts after recipes were re-imported.
func IngredientsStage() Stage {
	return Stage{Name: IngredientsStageName, Run: runIngredients}
}

type unmatchedName struct {
	example string
	count   int
}

func runIngredients(ctx context.Context, q *db.Queries, ids []pgtype.UUID) error {
	m, err := loadMatcher(ctx, q)
	if err != nil {
		return fmt.Errorf("load ingredient dictionary: %w", err)
	}
	unmatched := map[string]*unmatchedName{}
	if ids != nil {
		for start := 0; start < len(ids); start += ingredientsPage {
			if err := ingredientsPageRun(ctx, q, m, ids[start:min(start+ingredientsPage, len(ids))], unmatched); err != nil {
				return err
			}
		}
		return flushUnmatched(ctx, q, unmatched, false)
	}
	var after pgtype.UUID
	after.Valid = true // the zero uuid sorts before every id
	for {
		page, err := q.FoodCatalogueRecipeIDsAfter(ctx, db.FoodCatalogueRecipeIDsAfterParams{After: after, PageSize: ingredientsPage})
		if err != nil {
			return fmt.Errorf("list recipes: %w", err)
		}
		if len(page) == 0 {
			break
		}
		if err := ingredientsPageRun(ctx, q, m, page, unmatched); err != nil {
			return err
		}
		after = page[len(page)-1]
	}
	if err := flushUnmatched(ctx, q, unmatched, true); err != nil {
		return err
	}
	seen := make([]string, 0, len(unmatched))
	for k := range unmatched {
		seen = append(seen, k)
	}
	if err := q.FoodPruneUnmatched(ctx, seen); err != nil {
		return fmt.Errorf("prune unmatched names: %w", err)
	}
	return nil
}

type matchJSON struct {
	RecipeID     string   `json:"recipe_id"`
	Pos          int32    `json:"pos"`
	IngredientID *string  `json:"ingredient_id"`
	Qty          *float64 `json:"qty"`
	QtyMax       *float64 `json:"qty_max"`
	Unit         *string  `json:"unit"`
	Grams        *float64 `json:"grams"`
	Optional     bool     `json:"optional"`
}

func ingredientsPageRun(ctx context.Context, q *db.Queries, m *Matcher, recipes []pgtype.UUID, unmatched map[string]*unmatchedName) error {
	rows, err := q.FoodRecipeIngredientLines(ctx, recipes)
	if err != nil {
		return fmt.Errorf("read ingredient lines: %w", err)
	}
	out := make([]matchJSON, len(rows))
	for i, r := range rows {
		l := m.Parse(r.Raw)
		j := matchJSON{RecipeID: uuid.UUID(r.RecipeID.Bytes).String(), Pos: r.Pos, Qty: l.Qty, QtyMax: l.QtyMax, Grams: l.Grams, Optional: l.Optional}
		if l.Match != MatchNone {
			id := uuid.UUID(l.Ingredient.Bytes).String()
			j.IngredientID = &id
		} else if l.Norm != "" {
			u := unmatched[l.Norm]
			if u == nil {
				u = &unmatchedName{example: l.Name}
				unmatched[l.Norm] = u
			}
			u.count++
		}
		if l.Unit != "" {
			j.Unit = &l.Unit
		}
		out[i] = j
	}
	body, err := json.Marshal(out)
	if err != nil {
		return err
	}
	if err := q.FoodApplyIngredientMatches(ctx, body); err != nil {
		return fmt.Errorf("write ingredient matches: %w", err)
	}
	return nil
}

type unmatchedJSON struct {
	RawNorm    string `json:"raw_norm"`
	ExampleRaw string `json:"example_raw"`
	SeenCount  int    `json:"seen_count"`
}

// unmatchedChunk bounds one upsert.
const unmatchedChunk = 5000

func flushUnmatched(ctx context.Context, q *db.Queries, unmatched map[string]*unmatchedName, set bool) error {
	keys := make([]string, 0, len(unmatched))
	for k := range unmatched {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for start := 0; start < len(keys); start += unmatchedChunk {
		chunk := keys[start:min(start+unmatchedChunk, len(keys))]
		lines := make([]unmatchedJSON, len(chunk))
		for i, k := range chunk {
			lines[i] = unmatchedJSON{RawNorm: k, ExampleRaw: unmatched[k].example, SeenCount: unmatched[k].count}
		}
		body, err := json.Marshal(lines)
		if err != nil {
			return err
		}
		if set {
			err = q.FoodSetUnmatched(ctx, body)
		} else {
			err = q.FoodAddUnmatched(ctx, body)
		}
		if err != nil {
			return fmt.Errorf("save unmatched names: %w", err)
		}
	}
	return nil
}
