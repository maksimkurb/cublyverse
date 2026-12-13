package importer_test

import (
	"context"
	"fmt"
	"math"
	"path/filepath"
	"strconv"
	"testing"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/parquet-go/parquet-go"

	"github.com/maksimkurb/cublyverse/internal/features/food"
	"github.com/maksimkurb/cublyverse/internal/features/food/importer"
	"github.com/maksimkurb/cublyverse/internal/store"
)

// importTitled writes one recipe with the given source id, title and lines to
// a file and returns its path; likes maps recipe URLs to likes and is written
// to a sibling likes file when non-nil.
func importTitled(t *testing.T, dir string, id int, title string, likes map[string]int64, lines ...importer.Ingredient) (recipe, likesFile string) {
	t.Helper()
	r := rec(id, "v1")
	r.Title = &title
	r.Ingredients = lines
	recipe = filepath.Join(dir, fmt.Sprintf("%d.parquet", id))
	if err := parquet.WriteFile(recipe, []importer.PovarenokRecipe{r}); err != nil {
		t.Fatal(err)
	}
	if likes != nil {
		likesFile = filepath.Join(dir, fmt.Sprintf("%d.likes.parquet", id))
		rows := make([]likeRow, 0, len(likes))
		for u, n := range likes {
			u, n := u, n
			rows = append(rows, likeRow{Link: &u, Likes: &n})
		}
		if err := parquet.WriteFile(likesFile, rows); err != nil {
			t.Fatal(err)
		}
	}
	return recipe, likesFile
}

// recipeSet tracks one recipe file per source id (a changed recipe replaces
// its file) plus the additive likes files, and re-imports everything: a full
// idempotent import over the whole set.
type recipeSet struct {
	dir   string
	byID  map[int]string
	likes []string
}

func newRecipeSet(t *testing.T) *recipeSet {
	t.Helper()
	return &recipeSet{dir: t.TempDir(), byID: map[int]string{}}
}

func (s *recipeSet) add(t *testing.T, id int, title string, likes map[string]int64, lines ...importer.Ingredient) {
	t.Helper()
	f, l := importTitled(t, s.dir, id, title, likes, lines...)
	s.byID[id] = f // a changed recipe replaces its file: repeats keep the first record of the set
	if l != "" {
		s.likes = append(s.likes, l)
	}
}

func (s *recipeSet) reimport(t *testing.T, st *store.Store) {
	t.Helper()
	recipes := make([]string, 0, len(s.byID))
	for _, f := range s.byID {
		recipes = append(recipes, f)
	}
	if _, err := runner(st).RunPovarenok(context.Background(), importer.PovarenokConfig{Recipes: recipes, Likes: s.likes}); err != nil {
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

func TestDedupeNormalization(t *testing.T) {
	ctx := context.Background()
	st := newStore(t)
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

	set := newRecipeSet(t)
	t.Run("a title with the noise words and the same composition merges, another title does not", func(t *testing.T) {
		set.add(t, 1, "Борщ", map[string]int64{url(1): 30000}, a, b, c)
		set.add(t, 2, "Борщ классический", map[string]int64{url(2): 3000}, a, b, c, salt)
		set.add(t, 3, "Рецепт борща домашнего", nil, c, b, a)
		set.add(t, 4, "Борщ зелёный", nil, a, b, c)
		set.add(t, 5, "Борщ", nil, a, b, d)
		set.reimport(t, st)
		for _, id := range []int{1, 2, 3, 4, 5} {
			if dedupeOf(t, st, id).Key == nil {
				t.Fatalf("recipe %d has no dedupe_key", id)
			}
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
		set.add(t, 10, "Суп странный", nil, a, line("Кора дуба", "50 г"), line("Пыль веков", "5 г"), line("Хвост дракона", "1 шт"))
		set.add(t, 11, "Суп странный", nil, a)
		set.reimport(t, st)
		if dedupeOf(t, st, 10).Key != nil {
			t.Error("a recipe with most lines unmatched must not get a key")
		}
		wantAlone(t, st, 10, 11)
		// One of four unmatched is fine and keeps the key of the matched ones.
		set.add(t, 12, "Суп простой", nil, a, b, c, line("Кора дуба", "50 г"))
		set.add(t, 13, "Суп простой", nil, a, b, c)
		set.reimport(t, st)
		if dedupeOf(t, st, 12).Key == nil {
			t.Error("one unmatched line in four is allowed")
		}
	})

	t.Run("the safe version is the main one even with a lower rating", func(t *testing.T) {
		// Same titles and composition as 12/13 would merge the groups, so the
		// pair gets its own title.
		set.add(t, 14, "Суп честный", map[string]int64{url(14): 5000}, a, b, c, line("Кора дуба", "50 г"))
		set.add(t, 15, "Суп честный", map[string]int64{url(15): 10}, a, b, c)
		set.reimport(t, st)
		unsafe, safe := dedupeOf(t, st, 14), dedupeOf(t, st, 15)
		if unsafe.Matched || !safe.Matched {
			t.Fatalf("all_matched = %v, %v; the fixture needs an unknown and a safe recipe", unsafe.Matched, safe.Matched)
		}
		if unsafe.Bayes <= safe.Bayes {
			t.Fatalf("the unknown recipe should rate higher in this test: %v vs %v", unsafe.Bayes, safe.Bayes)
		}
		wantGroup(t, st, 15, 14)
	})

	t.Run("rating: few votes do not beat many", func(t *testing.T) {
		// 20: full ratio (r = 4.8) but only 60 likes; 21: same ratio, 30000 likes; 22: no likes known.
		set.add(t, 20, "Рейтинг один", map[string]int64{url(20): 60}, a)
		set.add(t, 21, "Рейтинг два", map[string]int64{url(21): 30000}, a)
		set.add(t, 22, "Рейтинг три", nil, a)
		set.reimport(t, st)
		r20, r21, r22 := dedupeOf(t, st, 20).Bayes, dedupeOf(t, st, 21).Bayes, dedupeOf(t, st, 22).Bayes
		if !(r21 > r20 && r20 > r22) {
			t.Errorf("rating_bayes = %v (60 likes), %v (30000 likes), %v (unknown); want 21 > 20 > 22", r20, r21, r22)
		}
		var mean float64
		if err := st.Pool().QueryRow(ctx, `SELECT avg(rating_value) FROM food_recipes WHERE rating_count > 0`).Scan(&mean); err != nil {
			t.Fatal(err)
		}
		if math.Abs(r22-mean) > 1e-9 {
			t.Errorf("unknown recipe rating = %v, want the source mean %v", r22, mean)
		}
		// The stored values agree with the reference implementation.
		var value float64
		var votes int
		if err := st.Pool().QueryRow(ctx, `SELECT rating_value, rating_count FROM food_recipes WHERE source_id = '21'`).Scan(&value, &votes); err != nil {
			t.Fatal(err)
		}
		likes := 30000
		wantR, wantN, _ := importer.PovarenokRating(&likes, 100*21)
		if math.Abs(value-wantR) > 1e-9 || votes != wantN {
			t.Errorf("stored %v/%d, reference %v/%d", value, votes, wantR, wantN)
		}
		if got := importer.Bayes(&wantR, wantN, mean); math.Abs(got-r21) > 1e-9 {
			t.Errorf("rating_bayes = %v, reference %v", r21, got)
		}
	})

	t.Run("a re-import is idempotent", func(t *testing.T) {
		before := canonicalSnapshot(t, st)
		for range 2 {
			set.reimport(t, st)
		}
		if after := canonicalSnapshot(t, st); after != before {
			t.Errorf("re-import changed the groups:\n%s\n%s", before, after)
		}
	})

	t.Run("a changed recipe leaves its group and the group elects again", func(t *testing.T) {
		groupMain(t, st, 1, 2, 3)
		set.add(t, 1, "Борщ необычный", nil, a, b, c)
		set.reimport(t, st)
		wantAlone(t, st, 1)
		groupMain(t, st, 2, 3)
	})

	t.Run("disabling a source hides its recipes and the copy of another source takes over", func(t *testing.T) {
		set.reimport(t, st)
		exec(`INSERT INTO food_recipes (source, source_id, title, dedupe_key, rating_value, rating_count, all_matched)
			SELECT 'eda', 'copy-' || source_id, title, dedupe_key, 1.0, 50, true FROM food_recipes WHERE source_id = '2'`)
		exec(`INSERT INTO food_recipe_ingredients (recipe_id, pos, ingredient_id, raw, optional, is_main)
			SELECT c.id, ri.pos, ri.ingredient_id, ri.raw, ri.optional, ri.is_main
			FROM food_recipes c JOIN food_recipes o ON o.source_id = '2' AND o.source = 'povarenok'
			JOIN food_recipe_ingredients ri ON ri.recipe_id = o.id WHERE c.source = 'eda'`)
		set.reimport(t, st)
		main := groupMain(t, st, 2, 3) // one of the povarenok copies rates higher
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
	st := newStore(t)
	if _, err := st.Pool().Exec(context.Background(), `INSERT INTO food_ingredients (name, synonyms, status) VALUES
		('ксилофон', '{}', 'approved') ON CONFLICT DO NOTHING`); err != nil {
		t.Fatal(err)
	}
	set := newRecipeSet(t)
	// No likes anywhere: every recipe rates the source mean, views decide.
	set.add(t, 40, "Вью тест", nil, line("Ксилофон", "100 г"))
	set.add(t, 41, "Вью тест", nil, line("Ксилофон", "100 г"))
	set.reimport(t, st)
	wantGroup(t, st, 41, 40)
}
