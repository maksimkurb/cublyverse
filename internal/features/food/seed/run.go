package seed

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"

	"github.com/jackc/pgx/v5"

	"github.com/maksimkurb/cublyverse/internal/store"
	"github.com/maksimkurb/cublyverse/internal/store/db"
)

// TableReport counts what one table's upsert did.
type TableReport struct {
	Table                        string
	Inserted, Updated, Unchanged int
	// Orphans are rows in the database that the CSV no longer lists. They are
	// left alone: other rows (recipes, stock) may point at them.
	Orphans int
}

// Report is the result of a seed run.
type Report struct {
	Tables []TableReport
	// IngredientsTotal and IngredientsWithNutrients cover the whole
	// food_ingredients table after the run.
	IngredientsTotal, IngredientsWithNutrients int
}

// NutrientShare is the fraction of ingredients with nutrients (0..1).
func (r Report) NutrientShare() float64 {
	if r.IngredientsTotal == 0 {
		return 0
	}
	return float64(r.IngredientsWithNutrients) / float64(r.IngredientsTotal)
}

// Write prints the report for the command output.
func (r Report) Write(w io.Writer) {
	for _, t := range r.Tables {
		fmt.Fprintf(w, "%-20s inserted %4d  updated %4d  unchanged %4d", t.Table, t.Inserted, t.Updated, t.Unchanged)
		if t.Orphans > 0 {
			fmt.Fprintf(w, "  not in CSV (left in place) %d", t.Orphans)
		}
		fmt.Fprintln(w)
	}
	fmt.Fprintf(w, "ingredients with nutrients: %d of %d (%.1f%%)\n",
		r.IngredientsWithNutrients, r.IngredientsTotal, 100*r.NutrientShare())
}

// Run upserts the set in one transaction. It is idempotent: a second run over
// the same set reports everything as unchanged and writes nothing.
func Run(ctx context.Context, st *store.Store, set *Set) (*Report, error) {
	var rep Report
	err := st.InTx(ctx, func(q *db.Queries) error {
		rep = Report{}
		tally := func(name string, n int, upsert func(i int) (bool, error), orphans func() (int64, error)) error {
			t := TableReport{Table: name}
			for i := 0; i < n; i++ {
				inserted, err := upsert(i)
				switch {
				case errors.Is(err, pgx.ErrNoRows):
					t.Unchanged++
				case err != nil:
					return fmt.Errorf("%s row %d: %w", name, i+1, err)
				case inserted:
					t.Inserted++
				default:
					t.Updated++
				}
			}
			o, err := orphans()
			if err != nil {
				return fmt.Errorf("%s: count rows not in CSV: %w", name, err)
			}
			t.Orphans = int(o)
			rep.Tables = append(rep.Tables, t)
			return nil
		}

		codes := func(n int, at func(int) string) []string {
			out := make([]string, n)
			for i := range out {
				out[i] = at(i)
			}
			return out
		}

		if err := tally("food_sources", len(set.Sources), func(i int) (bool, error) {
			s := set.Sources[i]
			return q.SeedFoodSource(ctx, db.SeedFoodSourceParams{Code: s.Code, Name: s.Name, Attribution: s.Attribution})
		}, func() (int64, error) {
			return q.CountFoodSourcesNotIn(ctx, codes(len(set.Sources), func(i int) string { return set.Sources[i].Code }))
		}); err != nil {
			return err
		}
		if err := tally("food_aisles", len(set.Aisles), func(i int) (bool, error) {
			a := set.Aisles[i]
			return q.SeedFoodAisle(ctx, db.SeedFoodAisleParams{Code: a.Code, Name: a.Name, Sort: a.Sort})
		}, func() (int64, error) {
			return q.CountFoodAislesNotIn(ctx, codes(len(set.Aisles), func(i int) string { return set.Aisles[i].Code }))
		}); err != nil {
			return err
		}
		if err := tally("food_equipment", len(set.Equipment), func(i int) (bool, error) {
			e := set.Equipment[i]
			return q.SeedFoodEquipment(ctx, db.SeedFoodEquipmentParams{Code: e.Code, Name: e.Name, Sort: e.Sort})
		}, func() (int64, error) {
			return q.CountFoodEquipmentNotIn(ctx, codes(len(set.Equipment), func(i int) string { return set.Equipment[i].Code }))
		}); err != nil {
			return err
		}
		if err := tally("food_cuisines", len(set.Cuisines), func(i int) (bool, error) {
			c := set.Cuisines[i]
			return q.SeedFoodCuisine(ctx, db.SeedFoodCuisineParams{Code: c.Code, Name: c.Name, Familiar: c.Familiar})
		}, func() (int64, error) {
			return q.CountFoodCuisinesNotIn(ctx, codes(len(set.Cuisines), func(i int) string { return set.Cuisines[i].Code }))
		}); err != nil {
			return err
		}
		if err := tally("food_ingredients", len(set.Ingredients), func(i int) (bool, error) {
			in := set.Ingredients[i]
			unitGrams, err := json.Marshal(in.UnitGrams) // map keys are sorted: stable
			if err != nil {
				return false, err
			}
			ok, err := q.SeedFoodIngredient(ctx, db.SeedFoodIngredientParams{
				Name: in.Name, Synonyms: in.Synonyms, Aisle: in.Aisle, ProteinKind: in.ProteinKind,
				PieceGrams: in.PieceGrams, MlGrams: in.MlGrams, UnitGrams: unitGrams, Staple: in.Staple, Spicy: in.Spicy,
				Kcal: in.Kcal, Protein: in.Protein, Fat: in.Fat, Carbs: in.Carbs, Fiber: in.Fiber,
				Allergens: in.Allergens, FdcID: in.FdcID, DefaultShelfDays: in.DefaultShelfDays,
				SuggestQty: in.SuggestQty, SuggestUnit: in.SuggestUnit, Status: in.Status,
			})
			if err != nil && !errors.Is(err, pgx.ErrNoRows) {
				err = fmt.Errorf("%q: %w", in.Name, err)
			}
			return ok, err
		}, func() (int64, error) {
			return q.CountFoodIngredientsNotIn(ctx, codes(len(set.Ingredients), func(i int) string { return set.Ingredients[i].Name }))
		}); err != nil {
			return err
		}

		keys := make([]string, len(set.KnownDishes))
		titles := map[string]string{}
		for i, d := range set.KnownDishes {
			key, err := q.FoodDishKey(ctx, d.Title)
			if err != nil {
				return fmt.Errorf("food_known_dishes %q: %w", d.Title, err)
			}
			if key == "" {
				return fmt.Errorf("food_known_dishes %q: the title has no searchable words", d.Title)
			}
			if prev, dup := titles[key]; dup {
				return fmt.Errorf("food_known_dishes: %q and %q reduce to the same key %q", prev, d.Title, key)
			}
			titles[key] = d.Title
			keys[i] = key
		}
		if err := tally("food_known_dishes", len(set.KnownDishes), func(i int) (bool, error) {
			d := set.KnownDishes[i]
			return q.SeedFoodKnownDish(ctx, db.SeedFoodKnownDishParams{DedupeKey: keys[i], Title: d.Title, Kind: d.Kind})
		}, func() (int64, error) {
			return q.CountFoodKnownDishesNotIn(ctx, keys)
		}); err != nil {
			return err
		}

		share, err := q.FoodIngredientNutrientShare(ctx)
		if err != nil {
			return fmt.Errorf("count ingredients with nutrients: %w", err)
		}
		rep.IngredientsTotal, rep.IngredientsWithNutrients = int(share.Total), int(share.WithNutrients)
		return nil
	})
	if err != nil {
		return nil, err
	}
	return &rep, nil
}
