package importer

import (
	"context"
	"encoding/json"
	"fmt"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/maksimkurb/cublyverse/internal/features/food/nutrition"
	"github.com/maksimkurb/cublyverse/internal/features/food/seed"
	"github.com/maksimkurb/cublyverse/internal/store/db"
)

// FeaturesStageName is the name of the features stage for `food recompute`.
const FeaturesStageName = "features"

// featuresPage is the number of recipes one round reads (with their steps) and
// writes.
const featuresPage = 1000

// FeaturesStage is the stage of F2-5. For every recipe it sets the main
// ingredient line and protein_kind, dish_type, cuisine and the equipment set
// (rubric and word dictionaries of N-9, embedded in the binary), and the
// nutrition per serving: kcal, protein, fat and carbs from the source or, when
// the source has none, from the ingredients; fibre always from the
// ingredients; the labels from both. It needs the ingredient stage to have run.
//
// The dictionaries are the embedded seed files, so after changing them a
// release is built and `food recompute features` applies them.
func FeaturesStage() Stage {
	return Stage{Name: FeaturesStageName, Run: runFeatures}
}

func loadClassifier() (*Classifier, error) {
	set, err := seed.Load(seed.Data())
	if err != nil {
		return nil, err
	}
	d, err := seed.LoadDictionaries(seed.Data(), set)
	if err != nil {
		return nil, err
	}
	return NewClassifier(d), nil
}

func runFeatures(ctx context.Context, q *db.Queries, ids []pgtype.UUID) error {
	c, err := loadClassifier()
	if err != nil {
		return fmt.Errorf("load dictionaries: %w", err)
	}
	if ids != nil {
		for start := 0; start < len(ids); start += featuresPage {
			if err := featuresPageRun(ctx, q, c, ids[start:min(start+featuresPage, len(ids))]); err != nil {
				return err
			}
		}
		return nil
	}
	var after pgtype.UUID
	after.Valid = true // the zero uuid sorts before every id
	for {
		page, err := q.FoodCatalogueRecipeIDsAfter(ctx, db.FoodCatalogueRecipeIDsAfterParams{After: after, PageSize: featuresPage})
		if err != nil {
			return fmt.Errorf("list recipes: %w", err)
		}
		if len(page) == 0 {
			return nil
		}
		if err := featuresPageRun(ctx, q, c, page); err != nil {
			return err
		}
		after = page[len(page)-1]
	}
}

type featuresJSON struct {
	ID                string   `json:"id"`
	DishType          string   `json:"dish_type"`
	Cuisine           string   `json:"cuisine"`
	ProteinKind       string   `json:"protein_kind"`
	Kcal              *float64 `json:"kcal"`
	Protein           *float64 `json:"protein"`
	Fat               *float64 `json:"fat"`
	Carbs             *float64 `json:"carbs"`
	Fiber             *float64 `json:"fiber"`
	FiberPartial      bool     `json:"fiber_partial"`
	Labels            []string `json:"labels"`
	NutritionComputed bool     `json:"nutrition_computed"`
}

type mainJSON struct {
	RecipeID string `json:"recipe_id"`
	MainPos  *int32 `json:"main_pos"`
}

type equipmentJSON struct {
	RecipeID string `json:"recipe_id"`
	Code     string `json:"code"`
}

func featuresPageRun(ctx context.Context, q *db.Queries, c *Classifier, ids []pgtype.UUID) error {
	recipes, err := q.FoodFeatureRecipes(ctx, ids)
	if err != nil {
		return fmt.Errorf("read recipes: %w", err)
	}
	rows, err := q.FoodFeatureLines(ctx, ids)
	if err != nil {
		return fmt.Errorf("read ingredient lines: %w", err)
	}
	lines := map[pgtype.UUID][]db.FoodFeatureLinesRow{}
	for _, r := range rows {
		lines[r.RecipeID] = append(lines[r.RecipeID], r)
	}

	features := make([]featuresJSON, 0, len(recipes))
	mains := make([]mainJSON, 0, len(recipes))
	equipment := []equipmentJSON{}
	for _, r := range recipes {
		ls := lines[r.ID]
		id := uuid.UUID(r.ID.Bytes).String()
		traits := c.Classify(r.Title, r.SourceRubrics, []string{r.Steps})
		for _, code := range traits.Equipment {
			equipment = append(equipment, equipmentJSON{RecipeID: id, Code: code})
		}

		mainLines := make([]MainLine, len(ls))
		nutLines := make([]nutrition.Line, len(ls))
		for i, l := range ls {
			mainLines[i] = MainLine{Matched: l.MatchedID.Valid, Optional: l.Optional, Grams: l.Grams}
			nutLines[i] = nutrition.Line{Grams: l.Grams, Optional: l.Optional}
			if l.MatchedID.Valid {
				mainLines[i].Staple = l.Staple != nil && *l.Staple
				if l.ProteinKind != nil {
					mainLines[i].ProteinKind = *l.ProteinKind
				}
				nutLines[i].Per100 = &nutrition.Per100{Kcal: l.Kcal, Protein: l.Protein, Fat: l.Fat, Carbs: l.Carbs, Fiber: l.Fiber}
			}
		}
		m := mainJSON{RecipeID: id}
		if i := MainIngredient(mainLines); i >= 0 {
			pos := ls[i].Pos
			m.MainPos = &pos
		}
		mains = append(mains, m)

		f := featuresJSON{
			ID: id, DishType: traits.DishType, Cuisine: traits.Cuisine,
			ProteinKind: ProteinKind(mainLines),
		}
		res := nutrition.Portion(nutLines, r.Servings)
		f.Fiber, f.FiberPartial = res.Fiber, res.Fiber != nil && res.FiberPartial
		switch {
		case !r.NutritionComputed && r.Kcal != nil && r.Protein != nil && r.Fat != nil && r.Carbs != nil:
			f.Kcal, f.Protein, f.Fat, f.Carbs = r.Kcal, r.Protein, r.Fat, r.Carbs
		case res.MacrosComplete && res.Kcal != nil && res.Protein != nil && res.Fat != nil && res.Carbs != nil:
			f.Kcal, f.Protein, f.Fat, f.Carbs = res.Kcal, res.Protein, res.Fat, res.Carbs
			f.NutritionComputed = true
		}
		f.Labels = nutrition.Labels(f.Fiber, f.Fat)
		features = append(features, f)
	}

	for _, w := range []struct {
		what string
		run  func(body []byte) error
		v    any
	}{
		{"features", func(b []byte) error { return q.FoodApplyRecipeFeatures(ctx, b) }, features},
		{"main ingredients", func(b []byte) error { return q.FoodApplyMainIngredients(ctx, b) }, mains},
	} {
		body, err := json.Marshal(w.v)
		if err != nil {
			return err
		}
		if err := w.run(body); err != nil {
			return fmt.Errorf("write %s: %w", w.what, err)
		}
	}
	body, err := json.Marshal(equipment)
	if err != nil {
		return err
	}
	if err := q.FoodApplyRecipeEquipment(ctx, db.FoodApplyRecipeEquipmentParams{Rows: body, RecipeIds: ids}); err != nil {
		return fmt.Errorf("write equipment: %w", err)
	}
	return nil
}
