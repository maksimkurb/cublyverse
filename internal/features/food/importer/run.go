package importer

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"hash/fnv"
	"log/slog"
	"sort"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/maksimkurb/cublyverse/internal/store"
	"github.com/maksimkurb/cublyverse/internal/store/db"
)

// ErrLocked is returned when another import of the same source (or another
// job in the food lock class) holds the advisory lock.
var ErrLocked = errors.New("another import of this source is running")

// DefaultBatchSize is the number of normalized recipes written per
// transaction.
const DefaultBatchSize = 500

// titlesChunk bounds one FoodTitleKeys call, existingChunk one
// FoodExistingRecipes call.
const titlesChunk = 10000
const existingChunk = 10000

// Runner imports datasets into the catalogue.
type Runner struct {
	Store *store.Store
	Log   *slog.Logger
	// LockClass is the advisory lock class (food.LockClassFood).
	LockClass int32
	// BatchSize is normalized recipes written per transaction; zero means
	// DefaultBatchSize.
	BatchSize int
}

// PovarenokConfig says what to read.
type PovarenokConfig struct {
	// Recipes are the d0rj/povarenok_recipes_detail parquet files and Likes the
	// dim/povarenok ones (optional: without them every recipe has no likes).
	Recipes, Likes []string
}

// Stats are the counts of a run; they are saved in food_import_runs.stats.
type Stats struct {
	Seen      int `json:"seen"`
	Upserted  int `json:"upserted"`
	Inserted  int `json:"inserted"`
	Updated   int `json:"updated"`
	Unchanged int `json:"unchanged"`
	// Failed is the number of rows that did not become a recipe; Unparsed says
	// why (the Reason* keys).
	Failed    int            `json:"failed"`
	Unparsed  map[string]int `json:"unparsed,omitempty"`
	LastError string         `json:"last_error,omitempty"`
	// ElapsedMS is the time spent in this run.
	ElapsedMS int64 `json:"elapsed_ms"`
}

// Cursor is the progress saved in food_import_runs.cursor. A run always reads
// the whole dataset from the first row, so the cursor only tracks progress
// (dataset rows handled of total) and ends at total.
type Cursor struct {
	// Row is the number of dataset rows already handled.
	Row int64 `json:"row"`
	// Total is the number of rows of the dataset the run started on.
	Total int64 `json:"total"`
}

// Report is the outcome of RunPovarenok.
type Report struct {
	Source  string
	Cursor  Cursor
	Stats   Stats
	Elapsed time.Duration
}

// RunPovarenok imports the povarenok dataset. It normalizes the whole source
// in memory first (ingredient matching, features, allergens, rating,
// duplicates over the merged set of normalized and already stored recipes)
// and only then writes the recipes in final form, so no post-processing pass
// over the stored rows exists: the stored row is final at write time. It is
// safe to repeat: rows are upserted by (source, source_id) and a row whose
// content hash did not change writes nothing, so a second run over the same
// files converges without rewriting anything.
func (r *Runner) RunPovarenok(ctx context.Context, cfg PovarenokConfig) (*Report, error) {
	log := r.Log.With("source", SourcePovarenok)
	release, ok, err := r.Store.TryAdvisoryLock(ctx, r.LockClass, lockKey(SourcePovarenok))
	if err != nil {
		return nil, err
	}
	if !ok {
		return nil, ErrLocked
	}
	defer release()

	counts, err := CountRows(cfg.Recipes)
	if err != nil {
		return nil, err
	}
	var total int64
	for _, n := range counts {
		total += n
	}
	var likes map[string]int64
	if len(cfg.Likes) > 0 {
		if likes, err = ReadLikes(cfg.Likes...); err != nil {
			return nil, err
		}
	}

	q := r.Store.Queries()
	norm, err := LoadNormalizer(ctx, q)
	if err != nil {
		return nil, err
	}
	rep := &Report{Source: SourcePovarenok, Cursor: Cursor{Total: total}, Stats: Stats{Unparsed: map[string]int{}}}

	startedAt, err := r.openRun(ctx, q, &rep.Cursor, &rep.Stats)
	if err != nil {
		return nil, err
	}
	log.Info("food import: start", "rows", total, "likes", len(likes))

	began := time.Now()
	elapse := func() { rep.Stats.ElapsedMS = time.Since(began).Milliseconds() }

	all, err := r.normalizeAll(ctx, cfg.Recipes, likes, norm, &rep.Stats)
	if err != nil {
		return r.fail(q, startedAt, log, err)
	}
	if err := r.writeAll(ctx, log, all, &rep.Cursor, &rep.Stats, elapse, startedAt); err != nil {
		return r.fail(q, startedAt, log, err)
	}

	rep.Cursor.Row = total
	elapse()
	rep.Stats.Upserted = rep.Stats.Inserted + rep.Stats.Updated
	rep.Stats.LastError = ""
	if err := q.FoodFinishImportRun(ctx, db.FoodFinishImportRunParams{Source: SourcePovarenok, StartedAt: startedAt, Cursor: mustJSON(rep.Cursor), Stats: mustJSON(rep.Stats)}); err != nil {
		return nil, fmt.Errorf("finish import run: %w", err)
	}
	rep.Elapsed = time.Since(began)
	log.Info("food import: done", "duration", rep.Elapsed.Round(time.Millisecond), "rows", total,
		"inserted", rep.Stats.Inserted, "updated", rep.Stats.Updated, "unchanged", rep.Stats.Unchanged,
		"failed", rep.Stats.Failed, "unparsed", rep.Stats.Unparsed)
	return rep, nil
}

func (r *Runner) fail(q *db.Queries, startedAt time.Time, log *slog.Logger, err error) (*Report, error) {
	if !errors.Is(err, context.Canceled) {
		if serr := r.saveError(q, startedAt, err); serr != nil {
			log.Warn("food import: cannot save the error", "error", serr)
		}
	}
	return nil, err
}

// openRun closes an unfinished run of the source, if any, and starts a fresh
// one. Every run reads the whole dataset: there is no resume from a cursor,
// a repeated run is idempotent by content hash instead.
func (r *Runner) openRun(ctx context.Context, q *db.Queries, cur *Cursor, stats *Stats) (time.Time, error) {
	if open, err := q.FoodOpenImportRun(ctx, SourcePovarenok); err == nil {
		var old Stats
		if uerr := json.Unmarshal(open.Stats, &old); uerr != nil {
			old = Stats{Unparsed: map[string]int{}}
		}
		if old.Unparsed == nil {
			old.Unparsed = map[string]int{}
		}
		if old.LastError == "" {
			old.LastError = "superseded by a new run"
		} else {
			old.LastError += "; superseded by a new run"
		}
		if err := q.FoodFinishImportRun(ctx, db.FoodFinishImportRunParams{Source: SourcePovarenok, StartedAt: open.StartedAt, Cursor: open.Cursor, Stats: mustJSON(old)}); err != nil {
			return time.Time{}, fmt.Errorf("close interrupted run: %w", err)
		}
	} else if !errors.Is(err, pgx.ErrNoRows) {
		return time.Time{}, fmt.Errorf("look for an interrupted run: %w", err)
	}
	startedAt, err := q.FoodStartImportRun(ctx, db.FoodStartImportRunParams{Source: SourcePovarenok, Cursor: mustJSON(*cur), Stats: mustJSON(*stats)})
	if err != nil {
		return time.Time{}, fmt.Errorf("start import run: %w", err)
	}
	return startedAt, nil
}

// normalizeAll reads every dataset row, maps it and normalizes it in memory,
// then computes the cross-recipe values: the source rating mean, the dedupe
// keys (title lexemes come from a read-only query) and the elected main
// versions over the merged set of normalized and already stored recipes.
// Nothing is written here.
func (r *Runner) normalizeAll(ctx context.Context, files []string, likes map[string]int64, norm *Normalizer, stats *Stats) ([]*Normalized, error) {
	// A source id that appears twice in the dataset keeps its first record.
	seen := map[string]bool{}
	var all []*Normalized
	if err := ForEachRow(files, 0, func(row int64, rec PovarenokRecipe) error {
		if err := ctx.Err(); err != nil {
			return err
		}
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
			all = append(all, norm.NormalizeSource(m))
		}
		return nil
	}); err != nil {
		return nil, err
	}

	ApplyRatings(all)

	titles := make([]string, 0, len(all))
	titleSeen := map[string]bool{}
	for _, n := range all {
		if !titleSeen[n.Title] {
			titleSeen[n.Title] = true
			titles = append(titles, n.Title)
		}
	}
	keys := make(map[string]string, len(titles))
	for start := 0; start < len(titles); start += titlesChunk {
		rows, err := r.Store.Queries().FoodTitleKeys(ctx, titles[start:min(start+titlesChunk, len(titles))])
		if err != nil {
			return nil, fmt.Errorf("compute title lexemes: %w", err)
		}
		for _, row := range rows {
			keys[row.Title] = row.TitleKey
		}
	}
	ComputeDedupeKeys(all, keys)

	if err := r.elect(ctx, all); err != nil {
		return nil, err
	}
	for _, n := range all {
		n.ComputeHash()
	}
	return all, nil
}

// elect assigns every normalized recipe its stored id (or a fresh one) and
// elects the main versions in memory over the merged election set: the
// normalized recipes plus the stored catalogue recipes they do not replace.
func (r *Runner) elect(ctx context.Context, all []*Normalized) error {
	q := r.Store.Queries()
	type known struct {
		id   pgtype.UUID
		hash string
	}
	storedKnown := make(map[string]known, len(all))
	for start := 0; start < len(all); start += existingChunk {
		end := min(start+existingChunk, len(all))
		chunk := make([]string, 0, end-start)
		for _, n := range all[start:end] {
			chunk = append(chunk, n.SourceID)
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
	stored, err := q.FoodElectionRows(ctx)
	if err != nil {
		return fmt.Errorf("read stored recipes for election: %w", err)
	}
	enabled, err := q.FoodSourceEnabled(ctx, SourcePovarenok)
	if err != nil {
		return fmt.Errorf("read source: %w", err)
	}
	overridden := make(map[string]bool, len(all))
	for _, n := range all {
		overridden[n.Source+"\x00"+n.SourceID] = true
	}

	ids := make([]pgtype.UUID, len(all))
	entries := make([]ElectionEntry, 0, len(all)+len(stored))
	for i, n := range all {
		id := pgtype.UUID{Bytes: uuid.New(), Valid: true}
		if k, ok := storedKnown[n.SourceID]; ok {
			id = k.id
		}
		ids[i] = id
		entries = append(entries, ElectionEntry{
			ID: id, Key: n.DedupeKey, AllMatched: n.AllMatched,
			RatingBayes: n.RatingBayes, Views: n.Views, Filled: n.Filled(),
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
	winners := ElectCanonical(entries)
	for i, n := range all {
		if canon, ok := winners[ids[i]]; ok {
			n.CanonicalID = canon
		}
		n.writeID = ids[i]
		if k, ok := storedKnown[n.SourceID]; ok {
			n.hasExisting = true
			n.existingHash = k.hash
		}
	}
	return nil
}

// writeAll upserts the normalized recipes in batches, in final form: the
// recipe row with every computed column, its lines with matches, steps and
// equipment. Unchanged rows (same content hash) write nothing. Afterwards the
// unknown-name totals are set from the normalized set and the elected main
// versions are stored (in one update, after every recipe exists, so the
// self-reference never points at a missing row).
func (r *Runner) writeAll(ctx context.Context, log *slog.Logger, all []*Normalized, cur *Cursor, stats *Stats, elapse func(), startedAt time.Time) error {
	batchSize := r.BatchSize
	if batchSize <= 0 {
		batchSize = DefaultBatchSize
	}
	flush := func(batch []*Normalized, next int64) error {
		return r.Store.InTx(ctx, func(q *db.Queries) error {
			if err := r.writeBatch(ctx, q, batch, stats); err != nil {
				return err
			}
			cur.Row = next
			stats.Upserted = stats.Inserted + stats.Updated
			elapse()
			return q.FoodSaveImportRun(ctx, db.FoodSaveImportRunParams{
				Source: SourcePovarenok, StartedAt: startedAt, Cursor: mustJSON(*cur), Stats: mustJSON(*stats)})
		})
	}
	for start := 0; start < len(all); start += batchSize {
		batch := all[start:min(start+batchSize, len(all))]
		if err := flush(batch, int64(start+len(batch))); err != nil {
			return err
		}
		if n := start / batchSize; n > 0 && n%20 == 0 {
			log.Info("food import: progress", "row", cur.Row, "of", cur.Total, "inserted", stats.Inserted, "updated", stats.Updated, "unchanged", stats.Unchanged, "failed", stats.Failed)
		}
	}
	return r.Store.InTx(ctx, func(q *db.Queries) error {
		if err := r.writeUnmatched(ctx, q, all); err != nil {
			return err
		}
		return r.writeCanonical(ctx, q, all)
	})
}

// saveError records a failure in the stats of the run without moving the
// cursor, which stays where the last committed batch left it.
func (r *Runner) saveError(q *db.Queries, startedAt time.Time, cause error) error {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	open, err := q.FoodOpenImportRun(ctx, SourcePovarenok)
	if err != nil {
		return err
	}
	committed := open.Stats
	var last Stats
	if err := json.Unmarshal(committed, &last); err != nil {
		return err
	}
	last.LastError = cause.Error()
	return q.FoodSaveImportRun(ctx, db.FoodSaveImportRunParams{Source: SourcePovarenok, StartedAt: startedAt, Cursor: open.Cursor, Stats: mustJSON(last)})
}

// writeBatch upserts one batch of normalized recipes inside tx. The batch
// holds every source id at most once (the caller drops repeats).
func (r *Runner) writeBatch(ctx context.Context, q *db.Queries, batch []*Normalized, stats *Stats) error {
	if len(batch) == 0 {
		return nil
	}
	var fresh []db.FoodCopyFullRecipesParams
	var changed []pgtype.UUID
	lineRows := []db.FoodCopyFullLinesParams{}
	stepRows := []db.FoodCopyRecipeStepsParams{}
	equipRows := []db.CopyFoodOwnRecipeEquipmentParams{}
	for _, n := range batch {
		if n.hasExisting && n.existingHash == n.Hash {
			stats.Unchanged++
			continue
		}
		if n.hasExisting {
			changed = append(changed, n.writeID)
			if err := q.FoodUpdateFullRecipe(ctx, updateParams(n)); err != nil {
				return fmt.Errorf("update recipe %s: %w", n.SourceID, err)
			}
			stats.Updated++
		} else {
			fresh = append(fresh, copyParams(n.writeID, n))
			stats.Inserted++
		}
		for _, l := range n.Lines {
			var ing pgtype.UUID
			if l.Known {
				ing = l.Line.Ingredient
			}
			var unit *string
			if l.Line.Unit != "" {
				unit = &l.Line.Unit
			}
			lineRows = append(lineRows, db.FoodCopyFullLinesParams{
				RecipeID: n.writeID, Pos: l.Pos, Raw: l.Raw, IngredientID: ing,
				Qty: l.Line.Qty, QtyMax: l.Line.QtyMax, Unit: unit,
				Grams: l.Line.Grams, Optional: l.Line.Optional, IsMain: l.IsMain,
			})
		}
		for pos, text := range n.Steps {
			stepRows = append(stepRows, db.FoodCopyRecipeStepsParams{RecipeID: n.writeID, Pos: int32(pos), Text: text})
		}
		for _, code := range n.Equipment {
			equipRows = append(equipRows, db.CopyFoodOwnRecipeEquipmentParams{RecipeID: n.writeID, EquipmentCode: code})
		}
	}
	if len(changed) > 0 {
		if err := q.FoodDeleteRecipeIngredients(ctx, changed); err != nil {
			return fmt.Errorf("clear ingredients: %w", err)
		}
		if err := q.FoodDeleteRecipeSteps(ctx, changed); err != nil {
			return fmt.Errorf("clear steps: %w", err)
		}
		if err := q.FoodDeleteManyRecipeEquipment(ctx, changed); err != nil {
			return fmt.Errorf("clear equipment: %w", err)
		}
	}
	if len(fresh) > 0 {
		if _, err := q.FoodCopyFullRecipes(ctx, fresh); err != nil {
			return fmt.Errorf("insert recipes: %w", err)
		}
	}
	if len(lineRows) > 0 {
		if _, err := q.FoodCopyFullLines(ctx, lineRows); err != nil {
			return fmt.Errorf("insert ingredients: %w", err)
		}
		if _, err := q.FoodCopyRecipeSteps(ctx, stepRows); err != nil {
			return fmt.Errorf("insert steps: %w", err)
		}
	}
	if len(equipRows) > 0 {
		if _, err := q.CopyFoodOwnRecipeEquipment(ctx, equipRows); err != nil {
			return fmt.Errorf("insert equipment: %w", err)
		}
	}
	return nil
}

// writeCanonical stores the elected main versions of the normalized recipes
// and of the stored recipes whose group changed. It runs after every recipe
// exists, so a canonical id never points at a missing row.
func (r *Runner) writeCanonical(ctx context.Context, q *db.Queries, all []*Normalized) error {
	var ids, canonicals []pgtype.UUID
	for _, n := range all {
		if n.CanonicalID.Valid {
			ids = append(ids, n.writeID)
			canonicals = append(canonicals, n.CanonicalID)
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
	overridden := make(map[string]bool, len(all))
	for _, n := range all {
		overridden[n.Source+"\x00"+n.SourceID] = true
	}
	entries := make([]ElectionEntry, 0, len(all)+len(stored))
	for _, n := range all {
		entries = append(entries, ElectionEntry{
			ID: n.writeID, Key: n.DedupeKey, AllMatched: n.AllMatched,
			RatingBayes: n.RatingBayes, Views: n.Views, Filled: n.Filled(),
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

// storedFilled counts the showcase fields of a stored catalogue row the way
// the election counts them.
func storedFilled(s db.FoodElectionRowsRow) int {
	filled := 0
	if s.Description != "" {
		filled++
	}
	if s.ImageUrl != nil {
		filled++
	}
	if s.TotalMin != nil {
		filled++
	}
	if s.Kcal != nil {
		filled++
	}
	if s.Cuisine != nil {
		filled++
	}
	if s.SourceUrl != nil {
		filled++
	}
	return filled
}

// writeUnmatched sets the unknown-name totals from the normalized set,
// dropping names no line has any more (resolved ones stay at zero).
func (r *Runner) writeUnmatched(ctx context.Context, q *db.Queries, all []*Normalized) error {
	counts, example := UnmatchedTotals(all)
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
	sort.Strings(keys)
	if err := q.FoodPruneUnmatched(ctx, keys); err != nil {
		return fmt.Errorf("prune unmatched names: %w", err)
	}
	return nil
}

// copyParams renders a normalized recipe as a recipe row. The canonical id is
// stored later by writeCanonical, after every recipe exists.
func copyParams(id pgtype.UUID, n *Normalized) db.FoodCopyFullRecipesParams {
	u := updateParams(n)
	return db.FoodCopyFullRecipesParams{
		ID: id, Source: n.Source, SourceID: n.SourceID, SourceUrl: u.SourceUrl, SourceLastmod: u.SourceLastmod,
		ContentHash: u.ContentHash, Views: u.Views, Likes: u.Likes, Title: u.Title, Description: u.Description,
		Course: u.Course, SourceRubrics: u.SourceRubrics, Servings: u.Servings, TotalMin: u.TotalMin,
		Kcal: u.Kcal, Protein: u.Protein, Fat: u.Fat, Carbs: u.Carbs,
		Fiber: u.Fiber, FiberPartial: u.FiberPartial, Labels: u.Labels, NutritionComputed: u.NutritionComputed,
		DishType: u.DishType, Cuisine: u.Cuisine, ProteinKind: u.ProteinKind,
		Allergens: u.Allergens, AllMatched: u.AllMatched,
		RatingValue: u.RatingValue, RatingCount: u.RatingCount, RatingBayes: u.RatingBayes,
		DedupeKey: u.DedupeKey, CanonicalID: pgtype.UUID{},
	}
}

// updateParams renders a normalized recipe as a recipe row update.
func updateParams(n *Normalized) db.FoodUpdateFullRecipeParams {
	var lastmod pgtype.Timestamptz
	if n.LastMod != nil {
		lastmod = pgtype.Timestamptz{Time: *n.LastMod, Valid: true}
	}
	cuisine := n.Cuisine
	return db.FoodUpdateFullRecipeParams{
		ID: n.writeID, SourceUrl: &n.SourceURL, SourceLastmod: lastmod, ContentHash: &n.Hash,
		Views: n.Views, Likes: n.Likes, Title: n.Title, Description: n.Description,
		Course: nonNil(n.Course), SourceRubrics: nonNil(n.Rubrics), Servings: n.Servings, TotalMin: n.TotalMin,
		Kcal: n.Kcal, Protein: n.ProteinG, Fat: n.Fat, Carbs: n.Carbs,
		Fiber: n.Fiber, FiberPartial: n.FiberPartial, Labels: nonNil(n.Labels), NutritionComputed: n.NutritionComputed,
		DishType: n.DishType, Cuisine: &cuisine, ProteinKind: n.Protein,
		Allergens: nonNil(n.Allergens), AllMatched: n.AllMatched,
		RatingValue: n.RatingValue, RatingCount: n.RatingCount, RatingBayes: n.RatingBayes,
		DedupeKey: n.DedupeKey, CanonicalID: pgtype.UUID{},
	}
}

func mustJSON(v any) []byte {
	b, err := json.Marshal(v)
	if err != nil {
		panic(err) // the types above always marshal
	}
	return b
}

// SourceLockKey is the advisory lock key of a source import within the food
// lock class.
func SourceLockKey(source string) int32 { return lockKey(source) }

// lockKey is the advisory lock key of a named job within the food lock class.
// The low bits keep it clear of the small constants other jobs use.
func lockKey(name string) int32 {
	h := fnv.New32a()
	h.Write([]byte("food_import_" + name))
	return int32(h.Sum32()&0x3fffffff) | 0x100
}

type unmatchedJSON struct {
	RawNorm    string `json:"raw_norm"`
	ExampleRaw string `json:"example_raw"`
	SeenCount  int    `json:"seen_count"`
}

// MarshalUnmatched renders unknown-name counts for the unmatched queries:
// counts maps the normalized name to its lines, example to an example raw
// line. The output is sorted by name for stable writes.
func MarshalUnmatched(counts map[string]int, example map[string]string) ([]byte, error) {
	keys := make([]string, 0, len(counts))
	for k := range counts {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	lines := make([]unmatchedJSON, len(keys))
	for i, k := range keys {
		lines[i] = unmatchedJSON{RawNorm: k, ExampleRaw: example[k], SeenCount: counts[k]}
	}
	return json.Marshal(lines)
}
