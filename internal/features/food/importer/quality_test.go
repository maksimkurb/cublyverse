package importer_test

import (
	"bytes"
	"context"
	"strings"
	"testing"

	"github.com/maksimkurb/cublyverse/internal/features/food/importer"
)

// The acceptance report of F2-9 covers the best main versions: every line
// matched means every recipe fully matched; an empty catalogue prints nothing.
func TestQualityStatus(t *testing.T) {
	ctx := context.Background()
	st := newStore(t)
	var out bytes.Buffer
	q, err := importer.ReadQualityStatus(ctx, st, 30)
	if err != nil {
		t.Fatal(err)
	}
	if q.Recipes != 0 {
		t.Errorf("empty quality = %+v, want no recipes", q)
	}
	importer.WriteQualityStatus(&out, q)
	if out.String() != "" {
		t.Errorf("empty quality output = %q, want nothing", out.String())
	}

	recipes, likes := fixture(t, "v1", false)
	p := importer.NewPipeline(importer.DefaultStages()...)
	if _, err := runner(st, p).RunPovarenok(ctx, importer.PovarenokConfig{Recipes: recipes, Likes: likes}); err != nil {
		t.Fatal(err)
	}
	q, err = importer.ReadQualityStatus(ctx, st, 30)
	if err != nil {
		t.Fatal(err)
	}
	// Five recipes with distinct titles stay five main versions; the egg and
	// the salt of the fixture are approved reference ingredients.
	if q.Recipes != 5 || q.FullyMatched != 5 {
		t.Errorf("recipes = %d of %d, want 5 of 5 fully matched", q.FullyMatched, q.Recipes)
	}
	if q.Lines != 10 || q.Matched != 10 {
		t.Errorf("lines = %d matched of %d, want 10 of 10", q.Matched, q.Lines)
	}
	if q.MatchedWithQty == 0 || q.MatchedWithGrams == 0 {
		t.Errorf("quantities = %+v, want grams on the egg lines", q)
	}
	out.Reset()
	importer.WriteQualityStatus(&out, q)
	for _, want := range []string{"best 10000 main versions", "5 of 5 recipes fully matched", "10, matched 10"} {
		if !strings.Contains(out.String(), want) {
			t.Errorf("output lacks %q:\n%s", want, out.String())
		}
	}
}
