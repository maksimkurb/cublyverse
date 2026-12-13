package importer

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/maksimkurb/cublyverse/internal/features/food/nutrition"
	"github.com/maksimkurb/cublyverse/internal/store/db"
)

// scanChunk bounds one FoodTitleKeys call of the scan pass and the pending
// records held until their title keys resolve.
const scanChunk = 10000

// saveEvery bounds how often the scan pass checkpoints its cursor. The scan
// holds no transaction, so a failure restarts the run from the first row
// like any other run: runs are idempotent by content hash.
const saveEvery = 10000

// compactRecipe is the per-recipe record the scan pass keeps in memory
// between the two streaming passes: only what the cross-recipe values need
// (the source-mean inputs, the dedupe inputs, the election inputs) and what
// the write pass looks up (the stored id, the elected canonical version, the
// existing hash). The full normalized recipe is rebuilt in the write pass
// and released per batch, so peak memory stays flat in the dataset size
// while the stored row is still final at write time: no post-processing
// pass over the stored rows exists.
type compactRecipe struct {
	sourceID string
	views    int64
	// rating and votes are the PovarenokRating outputs; hasVote reports the
	// recipe carries its own rating.
	rating  float64
	votes   int
	hasVote bool
	// bayes is the Bayesian rating against the source mean, filled once the
	// scan knows the mean.
	bayes      float64
	allMatched bool
	// filled counts the showcase fields the election uses as its fourth
	// tie-break, exactly like Normalized.Filled: description and image when
	// set, total time and kcal when known, plus cuisine and the source URL
	// which the import always sets.
	filled    int
	dedupeKey *string
	// Election outputs, assigned before the write pass.
	writeID      pgtype.UUID
	canonical    pgtype.UUID // invalid when the recipe is a main version
	hasExisting  bool
	existingHash string
	// The pending fields live only until the title key resolves, then are
	// released.
	title            string
	pendingIDs       []string
	pendingUnmatched int
	pendingTotal     int
}

// importPlan is the outcome of the scan pass: the compact records in
// first-occurrence dataset order with every cross-recipe value resolved.
type importPlan struct {
	order []*compactRecipe
	byID  map[string]*compactRecipe
	mean  float64
}

// summarizeCompact reduces one mapped recipe to its compact record: the
// rating inputs, the match facts the dedupe key and the election need, and
// the pending title. The matching runs through Normalizer.matchLines, the
// same function the write pass normalizes with, so both passes see identical
// facts. Strings heavier than the title (descriptions, steps, raw lines) are
// never retained.
func summarizeCompact(m Mapped, norm *Normalizer) *compactRecipe {
	c := &compactRecipe{sourceID: m.SourceID, views: m.Views, title: m.Title}
	if m.Likes != nil {
		l := int(*m.Likes)
		if r, votes, ok := PovarenokRating(&l, m.Views); ok {
			c.rating, c.votes, c.hasVote = r, votes, true
		}
	}
	lines := norm.matchLines(m.Ingredients)
	nut := make([]nutrition.Line, len(lines))
	c.allMatched = len(lines) > 0
	for i, l := range lines {
		nut[i] = nutrition.Line{Per100: l.Per100, Grams: l.Line.Grams, Optional: l.Line.Optional}
		if !l.Known {
			c.allMatched = false
		}
		if l.Line.Optional {
			continue
		}
		if !l.Known {
			c.pendingUnmatched++
			c.pendingTotal++
			continue
		}
		if l.Staple {
			continue
		}
		c.pendingTotal++
		c.pendingIDs = append(c.pendingIDs, uuid.UUID(l.Line.Ingredient.Bytes).String())
	}
	// Replicates the kcal branch of finish: the source block wins when
	// complete, otherwise the ingredient calculation when it is complete.
	kcalKnown := m.Kcal != nil
	if !kcalKnown {
		res := nutrition.Portion(nut, m.Servings)
		kcalKnown = res.MacrosComplete && res.Kcal != nil && res.Protein != nil && res.Fat != nil && res.Carbs != nil
	}
	// Cuisine and the source URL always count: the classifier defaults an
	// unknown cuisine to "other" and a source recipe always has its URL.
	filled := 2
	if m.Description != "" {
		filled++
	}
	if m.ImageURL != nil {
		filled++
	}
	if m.TotalMin != nil {
		filled++
	}
	if kcalKnown {
		filled++
	}
	c.filled = filled
	return c
}

// freshRecipeID assigns the stored id of a recipe the catalogue does not have
// yet. It is deterministic in (source, source id): the scan pass assigns it
// before the write pass needs it, and two runs over the same dataset agree
// on it, so fresh databases compare equal.
func freshRecipeID(source, sourceID string) pgtype.UUID {
	u := uuid.NewSHA1(uuid.NameSpaceURL, []byte("cublyverse food import\x00"+source+"\x00"+sourceID))
	return pgtype.UUID{Bytes: u, Valid: true}
}

// scanDataset is pass 1 of the import: it streams the dataset once, keeps
// one compact record per recipe, and resolves every cross-recipe value (the
// source mean, the title keys, the dedupe keys, the elected canonical
// versions and the stored ids). Nothing is written here.
func (r *Runner) scanDataset(ctx context.Context, q *db.Queries, files []string, likes map[string]int64, norm *Normalizer, stats *Stats, cur *Cursor, startedAt time.Time, elapse func(), log *slog.Logger) (*importPlan, error) {
	plan := &importPlan{byID: map[string]*compactRecipe{}}
	// A source id that appears twice in the dataset keeps its first record.
	seen := map[string]bool{}
	var pending []*compactRecipe
	var pendingTitles []string
	pendingSet := map[string]bool{}
	flushTitles := func() error {
		if len(pendingTitles) == 0 {
			return nil
		}
		rows, err := q.FoodTitleKeys(ctx, pendingTitles)
		if err != nil {
			return fmt.Errorf("compute title lexemes: %w", err)
		}
		keys := make(map[string]string, len(rows))
		for _, row := range rows {
			keys[row.Title] = row.TitleKey
		}
		for _, c := range pending {
			tk := keys[c.title]
			c.dedupeKey = dedupeKeyOf(&tk, c.pendingIDs, c.pendingUnmatched, c.pendingTotal)
			c.title = ""
			c.pendingIDs = nil
		}
		pending = pending[:0]
		pendingTitles = pendingTitles[:0]
		pendingSet = map[string]bool{}
		return nil
	}
	var sum float64
	var voted int
	var rows int64
	if err := ForEachRow(files, 0, func(row int64, rec PovarenokRecipe) error {
		if err := ctx.Err(); err != nil {
			return err
		}
		rows++
		stats.Seen++
		m, err := MapPovarenok(rec, likes)
		var un *Unparsed
		switch {
		case errors.As(err, &un):
			stats.Failed++
			stats.Unparsed[un.Reason]++
		case err != nil:
			return fmt.Errorf("row %d: %w", row, err)
		case seen[m.SourceID]:
			stats.Failed++
			stats.Unparsed[ReasonDuplicate]++
		default:
			seen[m.SourceID] = true
			c := summarizeCompact(m, norm)
			// The mean is over the voted recipes only, like ApplyRatings:
			// a recipe with likes but fewer than 10 of them has no votes.
			if c.hasVote && c.votes > 0 {
				sum += c.rating
				voted++
			}
			plan.order = append(plan.order, c)
			plan.byID[c.sourceID] = c
			if !pendingSet[c.title] {
				pendingSet[c.title] = true
				pendingTitles = append(pendingTitles, c.title)
			}
			pending = append(pending, c)
			if len(pending) >= scanChunk {
				if err := flushTitles(); err != nil {
					return err
				}
			}
		}
		if rows%saveEvery == 0 {
			cur.Row = int64(len(plan.order))
			elapse()
			if err := q.FoodSaveImportRun(ctx, db.FoodSaveImportRunParams{
				Source: SourcePovarenok, StartedAt: startedAt, Cursor: mustJSON(*cur), Stats: mustJSON(*stats),
			}); err != nil {
				return fmt.Errorf("save import run: %w", err)
			}
			log.Info("food import: scan", "row", rows, "of", cur.Total, "recipes", len(plan.order))
		}
		return nil
	}); err != nil {
		return nil, err
	}
	if err := flushTitles(); err != nil {
		return nil, err
	}

	mean := DefaultSourceMean
	if voted > 0 {
		mean = sum / float64(voted)
	}
	plan.mean = mean
	for _, c := range plan.order {
		var rp *float64
		if c.hasVote {
			rr := c.rating
			rp = &rr
		}
		c.bayes = Bayes(rp, c.votes, mean)
	}
	if err := r.assignElectionIDs(ctx, q, plan); err != nil {
		return nil, err
	}
	return plan, nil
}

// assignElectionIDs gives every compact record its stored id (or a fresh one)
// and elects the main versions in memory over the merged election set: the
// compact records plus the stored catalogue recipes they do not replace.
func (r *Runner) assignElectionIDs(ctx context.Context, q *db.Queries, plan *importPlan) error {
	type known struct {
		id   pgtype.UUID
		hash string
	}
	storedKnown := make(map[string]known, len(plan.order))
	for start := 0; start < len(plan.order); start += existingChunk {
		end := min(start+existingChunk, len(plan.order))
		chunk := make([]string, 0, end-start)
		for _, c := range plan.order[start:end] {
			chunk = append(chunk, c.sourceID)
		}
		rows, err := q.FoodExistingRecipes(ctx, db.FoodExistingRecipesParams{Source: SourcePovarenok, SourceIds: chunk})
		if err != nil {
			return fmt.Errorf("look up existing recipes: %w", err)
		}
		for _, e := range rows {
			var hash string
			if e.ContentHash != nil {
				hash = *e.ContentHash
			}
			storedKnown[e.SourceID] = known{e.ID, hash}
		}
	}
	for _, c := range plan.order {
		id := freshRecipeID(SourcePovarenok, c.sourceID)
		if k, ok := storedKnown[c.sourceID]; ok {
			id = k.id
			c.hasExisting = true
			c.existingHash = k.hash
		}
		c.writeID = id
	}
	stored, err := q.FoodElectionRows(ctx)
	if err != nil {
		return fmt.Errorf("read stored recipes for election: %w", err)
	}
	enabled, err := q.FoodSourceEnabled(ctx, SourcePovarenok)
	if err != nil {
		return fmt.Errorf("read source: %w", err)
	}
	entries, _ := electionEntries(plan, stored, enabled)
	winners := ElectCanonical(entries)
	for _, c := range plan.order {
		if canon, ok := winners[c.writeID]; ok {
			c.canonical = canon
		}
	}
	return nil
}

// electionEntries builds the merged election set from the plan compacts and
// the stored catalogue rows. overridden marks the source ids the import
// replaces, so their stored rows stay out of the set.
func electionEntries(plan *importPlan, stored []db.FoodElectionRowsRow, enabled bool) ([]ElectionEntry, map[string]bool) {
	overridden := make(map[string]bool, len(plan.order))
	for _, c := range plan.order {
		overridden[SourcePovarenok+"\x00"+c.sourceID] = true
	}
	entries := make([]ElectionEntry, 0, len(plan.order)+len(stored))
	for _, c := range plan.order {
		entries = append(entries, ElectionEntry{
			ID: c.writeID, Key: c.dedupeKey, AllMatched: c.allMatched,
			RatingBayes: c.bayes, Views: c.views, Filled: c.filled,
			SourceEnabled: enabled,
		})
	}
	for _, s := range stored {
		if overridden[s.Source+"\x00"+s.SourceID] {
			continue
		}
		entries = append(entries, ElectionEntry{
			ID: s.ID, Key: s.DedupeKey, AllMatched: s.AllMatched,
			RatingBayes: s.RatingBayes, Views: s.Views, Filled: storedFilled(s),
			Hidden: s.Hidden, SourceEnabled: s.SourceEnabled,
		})
	}
	return entries, overridden
}

// writeStream is pass 2 of the import: it streams the dataset again,
// normalizes each recipe fully, attaches its final rating_bayes and
// canonical_id from the scan plan, and writes the batches in final form.
// Only one batch of normalized recipes is held at a time. Unchanged rows
// (same content hash) write nothing. Afterwards the unknown-name totals are
// set from the streamed set and the elected main versions are stored (in one
// update, after every recipe exists, so the self-reference never points at a
// missing row).
func (r *Runner) writeStream(ctx context.Context, log *slog.Logger, q *db.Queries, files []string, likes map[string]int64, norm *Normalizer, plan *importPlan, cur *Cursor, stats *Stats, elapse func(), startedAt time.Time) error {
	batchSize := r.BatchSize
	if batchSize <= 0 {
		batchSize = DefaultBatchSize
	}
	var batch []*Normalized
	counts, example := map[string]int{}, map[string]string{}
	var written int64
	flush := func() error {
		return r.Store.InTx(ctx, func(q *db.Queries) error {
			if err := r.writeBatch(ctx, q, batch, stats); err != nil {
				return err
			}
			if r.batchHook != nil {
				r.batchHook(len(batch))
			}
			written += int64(len(batch))
			batch = nil
			cur.Row = written
			stats.Upserted = stats.Inserted + stats.Updated
			elapse()
			return q.FoodSaveImportRun(ctx, db.FoodSaveImportRunParams{
				Source: SourcePovarenok, StartedAt: startedAt, Cursor: mustJSON(*cur), Stats: mustJSON(*stats),
			})
		})
	}
	// A source id that appears twice keeps its first record, as in the scan.
	seen := map[string]bool{}
	if err := ForEachRow(files, 0, func(row int64, rec PovarenokRecipe) error {
		if err := ctx.Err(); err != nil {
			return err
		}
		m, err := MapPovarenok(rec, likes)
		var un *Unparsed
		switch {
		case errors.As(err, &un):
			return nil // counted in the scan pass
		case err != nil:
			return fmt.Errorf("row %d: %w", row, err)
		case seen[m.SourceID]:
			return nil // a repeat: the first record won in the scan pass
		}
		seen[m.SourceID] = true
		c, ok := plan.byID[m.SourceID]
		if !ok {
			return fmt.Errorf("row %d: recipe %s missing from the scan plan", row, m.SourceID)
		}
		n := norm.NormalizeSource(m)
		n.RatingBayes = c.bayes
		n.DedupeKey = c.dedupeKey
		n.CanonicalID = c.canonical
		n.ComputeHash()
		n.writeID = c.writeID
		n.hasExisting = c.hasExisting
		n.existingHash = c.existingHash
		for _, l := range n.Lines {
			if l.Known || l.Line.Norm == "" {
				continue
			}
			counts[l.Line.Norm]++
			if _, ok := example[l.Line.Norm]; !ok {
				example[l.Line.Norm] = l.Line.Name
			}
		}
		batch = append(batch, n)
		if len(batch) < batchSize {
			return nil
		}
		if err := flush(); err != nil {
			return err
		}
		if n := written / int64(batchSize); n > 0 && n%20 == 0 {
			log.Info("food import: progress", "row", cur.Row, "of", cur.Total, "inserted", stats.Inserted, "updated", stats.Updated, "unchanged", stats.Unchanged, "failed", stats.Failed)
		}
		return nil
	}); err != nil {
		return err
	}
	if len(batch) > 0 {
		if err := flush(); err != nil {
			return err
		}
	}
	return r.Store.InTx(ctx, func(q *db.Queries) error {
		if err := r.writeUnmatchedCounts(ctx, q, counts, example); err != nil {
			return err
		}
		return r.writeCanonicalPlan(ctx, q, plan)
	})
}

// writeCanonicalPlan stores the elected main versions of the plan recipes
// and of the stored recipes whose group changed. It runs after every recipe
// exists, so a canonical id never points at a missing row.
func (r *Runner) writeCanonicalPlan(ctx context.Context, q *db.Queries, plan *importPlan) error {
	var ids, canonicals []pgtype.UUID
	for _, c := range plan.order {
		if c.canonical.Valid {
			ids = append(ids, c.writeID)
			canonicals = append(canonicals, c.canonical)
		}
	}
	stored, err := q.FoodElectionRows(ctx)
	if err != nil {
		return fmt.Errorf("read stored recipes for canonical diff: %w", err)
	}
	enabled, err := q.FoodSourceEnabled(ctx, SourcePovarenok)
	if err != nil {
		return fmt.Errorf("read source: %w", err)
	}
	entries, overridden := electionEntries(plan, stored, enabled)
	winners := ElectCanonical(entries)
	for _, s := range stored {
		if overridden[s.Source+"\x00"+s.SourceID] {
			continue
		}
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

// writeUnmatchedCounts sets the unknown-name totals from the streamed set,
// dropping names no line has any more (resolved ones stay at zero).
func (r *Runner) writeUnmatchedCounts(ctx context.Context, q *db.Queries, counts map[string]int, example map[string]string) error {
	body, err := MarshalUnmatched(counts, example)
	if err != nil {
		return err
	}
	if err := q.FoodSetUnmatched(ctx, body); err != nil {
		return fmt.Errorf("save unmatched names: %w", err)
	}
	keys := make([]string, 0, len(counts))
	for k := range counts {
		keys = append(keys, k)
	}
	if err := q.FoodPruneUnmatched(ctx, keys); err != nil {
		return fmt.Errorf("prune unmatched names: %w", err)
	}
	return nil
}
