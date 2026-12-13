package importer

import (
	"context"
	"errors"
	"fmt"
	"slices"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/maksimkurb/cublyverse/internal/store"
	"github.com/maksimkurb/cublyverse/internal/store/db"
)

// Stage names for `food recompute`.
const (
	RatingStageName = "rating"
	DedupeStageName = "dedupe"
)

// RatingStage is the rating part of F2-6: it stores rating_value and
// rating_count of every recipe (povarenok: from likes and views) and its
// rating_bayes (constants in rating.go). It runs before the duplicate stage
// because the choice of the main version reads rating_bayes. The mean of a
// source moves as recipes arrive, so the import runs it again over the whole
// catalogue when it ends (Finish).
func RatingStage() Stage {
	return Stage{Name: RatingStageName, Run: runRating, Finish: func(ctx context.Context, q *db.Queries) error {
		return runRating(ctx, q, nil)
	}}
}

func runRating(ctx context.Context, q *db.Queries, ids []pgtype.UUID) error {
	if err := q.FoodApplyRatingInputs(ctx, db.FoodApplyRatingInputsParams{
		Base: PovarenokBase, Span: PovarenokSpan, CapLp: PovarenokCapLikesPer1000, LikesPerVote: PovarenokLikesPerVote, Ids: ids,
	}); err != nil {
		return fmt.Errorf("rating inputs: %w", err)
	}
	if err := q.FoodApplyRatingBayes(ctx, db.FoodApplyRatingBayesParams{DefaultMean: DefaultSourceMean, Prior: RatingPrior, Ids: ids}); err != nil {
		return fmt.Errorf("rating_bayes: %w", err)
	}
	return nil
}

// DedupeStage is the duplicate part of F2-6: dedupe_key from the normalised
// title and the main ingredients, then canonical_id (the main version of every
// group of two or more visible recipes, DESIGN §3). It is idempotent and
// source-agnostic: the groups cross sources. With ids it computes their keys
// and elects again only the groups they belong to or left; without ids it does
// the whole catalogue.
func DedupeStage() Stage {
	return Stage{Name: DedupeStageName, Run: runDedupe, Finish: func(ctx context.Context, q *db.Queries) error {
		_, err := q.FoodElectCanonical(ctx, db.FoodElectCanonicalParams{Every: true, ExtraKeys: []string{}})
		return err
	}}
}

func runDedupe(ctx context.Context, q *db.Queries, ids []pgtype.UUID) error {
	if ids == nil {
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
			if _, err := q.FoodComputeDedupeKeys(ctx, page); err != nil {
				return fmt.Errorf("dedupe keys: %w", err)
			}
			after = page[len(page)-1]
		}
		if _, err := q.FoodElectCanonical(ctx, db.FoodElectCanonicalParams{Every: true, ExtraKeys: []string{}}); err != nil {
			return fmt.Errorf("elect main versions: %w", err)
		}
		return nil
	}
	var left []string
	for start := 0; start < len(ids); start += ingredientsPage {
		page := ids[start:min(start+ingredientsPage, len(ids))]
		old, err := q.FoodComputeDedupeKeys(ctx, page)
		if err != nil {
			return fmt.Errorf("dedupe keys: %w", err)
		}
		for _, k := range old {
			if k != "" {
				left = append(left, k)
			}
		}
	}
	slices.Sort(left)
	left = slices.Compact(left)
	if left == nil {
		left = []string{}
	}
	if _, err := q.FoodElectCanonical(ctx, db.FoodElectCanonicalParams{Ids: ids, ExtraKeys: left}); err != nil {
		return fmt.Errorf("elect main versions: %w", err)
	}
	return nil
}

// ErrUnknownSource is returned by SetSourceEnabled for a code that is not in
// food_sources.
var ErrUnknownSource = errors.New("unknown source")

// SetSourceEnabled switches a source off or on (DESIGN §3). Off: the
// source's catalogue recipes get hidden_at and food_sources.enabled becomes
// false, then the duplicate groups are elected again, so a copy from another
// source becomes the main version. On: hidden_at is cleared and the groups
// are elected again. Plans, ratings and favourites reference the recipes and
// are left alone. It returns how many recipes changed visibility.
func SetSourceEnabled(ctx context.Context, st *store.Store, lockClass int32, code string, enabled bool) (int64, error) {
	release, ok, err := st.TryAdvisoryLock(ctx, lockClass, lockKey("recompute"))
	if err != nil {
		return 0, err
	}
	if !ok {
		return 0, ErrLocked
	}
	defer release()
	var changed int64
	err = st.InTx(ctx, func(q *db.Queries) error {
		n, err := q.FoodSetSourceEnabled(ctx, db.FoodSetSourceEnabledParams{Enabled: enabled, Code: code})
		if err != nil {
			return err
		}
		if n == 0 {
			return fmt.Errorf("%w %q", ErrUnknownSource, code)
		}
		if enabled {
			changed, err = q.FoodShowSourceRecipes(ctx, code)
		} else {
			changed, err = q.FoodHideSourceRecipes(ctx, code)
		}
		if err != nil {
			return err
		}
		_, err = q.FoodElectCanonical(ctx, db.FoodElectCanonicalParams{Every: true, ExtraKeys: []string{}})
		return err
	})
	return changed, err
}

// SourceDisabledText is what a screen shows for a hidden recipe whose source is
// switched off.
const SourceDisabledText = "источник отключён"

// Availability tells whether a catalogue recipe can be offered and, if not,
// the line to show when it is opened by id anyway.
type Availability struct {
	Hidden bool
	// Note is SourceDisabledText when the source is switched off, empty
	// otherwise.
	Note string
}

// ReadAvailability reads the visibility of a catalogue recipe by id.
func ReadAvailability(ctx context.Context, q *db.Queries, id pgtype.UUID) (Availability, error) {
	row, err := q.FoodRecipeAvailability(ctx, id)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return Availability{}, err
		}
		return Availability{}, fmt.Errorf("read availability: %w", err)
	}
	a := Availability{Hidden: row.Hidden}
	if !row.SourceEnabled {
		a.Hidden, a.Note = true, SourceDisabledText
	}
	return a, nil
}

// DedupeStatus is the report of the duplicate stage.
type DedupeStatus struct {
	// Groups is the number of duplicate groups, Recipes the recipes in them.
	Groups, Recipes int64
}

// ReadDedupeStatus reads the report.
func ReadDedupeStatus(ctx context.Context, q *db.Queries) (DedupeStatus, error) {
	row, err := q.FoodDedupeTotals(ctx)
	if err != nil {
		return DedupeStatus{}, fmt.Errorf("count duplicate groups: %w", err)
	}
	return DedupeStatus{Groups: row.Groups, Recipes: row.Recipes}, nil
}
