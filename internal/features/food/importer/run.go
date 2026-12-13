package importer

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/maksimkurb/cublyverse/internal/store"
	"github.com/maksimkurb/cublyverse/internal/store/db"
)

// ErrLocked is returned when another import of the same source (or another
// recompute) holds the advisory lock.
var ErrLocked = errors.New("another import of this source is running")

// DefaultBatchSize is the number of dataset rows written per transaction.
const DefaultBatchSize = 500

// Runner imports datasets into the catalogue.
type Runner struct {
	Store *store.Store
	Log   *slog.Logger
	// Pipeline runs after every written batch; nil means no stages.
	Pipeline *Pipeline
	// LockClass is the advisory lock class (food.LockClassFood).
	LockClass int32
	// BatchSize is rows per transaction; zero means DefaultBatchSize.
	BatchSize int
}

// PovarenokConfig says what to read.
type PovarenokConfig struct {
	// Recipes are the d0rj/povarenok_recipes_detail parquet files and Likes the
	// dim/povarenok ones (optional: without them every recipe has no likes).
	Recipes, Likes []string
	// Restart starts from the first row even if an interrupted run exists.
	Restart bool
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
	// ElapsedMS is the time spent in this run, summed over its restarts.
	ElapsedMS int64 `json:"elapsed_ms"`
}

// Cursor is the resume point saved in food_import_runs.cursor.
type Cursor struct {
	// Row is the number of dataset rows already handled (the next row to read).
	Row int64 `json:"row"`
	// Total is the number of rows of the dataset the run started on.
	Total int64 `json:"total"`
}

// Report is the outcome of RunPovarenok.
type Report struct {
	Source string
	// Resumed is true when the run continued an interrupted one from Cursor.Row.
	Resumed bool
	Cursor  Cursor
	Stats   Stats
	Elapsed time.Duration
}

// RunPovarenok imports the povarenok dataset. It is safe to repeat: rows are
// upserted by (source, source_id) and an unchanged record writes nothing. A run
// that was interrupted continues from its cursor; a finished one starts over
// from the first row (and then finds everything unchanged).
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
	rep := &Report{Source: SourcePovarenok, Cursor: Cursor{Total: total}, Stats: Stats{Unparsed: map[string]int{}}}
	var startedAt time.Time
	open, err := q.FoodOpenImportRun(ctx, SourcePovarenok)
	switch {
	case err == nil && !cfg.Restart:
		var cur Cursor
		if err := json.Unmarshal(open.Cursor, &cur); err != nil {
			return nil, fmt.Errorf("read the cursor of the interrupted run: %w", err)
		}
		if cur.Total != total {
			return nil, fmt.Errorf("the interrupted run started on %d rows, these files have %d: pass the same files or restart", cur.Total, total)
		}
		startedAt, rep.Resumed, rep.Cursor.Row = open.StartedAt, true, cur.Row
		if err := json.Unmarshal(open.Stats, &rep.Stats); err != nil {
			return nil, fmt.Errorf("read the stats of the interrupted run: %w", err)
		}
		if rep.Stats.Unparsed == nil {
			rep.Stats.Unparsed = map[string]int{}
		}
	case err == nil || errors.Is(err, pgx.ErrNoRows):
		if err == nil { // -restart: close the old run so it is not resumed later
			if err := q.FoodFinishImportRun(ctx, db.FoodFinishImportRunParams{Source: SourcePovarenok, StartedAt: open.StartedAt, Cursor: open.Cursor, Stats: open.Stats}); err != nil {
				return nil, err
			}
		}
		if startedAt, err = q.FoodStartImportRun(ctx, db.FoodStartImportRunParams{Source: SourcePovarenok, Cursor: mustJSON(rep.Cursor), Stats: mustJSON(rep.Stats)}); err != nil {
			return nil, fmt.Errorf("start import run: %w", err)
		}
	default:
		return nil, fmt.Errorf("look for an interrupted run: %w", err)
	}
	log.Info("food import: start", "rows", total, "from_row", rep.Cursor.Row, "resumed", rep.Resumed, "likes", len(likes))

	began := time.Now()
	priorMS := rep.Stats.ElapsedMS
	elapse := func() { rep.Stats.ElapsedMS = priorMS + time.Since(began).Milliseconds() }
	batchSize := r.BatchSize
	if batchSize <= 0 {
		batchSize = DefaultBatchSize
	}
	var batch []Mapped
	flush := func(next int64) error {
		// next is the row after the last one in the batch.
		if err := r.Store.InTx(ctx, func(q *db.Queries) error {
			if err := r.writeBatch(ctx, q, batch, &rep.Stats); err != nil {
				return err
			}
			rep.Cursor.Row = next
			rep.Stats.Upserted = rep.Stats.Inserted + rep.Stats.Updated
			elapse()
			return q.FoodSaveImportRun(ctx, db.FoodSaveImportRunParams{
				Source: SourcePovarenok, StartedAt: startedAt, Cursor: mustJSON(rep.Cursor), Stats: mustJSON(rep.Stats)})
		}); err != nil {
			return err
		}
		batch = batch[:0]
		return nil
	}

	batches := 0
	var rowsInBatch int
	// A source id that appears twice in the dataset keeps its first record, so
	// a repeated run does not flip the recipe between the two. The set covers
	// the current run; a repeat that falls on the other side of a resume point
	// is written over the earlier record.
	seen := map[string]bool{}
	err = ForEachRow(cfg.Recipes, rep.Cursor.Row, func(row int64, rec PovarenokRecipe) error {
		rep.Stats.Seen++
		rowsInBatch++
		m, err := MapPovarenok(rec, likes)
		var un *Unparsed
		switch {
		case errors.As(err, &un):
			rep.Stats.Failed++
			rep.Stats.Unparsed[un.Reason]++
		case err != nil:
			return fmt.Errorf("row %d: %w", row, err)
		case seen[m.SourceID]:
			rep.Stats.Failed++
			rep.Stats.Unparsed[ReasonDuplicate]++
		default:
			seen[m.SourceID] = true
			batch = append(batch, m)
		}
		if rowsInBatch < batchSize {
			return nil
		}
		rowsInBatch = 0
		if err := flush(row + 1); err != nil {
			return err
		}
		if batches++; batches%20 == 0 {
			log.Info("food import: progress", "row", rep.Cursor.Row, "of", total, "inserted", rep.Stats.Inserted, "updated", rep.Stats.Updated, "unchanged", rep.Stats.Unchanged, "failed", rep.Stats.Failed)
		}
		return nil
	})
	if err == nil && (rowsInBatch > 0 || len(batch) > 0) {
		err = flush(total)
	}
	if err != nil {
		// Counts of rows read since the last saved batch are lost with it; the
		// next run reads them again from the cursor.
		if !errors.Is(err, context.Canceled) {
			if serr := r.saveError(q, startedAt, err); serr != nil {
				log.Warn("food import: cannot save the error", "error", serr)
			}
		}
		return nil, err
	}
	if r.Pipeline != nil {
		if err := r.Pipeline.Finish(ctx, q); err != nil {
			return nil, err
		}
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

// writeBatch upserts the recipes of one batch inside tx q. The batch holds
// every source id at most once (the caller drops repeats).
func (r *Runner) writeBatch(ctx context.Context, q *db.Queries, batch []Mapped, stats *Stats) error {
	if len(batch) == 0 {
		return nil
	}
	ids := make([]string, len(batch))
	for i, m := range batch {
		ids[i] = m.SourceID
	}
	rows, err := q.FoodExistingRecipes(ctx, db.FoodExistingRecipesParams{Source: SourcePovarenok, SourceIds: ids})
	if err != nil {
		return fmt.Errorf("look up existing recipes: %w", err)
	}
	type known struct {
		id   pgtype.UUID
		hash string
	}
	existing := make(map[string]known, len(rows))
	for _, e := range rows {
		existing[e.SourceID] = known{e.ID, deref(e.ContentHash)}
	}

	var fresh []db.FoodCopyRecipesParams
	var changed, written []pgtype.UUID
	ingredients := []db.FoodCopyRecipeIngredientsParams{}
	steps := []db.FoodCopyRecipeStepsParams{}
	for _, m := range batch {
		k, found := existing[m.SourceID]
		if found && k.hash == m.Hash {
			stats.Unchanged++
			continue
		}
		id := k.id
		if found {
			if err := q.FoodUpdateImportedRecipe(ctx, updateParams(id, m)); err != nil {
				return fmt.Errorf("update recipe %s: %w", m.SourceID, err)
			}
			changed = append(changed, id)
			stats.Updated++
		} else {
			id = pgtype.UUID{Bytes: uuid.New(), Valid: true}
			fresh = append(fresh, copyParams(id, m))
			stats.Inserted++
		}
		written = append(written, id)
		for pos, raw := range m.Ingredients {
			ingredients = append(ingredients, db.FoodCopyRecipeIngredientsParams{RecipeID: id, Pos: int32(pos), Raw: raw})
		}
		for pos, text := range m.Steps {
			steps = append(steps, db.FoodCopyRecipeStepsParams{RecipeID: id, Pos: int32(pos), Text: text})
		}
	}
	if len(changed) > 0 {
		if err := q.FoodDeleteRecipeIngredients(ctx, changed); err != nil {
			return err
		}
		if err := q.FoodDeleteRecipeSteps(ctx, changed); err != nil {
			return err
		}
	}
	if len(fresh) > 0 {
		if _, err := q.FoodCopyRecipes(ctx, fresh); err != nil {
			return fmt.Errorf("insert recipes: %w", err)
		}
	}
	if len(ingredients) > 0 {
		if _, err := q.FoodCopyRecipeIngredients(ctx, ingredients); err != nil {
			return fmt.Errorf("insert ingredients: %w", err)
		}
		if _, err := q.FoodCopyRecipeSteps(ctx, steps); err != nil {
			return fmt.Errorf("insert steps: %w", err)
		}
	}
	if len(written) > 0 && r.Pipeline != nil {
		return r.Pipeline.Process(ctx, q, written)
	}
	return nil
}

func copyParams(id pgtype.UUID, m Mapped) db.FoodCopyRecipesParams {
	u := updateParams(id, m)
	return db.FoodCopyRecipesParams{
		ID: id, Source: SourcePovarenok, SourceID: m.SourceID, SourceUrl: u.SourceUrl, SourceLastmod: u.SourceLastmod,
		ContentHash: u.ContentHash, Views: u.Views, Likes: u.Likes, Title: u.Title, Description: u.Description,
		Course: u.Course, SourceRubrics: u.SourceRubrics, Servings: u.Servings, TotalMin: u.TotalMin,
		Kcal: u.Kcal, Protein: u.Protein, Fat: u.Fat, Carbs: u.Carbs,
	}
}

func updateParams(id pgtype.UUID, m Mapped) db.FoodUpdateImportedRecipeParams {
	var lastmod pgtype.Timestamptz
	if m.LastMod != nil {
		lastmod = pgtype.Timestamptz{Time: *m.LastMod, Valid: true}
	}
	return db.FoodUpdateImportedRecipeParams{
		ID: id, SourceUrl: &m.SourceURL, SourceLastmod: lastmod, ContentHash: &m.Hash,
		Views: m.Views, Likes: m.Likes, Title: m.Title, Description: m.Description,
		Course: m.Course, SourceRubrics: m.Rubrics, Servings: m.Servings, TotalMin: m.TotalMin,
		Kcal: m.Kcal, Protein: m.Protein, Fat: m.Fat, Carbs: m.Carbs,
	}
}

func mustJSON(v any) []byte {
	b, err := json.Marshal(v)
	if err != nil {
		panic(err) // the types above always marshal
	}
	return b
}
