package importer

import (
	"errors"
	"path/filepath"
	"reflect"
	"testing"

	"github.com/parquet-go/parquet-go"
)

func writeParquet[T any](t *testing.T, path string, rows []T) {
	t.Helper()
	if err := parquet.WriteFile(path, rows); err != nil {
		t.Fatal(err)
	}
}

func ptr[T any](v T) *T { return &v }

// likeFileRow mirrors the dim/povarenok columns the reader uses, plus one it
// ignores.
type likeFileRow struct {
	Link  *string `parquet:"link,optional"`
	Likes *int64  `parquet:"likes,optional"`
	Ups   *int64  `parquet:"ups,optional"`
}

func recipe(url string, views int64) PovarenokRecipe {
	return PovarenokRecipe{
		Title:       ptr("T " + url),
		PageURL:     ptr(url),
		Views:       ptr(views),
		Kroshki:     []string{"Горячие блюда"},
		Ingredients: []Ingredient{{Count: ptr("2 шт"), Name: ptr("Яйцо куриное")}, {Name: ptr("Соль")}},
		NAEValue:    &NAEValue{Per100g: &Nutrition{Kcal: ptr(120.5)}},
	}
}

func TestReadLikes(t *testing.T) {
	dir := t.TempDir()
	a, b := filepath.Join(dir, "a.parquet"), filepath.Join(dir, "b.parquet")
	writeParquet(t, a, []likeFileRow{
		{Link: ptr("u1"), Likes: ptr[int64](5)},
		{Link: ptr("u1"), Likes: ptr[int64](9)}, // duplicate URL: larger wins
		{Link: ptr("u2"), Likes: ptr[int64](0)},
		{Link: nil, Likes: ptr[int64](3)}, // no URL: skipped
	})
	writeParquet(t, b, []likeFileRow{{Link: ptr("u3"), Likes: ptr[int64](2)}, {Link: ptr("u1"), Likes: ptr[int64](4)}})

	got, err := ReadLikes(a, b)
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]int64{"u1": 9, "u2": 0, "u3": 2}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %v, want %v", got, want)
	}
}

func TestForEachRow(t *testing.T) {
	dir := t.TempDir()
	a, b := filepath.Join(dir, "a.parquet"), filepath.Join(dir, "b.parquet")
	writeParquet(t, a, []PovarenokRecipe{recipe("u0", 1), recipe("u1", 2), recipe("u2", 3)})
	writeParquet(t, b, []PovarenokRecipe{recipe("u3", 4), recipe("u4", 5)})

	counts, err := CountRows([]string{a, b})
	if err != nil || !reflect.DeepEqual(counts, []int64{3, 2}) {
		t.Fatalf("CountRows = %v, %v", counts, err)
	}
	tests := []struct {
		name string
		from int64
		want []string
	}{
		{"from the start", 0, []string{"u0", "u1", "u2", "u3", "u4"}},
		{"inside the first file", 2, []string{"u2", "u3", "u4"}},
		{"first file skipped whole", 3, []string{"u3", "u4"}},
		{"inside the second file", 4, []string{"u4"}},
		{"past the end", 5, nil},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			var urls []string
			err := ForEachRow([]string{a, b}, tc.from, func(row int64, r PovarenokRecipe) error {
				urls = append(urls, *r.PageURL)
				if want := "u" + string(rune('0'+row)); *r.PageURL != want {
					t.Errorf("row %d is %s, want %s", row, *r.PageURL, want)
				}
				return nil
			})
			if err != nil {
				t.Fatal(err)
			}
			if !reflect.DeepEqual(urls, tc.want) {
				t.Fatalf("got %v, want %v", urls, tc.want)
			}
		})
	}
}

func TestForEachRowStopsOnError(t *testing.T) {
	path := filepath.Join(t.TempDir(), "r.parquet")
	writeParquet(t, path, []PovarenokRecipe{recipe("u0", 1), recipe("u1", 2)})
	stop := errors.New("stop")
	n := 0
	err := ForEachRow([]string{path}, 0, func(int64, PovarenokRecipe) error { n++; return stop })
	if !errors.Is(err, stop) || n != 1 {
		t.Fatalf("err = %v after %d rows, want stop after 1", err, n)
	}
}

func TestRowRoundTrip(t *testing.T) {
	path := filepath.Join(t.TempDir(), "r.parquet")
	in := recipe("u1", 10)
	in.CookingSteps = []string{"Смешать.", "Запечь."}
	writeParquet(t, path, []PovarenokRecipe{in})

	var got []PovarenokRecipe
	if err := ForEachRow([]string{path}, 0, func(_ int64, r PovarenokRecipe) error { got = append(got, r); return nil }); err != nil || len(got) != 1 {
		t.Fatalf("got %v, %v", got, err)
	}
	r := got[0]
	if len(r.Ingredients) != 2 || r.Ingredients[1].Count != nil ||
		*r.Ingredients[0].Count != "2 шт" || *r.NAEValue.Per100g.Kcal != 120.5 ||
		r.NAEValue.PerPortion != nil || !reflect.DeepEqual(r.CookingSteps, in.CookingSteps) {
		t.Fatalf("unexpected row %+v", r)
	}
}

func TestReadMissingFile(t *testing.T) {
	if _, err := ReadLikes(filepath.Join(t.TempDir(), "none.parquet")); err == nil {
		t.Fatal("expected an error")
	}
}
