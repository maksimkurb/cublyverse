package importer

import (
	"context"
	"errors"
	"fmt"
	"log/slog"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/maksimkurb/cublyverse/internal/store"
	"github.com/maksimkurb/cublyverse/internal/store/db"
)

// ErrUnknownSource is returned by SetSourceEnabled for a code that is not in
// food_sources.
var ErrUnknownSource = errors.New("unknown source")

// SetSourceEnabled switches a source off or on (DESIGN §3). Off: the
// source's catalogue recipes get hidden_at and food_sources.enabled becomes
// false, then the duplicate groups are elected again, so a copy from another
// source becomes the main version. On: hidden_at is cleared and the groups
// are elected again. Plans, ratings and favourites reference the recipes and
// are left alone. It returns how many recipes changed visibility.
//
// The election is computed in Go over the stored rows and only the changed
// canonical ids are written: an owner action, not import post-processing.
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
		return electStored(ctx, q)
	})
	if err != nil {
		return changed, err
	}
	recomputeRecipeCounts(ctx, st.Queries(), slog.Default())
	return changed, nil
}

// electStored re-elects the main versions over the stored catalogue rows,
// writing only the canonical ids that changed.
func electStored(ctx context.Context, q *db.Queries) error {
	stored, err := q.FoodElectionRows(ctx)
	if err != nil {
		return fmt.Errorf("read recipes for election: %w", err)
	}
	entries := make([]ElectionEntry, 0, len(stored))
	for _, s := range stored {
		entries = append(entries, ElectionEntry{
			ID: s.ID, Key: s.DedupeKey, AllMatched: s.AllMatched,
			RatingBayes: s.RatingBayes, Views: s.Views, Filled: storedFilled(s),
			Hidden: s.Hidden, SourceEnabled: s.SourceEnabled,
		})
	}
	winners := ElectCanonical(entries)
	var ids, canonicals []pgtype.UUID
	for _, s := range stored {
		want, inGroup := winners[s.ID]
		if !inGroup {
			want = pgtype.UUID{}
		}
		if s.CanonicalID != want {
			ids = append(ids, s.ID)
			canonicals = append(canonicals, want)
		}
	}
	if len(ids) == 0 {
		return nil
	}
	if err := q.FoodApplyCanonical(ctx, db.FoodApplyCanonicalParams{Ids: ids, Canonicals: canonicals}); err != nil {
		return fmt.Errorf("write canonical ids: %w", err)
	}
	return nil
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

// DedupeStatus is the report of the duplicates over the catalogue.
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
