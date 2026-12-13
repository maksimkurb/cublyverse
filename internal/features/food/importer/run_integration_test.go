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
	"sync"
	"testing"

	"github.com/jackc/pgx/v5/pgtype"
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
// change the content of one recipe.
func rec(id int, version string) importer.PovarenokRecipe {
	return importer.PovarenokRecipe{
		Title:         ptr(fmt.Sprintf("Блюдо %d %s", id, version)),
		PageURL:       ptr(url(id)),
		Views:         ptr(int64(100 * id)),
		Kroshki:       []string{"Горячие блюда", "Мясо"},
		Ingredients:   []importer.Ingredient{{Name: ptr("Яйцо куриное"), Count: ptr("2 шт")}, {Name: ptr("Соль")}},
		CookingSteps:  []string{"Смешать.", "Запечь.", "Приятного аппетита!"},
		CookingTime:   ptr("30 минут"),
		PortionsCount: ptr("2"),
		NAEValue: &importer.NAEValue{
			PerPortion: &importer.Nutrition{Kcal: ptr(400.0), Protein: ptr(20.0), Fats: ptr(10.0), Carb: ptr(50.0)},
		},
	}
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

func runner(st *store.Store, p *importer.Pipeline) *importer.Runner {
	return &importer.Runner{Store: st, Log: quiet(), Pipeline: p, LockClass: food.LockClassFood, BatchSize: 3}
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
	r := runner(st, nil)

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
	if rep.Cursor.Row != 8 || rep.Cursor.Total != 8 || rep.Resumed {
		t.Errorf("cursor = %+v resumed %v", rep.Cursor, rep.Resumed)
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
	if n := count(t, st, `SELECT count(*) FROM food_recipes WHERE image_url IS NOT NULL OR canonical_id IS NOT NULL OR hidden_at IS NOT NULL`); n != 0 {
		t.Errorf("%d recipes carry fields the import must not set", n)
	}

	// A second run reads everything again and changes nothing.
	rep, err = r.RunPovarenok(ctx, importer.PovarenokConfig{Recipes: recipes, Likes: likes})
	if err != nil {
		t.Fatal(err)
	}
	if rep.Resumed || rep.Stats.Inserted != 0 || rep.Stats.Updated != 0 || rep.Stats.Unchanged != 5 || rep.Stats.Failed != 3 {
		t.Errorf("second run stats = %+v resumed %v", rep.Stats, rep.Resumed)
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

func TestImportResumesFromTheCursor(t *testing.T) {
	ctx := context.Background()
	st := newStore(t)
	recipes, likes := fixture(t, "v1", false)

	// The stage fails on the third batch (rows 6-7): the first two commit.
	boom := errors.New("boom")
	calls := 0
	p := importer.NewPipeline(importer.Stage{Name: "fail-third", Run: func(context.Context, *db.Queries, []pgtype.UUID) error {
		if calls++; calls == 3 {
			return boom
		}
		return nil
	}})
	if _, err := runner(st, p).RunPovarenok(ctx, importer.PovarenokConfig{Recipes: recipes, Likes: likes}); !errors.Is(err, boom) {
		t.Fatalf("err = %v, want boom", err)
	}
	if n := count(t, st, `SELECT count(*) FROM food_recipes`); n != 4 {
		t.Fatalf("recipes after the failure = %d, want 4 from the committed batches", n)
	}
	var cursor string
	if err := st.Pool().QueryRow(ctx, `SELECT cursor::text FROM food_import_runs WHERE finished_at IS NULL`).Scan(&cursor); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(cursor, `"row": 6`) {
		t.Errorf("cursor = %s, want row 6", cursor)
	}

	rep, err := runner(st, nil).RunPovarenok(ctx, importer.PovarenokConfig{Recipes: recipes, Likes: likes})
	if err != nil {
		t.Fatal(err)
	}
	if !rep.Resumed {
		t.Error("the second run must continue the interrupted one")
	}
	if n := count(t, st, `SELECT count(*) FROM food_recipes`); n != 5 {
		t.Errorf("recipes = %d, want 5", n)
	}
	if rep.Stats.Inserted != 5 || rep.Stats.Seen != 7 || rep.Stats.Failed != 2 {
		t.Errorf("stats = %+v, want the totals of both runs", rep.Stats)
	}
	if n := count(t, st, `SELECT count(*) FROM food_import_runs`); n != 1 {
		t.Errorf("runs = %d, want the one run continued", n)
	}
}

func TestImportRefusesOtherFilesOnResume(t *testing.T) {
	ctx := context.Background()
	st := newStore(t)
	recipes, likes := fixture(t, "v1", true)
	boom := errors.New("boom")
	p := importer.NewPipeline(importer.Stage{Name: "fail", Run: func(context.Context, *db.Queries, []pgtype.UUID) error { return boom }})
	if _, err := runner(st, p).RunPovarenok(ctx, importer.PovarenokConfig{Recipes: recipes, Likes: likes}); !errors.Is(err, boom) {
		t.Fatal(err)
	}
	if _, err := runner(st, nil).RunPovarenok(ctx, importer.PovarenokConfig{Recipes: recipes[:1]}); err == nil || !strings.Contains(err.Error(), "restart") {
		t.Fatalf("err = %v, want a refusal that mentions restart", err)
	}
	rep, err := runner(st, nil).RunPovarenok(ctx, importer.PovarenokConfig{Recipes: recipes[:1], Restart: true})
	if err != nil || rep.Resumed || rep.Stats.Seen != 4 {
		t.Fatalf("restart: %+v, %v", rep, err)
	}
}

func TestImportLocksTheSource(t *testing.T) {
	ctx := context.Background()
	st := newStore(t)
	recipes, likes := fixture(t, "v1", true)

	entered, release := make(chan struct{}), make(chan struct{})
	var once sync.Once
	block := importer.NewPipeline(importer.Stage{Name: "block", Run: func(context.Context, *db.Queries, []pgtype.UUID) error {
		once.Do(func() {
			close(entered)
			<-release
		})
		return nil
	}})
	done := make(chan error, 1)
	go func() {
		_, err := runner(st, block).RunPovarenok(ctx, importer.PovarenokConfig{Recipes: recipes, Likes: likes})
		done <- err
	}()
	<-entered
	if _, err := runner(st, nil).RunPovarenok(ctx, importer.PovarenokConfig{Recipes: recipes, Likes: likes}); !errors.Is(err, importer.ErrLocked) {
		t.Errorf("second import: err = %v, want ErrLocked", err)
	}
	close(release)
	if err := <-done; err != nil {
		t.Fatalf("first import: %v", err)
	}
	if _, err := runner(st, nil).RunPovarenok(ctx, importer.PovarenokConfig{Recipes: recipes, Likes: likes}); err != nil {
		t.Errorf("import after the first finished: %v", err)
	}
}

func TestPipelineStages(t *testing.T) {
	ctx := context.Background()
	st := newStore(t)
	recipes, likes := fixture(t, "v1", true)
	var seen [][]pgtype.UUID
	var order []string
	stage := func(name string) importer.Stage {
		return importer.Stage{Name: name, Run: func(_ context.Context, _ *db.Queries, ids []pgtype.UUID) error {
			order = append(order, name)
			seen = append(seen, ids)
			return nil
		}}
	}
	p := importer.NewPipeline(stage("a"), stage("b"))
	if _, err := runner(st, p).RunPovarenok(ctx, importer.PovarenokConfig{Recipes: recipes, Likes: likes}); err != nil {
		t.Fatal(err)
	}
	total := 0
	for i, ids := range seen {
		if ids == nil {
			t.Errorf("stage call %d got nil ids during an import", i)
		}
		total += len(ids)
	}
	if total != 10 { // 5 recipes x 2 stages
		t.Errorf("stages saw %d ids, want 10", total)
	}

	order, seen = nil, nil
	ran, err := p.Recompute(ctx, st, food.LockClassFood, quiet(), "b")
	if err != nil || strings.Join(ran, ",") != "b" || len(seen) != 1 || seen[0] != nil {
		t.Errorf("recompute b: ran %v, err %v, ids %v", ran, err, seen)
	}
	order = nil
	if ran, err = p.Recompute(ctx, st, food.LockClassFood, quiet(), importer.AllStages); err != nil || strings.Join(order, ",") != "a,b" {
		t.Errorf("recompute all: ran %v order %v err %v", ran, order, err)
	}
	if _, err := p.Recompute(ctx, st, food.LockClassFood, quiet(), "nope"); !errors.Is(err, importer.ErrUnknownStage) {
		t.Errorf("unknown stage: err = %v", err)
	}
	if ran, err := importer.NewPipeline().Recompute(ctx, st, food.LockClassFood, quiet(), importer.AllStages); err != nil || len(ran) != 0 {
		t.Errorf("empty pipeline: %v %v", ran, err)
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
	if _, err := runner(st, nil).RunPovarenok(ctx, importer.PovarenokConfig{Recipes: recipes, Likes: likes}); err != nil {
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
