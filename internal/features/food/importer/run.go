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

// existingChunk bounds one FoodExistingRecipes call.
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
	// batchHook observes the size of every flushed write batch; nil in
	// production, set by tests to prove the import holds only one batch of
	// normalized recipes at a time.
	batchHook func(int)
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

// RunPovarenok imports the povarenok dataset in two streaming passes over the
// parquet files: the scan pass reads only what the cross-recipe values need
// and keeps one compact record per recipe (the source rating inputs, the
// dedupe inputs, the stored id and the elected canonical version), then the
// write pass normalizes each recipe fully, attaches its final rating_bayes
// and canonical_id and writes the batches in final form. No
// post-processing pass over the stored rows exists: the stored row is final
// at write time. Only one batch of normalized recipes is ever held in
// memory, so peak memory stays flat in the dataset size. It is safe to
// repeat: rows are upserted by (source, source_id) and a row whose content
// hash did not change writes nothing, so a second run over the same files
// converges without rewriting anything.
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

	plan, err := r.scanDataset(ctx, q, cfg.Recipes, likes, norm, &rep.Stats, &rep.Cursor, startedAt, elapse, log)
	if err != nil {
		return r.fail(q, startedAt, log, err)
	}
	log.Info("food import: scan done", "recipes", len(plan.order), "mean", plan.mean)
	if err := r.writeStream(ctx, log, q, cfg.Recipes, likes, norm, plan, &rep.Cursor, &rep.Stats, elapse, startedAt); err != nil {
		return r.fail(q, startedAt, log, err)
	}

	rep.Cursor.Row = total
	elapse()
	rep.Stats.Upserted = rep.Stats.Inserted + rep.Stats.Updated
	rep.Stats.LastError = ""
	if err := q.FoodFinishImportRun(ctx, db.FoodFinishImportRunParams{Source: SourcePovarenok, StartedAt: startedAt, Cursor: mustJSON(rep.Cursor), Stats: mustJSON(rep.Stats)}); err != nil {
		return nil, fmt.Errorf("finish import run: %w", err)
	}
	recomputeRecipeCounts(ctx, q, log)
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

// emptyStepJSON returns the stored shape of a step without refs or timers:
// the column default, spelled out for the markup-carrying copy. A fresh
// slice per call, so step rows never share one.
func emptyStepJSON() []byte { return []byte("[]") }

// loadImportMarkup reads, for the changed recipes of one batch, their
// steps_annotated_at stamps and their stored steps with markup. It runs
// before any row of the batch is rewritten or deleted, inside the same
// transaction, so the rewrite can carry the annotation over (DESIGN §3,
// markup persistence) instead of losing it with the deleted step rows.
func loadImportMarkup(ctx context.Context, q *db.Queries, ids []pgtype.UUID) (map[pgtype.UUID]bool, map[pgtype.UUID]map[int32]db.FoodImportStepMarkupRowsRow, error) {
	stamped := map[pgtype.UUID]bool{}
	oldSteps := map[pgtype.UUID]map[int32]db.FoodImportStepMarkupRowsRow{}
	if len(ids) == 0 {
		return stamped, oldSteps, nil
	}
	stamps, err := q.FoodImportRecipeStamps(ctx, ids)
	if err != nil {
		return nil, nil, fmt.Errorf("load annotation stamps: %w", err)
	}
	for _, s := range stamps {
		stamped[s.ID] = s.StepsAnnotatedAt.Valid
	}
	rows, err := q.FoodImportStepMarkupRows(ctx, ids)
	if err != nil {
		return nil, nil, fmt.Errorf("load step markup: %w", err)
	}
	for _, row := range rows {
		byPos, ok := oldSteps[row.RecipeID]
		if !ok {
			byPos = map[int32]db.FoodImportStepMarkupRowsRow{}
			oldSteps[row.RecipeID] = byPos
		}
		byPos[row.Pos] = row
	}
	return stamped, oldSteps, nil
}

// keepAnnotatedStamp reports whether the steps_annotated_at stamp of a
// rewritten recipe survives the rewrite: the recipe was stamped before and
// every new text step carries a non-null text_annotated over from the old
// row at the same position with the exact same text. Photo-only steps
// (empty text) carry no markup and never block keeping the stamp.
func keepAnnotatedStamp(n *Normalized, wasStamped bool, old map[int32]db.FoodImportStepMarkupRowsRow) bool {
	if !wasStamped {
		return false
	}
	for pos, text := range n.Steps {
		if text == "" {
			continue
		}
		oldRow, ok := old[int32(pos)]
		if !ok || oldRow.Text != text || oldRow.TextAnnotated == nil {
			return false
		}
	}
	return true
}

func jsonOrEmpty(b []byte) []byte {
	if len(b) == 0 {
		return emptyStepJSON()
	}
	return b
}

// writeBatch upserts one batch of normalized recipes inside tx. The batch
// holds every source id at most once (the caller drops repeats).
func (r *Runner) writeBatch(ctx context.Context, q *db.Queries, batch []*Normalized, stats *Stats) error {
	if len(batch) == 0 {
		return nil
	}
	// The markup of the changed recipes is loaded before anything is
	// rewritten or deleted: a changed recipe (any field, views and likes
	// included) has its step rows deleted and reinserted below, and the
	// annotation of steps whose text did not change must survive that.
	var changedIDs []pgtype.UUID
	for _, n := range batch {
		if n.hasExisting && n.existingHash != n.Hash {
			changedIDs = append(changedIDs, n.writeID)
		}
	}
	stamped, oldSteps, err := loadImportMarkup(ctx, q, changedIDs)
	if err != nil {
		return err
	}
	var fresh []db.FoodCopyFullRecipesParams
	var changed []pgtype.UUID
	lineRows := []db.FoodCopyFullLinesParams{}
	stepRows := []db.FoodCopyRecipeStepsWithMarkupParams{}
	equipRows := []db.CopyFoodOwnRecipeEquipmentParams{}
	for _, n := range batch {
		if n.hasExisting && n.existingHash == n.Hash {
			stats.Unchanged++
			continue
		}
		if n.hasExisting {
			changed = append(changed, n.writeID)
			params := updateParams(n)
			params.KeepAnnotated = keepAnnotatedStamp(n, stamped[n.writeID], oldSteps[n.writeID])
			if err := q.FoodUpdateFullRecipe(ctx, params); err != nil {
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
			var img *string
			if pos < len(n.StepImages) && n.StepImages[pos] != "" {
				img = &n.StepImages[pos]
			}
			row := db.FoodCopyRecipeStepsWithMarkupParams{
				RecipeID: n.writeID, Pos: int32(pos), Text: text,
				Refs: emptyStepJSON(), Timers: emptyStepJSON(), ImageUrl: img,
			}
			// Carry the markup over when the step at this position has
			// the exact same text (a photo-only step carries only when
			// the old text is empty too, which the same equality
			// covers; markup never applies to those anyway). The carry
			// applies per step regardless of the stamp; the stamp
			// itself is kept only per keepAnnotatedStamp above.
			if old, ok := oldSteps[n.writeID][int32(pos)]; ok && old.Text == text {
				row.TextAnnotated = old.TextAnnotated
				row.Refs = jsonOrEmpty(old.Refs)
				row.Timers = jsonOrEmpty(old.Timers)
			}
			stepRows = append(stepRows, row)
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
		if _, err := q.FoodCopyRecipeStepsWithMarkup(ctx, stepRows); err != nil {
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

// copyParams renders a normalized recipe as a recipe row. The canonical id is
// stored later by writeCanonicalPlan, after every recipe exists.
func copyParams(id pgtype.UUID, n *Normalized) db.FoodCopyFullRecipesParams {
	u := updateParams(n)
	return db.FoodCopyFullRecipesParams{
		ID: id, Source: n.Source, SourceID: n.SourceID, SourceUrl: u.SourceUrl, SourceLastmod: u.SourceLastmod,
		ContentHash: u.ContentHash, Views: u.Views, Likes: u.Likes, Title: u.Title, Description: u.Description,
		Course: u.Course, SourceRubrics: u.SourceRubrics, Servings: u.Servings, TotalMin: u.TotalMin, ImageUrl: u.ImageUrl,
		ExtraImageUrls: u.ExtraImageUrls,
		Kcal:           u.Kcal, Protein: u.Protein, Fat: u.Fat, Carbs: u.Carbs,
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
		ImageUrl:       n.ImageURL,
		ExtraImageUrls: nonNil(n.ExtraImages),
		Kcal:           n.Kcal, Protein: n.ProteinG, Fat: n.Fat, Carbs: n.Carbs,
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
