package importer_test

import (
	"testing"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/maksimkurb/cublyverse/internal/features/food/importer"
)

// TestApplyRatingsMeanAndBayes checks the pure source-mean and Bayesian
// average against hand-computed values.
func TestApplyRatingsMeanAndBayes(t *testing.T) {
	mk := func(r *float64, n int32) *importer.Normalized {
		return &importer.Normalized{RatingValue: r, RatingCount: n}
	}
	f := func(v float64) *float64 { return &v }
	all := []*importer.Normalized{mk(f(4.8), 3000), mk(f(4.2), 30), mk(nil, 0)}
	importer.ApplyRatings(all)
	// The mean is over the voted recipes only: (4.8 + 4.2) / 2 = 4.5.
	if got := all[2].RatingBayes; got != 4.5 {
		t.Errorf("unvoted recipe bayes = %v, want the source mean 4.5", got)
	}
	want := (importer.RatingPrior*4.5 + 30*4.2) / (importer.RatingPrior + 30)
	if got := all[1].RatingBayes; got != want {
		t.Errorf("bayes = %v, want %v", got, want)
	}
}

func TestApplyRatingsEmptySource(t *testing.T) {
	all := []*importer.Normalized{{}, {}}
	importer.ApplyRatings(all)
	for _, r := range all {
		if r.RatingBayes != importer.DefaultSourceMean {
			t.Errorf("bayes = %v, want the default mean %v", r.RatingBayes, importer.DefaultSourceMean)
		}
	}
}

func idem(match bool, staple bool, optional bool) importer.NormalizedLine {
	var l importer.NormalizedLine
	l.Known = match
	l.Staple = staple
	l.Line.Optional = optional
	if match {
		l.Line.Ingredient = pgtype.UUID{Bytes: [16]byte{1, 2, 3}, Valid: true}
	}
	return l
}

// TestDedupeKeyRules checks the pure key rule: no lexemes, no matched
// non-staple lines, or more than a third unmatched lines give no key.
func TestDedupeKeyRules(t *testing.T) {
	title := "борщ"
	if k := importer.DedupeKey(&title, []importer.NormalizedLine{idem(true, false, false)}); k == nil {
		t.Error("a matched line must give a key")
	}
	if k := importer.DedupeKey(nil, []importer.NormalizedLine{idem(true, false, false)}); k != nil {
		t.Errorf("a missing title key must give no key, got %v", *k)
	}
	if k := importer.DedupeKey(&title, []importer.NormalizedLine{idem(true, true, false)}); k != nil {
		t.Errorf("a staple-only recipe must give no key, got %v", *k)
	}
	// One of four unmatched is fine, two of four are not.
	lines := []importer.NormalizedLine{idem(true, false, false), idem(true, false, false), idem(true, false, false), idem(false, false, false)}
	if k := importer.DedupeKey(&title, lines); k == nil {
		t.Error("one unmatched line in four must keep the key")
	}
	lines = append(lines, idem(false, false, false))
	if k := importer.DedupeKey(&title, lines); k != nil {
		t.Errorf("two unmatched lines in five must drop the key, got %v", *k)
	}
	// Optional lines do not count either way.
	lines = []importer.NormalizedLine{idem(true, false, false), idem(false, false, true)}
	if k := importer.DedupeKey(&title, lines); k == nil {
		t.Error("an optional unmatched line must not drop the key")
	}
}

// TestDedupeKeyDistinctIDs checks that a product named twice counts once,
// like array_agg(DISTINCT ...) in the key rule.
func TestDedupeKeyDistinctIDs(t *testing.T) {
	title := "суп"
	once := []importer.NormalizedLine{idem(true, false, false)}
	twice := []importer.NormalizedLine{idem(true, false, false), idem(true, false, false)}
	k1, k2 := importer.DedupeKey(&title, once), importer.DedupeKey(&title, twice)
	if k1 == nil || k2 == nil || *k1 != *k2 {
		t.Errorf("keys differ by repetition: %v vs %v", k1, k2)
	}
}
func TestDedupeKeyOrder(t *testing.T) {
	title := "b a"
	other := idem(true, false, false)
	other.Line.Ingredient = pgtype.UUID{Bytes: [16]byte{9, 9, 9}, Valid: true}
	a := []importer.NormalizedLine{idem(true, false, false), other}
	b := []importer.NormalizedLine{other, idem(true, false, false)}
	ka, kb := importer.DedupeKey(&title, a), importer.DedupeKey(&title, b)
	if ka == nil || kb == nil || *ka != *kb {
		t.Errorf("keys differ by line order: %v vs %v", ka, kb)
	}
}

func entry(id byte, key string, matched bool, bayes float64, views int64, filled int) importer.ElectionEntry {
	e := importer.ElectionEntry{
		ID:         pgtype.UUID{Bytes: [16]byte{id}, Valid: true},
		AllMatched: matched, RatingBayes: bayes, Views: views, Filled: filled,
		Hidden: false, SourceEnabled: true,
	}
	if key != "" {
		e.Key = &key
	}
	return e
}

// TestElectCanonicalOrder checks the election order: all_matched first, then
// rating_bayes, views, filled fields, id.
func TestElectCanonicalOrder(t *testing.T) {
	byID := func(entries []importer.ElectionEntry, wantMain byte) {
		t.Helper()
		won := importer.ElectCanonical(entries)
		var main byte
		seen := map[byte]bool{}
		for _, e := range entries {
			id := e.ID.Bytes[0]
			seen[id] = true
			if _, ok := won[e.ID]; !ok {
				if main != 0 {
					t.Fatalf("two mains: %d and %d", main, id)
				}
				main = id
			}
		}
		if main != wantMain {
			t.Errorf("main = %d, want %d", main, wantMain)
		}
	}
	safe, unsafe := true, false
	byID([]importer.ElectionEntry{entry(1, "k", unsafe, 5, 9, 9), entry(2, "k", safe, 1, 1, 0)}, 2) // safety first
	byID([]importer.ElectionEntry{entry(1, "k", safe, 1, 9, 9), entry(2, "k", safe, 5, 1, 0)}, 2)   // then rating
	byID([]importer.ElectionEntry{entry(1, "k", safe, 4, 1, 9), entry(2, "k", safe, 4, 9, 0)}, 2)   // then views
	byID([]importer.ElectionEntry{entry(1, "k", safe, 4, 9, 0), entry(2, "k", safe, 4, 9, 9)}, 2)   // then filled fields
	byID([]importer.ElectionEntry{entry(2, "k", safe, 4, 9, 5), entry(1, "k", safe, 4, 9, 5)}, 1)   // then id

	// A hidden recipe and a recipe of a disabled source never win, and single
	// keys elect no one.
	hidden := entry(3, "k", safe, 9, 9, 9)
	hidden.Hidden = true
	off := entry(4, "k", safe, 9, 9, 9)
	off.SourceEnabled = false
	if won := importer.ElectCanonical([]importer.ElectionEntry{entry(1, "k", safe, 1, 1, 0), hidden, off}); len(won) != 0 {
		t.Errorf("hidden and disabled recipes must stand alone: %v", won)
	}
	if won := importer.ElectCanonical([]importer.ElectionEntry{entry(1, "solo", safe, 1, 1, 0)}); len(won) != 0 {
		t.Errorf("a single key elects no one: %v", won)
	}
}

// TestNormalizedHashStability checks that the hash is stable for the same
// values and moves when any stored value moves (a changed dictionary
// rewrites the row on the next import).
func TestNormalizedHashStability(t *testing.T) {
	a := &importer.Normalized{Source: "povarenok", SourceID: "1", Title: "Борщ", Servings: ptrInt32(2)}
	b := &importer.Normalized{Source: "povarenok", SourceID: "1", Title: "Борщ", Servings: ptrInt32(2)}
	a.ComputeHash()
	b.ComputeHash()
	if a.Hash == "" || a.Hash != b.Hash {
		t.Errorf("hash is not stable: %q vs %q", a.Hash, b.Hash)
	}
	b.AllMatched = true
	b.ComputeHash()
	if a.Hash == b.Hash {
		t.Error("a changed normalized value must change the hash")
	}
}

func ptrStr(s string) *string { return &s }

// TestNormalizedHashCoversPhotos checks that the content hash fingerprints
// the stored photos: adding or changing a recipe or step photo rewrites the
// row on the next import, so a re-run over an already imported catalogue
// fills photos that were missing before.
func TestNormalizedHashCoversPhotos(t *testing.T) {
	a := &importer.Normalized{Source: "povarenok", SourceID: "1", Title: "Борщ", Servings: ptrInt32(2)}
	b := &importer.Normalized{Source: "povarenok", SourceID: "1", Title: "Борщ", Servings: ptrInt32(2)}
	a.ComputeHash()
	b.ImageURL = ptrStr("https://www.povarenok.ru/images/recipes/0/1/153.jpg")
	b.ComputeHash()
	if a.Hash == b.Hash {
		t.Error("a new main photo must change the hash")
	}
	c := &importer.Normalized{Source: "povarenok", SourceID: "1", Title: "Борщ", Servings: ptrInt32(2)}
	c.ImageURL = ptrStr("https://www.povarenok.ru/images/recipes/0/1/153.jpg")
	c.Steps = []string{"Сварить.", "Подать."}
	c.ComputeHash()
	if b.Hash == c.Hash {
		t.Error("changed steps must change the hash")
	}
	c.StepImages = []string{"", "https://www.povarenok.ru/data/cache/2013jun/25/41/184370_57528-300x0.jpg"}
	c.ComputeHash()
	if b.Hash == c.Hash {
		t.Error("a new step photo must change the hash")
	}
	d := &importer.Normalized{Source: "povarenok", SourceID: "1", Title: "Борщ", Servings: ptrInt32(2)}
	d.ImageURL = ptrStr("https://www.povarenok.ru/images/recipes/0/1/153.jpg")
	d.Steps = []string{"Сварить.", "Подать."}
	d.StepImages = []string{"", "https://www.povarenok.ru/data/cache/2013jun/25/41/184370_57528-300x0.jpg"}
	d.ComputeHash()
	if c.Hash != d.Hash {
		t.Error("the hash is not stable")
	}
	// Extra article photos fingerprint too: a recipe that gains only an
	// extra photo must be rewritten by the next import.
	c.ExtraImages = []string{"https://www.povarenok.ru/data/cache/x/extra.jpg"}
	c.ComputeHash()
	if d.Hash == c.Hash {
		t.Error("a new extra photo must change the hash")
	}
}

// TestFilledCountsPhoto checks the election tie-break counts a photo like
// the stored rows do.
func TestFilledCountsPhoto(t *testing.T) {
	plain := &importer.Normalized{Title: "Борщ"}
	withPhoto := &importer.Normalized{Title: "Борщ", ImageURL: ptrStr("https://www.povarenok.ru/x.jpg")}
	if got := withPhoto.Filled() - plain.Filled(); got != 1 {
		t.Errorf("a photo adds %d to Filled, want 1", got)
	}
}

func ptrInt32(n int32) *int32 { return &n }
