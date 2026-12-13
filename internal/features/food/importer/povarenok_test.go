package importer

import (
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

func TestTopByLikes(t *testing.T) {
	dir := t.TempDir()
	a, b := filepath.Join(dir, "a.parquet"), filepath.Join(dir, "b.parquet")
	writeParquet(t, a, []PovarenokRecipe{recipe("u1", 10), recipe("u2", 5), recipe("nolikes", 99)})
	writeParquet(t, b, []PovarenokRecipe{recipe("u3", 50), recipe("u4", 7), recipe("u5", 7)})
	likes := map[string]int64{"u1": 10, "u2": 30, "u3": 10, "u4": 1, "u5": 1, "unused": 100}

	tests := []struct {
		name string
		n    int
		want []string
	}{
		{"all, ties by views then URL", 10, []string{"u2", "u3", "u1", "u4", "u5"}},
		{"cut keeps best", 3, []string{"u2", "u3", "u1"}},
		{"one", 1, []string{"u2"}},
		{"zero", 0, nil},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got, err := TopByLikes([]string{a, b}, likes, tc.n)
			if err != nil {
				t.Fatal(err)
			}
			var urls []string
			for _, r := range got {
				urls = append(urls, *r.PageURL)
			}
			if !reflect.DeepEqual(urls, tc.want) {
				t.Fatalf("got %v, want %v", urls, tc.want)
			}
		})
	}
}

func TestTopByLikesRoundTrip(t *testing.T) {
	path := filepath.Join(t.TempDir(), "r.parquet")
	in := recipe("u1", 10)
	in.CookingSteps = []string{"Смешать.", "Запечь."}
	writeParquet(t, path, []PovarenokRecipe{in})

	got, err := TopByLikes([]string{path}, map[string]int64{"u1": 7}, 5)
	if err != nil || len(got) != 1 {
		t.Fatalf("got %v, %v", got, err)
	}
	r := got[0]
	if r.Likes != 7 || len(r.Ingredients) != 2 || r.Ingredients[1].Count != nil ||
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
