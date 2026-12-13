package importer_test

import (
	"context"
	"math"
	"path/filepath"
	"slices"
	"strconv"
	"testing"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/parquet-go/parquet-go"

	"github.com/maksimkurb/cublyverse/internal/features/food"
	"github.com/maksimkurb/cublyverse/internal/features/food/importer"
	"github.com/maksimkurb/cublyverse/internal/store"
)

// importTitled imports recipes with the given source ids, titles and lines.
func importTitled(t *testing.T, st *store.Store, p *importer.Pipeline, id int, title string, lines ...importer.Ingredient) {
	t.Helper()
	r := rec(id, "v1")
	r.Title = &title
	r.Ingredients = lines
	f := filepath.Join(t.TempDir(), "0.parquet")
	if err := parquet.WriteFile(f, []importer.PovarenokRecipe{r}); err != nil {
		t.Fatal(err)
	}
	if _, err := runner(st, p).RunPovarenok(context.Background(), importer.PovarenokConfig{Recipes: []string{f}, Restart: true}); err != nil {
		t.Fatalf("import: %v", err)
	}
}

type dedupeRow struct {
	ID        pgtype.UUID
	Key       *string
	Canonical pgtype.UUID
	Bayes     float64
	Matched   bool
}

func dedupeOf(t *testing.T, st *store.Store, sourceID int) dedupeRow {
	t.Helper()
	var r dedupeRow
	err := st.Pool().QueryRow(context.Background(),
		`SELECT id, dedupe_key, canonical_id, rating_bayes, all_matched FROM food_recipes WHERE source = 'povarenok' AND source_id = $1`,
		strconv.Itoa(sourceID)).Scan(&r.ID, &r.Key, &r.Canonical, &r.Bayes, &r.Matched)
	if err != nil {
		t.Fatal(err)
	}
	return r
}

// sameGroup reports that all recipes share a group with exactly one main.
func wantGroup(t *testing.T, st *store.Store, main int, others ...int) {
	t.Helper()
	m := dedupeOf(t, st, main)
	if m.Canonical.Valid {
		t.Errorf("recipe %d should be the main version, canonical_id = %v", main, m.Canonical)
	}
	for _, o := range others {
		if r := dedupeOf(t, st, o); r.Canonical != m.ID {
			t.Errorf("recipe %d: canonical_id = %v, want recipe %d (%v)", o, r.Canonical, main, m.ID)
		}
	}
}

// groupMain checks that the recipes form one group (exactly one main, the
// others pointing at it, the main having the best rating among the safe
// ones) and returns the source id of the main.
func groupMain(t *testing.T, st *store.Store, ids ...int) int {
	t.Helper()
	main := -1
	for _, id := range ids {
		if !dedupeOf(t, st, id).Canonical.Valid {
			if main >= 0 {
				t.Fatalf("recipes %d and %d are both main versions", main, id)
			}
			main = id
		}
	}
	if main < 0 {
		t.Fatalf("no main version among %v", ids)
	}
	m := dedupeOf(t, st, main)
	for _, id := range ids {
		r := dedupeOf(t, st, id)
		if id != main && r.Canonical != m.ID {
			t.Errorf("recipe %d points at %v, want the main %d (%v)", id, r.Canonical, main, m.ID)
		}
		if r.Matched && !m.Matched || r.Matched == m.Matched && r.Bayes > m.Bayes {
			t.Errorf("recipe %d (matched %v, rating %v) should beat the main %d (matched %v, rating %v)", id, r.Matched, r.Bayes, main, m.Matched, m.Bayes)
		}
	}
	return main
}

func wantAlone(t *testing.T, st *store.Store, ids ...int) {
	t.Helper()
	for _, id := range ids {
		if r := dedupeOf(t, st, id); r.Canonical.Valid {
			t.Errorf("recipe %d should stand alone, canonical_id = %v", id, r.Canonical)
		}
	}
}

func canonicalSnapshot(t *testing.T, st *store.Store) string {
	t.Helper()
	var s string
	if err := st.Pool().QueryRow(context.Background(),
		`SELECT coalesce(string_agg(source_id || '=' || coalesce(dedupe_key, '-') || '>' || coalesce(canonical_id::text, '-'), ',' ORDER BY source_id), '') FROM food_recipes`).Scan(&s); err != nil {
		t.Fatal(err)
	}
	return s
}

func TestDedupeStage(t *testing.T) {
	ctx := context.Background()
	st := newStore(t)
	pipe := importer.NewPipeline(importer.DefaultStages()...)
	names := pipe.Names()
	if slices.Index(names, importer.RatingStageName) < 0 || slices.Index(names, importer.RatingStageName) > slices.Index(names, importer.DedupeStageName) {
		t.Fatalf("stages = %v: rating must run before dedupe", names)
	}
	exec := func(sql string, args ...any) {
		t.Helper()
		if _, err := st.Pool().Exec(ctx, sql, args...); err != nil {
			t.Fatal(err)
		}
	}
	exec(`INSERT INTO food_ingredients (name, synonyms, status) VALUES
		('ксилофон', '{}', 'approved'), ('тромбон', '{}', 'approved'), ('цитра', '{}', 'approved'), ('окарина', '{}', 'approved')
		ON CONFLICT DO NOTHING`)
	a, b, c, d := line("Ксилофон", "100 г"), line("Тромбон", "2 шт"), line("Цитра", "50 г"), line("Окарина", "1 шт")
	salt := line("Соль", "по вкусу")

	t.Run("a title with the noise words and the same composition merges, another title does not", func(t *testing.T) {
		importTitled(t, st, pipe, 1, "Борщ", a, b, c)
		importTitled(t, st, pipe, 2, "Борщ классический", a, b, c, salt)
		importTitled(t, st, pipe, 3, "Рецепт борща домашнего", c, b, a)
		importTitled(t, st, pipe, 4, "Борщ зелёный", a, b, c)
		importTitled(t, st, pipe, 5, "Борщ", a, b, d)
		for _, id := range []int{1, 2, 3, 4, 5} {
			if dedupeOf(t, st, id).Key == nil {
				t.Fatalf("recipe %d has no dedupe_key", id)
			}
		}
		// Equal ratings leave the choice to the id, so rank them first.
		exec(`UPDATE food_recipes SET likes = 30000, views = 100000 WHERE source_id = '1'`)
		exec(`UPDATE food_recipes SET likes = 3000, views = 100000 WHERE source_id = '2'`)
		exec(`UPDATE food_recipes SET likes = 0, views = 100000 WHERE source_id = '3'`)
		if _, err := pipe.Recompute(ctx, st, food.LockClassFood, quiet(), importer.RatingStageName, importer.DedupeStageName); err != nil {
			t.Fatal(err)
		}
		groupMain(t, st, 1, 2, 3)
		wantAlone(t, st, 4, 5)
		ds, err := importer.ReadDedupeStatus(ctx, st.Queries())
		if err != nil || ds.Groups != 1 || ds.Recipes != 3 {
			t.Errorf("status = %+v, %v; want 1 group of 3 recipes", ds, err)
		}
	})

	t.Run("a recipe with too many unmatched lines stays a card of its own", func(t *testing.T) {
		// Three of the four non-staple lines are not matched: more than a third.
		importTitled(t, st, pipe, 10, "Суп странный", a, line("Кора дуба", "50 г"), line("Пыль веков", "5 г"), line("Хвост дракона", "1 шт"))
		importTitled(t, st, pipe, 11, "Суп странный", a)
		if dedupeOf(t, st, 10).Key != nil {
			t.Error("a recipe with most lines unmatched must not get a key")
		}
		wantAlone(t, st, 10, 11)
		// One of four unmatched is fine and keeps the key of the matched ones.
		importTitled(t, st, pipe, 12, "Суп простой", a, b, c, line("Кора дуба", "50 г"))
		importTitled(t, st, pipe, 13, "Суп простой", a, b, c)
		if dedupeOf(t, st, 12).Key == nil {
			t.Error("one unmatched line in four is allowed")
		}
	})

	t.Run("the safe version is the main one even with a lower rating", func(t *testing.T) {
		unsafe, safe := dedupeOf(t, st, 12), dedupeOf(t, st, 13)
		if unsafe.Matched || !safe.Matched {
			t.Fatalf("all_matched = %v, %v; the fixture needs an unknown and a safe recipe", unsafe.Matched, safe.Matched)
		}
		exec(`UPDATE food_recipes SET likes = 5000, views = 10000 WHERE source_id = '12'`)
		exec(`UPDATE food_recipes SET likes = 100, views = 100000 WHERE source_id = '13'`)
		if _, err := pipe.Recompute(ctx, st, food.LockClassFood, quiet(), importer.RatingStageName, importer.DedupeStageName); err != nil {
			t.Fatal(err)
		}
		if dedupeOf(t, st, 12).Bayes <= dedupeOf(t, st, 13).Bayes {
			t.Fatal("the unknown recipe should rate higher in this test")
		}
		wantGroup(t, st, 13, 12)
	})

	t.Run("rating: few votes do not beat many", func(t *testing.T) {
		importTitled(t, st, pipe, 20, "Рейтинг один", a)
		importTitled(t, st, pipe, 21, "Рейтинг два", a)
		importTitled(t, st, pipe, 22, "Рейтинг три", a)
		// 20: perfect ratio but only 30 likes; 21: same ratio, 30000 likes; 22: no likes known.
		exec(`UPDATE food_recipes SET likes = 30, views = 1000 WHERE source_id = '20'`)
		exec(`UPDATE food_recipes SET likes = 30000, views = 1000000 WHERE source_id = '21'`)
		exec(`UPDATE food_recipes SET likes = NULL WHERE source_id = '22'`)
		if _, err := pipe.Recompute(ctx, st, food.LockClassFood, quiet(), importer.RatingStageName, importer.DedupeStageName); err != nil {
			t.Fatal(err)
		}
		r20, r21, r22 := dedupeOf(t, st, 20).Bayes, dedupeOf(t, st, 21).Bayes, dedupeOf(t, st, 22).Bayes
		if !(r21 > r20 && r20 > r22) {
			t.Errorf("rating_bayes = %v (30 likes), %v (30000 likes), %v (unknown); want 21 > 20 > 22", r20, r21, r22)
		}
		var mean float64
		if err := st.Pool().QueryRow(ctx, `SELECT avg(rating_value) FROM food_recipes WHERE rating_count > 0`).Scan(&mean); err != nil {
			t.Fatal(err)
		}
		if math.Abs(r22-mean) > 1e-9 {
			t.Errorf("unknown recipe rating = %v, want the source mean %v", r22, mean)
		}
		// The SQL agrees with the reference implementation.
		var value float64
		var votes int
		if err := st.Pool().QueryRow(ctx, `SELECT rating_value, rating_count FROM food_recipes WHERE source_id = '21'`).Scan(&value, &votes); err != nil {
			t.Fatal(err)
		}
		likes := 30000
		wantR, wantN, _ := importer.PovarenokRating(&likes, 1_000_000)
		if math.Abs(value-wantR) > 1e-9 || votes != wantN {
			t.Errorf("stored %v/%d, reference %v/%d", value, votes, wantR, wantN)
		}
		if got := importer.Bayes(&wantR, wantN, mean); math.Abs(got-r21) > 1e-9 {
			t.Errorf("rating_bayes = %v, reference %v", r21, got)
		}
	})

	t.Run("recompute is idempotent", func(t *testing.T) {
		before := canonicalSnapshot(t, st)
		// A rating recompute alone leaves the groups as they were; dedupe follows it.
		for range 2 {
			if _, err := pipe.Recompute(ctx, st, food.LockClassFood, quiet(), importer.DedupeStageName); err != nil {
				t.Fatal(err)
			}
		}
		if after := canonicalSnapshot(t, st); after != before {
			t.Errorf("recompute changed the groups:\n%s\n%s", before, after)
		}
		if _, err := pipe.Recompute(ctx, st, food.LockClassFood, quiet(), importer.AllStages); err != nil {
			t.Fatal(err)
		}
		if after := canonicalSnapshot(t, st); after != before {
			t.Errorf("recompute all changed the groups:\n%s\n%s", before, after)
		}
	})

	t.Run("a changed recipe leaves its group and the group elects again", func(t *testing.T) {
		groupMain(t, st, 1, 2, 3)
		importTitled(t, st, pipe, 1, "Борщ необычный", a, b, c)
		wantAlone(t, st, 1)
		groupMain(t, st, 2, 3)
	})

	t.Run("disabling a source hides its recipes and the copy of another source takes over", func(t *testing.T) {
		exec(`INSERT INTO food_recipes (source, source_id, title, dedupe_key, rating_value, rating_count, all_matched)
			SELECT 'eda', 'copy-' || source_id, title, dedupe_key, 1.0, 50, true FROM food_recipes WHERE source_id = '2'`)
		exec(`INSERT INTO food_recipe_ingredients (recipe_id, pos, ingredient_id, raw, optional, is_main)
			SELECT c.id, ri.pos, ri.ingredient_id, ri.raw, ri.optional, ri.is_main
			FROM food_recipes c JOIN food_recipes o ON o.source_id = '2' AND o.source = 'povarenok'
			JOIN food_recipe_ingredients ri ON ri.recipe_id = o.id WHERE c.source = 'eda'`)
		if _, err := pipe.Recompute(ctx, st, food.LockClassFood, quiet(), importer.RatingStageName, importer.DedupeStageName); err != nil {
			t.Fatal(err)
		}
		main := groupMain(t, st, 2, 3) // the povarenok copy rates higher
		var copyID pgtype.UUID
		if err := st.Pool().QueryRow(ctx, `SELECT id FROM food_recipes WHERE source = 'eda'`).Scan(&copyID); err != nil {
			t.Fatal(err)
		}
		var canon pgtype.UUID
		if err := st.Pool().QueryRow(ctx, `SELECT canonical_id FROM food_recipes WHERE id = $1`, copyID).Scan(&canon); err != nil || canon != dedupeOf(t, st, main).ID {
			t.Fatalf("the eda copy points at %v, want the povarenok main %d (%v)", canon, main, err)
		}

		n, err := importer.SetSourceEnabled(ctx, st, food.LockClassFood, "povarenok", false)
		if err != nil || n == 0 {
			t.Fatalf("disable = %d, %v", n, err)
		}
		if got := count(t, st, `SELECT count(*) FROM food_recipes WHERE source = 'povarenok' AND hidden_at IS NULL`); got != 0 {
			t.Errorf("%d povarenok recipes still visible", got)
		}
		if err := st.Pool().QueryRow(ctx, `SELECT canonical_id FROM food_recipes WHERE id = $1`, copyID).Scan(&canon); err != nil || canon.Valid {
			t.Errorf("the eda copy must be a main version now: %v, %v", canon, err)
		}
		if got := count(t, st, `SELECT count(*) FROM food_recipes WHERE source = 'povarenok' AND canonical_id IS NOT NULL`); got != 0 {
			t.Errorf("%d hidden recipes still point at a main version", got)
		}
		av, err := importer.ReadAvailability(ctx, st.Queries(), dedupeOf(t, st, main).ID)
		if err != nil || !av.Hidden || av.Note != "источник отключён" {
			t.Errorf("availability = %+v, %v", av, err)
		}
		if got := count(t, st, `SELECT count(*) FROM food_recipes WHERE source = 'povarenok'`); got < 10 {
			t.Errorf("recipes were deleted: %d left", got)
		}
		// Disabling again changes nothing.
		if n, err := importer.SetSourceEnabled(ctx, st, food.LockClassFood, "povarenok", false); err != nil || n != 0 {
			t.Errorf("second disable = %d, %v", n, err)
		}

		if _, err := importer.SetSourceEnabled(ctx, st, food.LockClassFood, "povarenok", true); err != nil {
			t.Fatal(err)
		}
		if got := groupMain(t, st, 2, 3); got != main {
			t.Errorf("main after enable = %d, want %d again", got, main)
		}
		if av, err := importer.ReadAvailability(ctx, st.Queries(), dedupeOf(t, st, main).ID); err != nil || av.Hidden || av.Note != "" {
			t.Errorf("availability after enable = %+v, %v", av, err)
		}
		if err := st.Pool().QueryRow(ctx, `SELECT canonical_id FROM food_recipes WHERE id = $1`, copyID).Scan(&canon); err != nil || canon != dedupeOf(t, st, main).ID {
			t.Errorf("the eda copy must point at the povarenok main again: %v, %v", canon, err)
		}
	})

	t.Run("an unknown source is an error", func(t *testing.T) {
		if _, err := importer.SetSourceEnabled(ctx, st, food.LockClassFood, "nope", false); err == nil {
			t.Error("want an error")
		}
		if _, err := importer.ReadAvailability(ctx, st.Queries(), pgtype.UUID{}); err != pgx.ErrNoRows {
			t.Errorf("unknown recipe: %v", err)
		}
	})
}

// TestDedupeViewsTieBreak checks that an equal rating_bayes leaves the main
// version to the recipe with more views (DESIGN §3).
func TestDedupeViewsTieBreak(t *testing.T) {
	ctx := context.Background()
	st := newStore(t)
	pipe := importer.NewPipeline(importer.DefaultStages()...)
	exec := func(sql string, args ...any) {
		t.Helper()
		if _, err := st.Pool().Exec(ctx, sql, args...); err != nil {
			t.Fatal(err)
		}
	}
	exec(`INSERT INTO food_ingredients (name, synonyms, status) VALUES
		('ксилофон', '{}', 'approved') ON CONFLICT DO NOTHING`)
	x := line("Ксилофон", "100 г")
	importTitled(t, st, pipe, 40, "Вью тест", x)
	importTitled(t, st, pipe, 41, "Вью тест", x)
	// Same rating, different views; the election must not depend on the id.
	exec(`UPDATE food_recipes SET rating_bayes = 4.2, rating_count = 0, views = 500 WHERE source_id = '40'`)
	exec(`UPDATE food_recipes SET rating_bayes = 4.2, rating_count = 0, views = 9000 WHERE source_id = '41'`)
	if _, err := pipe.Recompute(ctx, st, food.LockClassFood, quiet(), importer.DedupeStageName); err != nil {
		t.Fatal(err)
	}
	wantGroup(t, st, 41, 40)
}
