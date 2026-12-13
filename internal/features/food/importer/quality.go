package importer

import (
	"context"
	"fmt"
	"io"

	"github.com/maksimkurb/cublyverse/internal/store"
)

// QualityScope is the recipe set the acceptance report of F2-9 covers: the
// 10 thousand best main versions of the visible catalogue.
const QualityScope = 10000

// QualityStatus is the acceptance report of F2-9 (DESIGN §3, TECH_STORIES
// F2-9): the share of all_matched among the 10 thousand best main versions,
// the share of unmatched lines among their lines, and the most frequent
// unknown names.
type QualityStatus struct {
	// Recipes and FullyMatched count the scoped recipes and those whose
	// every line is matched.
	Recipes, FullyMatched int64
	// Lines and Matched count the ingredient lines of the scoped recipes and
	// those with an ingredient; WithQty counts the lines with a parsed
	// quantity, MatchedWithQty those that are also matched, MatchedWithGrams
	// of them those that got grams.
	Lines, Matched, WithQty, MatchedWithQty, MatchedWithGrams int64
	// Top are the most frequent unknown names of the whole catalogue.
	Top []UnmatchedName
}

// ReadQualityStatus reads the report; top is how many unknown names to list.
func ReadQualityStatus(ctx context.Context, st *store.Store, top int) (QualityStatus, error) {
	q := st.Queries()
	r, err := q.FoodQualityRecipeCount(ctx)
	if err != nil {
		return QualityStatus{}, fmt.Errorf("count quality recipes: %w", err)
	}
	t, err := q.FoodQualityLineTotals(ctx)
	if err != nil {
		return QualityStatus{}, fmt.Errorf("count quality lines: %w", err)
	}
	out := QualityStatus{
		Recipes: r.Total, FullyMatched: r.FullyMatched,
		Lines: t.Lines, Matched: t.Matched, WithQty: t.WithQty,
		MatchedWithQty: t.MatchedWithQty, MatchedWithGrams: t.MatchedWithGrams,
	}
	rows, err := q.FoodTopUnmatched(ctx, int32(top))
	if err != nil {
		return QualityStatus{}, fmt.Errorf("read unmatched names: %w", err)
	}
	for _, u := range rows {
		out.Top = append(out.Top, UnmatchedName{Norm: u.RawNorm, Example: u.ExampleRaw, Count: u.SeenCount})
	}
	return out, nil
}

// WriteQualityStatus prints the report; nothing for an empty catalogue.
func WriteQualityStatus(w io.Writer, s QualityStatus) {
	if s.Recipes == 0 {
		return
	}
	fmt.Fprintf(w, "quality (best %d main versions): %d of %d recipes fully matched (%.1f%%)\n",
		QualityScope, s.FullyMatched, s.Recipes, percent(s.FullyMatched, s.Recipes))
	fmt.Fprintf(w, "  lines: %d, matched %d (%.1f%%), unmatched %d (%.1f%%)\n",
		s.Lines, s.Matched, percent(s.Matched, s.Lines), s.Lines-s.Matched, percent(s.Lines-s.Matched, s.Lines))
	fmt.Fprintf(w, "  matched lines with a quantity: %d, with grams: %d (%.1f%%)\n",
		s.MatchedWithQty, s.MatchedWithGrams, percent(s.MatchedWithGrams, s.MatchedWithQty))
	if len(s.Top) > 0 {
		fmt.Fprintln(w, "  most frequent unknown names:")
		for _, u := range s.Top {
			fmt.Fprintf(w, "    %6d  %s\n", u.Count, u.Example)
		}
	}
}
