package store_test

import (
	"context"
	"database/sql"
	"os"
	"testing"

	"github.com/pressly/goose/v3"

	"github.com/maksimkurb/cublyverse/internal/store/testdb"
)

// TestFoodDefaultUnitsMigration applies 00066 over a dictionary that already
// holds rows: the known products get their reviewed unit, a row the seed does
// not know keeps its own values, and Down restores the pins of before.
func TestFoodDefaultUnitsMigration(t *testing.T) {
	url := testdb.Start(t)
	ctx := context.Background()

	sqlDB, err := sql.Open("pgx", url)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = sqlDB.Close() })
	provider, err := goose.NewProvider(goose.DialectPostgres, sqlDB, os.DirFS("migrations"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := provider.UpTo(ctx, 65); err != nil {
		t.Fatalf("migrate to 65: %v", err)
	}
	if _, err := sqlDB.Exec(`INSERT INTO food_aisles (code, name) VALUES ('dairy', 'Молочка'), ('grocery', 'Бакалея'), ('other', 'Прочее')
		ON CONFLICT (code) DO NOTHING`); err != nil {
		t.Fatalf("insert aisles: %v", err)
	}
	if _, err := sqlDB.Exec(`INSERT INTO food_ingredients (name, aisle, status, suggest_qty, suggest_unit, ml_grams, unit_grams) VALUES
		('молоко', 'dairy', 'approved', 1, 'l', 1.03, '{}'),
		('масло сливочное', 'dairy', 'approved', 1, 'box', 0.91, '{"box": 180}'),
		('сметана', 'dairy', 'approved', NULL, NULL, 1.02, '{}'),
		('перец черный', 'grocery', 'approved', NULL, NULL, NULL, '{}'),
		('яйцо куриное', 'dairy', 'approved', NULL, NULL, NULL, '{}'),
		('продукт без пина', 'other', 'draft', NULL, NULL, NULL, '{}'),
		('чеснок', 'other', 'approved', NULL, NULL, NULL, '{}')`); err != nil {
		t.Fatalf("insert ingredients: %v", err)
	}

	type pin struct {
		qty  sql.NullFloat64
		unit sql.NullString
	}
	num := func(v float64) sql.NullFloat64 { return sql.NullFloat64{Float64: v, Valid: true} }
	str := func(v string) sql.NullString { return sql.NullString{String: v, Valid: true} }
	check := func(step string, want map[string]pin) {
		t.Helper()
		for name, w := range want {
			var got pin
			if err := sqlDB.QueryRow(`SELECT suggest_qty, suggest_unit FROM food_ingredients WHERE name = $1`, name).Scan(&got.qty, &got.unit); err != nil {
				t.Fatalf("%s: read %s: %v", step, name, err)
			}
			if got != w {
				t.Errorf("%s: %s = %+v, want %+v", step, name, got, w)
			}
		}
	}
	filled := map[string]pin{
		"молоко":           {num(1), str("l")},
		"масло сливочное":  {num(200), str("g")},
		"перец черный":     {sql.NullFloat64{}, str("g")},
		"яйцо куриное":     {num(10), str("pcs")},
		"продукт без пина": {},
	}

	if _, err := provider.UpTo(ctx, 66); err != nil {
		t.Fatalf("migrate to 66: %v", err)
	}
	check("up", filled)
	weights := func(step, name, want string) {
		t.Helper()
		var got string
		if err := sqlDB.QueryRow(`SELECT unit_grams::text FROM food_ingredients WHERE name = $1`, name).Scan(&got); err != nil || got != want {
			t.Errorf("%s: %s unit_grams = %s, %v, want %s", step, name, got, err, want)
		}
	}
	weights("up", "чеснок", `{"shop": 50}`)
	weights("up", "масло сливочное", `{"box": 180}`) // a known pack stays
	weights("up", "сметана", `{"shop": 300.0}`)
	weights("up", "молоко", `{"shop": 1030.0}`)
	weights("up", "перец черный", `{}`)

	if _, err := provider.DownTo(ctx, 65); err != nil {
		t.Fatalf("migrate down: %v", err)
	}
	check("down", map[string]pin{
		"молоко":          {num(1), str("l")},
		"масло сливочное": {num(1), str("box")},
		"перец черный":    {},
		"яйцо куриное":    {num(10), str("pcs")},
	})
	weights("down", "чеснок", `{}`)
	weights("down", "сметана", `{}`)

	if _, err := provider.UpTo(ctx, 66); err != nil {
		t.Fatalf("migrate up again: %v", err)
	}
	check("up again", filled)
}
