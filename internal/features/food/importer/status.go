package importer

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"time"

	"github.com/maksimkurb/cublyverse/internal/store"
	"github.com/maksimkurb/cublyverse/internal/store/db"
)

// SourceStatus is the latest run of a source and its recipes in the catalogue.
type SourceStatus struct {
	Source string
	// Recipes and Hidden count the catalogue recipes of the source.
	Recipes, Hidden int64
	// Run is the latest run, nil when the source was never imported.
	Run *RunStatus
}

// RunStatus is one row of food_import_runs.
type RunStatus struct {
	StartedAt  time.Time
	FinishedAt *time.Time
	Cursor     Cursor
	Stats      Stats
}

// Status reads the progress and the totals of every source that has a run or
// recipes.
func Status(ctx context.Context, st *store.Store) ([]SourceStatus, error) {
	q := st.Queries()
	runs, err := q.FoodLatestImportRuns(ctx)
	if err != nil {
		return nil, fmt.Errorf("read import runs: %w", err)
	}
	counts, err := q.FoodRecipeCountsBySource(ctx)
	if err != nil {
		return nil, fmt.Errorf("count recipes: %w", err)
	}
	bySource := map[string]*SourceStatus{}
	var order []string
	get := func(source string) *SourceStatus {
		s, ok := bySource[source]
		if !ok {
			s = &SourceStatus{Source: source}
			bySource[source] = s
			order = append(order, source)
		}
		return s
	}
	for _, c := range counts {
		s := get(c.Source)
		s.Recipes, s.Hidden = c.Total, c.Hidden
	}
	for _, r := range runs {
		rs := &RunStatus{StartedAt: r.StartedAt}
		if r.FinishedAt.Valid {
			rs.FinishedAt = &r.FinishedAt.Time
		}
		if err := json.Unmarshal(r.Cursor, &rs.Cursor); err != nil {
			return nil, fmt.Errorf("cursor of %s: %w", r.Source, err)
		}
		if err := json.Unmarshal(r.Stats, &rs.Stats); err != nil {
			return nil, fmt.Errorf("stats of %s: %w", r.Source, err)
		}
		get(r.Source).Run = rs
	}
	out := make([]SourceStatus, 0, len(order))
	for _, k := range order {
		out = append(out, *bySource[k])
	}
	return out, nil
}

// WriteStatus prints the statuses for the command line.
func WriteStatus(w io.Writer, all []SourceStatus) {
	if len(all) == 0 {
		fmt.Fprintln(w, "no recipes and no import runs yet")
		return
	}
	for _, s := range all {
		fmt.Fprintf(w, "%s: %d recipes in the catalogue, %d hidden\n", s.Source, s.Recipes, s.Hidden)
		r := s.Run
		if r == nil {
			fmt.Fprintln(w, "  never imported")
			continue
		}
		state := "running or interrupted"
		if r.FinishedAt != nil {
			state = "finished " + r.FinishedAt.Format(time.RFC3339)
		}
		pct := 0.0
		if r.Cursor.Total > 0 {
			pct = 100 * float64(r.Cursor.Row) / float64(r.Cursor.Total)
		}
		fmt.Fprintf(w, "  last run started %s, %s\n", r.StartedAt.Format(time.RFC3339), state)
		fmt.Fprintf(w, "  rows %d of %d (%.1f%%), time %s\n", r.Cursor.Row, r.Cursor.Total, pct, (time.Duration(r.Stats.ElapsedMS) * time.Millisecond).Round(time.Second))
		fmt.Fprintf(w, "  seen %d: new %d, updated %d, unchanged %d, not imported %d\n",
			r.Stats.Seen, r.Stats.Inserted, r.Stats.Updated, r.Stats.Unchanged, r.Stats.Failed)
		for _, reason := range []string{ReasonNoID, ReasonNoTitle, ReasonNoIngredients, ReasonNoSteps, ReasonDuplicate} {
			if n := r.Stats.Unparsed[reason]; n > 0 {
				fmt.Fprintf(w, "    %s: %d\n", reason, n)
			}
		}
		if r.Stats.LastError != "" {
			fmt.Fprintf(w, "  last error: %s\n", r.Stats.LastError)
		}
	}
}

// AllergenStatus is the report of the allergen normalization over the
// catalogue.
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
