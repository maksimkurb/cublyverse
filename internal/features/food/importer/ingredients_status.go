package importer

import (
	"context"
	"fmt"
	"io"

	"github.com/maksimkurb/cublyverse/internal/store"
)

// IngredientStatus is the report of the ingredient stage over the catalogue.
type IngredientStatus struct {
	// Lines and Matched count ingredient lines and those with an ingredient.
	Lines, Matched int64
	// WithQty counts lines with a parsed quantity; MatchedWithQty those that
	// are also matched, MatchedWithGrams of them those that got grams.
	WithQty, MatchedWithQty, MatchedWithGrams int64
	// Recipes and FullyMatched count recipes and those whose every line is
	// matched.
	Recipes, FullyMatched int64
	// Top are the most frequent unknown names.
	Top []UnmatchedName
}

// UnmatchedName is a row of food_ingredient_unmatched.
type UnmatchedName struct {
	Norm, Example string
	Count         int32
}

// ReadIngredientStatus reads the report; top is how many unknown names to list.
func ReadIngredientStatus(ctx context.Context, st *store.Store, top int) (IngredientStatus, error) {
	q := st.Queries()
	t, err := q.FoodIngredientMatchTotals(ctx)
	if err != nil {
		return IngredientStatus{}, fmt.Errorf("count ingredient lines: %w", err)
	}
	r, err := q.FoodAllMatchedRecipeCount(ctx)
	if err != nil {
		return IngredientStatus{}, fmt.Errorf("count matched recipes: %w", err)
	}
	out := IngredientStatus{
		Lines: t.Lines, Matched: t.Matched, WithQty: t.WithQty, MatchedWithQty: t.MatchedWithQty, MatchedWithGrams: t.MatchedWithGrams,
		Recipes: r.Total, FullyMatched: r.FullyMatched,
	}
	rows, err := q.FoodTopUnmatched(ctx, int32(top))
	if err != nil {
		return IngredientStatus{}, fmt.Errorf("read unmatched names: %w", err)
	}
	for _, u := range rows {
		out.Top = append(out.Top, UnmatchedName{Norm: u.RawNorm, Example: u.ExampleRaw, Count: u.SeenCount})
	}
	return out, nil
}

func percent(part, whole int64) float64 {
	if whole == 0 {
		return 0
	}
	return 100 * float64(part) / float64(whole)
}

// WriteIngredientStatus prints the report; nothing for an empty catalogue.
func WriteIngredientStatus(w io.Writer, s IngredientStatus) {
	if s.Lines == 0 {
		return
	}
	fmt.Fprintf(w, "ingredients: %d lines, %d matched (%.1f%%)\n", s.Lines, s.Matched, percent(s.Matched, s.Lines))
	fmt.Fprintf(w, "  recipes with every line matched: %d of %d (%.1f%%)\n", s.FullyMatched, s.Recipes, percent(s.FullyMatched, s.Recipes))
	fmt.Fprintf(w, "  matched lines with a quantity: %d, with grams: %d (%.1f%%)\n", s.MatchedWithQty, s.MatchedWithGrams, percent(s.MatchedWithGrams, s.MatchedWithQty))
	if len(s.Top) > 0 {
		fmt.Fprintln(w, "  most frequent unknown names:")
		for _, u := range s.Top {
			fmt.Fprintf(w, "    %6d  %s\n", u.Count, u.Example)
		}
	}
}
