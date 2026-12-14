package importer_test

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"path/filepath"
	"strings"
	"testing"

	"github.com/parquet-go/parquet-go"

	"github.com/maksimkurb/cublyverse/internal/features/food"
	"github.com/maksimkurb/cublyverse/internal/features/food/importer"
	"github.com/maksimkurb/cublyverse/internal/features/food/seed"
	"github.com/maksimkurb/cublyverse/internal/store"
	"github.com/maksimkurb/cublyverse/internal/store/db"
	"github.com/maksimkurb/cublyverse/internal/store/testdb"
)

func ptr[T any](v T) *T { return &v }

type likeRow struct {
	Link  *string `parquet:"link,optional"`
	Likes *int64  `parquet:"likes,optional"`
}

func url(id int) string { return fmt.Sprintf("https://www.povarenok.ru/recipes/show/%d/", id) }

// rec is a small valid recipe; the title carries the version so a test can
// change the content of one recipe. Every recipe carries a main photo; odd
// ids carry one step photo per cleaned step, even ids a single step photo
// (paired to the first step by raw index) plus a trailing article photo
// past the last raw step, stored as an extra.
func rec(id int, version string) importer.PovarenokRecipe {
	r := importer.PovarenokRecipe{
		Title:         ptr(fmt.Sprintf("Блюдо %d %s", id, version)),
		PageURL:       ptr(url(id)),
		Views:         ptr(int64(100 * id)),
		Kroshki:       []string{"Горячие блюда", "Мясо"},
		Ingredients:   []importer.Ingredient{{Name: ptr("Яйцо куриное"), Count: ptr("2 шт")}, {Name: ptr("Соль")}},
		CookingSteps:  []string{"Смешать.", "Запечь.", "Приятного аппетита!"},
		CookingTime:   ptr("30 минут"),
		PortionsCount: ptr("2"),
		MainImageURL:  ptr(fmt.Sprintf("https://www.povarenok.ru/images/recipes/%d-%s.jpg", id, version)),
		NAEValue: &importer.NAEValue{
			PerPortion: &importer.Nutrition{Kcal: ptr(400.0), Protein: ptr(20.0), Fats: ptr(10.0), Carb: ptr(50.0)},
		},
	}
	if id%2 == 1 {
		r.CookingStepsImagesURLs = []string{
			fmt.Sprintf("https://www.povarenok.ru/data/cache/%d-a-%s.jpg", id, version),
			fmt.Sprintf("https://www.povarenok.ru/data/cache/%d-b-%s.jpg", id, version),
		}
	} else {
		r.CookingStepsImagesURLs = []string{
			fmt.Sprintf("https://www.povarenok.ru/data/cache/%d-only-%s.jpg", id, version),
			"", "",
			fmt.Sprintf("https://www.povarenok.ru/data/cache/%d-trailing-%s.jpg", id, version),
		}
	}
	return r
}

// fixture writes two recipe files (ids 1-4 and 5-7, with a recipe without
// steps, a row without an id and, with withRepeat, a repeat of id 6) and a
// likes file, and returns their paths.
func fixture(t *testing.T, version string, withRepeat bool) (recipes []string, likes []string) {
	t.Helper()
	dir := t.TempDir()
	noSteps := rec(4, version)
	noSteps.CookingSteps = nil
	badURL := rec(5, version)
	badURL.PageURL = ptr("https://www.povarenok.ru/")
	a, b := filepath.Join(dir, "0.parquet"), filepath.Join(dir, "1.parquet")
	if err := parquet.WriteFile(a, []importer.PovarenokRecipe{rec(1, version), rec(2, version), rec(3, version), noSteps}); err != nil {
		t.Fatal(err)
	}
	rowsB := []importer.PovarenokRecipe{badURL, rec(6, version), rec(7, version)}
	if withRepeat {
		rowsB = append(rowsB, rec(6, version+" again"))
	}
	if err := parquet.WriteFile(b, rowsB); err != nil {
		t.Fatal(err)
	}
	l := filepath.Join(dir, "likes.parquet")
	if err := parquet.WriteFile(l, []likeRow{{Link: ptr(url(1)), Likes: ptr[int64](10)}, {Link: ptr(url(1)), Likes: ptr[int64](25)}, {Link: ptr(url(2)), Likes: ptr[int64](0)}}); err != nil {
		t.Fatal(err)
	}
	return []string{a, b}, []string{l}
}

func newStore(t *testing.T) *store.Store {
	t.Helper()
	ctx := context.Background()
	u := testdb.StartMigrated(t)
	if err := store.Migrate(ctx, u, quiet()); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	st, err := store.Open(ctx, u)
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	t.Cleanup(st.Close)
	set, err := seed.Load(seed.Data())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := seed.Run(ctx, st, set); err != nil {
		t.Fatalf("seed: %v", err)
	}
	return st
}

func quiet() *slog.Logger { return slog.New(slog.NewTextHandler(io.Discard, nil)) }

func runner(st *store.Store) *importer.Runner {
	return &importer.Runner{Store: st, Log: quiet(), LockClass: food.LockClassFood, BatchSize: 3}
}

func count(t *testing.T, st *store.Store, query string, args ...any) int {
	t.Helper()
	var n int
	if err := st.Pool().QueryRow(context.Background(), query, args...).Scan(&n); err != nil {
		t.Fatalf("%s: %v", query, err)
	}
	return n
}

func TestImportPovarenok(t *testing.T) {
	ctx := context.Background()
	st := newStore(t)
	recipes, likes := fixture(t, "v1", true)
	r := runner(st)

	rep, err := r.RunPovarenok(ctx, importer.PovarenokConfig{Recipes: recipes, Likes: likes})
	if err != nil {
		t.Fatal(err)
	}
	s := rep.Stats
	// 8 rows: recipes 1,2,3,6,7 are good; 4 has no steps, one row has no id,
	// the second row of recipe 6 is a repeat.
	if s.Seen != 8 || s.Failed != 3 || s.Unparsed[importer.ReasonNoSteps] != 1 || s.Unparsed[importer.ReasonNoID] != 1 || s.Unparsed[importer.ReasonDuplicate] != 1 {
		t.Errorf("stats = %+v", s)
	}
	if s.Inserted != 5 || s.Unchanged != 0 || s.Updated != 0 || s.Upserted != 5 {
		t.Errorf("stats = %+v, want 5 new", s)
	}
	if rep.Cursor.Row != 8 || rep.Cursor.Total != 8 {
		t.Errorf("cursor = %+v", rep.Cursor)
	}
	if n := count(t, st, `SELECT count(*) FROM food_recipes WHERE source = 'povarenok' AND workspace_id IS NULL`); n != 5 {
		t.Errorf("recipes = %d, want 5", n)
	}

	var title string
	var likesCol *int32
	var servings, total *int32
	var views int64
	var kcal *float64
	var rubrics []string
	if err := st.Pool().QueryRow(ctx,
		`SELECT title, likes, servings, total_min, views, kcal, source_rubrics FROM food_recipes WHERE source_id = '1'`).
		Scan(&title, &likesCol, &servings, &total, &views, &kcal, &rubrics); err != nil {
		t.Fatal(err)
	}
	if title != "Блюдо 1 v1" || likesCol == nil || *likesCol != 25 || *servings != 2 || *total != 30 || views != 100 || *kcal != 400 ||
		strings.Join(rubrics, "|") != "Горячие блюда|Мясо" {
		t.Errorf("recipe 1 = %q likes %v servings %v total %v views %d kcal %v rubrics %v", title, likesCol, servings, total, views, kcal, rubrics)
	}
	if n := count(t, st, `SELECT count(*) FROM food_recipes WHERE source_id = '3' AND likes IS NULL`); n != 1 {
		t.Error("a recipe without a likes row must keep NULL likes")
	}
	if n := count(t, st, `SELECT count(*) FROM food_recipes WHERE source_id = '2' AND likes = 0`); n != 1 {
		t.Error("an explicit 0 likes must stay 0")
	}
	if n := count(t, st, `SELECT count(*) FROM food_recipes WHERE source_id = '6' AND title = 'Блюдо 6 v1'`); n != 1 {
		t.Error("the first of two rows with the same id must win")
	}
	var raw []string
	rows, err := st.Pool().Query(ctx, `SELECT i.raw FROM food_recipe_ingredients i JOIN food_recipes r ON r.id = i.recipe_id WHERE r.source_id = '1' ORDER BY pos`)
	if err != nil {
		t.Fatal(err)
	}
	for rows.Next() {
		var s string
		if err := rows.Scan(&s); err != nil {
			t.Fatal(err)
		}
		raw = append(raw, s)
	}
	rows.Close()
	if strings.Join(raw, "|") != "Яйцо куриное"+importer.AmountSeparator+"2 шт|Соль" {
		t.Errorf("ingredient lines = %q", raw)
	}
	if n := count(t, st, `SELECT count(*) FROM food_recipe_steps s JOIN food_recipes r ON r.id = s.recipe_id WHERE r.source_id = '1'`); n != 2 {
		t.Errorf("steps of recipe 1 = %d, want 2 (the farewell is dropped)", n)
	}
	if n := count(t, st, `SELECT count(*) FROM food_recipes WHERE source = 'povarenok' AND image_url IS NOT NULL`); n != 5 {
		t.Errorf("recipes with a main photo = %d, want 5", n)
	}
	if n := count(t, st, `SELECT count(*) FROM food_recipe_steps s JOIN food_recipes r ON r.id = s.recipe_id WHERE r.source = 'povarenok' AND s.image_url IS NOT NULL`); n != 8 {
		t.Errorf("steps with a photo = %d, want 8 (two per odd recipe, one paired by index per even recipe)", n)
	}
	if n := count(t, st, `SELECT count(*) FROM food_recipes WHERE source = 'povarenok' AND extra_image_urls <> '{}'`); n != 2 {
		t.Errorf("recipes with extra photos = %d, want 2 (the even ones)", n)
	}
	var extras []string
	if err := st.Pool().QueryRow(ctx, `SELECT extra_image_urls FROM food_recipes WHERE source_id = '2'`).Scan(&extras); err != nil {
		t.Fatal(err)
	}
	if len(extras) != 1 || extras[0] != "https://www.povarenok.ru/data/cache/2-trailing-v1.jpg" {
		t.Errorf("extra photos of recipe 2 = %q, want the trailing article photo", extras)
	}
	if n := count(t, st, `SELECT count(*) FROM food_recipes WHERE hidden_at IS NOT NULL`); n != 0 {
		t.Errorf("%d recipes hidden by the import, want none", n)
	}
	// The import normalizes in memory: the stored rows already carry the
	// match, the features and the rating.
	if n := count(t, st, `SELECT count(*) FROM food_recipe_ingredients WHERE ingredient_id IS NULL AND qty IS NULL AND NOT optional`); n != 0 {
		t.Errorf("%d lines carry no normalization", n)
	}
	if n := count(t, st, `SELECT count(*) FROM food_recipes WHERE source = 'povarenok' AND dish_type = 'other' AND kcal IS NULL`); n != 0 {
		t.Errorf("%d recipes carry no features", n)
	}
	if n := count(t, st, `SELECT count(*) FROM food_recipes WHERE source_id = '1' AND rating_bayes <= 0`); n != 0 {
		t.Error("recipe 1 has no rating")
	}

	// A second run reads everything again and changes nothing.
	rep, err = r.RunPovarenok(ctx, importer.PovarenokConfig{Recipes: recipes, Likes: likes})
	if err != nil {
		t.Fatal(err)
	}
	if rep.Stats.Inserted != 0 || rep.Stats.Updated != 0 || rep.Stats.Unchanged != 5 || rep.Stats.Failed != 3 {
		t.Errorf("second run stats = %+v", rep.Stats)
	}
	if n := count(t, st, `SELECT count(*) FROM food_import_runs WHERE source = 'povarenok' AND finished_at IS NOT NULL`); n != 2 {
		t.Errorf("finished runs = %d, want 2", n)
	}

	// New content for the same ids updates the rows and replaces their children.
	changed, _ := fixture(t, "v2", true)
	rep, err = r.RunPovarenok(ctx, importer.PovarenokConfig{Recipes: changed, Likes: likes})
	if err != nil {
		t.Fatal(err)
	}
	if rep.Stats.Updated != 5 || rep.Stats.Inserted != 0 {
		t.Errorf("third run stats = %+v, want 5 updated", rep.Stats)
	}
	if n := count(t, st, `SELECT count(*) FROM food_recipes WHERE title LIKE '% v2'`); n != 5 {
		t.Errorf("recipes on v2 = %d, want 5", n)
	}
	// New content includes new photos: changed rows are rewritten with them.
	if n := count(t, st, `SELECT count(*) FROM food_recipes WHERE image_url LIKE '%-v2.jpg'`); n != 5 {
		t.Errorf("recipes with a v2 photo = %d, want 5", n)
	}
	if n := count(t, st, `SELECT count(*) FROM food_recipe_steps s JOIN food_recipes r ON r.id = s.recipe_id WHERE s.image_url LIKE '%-v2.jpg'`); n != 8 {
		t.Errorf("steps with a v2 photo = %d, want 8", n)
	}
	if n := count(t, st, `SELECT count(*) FROM food_recipe_ingredients`); n != 10 {
		t.Errorf("ingredient rows = %d, want 10 (no duplicates after the update)", n)
	}
	if n := count(t, st, `SELECT count(*) FROM food_recipe_steps`); n != 10 {
		t.Errorf("step rows = %d, want 10", n)
	}
	if n := count(t, st, `SELECT count(*) FROM food_recipes`); n != 5 {
		t.Errorf("recipes = %d, want still 5", n)
	}
}

// TestImportFillsMissingPhotos replays the upgrade from a catalogue that was
// imported before photos were stored: the stored rows carry no photo but a
// stale hash, and the re-run over the same files must update them with the
// photos instead of skipping them as unchanged.
func TestImportFillsMissingPhotos(t *testing.T) {
	ctx := context.Background()
	st := newStore(t)
	recipes, likes := fixture(t, "v1", false)
	r := runner(st)

	if _, err := r.RunPovarenok(ctx, importer.PovarenokConfig{Recipes: recipes, Likes: likes}); err != nil {
		t.Fatal(err)
	}
	// Simulate the pre-photo catalogue: no photo anywhere, hashes that the
	// photo-carrying normalization no longer produces.
	if _, err := st.Pool().Exec(ctx, `UPDATE food_recipes SET image_url = NULL, extra_image_urls = '{}', content_hash = 'pre-photo' WHERE source = 'povarenok'`); err != nil {
		t.Fatal(err)
	}
	if _, err := st.Pool().Exec(ctx, `UPDATE food_recipe_steps s SET image_url = NULL FROM food_recipes r WHERE r.id = s.recipe_id AND r.source = 'povarenok'`); err != nil {
		t.Fatal(err)
	}

	rep, err := r.RunPovarenok(ctx, importer.PovarenokConfig{Recipes: recipes, Likes: likes})
	if err != nil {
		t.Fatal(err)
	}
	if rep.Stats.Updated != 5 || rep.Stats.Unchanged != 0 || rep.Stats.Inserted != 0 {
		t.Errorf("photo-fill run stats = %+v, want 5 updated", rep.Stats)
	}
	if n := count(t, st, `SELECT count(*) FROM food_recipes WHERE source = 'povarenok' AND image_url IS NOT NULL`); n != 5 {
		t.Errorf("recipes with a main photo = %d, want 5", n)
	}
	if n := count(t, st, `SELECT count(*) FROM food_recipe_steps s JOIN food_recipes r ON r.id = s.recipe_id WHERE r.source = 'povarenok' AND s.image_url IS NOT NULL`); n != 8 {
		t.Errorf("steps with a photo = %d, want 8", n)
	}
	if n := count(t, st, `SELECT count(*) FROM food_recipes WHERE source = 'povarenok' AND extra_image_urls <> '{}'`); n != 2 {
		t.Errorf("recipes with extra photos backfilled = %d, want 2", n)
	}

	// A third run over the same files changes nothing.
	rep, err = r.RunPovarenok(ctx, importer.PovarenokConfig{Recipes: recipes, Likes: likes})
	if err != nil {
		t.Fatal(err)
	}
	if rep.Stats.Updated != 0 || rep.Stats.Unchanged != 5 {
		t.Errorf("settled run stats = %+v, want 5 unchanged", rep.Stats)
	}
}

func TestImportSupersedesInterruptedRun(t *testing.T) {
	ctx := context.Background()
	st := newStore(t)
	recipes, likes := fixture(t, "v1", false)

	// An open run left behind (a killed process) is closed by the next run.
	started, err := st.Queries().FoodStartImportRun(ctx, db.FoodStartImportRunParams{
		Source: importer.SourcePovarenok, Cursor: []byte(`{"row":6,"total":7}`), Stats: []byte(`{"seen":6}`),
	})
	if err != nil {
		t.Fatal(err)
	}
	rep, err := runner(st).RunPovarenok(ctx, importer.PovarenokConfig{Recipes: recipes, Likes: likes})
	if err != nil {
		t.Fatal(err)
	}
	if n := count(t, st, `SELECT count(*) FROM food_recipes`); n != 5 {
		t.Errorf("recipes = %d, want 5", n)
	}
	if rep.Stats.Inserted != 5 || rep.Stats.Seen != 7 || rep.Stats.Failed != 2 {
		t.Errorf("stats = %+v, want one full run", rep.Stats)
	}
	if n := count(t, st, `SELECT count(*) FROM food_import_runs`); n != 2 {
		t.Errorf("runs = %d, want the interrupted one and the new one", n)
	}
	var stats string
	if err := st.Pool().QueryRow(ctx, `SELECT stats::text FROM food_import_runs WHERE started_at = $1`, started).Scan(&stats); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(stats, "superseded") {
		t.Errorf("interrupted run stats = %s, want a superseded note", stats)
	}
}

func TestImportLocksTheSource(t *testing.T) {
	ctx := context.Background()
	st := newStore(t)
	recipes, likes := fixture(t, "v1", true)

	release, ok, err := st.TryAdvisoryLock(ctx, food.LockClassFood, importer.SourceLockKey(importer.SourcePovarenok))
	if err != nil || !ok {
		t.Fatalf("lock = %v, %v", ok, err)
	}
	defer release()
	if _, err := runner(st).RunPovarenok(ctx, importer.PovarenokConfig{Recipes: recipes, Likes: likes}); !errors.Is(err, importer.ErrLocked) {
		t.Errorf("locked import: err = %v, want ErrLocked", err)
	}
}

func TestStatus(t *testing.T) {
	ctx := context.Background()
	st := newStore(t)
	recipes, likes := fixture(t, "v1", true)
	var out bytes.Buffer
	all, err := importer.Status(ctx, st)
	if err != nil || len(all) != 0 {
		t.Fatalf("empty status: %v %v", all, err)
	}
	importer.WriteStatus(&out, all)
	if !strings.Contains(out.String(), "no recipes") {
		t.Errorf("empty output = %q", out.String())
	}
	if _, err := runner(st).RunPovarenok(ctx, importer.PovarenokConfig{Recipes: recipes, Likes: likes}); err != nil {
		t.Fatal(err)
	}
	all, err = importer.Status(ctx, st)
	if err != nil || len(all) != 1 {
		t.Fatalf("status: %v %v", all, err)
	}
	s := all[0]
	if s.Source != "povarenok" || s.Recipes != 5 || s.Run == nil || s.Run.FinishedAt == nil || s.Run.Cursor.Row != 8 || s.Run.Stats.Failed != 3 {
		t.Errorf("status = %+v run %+v", s, s.Run)
	}
	out.Reset()
	importer.WriteStatus(&out, all)
	for _, want := range []string{"povarenok: 5 recipes", "rows 8 of 8", "no_steps: 1", "no_id: 1", "duplicate: 1"} {
		if !strings.Contains(out.String(), want) {
			t.Errorf("output lacks %q:\n%s", want, out.String())
		}
	}
}

// TestImportPreservesStepMarkup proves markup persistence across reimports
// (DESIGN §3): a content-hash change that leaves the step texts untouched
// (views only) rewrites the recipe and its steps but keeps text_annotated,
// refs, timers and the steps_annotated_at stamp; changing one step text
// drops only that step's annotation and clears the stamp; a fresh recipe
// imports exactly as before, with no markup.
func TestImportPreservesStepMarkup(t *testing.T) {
	ctx := context.Background()
	st := newStore(t)
	r := runner(st)

	write := func(rows ...importer.PovarenokRecipe) []string {
		t.Helper()
		p := filepath.Join(t.TempDir(), "recipes.parquet")
		if err := parquet.WriteFile(p, rows); err != nil {
			t.Fatal(err)
		}
		return []string{p}
	}
	type step struct {
		pos       int32
		text      string
		annotated *string
		refs      string
		timers    string
	}
	stepsOf := func(sourceID string) []step {
		t.Helper()
		rows, err := st.Pool().Query(ctx, `SELECT s.pos, s.text, s.text_annotated, s.refs::text, s.timers::text
			FROM food_recipe_steps s JOIN food_recipes r ON r.id = s.recipe_id
			WHERE r.source_id = $1 ORDER BY s.pos`, sourceID)
		if err != nil {
			t.Fatal(err)
		}
		defer rows.Close()
		var out []step
		for rows.Next() {
			var s step
			if err := rows.Scan(&s.pos, &s.text, &s.annotated, &s.refs, &s.timers); err != nil {
				t.Fatal(err)
			}
			out = append(out, s)
		}
		if err := rows.Err(); err != nil {
			t.Fatal(err)
		}
		return out
	}
	stampOf := func(sourceID string) *string {
		t.Helper()
		var v *string
		if err := st.Pool().QueryRow(ctx, `SELECT steps_annotated_at::text FROM food_recipes WHERE source_id = $1`, sourceID).Scan(&v); err != nil {
			t.Fatal(err)
		}
		return v
	}
	annotated := func(s step) string {
		if s.annotated == nil {
			return "<nil>"
		}
		return *s.annotated
	}

	if _, err := r.RunPovarenok(ctx, importer.PovarenokConfig{Recipes: write(rec(1, "v1"))}); err != nil {
		t.Fatal(err)
	}
	// Simulate the LLM markup of recipe 1: annotated text, refs and timers
	// on every step, plus the stamp.
	if _, err := st.Pool().Exec(ctx, `UPDATE food_recipe_steps AS s
		SET text_annotated = 'ann-' || s.pos::text,
		    refs = '[{"ingredient_pos":0,"share":1,"span":[0,1]}]'::jsonb,
		    timers = '[{"seconds":600,"span":[0,3]}]'::jsonb
		FROM food_recipes AS r WHERE r.id = s.recipe_id AND r.source_id = '1'`); err != nil {
		t.Fatal(err)
	}
	if _, err := st.Pool().Exec(ctx, `UPDATE food_recipes SET steps_annotated_at = '2026-01-02 03:04:05+00'::timestamptz WHERE source_id = '1'`); err != nil {
		t.Fatal(err)
	}
	stamp := stampOf("1")
	if stamp == nil {
		t.Fatal("stamp lost while setting up the markup")
	}

	// (a) Views only: the hash changes, the step texts do not. The recipe
	// and its steps are rewritten, the markup and the stamp survive.
	viewsOnly := rec(1, "v1")
	viewsOnly.Views = ptr(int64(9999))
	rep, err := r.RunPovarenok(ctx, importer.PovarenokConfig{Recipes: write(viewsOnly)})
	if err != nil {
		t.Fatal(err)
	}
	if rep.Stats.Updated != 1 || rep.Stats.Inserted != 0 || rep.Stats.Unchanged != 0 {
		t.Fatalf("views-only run stats = %+v, want 1 updated", rep.Stats)
	}
	if n := count(t, st, `SELECT count(*) FROM food_recipes WHERE source_id = '1' AND views = 9999`); n != 1 {
		t.Fatalf("views-only run did not rewrite recipe 1 (views rows = %d)", n)
	}
	got := stepsOf("1")
	if len(got) != 2 {
		t.Fatalf("steps of recipe 1 = %d, want 2", len(got))
	}
	for i, s := range got {
		if want := fmt.Sprintf("ann-%d", i); annotated(s) != want {
			t.Errorf("step %d annotated = %q, want %q (markup lost on a views-only reimport)", s.pos, annotated(s), want)
		}
		if !strings.Contains(s.refs, `"ingredient_pos"`) || !strings.Contains(s.timers, `"seconds"`) {
			t.Errorf("step %d refs/timers = %s / %s, want the carried markup", s.pos, s.refs, s.timers)
		}
	}
	if after := stampOf("1"); after == nil || *after != *stamp {
		t.Errorf("stamp after views-only reimport = %v, want the preserved %q", after, *stamp)
	}

	// (b) One step text changes: that step's annotation is dropped, the
	// other step carries over, the stamp is cleared (the whole recipe is
	// marked up again on the next trigger).
	changedStep := rec(1, "v1")
	changedStep.Views = ptr(int64(9999))
	changedStep.CookingSteps = []string{"Смешать 2 минуты.", "Запечь.", "Приятного аппетита!"}
	rep, err = r.RunPovarenok(ctx, importer.PovarenokConfig{Recipes: write(changedStep)})
	if err != nil {
		t.Fatal(err)
	}
	if rep.Stats.Updated != 1 {
		t.Fatalf("step-change run stats = %+v, want 1 updated", rep.Stats)
	}
	got = stepsOf("1")
	if len(got) != 2 {
		t.Fatalf("steps of recipe 1 = %d, want 2", len(got))
	}
	if got[0].text != "Смешать 2 минуты." || got[0].annotated != nil || got[0].refs != "[]" || got[0].timers != "[]" {
		t.Errorf("changed step = %+v, want the new text with no annotation and empty refs/timers", got[0])
	}
	if annotated(got[1]) != "ann-1" || !strings.Contains(got[1].refs, `"ingredient_pos"`) || !strings.Contains(got[1].timers, `"seconds"`) {
		t.Errorf("unchanged step = %+v, want its annotation carried over", got[1])
	}
	if after := stampOf("1"); after != nil {
		t.Errorf("stamp after a step text change = %q, want NULL (cleared)", *after)
	}

	// (c) A fresh recipe imports as before: no markup, no stamp.
	rep, err = r.RunPovarenok(ctx, importer.PovarenokConfig{Recipes: write(rec(2, "v1"))})
	if err != nil {
		t.Fatal(err)
	}
	if rep.Stats.Inserted != 1 || rep.Stats.Updated != 0 {
		t.Fatalf("fresh run stats = %+v, want 1 inserted", rep.Stats)
	}
	got = stepsOf("2")
	if len(got) != 2 {
		t.Fatalf("steps of fresh recipe 2 = %d, want 2", len(got))
	}
	for _, s := range got {
		if s.annotated != nil || s.refs != "[]" || s.timers != "[]" {
			t.Errorf("fresh step = %+v, want no annotation and empty refs/timers", s)
		}
	}
	if after := stampOf("2"); after != nil {
		t.Errorf("fresh recipe stamp = %q, want NULL", *after)
	}
	// Recipe 1 was absent from that run and stays untouched.
	if after := stampOf("1"); after != nil {
		t.Errorf("recipe 1 stamp = %q, want still NULL", *after)
	}
	if s := stepsOf("1"); len(s) != 2 || annotated(s[1]) != "ann-1" {
		t.Errorf("recipe 1 steps after the fresh run = %+v, want the carried annotation intact", s)
	}
}
