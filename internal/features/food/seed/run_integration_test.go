package seed_test

import (
	"context"
	"io"
	"log/slog"
	"testing"
	"testing/fstest"

	"github.com/maksimkurb/cublyverse/internal/features/food/seed"
	"github.com/maksimkurb/cublyverse/internal/store"
	"github.com/maksimkurb/cublyverse/internal/store/db"
	"github.com/maksimkurb/cublyverse/internal/store/testdb"
)

func newStore(t *testing.T) *store.Store {
	t.Helper()
	ctx := context.Background()
	url := testdb.StartMigrated(t)
	if err := store.Migrate(ctx, url, slog.New(slog.NewTextHandler(io.Discard, nil))); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	st, err := store.Open(ctx, url)
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	t.Cleanup(st.Close)
	return st
}

func TestSeedIsIdempotentAndComplete(t *testing.T) {
	ctx := context.Background()
	st := newStore(t)
	set, err := seed.Load(seed.Data())
	if err != nil {
		t.Fatalf("load: %v", err)
	}
	first, err := seed.Run(ctx, st, set)
	if err != nil {
		t.Fatalf("first run: %v", err)
	}
	for _, tr := range first.Tables {
		if tr.Inserted+tr.Updated+tr.Unchanged == 0 && tr.Table != "food_known_dishes" {
			t.Errorf("%s: nothing processed", tr.Table)
		}
	}
	second, err := seed.Run(ctx, st, set)
	if err != nil {
		t.Fatalf("second run: %v", err)
	}
	for _, tr := range second.Tables {
		if tr.Inserted != 0 || tr.Updated != 0 {
			t.Errorf("second run changed %s: %+v", tr.Table, tr)
		}
	}
	if second.NutrientShare() < 0.9 {
		t.Errorf("nutrient share = %.2f, want >= 0.9", second.NutrientShare())
	}

	q := st.Queries()
	var n, bare int
	if err := st.Pool().QueryRow(ctx, `SELECT count(*), count(*) FILTER (WHERE aisle = '' OR cardinality(synonyms) = 0) FROM food_ingredients`).Scan(&n, &bare); err != nil {
		t.Fatal(err)
	}
	if n < 500 || bare != 0 {
		t.Errorf("ingredients = %d, without aisle or synonym = %d", n, bare)
	}

	// The three spellings find the same ingredient through the F1-1 search.
	var ids []string
	for _, word := range []string{"свекла", "свёкла", "буряк"} {
		rows, err := q.FindFoodIngredients(ctx, db.FindFoodIngredientsParams{Word: foldWord(t, st, word), RowLimit: 1})
		if err != nil || len(rows) == 0 {
			t.Fatalf("find %q: %v (%d rows)", word, err, len(rows))
		}
		ids = append(ids, rows[0].Name)
	}
	if ids[0] != ids[1] || ids[1] != ids[2] {
		t.Errorf("свекла/свёкла/буряк resolve to %v", ids)
	}

	// N-9 fields on sample rows.
	var piece *float64
	var staple, spicy bool
	var protein string
	var shelf *int32
	var allergens []string
	err = st.Pool().QueryRow(ctx, `SELECT piece_grams, staple, spicy, protein_kind, default_shelf_days, allergens
		FROM food_ingredients WHERE name = 'яйцо куриное'`).Scan(&piece, &staple, &spicy, &protein, &shelf, &allergens)
	if err != nil {
		t.Fatal(err)
	}
	if piece == nil || *piece != 55 || staple || protein != "egg" || shelf == nil || *shelf != 28 || len(allergens) != 1 || allergens[0] != "eggs" {
		t.Errorf("яйцо куриное: piece=%v staple=%v protein=%s shelf=%v allergens=%v", piece, staple, protein, shelf, allergens)
	}
	if err := st.Pool().QueryRow(ctx, `SELECT staple, spicy FROM food_ingredients WHERE name = 'перец черный'`).Scan(&staple, &spicy); err != nil || !staple || !spicy {
		t.Errorf("перец черный: staple=%v spicy=%v err=%v", staple, spicy, err)
	}
	var familiar int
	if err := st.Pool().QueryRow(ctx, `SELECT count(*) FROM food_cuisines WHERE familiar`).Scan(&familiar); err != nil || familiar == 0 {
		t.Errorf("familiar cuisines = %d, err = %v", familiar, err)
	}
}

func foldWord(t *testing.T, st *store.Store, word string) string {
	t.Helper()
	var folded string
	if err := st.Pool().QueryRow(context.Background(), `SELECT craft_search_text($1)`, word).Scan(&folded); err != nil {
		t.Fatal(err)
	}
	return folded
}

func TestSeedUpdatesAndKeepsRemovedRows(t *testing.T) {
	ctx := context.Background()
	st := newStore(t)
	set, err := seed.Load(fixture(nil))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := seed.Run(ctx, st, set); err != nil {
		t.Fatal(err)
	}

	edited := fixture(map[string]string{
		"food_aisles.csv":       "code,name,sort\ngrocery,Бакалея и специи,1\n",
		"food_known_dishes.csv": "title,kind\nБорщ классический,liked\nборщ домашний,avoid\n",
	})
	set2, err := seed.Load(edited)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := seed.Run(ctx, st, set2); err == nil {
		t.Fatal("two titles with the same lexemes were accepted")
	}

	edited["food_known_dishes.csv"] = &fstest.MapFile{Data: []byte("title,kind\nБорщ классический,liked\n")}
	edited["food_ingredients.csv"] = &fstest.MapFile{Data: []byte("name,synonyms,aisle,protein_kind,piece_grams,ml_grams,unit_grams,staple,spicy,kcal,protein,fat,carbs,fiber,allergens,fdc_id,default_shelf_days,suggest_qty,suggest_unit,status\n" +
		"сахар,сахар песок,grocery,none,,,,true,false,,,,,,,,,,kg,approved\n")}
	set2, err = seed.Load(edited)
	if err != nil {
		t.Fatal(err)
	}
	rep, err := seed.Run(ctx, st, set2)
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]seed.TableReport{}
	for _, tr := range rep.Tables {
		got[tr.Table] = tr
	}
	if a := got["food_aisles"]; a.Updated != 1 {
		t.Errorf("aisles: %+v", a)
	}
	if i := got["food_ingredients"]; i.Inserted != 1 || i.Orphans != 1 {
		t.Errorf("ingredients: %+v", i)
	}
	var key string
	if err := st.Pool().QueryRow(ctx, `SELECT dedupe_key FROM food_known_dishes`).Scan(&key); err != nil || key != "борщ" {
		t.Errorf("dedupe_key = %q, err = %v", key, err)
	}
	var left int
	if err := st.Pool().QueryRow(ctx, `SELECT count(*) FROM food_ingredients WHERE name = 'соль'`).Scan(&left); err != nil || left != 1 {
		t.Errorf("a row removed from the CSV was deleted (count %d, err %v)", left, err)
	}
}
