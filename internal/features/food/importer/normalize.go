package importer

import (
	"context"
	"crypto/md5"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/maksimkurb/cublyverse/internal/features/food/nutrition"
	"github.com/maksimkurb/cublyverse/internal/features/food/seed"
	"github.com/maksimkurb/cublyverse/internal/store/db"
)

// RefIngredient is the reference data of one approved ingredient that the
// in-memory normalization needs: the flags for the main-ingredient rule and
// the per-100-g nutrition and allergens for the features and allergen rules.
// It comes from FoodIngredientCatalog, loaded once per import.
type RefIngredient struct {
	ID          pgtype.UUID
	Staple      bool
	ProteinKind string
	Per100      *nutrition.Per100
	Allergens   []string
}

// NormalizedLine is one ingredient line with everything the import computes
// for it in memory: the match, the nutrition input and whether it is the
// main ingredient of the recipe.
type NormalizedLine struct {
	Raw  string
	Pos  int32
	Line Line
	// Staple, ProteinKind, Per100 and Allergens are the reference data of the
	// matched ingredient; they are zero when the line is unmatched.
	Staple      bool
	ProteinKind string
	Per100      *nutrition.Per100
	Allergens   []string
	// Known is true when the line is matched to an approved ingredient.
	Known  bool
	IsMain bool
}

// Normalized is a recipe with every stored value computed in memory before
// anything is written: the source fields, the features, nutrition, allergens,
// rating and duplicates. The row written to the database is exactly this.
type Normalized struct {
	Source   string
	SourceID string
	// SourceURL is always set for a source recipe, empty for an own one.
	SourceURL   string
	LastMod     *time.Time
	Views       int64
	Likes       *int32
	Title       string
	Description string
	Course      []string
	Rubrics     []string
	Servings    *int32
	TotalMin    *int32
	// Source nutrition per serving; nil when the source says nothing.
	SrcKcal, SrcProtein, SrcFat, SrcCarbs *float64
	Steps                                 []string
	// ImageURL is the stored main photo address (nil when the source gave
	// none usable); StepImages runs parallel to Steps ("" means that step
	// has no photo), aligned to the raw steps by index before cleaning.
	// ExtraImages are the article photos that belong to no kept step:
	// photos of dropped closer/chatter steps and trailing article photos.
	ImageURL    *string
	StepImages  []string
	ExtraImages []string

	Lines     []NormalizedLine
	Equipment []string

	DishType                          string
	Cuisine                           string
	Protein                           string
	Kcal, ProteinG, Fat, Carbs, Fiber *float64
	FiberPartial                      bool
	Labels                            []string
	NutritionComputed                 bool

	Allergens  []string
	AllMatched bool

	RatingValue *float64
	RatingCount int32
	RatingBayes float64

	DedupeKey   *string
	CanonicalID pgtype.UUID

	// Hash fingerprints the final stored values: an unchanged hash means
	// nothing is written. A changed dictionary changes the normalized values
	// and so the hash, which is what rewrites the rows.
	Hash string

	// writeID is the stored id (or the fresh one for a new recipe) and
	// hasExisting reports a stored row with existingHash. They are assigned
	// by the election and are not part of the hash.
	writeID      pgtype.UUID
	existingHash string
	hasExisting  bool
}

// Normalizer holds the reference data an import normalizes against: the
// ingredient matcher, the per-ingredient facts and the dish classifier. It is
// built once per import and then only read.
type Normalizer struct {
	Matcher *Matcher
	Refs    map[pgtype.UUID]RefIngredient
	Classes *Classifier
}

// LoadNormalizer reads the dictionaries once: the approved ingredients for
// the matcher, their nutrition facts, and the seed dictionaries for the
// classifier.
func LoadNormalizer(ctx context.Context, q *db.Queries) (*Normalizer, error) {
	m, err := loadMatcher(ctx, q)
	if err != nil {
		return nil, err
	}
	rows, err := q.FoodIngredientCatalog(ctx)
	if err != nil {
		return nil, fmt.Errorf("load ingredient catalog: %w", err)
	}
	refs := make(map[pgtype.UUID]RefIngredient, len(rows))
	for _, r := range rows {
		refs[r.ID] = RefIngredient{
			ID:          r.ID,
			Staple:      r.Staple,
			ProteinKind: r.ProteinKind,
			Per100:      &nutrition.Per100{Kcal: r.Kcal, Protein: r.Protein, Fat: r.Fat, Carbs: r.Carbs, Fiber: r.Fiber},
			Allergens:   r.Allergens,
		}
	}
	c, err := loadClassifier()
	if err != nil {
		return nil, err
	}
	return &Normalizer{Matcher: m, Refs: refs, Classes: c}, nil
}

// NormalizeSource normalizes one mapped source recipe: ingredient matching,
// main ingredient, features, nutrition, allergens and the rating inputs. The
// cross-recipe values (source mean, dedupe key, election) are filled in later
// by ApplyRatings, ComputeDedupeKeys and the election over the whole set.
func (n *Normalizer) NormalizeSource(m Mapped) *Normalized {
	out := &Normalized{
		Source: SourcePovarenok, SourceID: m.SourceID, SourceURL: m.SourceURL,
		Views: m.Views, Likes: m.Likes,
		Title: m.Title, Description: m.Description,
		Course: m.Course, Rubrics: m.Rubrics,
		Steps:    append([]string{}, m.Steps...),
		ImageURL: m.ImageURL, StepImages: append([]string{}, m.StepImages...),
		ExtraImages: append([]string{}, m.ExtraImages...),
		SrcKcal:     m.Kcal, SrcProtein: m.Protein, SrcFat: m.Fat, SrcCarbs: m.Carbs,
		Labels: []string{}, Allergens: []string{},
	}
	if m.LastMod != nil {
		out.LastMod = m.LastMod
	}
	out.Servings = m.Servings
	if m.TotalMin != nil {
		out.TotalMin = m.TotalMin
	}
	out.Lines = n.matchLines(m.Ingredients)
	n.finish(out, m.Rubrics, out.Steps, nil)
	if likes := m.Likes; likes != nil {
		l := int(*likes)
		if r, votes, ok := PovarenokRating(&l, m.Views); ok {
			out.RatingValue = &r
			out.RatingCount = int32(votes)
		}
	}
	return out
}

// NormalizeOwn normalizes a hand-written recipe of a space from its stored
// raw lines. A space recipe keeps rating_bayes 0 and never joins a duplicate
// group; when equipment is nil the detected set is used, otherwise the given
// one (already validated) wins.
func (n *Normalizer) NormalizeOwn(title string, servings int32, totalMin *int32, rawLines, steps, equipment []string, hasEquipment bool) *Normalized {
	out := &Normalized{
		Source: "manual", Title: title,
		Steps:  append([]string{}, steps...),
		Labels: []string{}, Allergens: []string{},
	}
	out.Servings = &servings
	out.TotalMin = totalMin
	out.Lines = n.matchLines(rawLines)
	var keep []string
	if hasEquipment {
		keep = equipment
	}
	n.finish(out, nil, steps, keep)
	return out
}

// matchLines runs the matcher over raw lines, in order, attaching the
// reference facts of every matched ingredient.
func (n *Normalizer) matchLines(raw []string) []NormalizedLine {
	lines := make([]NormalizedLine, len(raw))
	for i, r := range raw {
		l := n.Matcher.Parse(r)
		nl := NormalizedLine{Raw: r, Pos: int32(i), Line: l, Known: l.Match != MatchNone}
		if nl.Known {
			if ref, ok := n.Refs[l.Ingredient]; ok {
				nl.Staple, nl.ProteinKind, nl.Per100, nl.Allergens = ref.Staple, ref.ProteinKind, ref.Per100, ref.Allergens
			} else {
				nl.Known = false
			}
		}
		lines[i] = nl
	}
	return lines
}

// finish derives the recipe-level values from matched lines: the main
// ingredient, the classifier traits, the nutrition, the labels and the
// allergens. keepEquipment, when non-nil, replaces the detected set (own
// recipes with an explicit choice).
func (n *Normalizer) finish(out *Normalized, rubrics, steps []string, keepEquipment []string) {
	mainLines := make([]MainLine, len(out.Lines))
	nutLines := make([]nutrition.Line, len(out.Lines))
	alLines := make([]nutrition.AllergenLine, len(out.Lines))
	for i, l := range out.Lines {
		mainLines[i] = MainLine{Matched: l.Known, Staple: l.Staple, Optional: l.Line.Optional, Grams: l.Line.Grams, ProteinKind: l.ProteinKind}
		nutLines[i] = nutrition.Line{Per100: l.Per100, Grams: l.Line.Grams, Optional: l.Line.Optional}
		alLines[i] = nutrition.AllergenLine{Raw: l.Raw, Known: l.Known, Allergens: l.Allergens}
	}
	if main := MainIngredient(mainLines); main >= 0 {
		out.Lines[main].IsMain = true
	}
	traits := n.Classes.Classify(out.Title, rubrics, steps)
	out.DishType, out.Cuisine, out.Equipment = traits.DishType, traits.Cuisine, traits.Equipment
	if keepEquipment != nil {
		out.Equipment = keepEquipment
	}
	out.Protein = ProteinKind(mainLines)

	servings := out.Servings
	res := nutrition.Portion(nutLines, servings)
	out.Fiber, out.FiberPartial = res.Fiber, res.Fiber != nil && res.FiberPartial
	switch {
	case out.SrcKcal != nil && out.SrcProtein != nil && out.SrcFat != nil && out.SrcCarbs != nil:
		out.Kcal, out.ProteinG, out.Fat, out.Carbs = out.SrcKcal, out.SrcProtein, out.SrcFat, out.SrcCarbs
	case res.MacrosComplete && res.Kcal != nil && res.Protein != nil && res.Fat != nil && res.Carbs != nil:
		out.Kcal, out.ProteinG, out.Fat, out.Carbs = res.Kcal, res.Protein, res.Fat, res.Carbs
		out.NutritionComputed = true
	}
	out.Labels = nutrition.Labels(out.Fiber, out.Fat)

	al := nutrition.Recipe(alLines)
	out.Allergens, out.AllMatched = al.Allergens, al.AllMatched
}

// ApplyRatings fills the Bayesian rating of every normalized recipe of one
// source: the source mean m over the recipes with votes (the default when the
// source has none) and (C*m + n*r)/(C + n) each. It replicates the rating
// stage SQL exactly.
func ApplyRatings(all []*Normalized) {
	var sum float64
	var voted int
	for _, r := range all {
		if r.RatingCount > 0 && r.RatingValue != nil {
			sum += *r.RatingValue
			voted++
		}
	}
	m := DefaultSourceMean
	if voted > 0 {
		m = sum / float64(voted)
	}
	for _, r := range all {
		r.RatingBayes = Bayes(r.RatingValue, int(r.RatingCount), m)
	}
}

// ComputeDedupeKeys sets the dedupe key of every normalized recipe from the
// title lexemes the database computed read-only (FoodTitleKeys, the same
// expression the old stage used) and the matched non-staple ingredients: the
// sorted lexemes, then the md5 of the sorted ingredient ids. A recipe with no
// lexemes, with no such ingredient, or with more than a third of its
// non-optional lines unmatched gets no key and stays a card of its own.
func ComputeDedupeKeys(all []*Normalized, keys map[string]string) {
	for _, r := range all {
		var key *string
		if k := keys[r.Title]; k != "" {
			key = &k
		}
		r.DedupeKey = DedupeKey(key, r.Lines)
	}
}

// DedupeKey is the pure key rule for one recipe: titleKey from FoodTitleKeys,
// lines with their match facts.
func DedupeKey(titleKey *string, lines []NormalizedLine) *string {
	var unmatched, total int
	var ids []string
	for _, l := range lines {
		if l.Line.Optional {
			continue
		}
		if !l.Known {
			unmatched++
			total++
			continue
		}
		if l.Staple {
			continue
		}
		total++
		ids = append(ids, uuid.UUID(l.Line.Ingredient.Bytes).String())
	}
	return dedupeKeyOf(titleKey, ids, unmatched, total)
}

// dedupeKeyOf builds the key from the title key and the per-line facts the
// streaming scan keeps: the matched non-staple ingredient ids and the
// unmatched/total counts of the non-optional lines. Both the full
// normalization and the scan go through it, so the election sees identical
// keys.
func dedupeKeyOf(titleKey *string, ids []string, unmatched, total int) *string {
	if titleKey == nil || *titleKey == "" {
		return nil
	}
	if len(ids) == 0 || unmatched*3 > total {
		return nil
	}
	// The key hashes the distinct ids, like array_agg(DISTINCT ...): a
	// product named twice in the recipe counts once.
	sort.Strings(ids)
	ids = slices.Compact(ids)
	sum := md5.Sum([]byte(strings.Join(ids, ",")))
	key := *titleKey + ":" + hex.EncodeToString(sum[:])
	return &key
}

// ElectionEntry is one catalogue recipe as the duplicate election sees it:
// either a normalized import row or a stored row of another source.
type ElectionEntry struct {
	ID          pgtype.UUID
	Key         *string
	AllMatched  bool
	RatingBayes float64
	Views       int64
	// Filled counts the filled showcase fields the old election used as the
	// fourth tie-break: description, image, total time, kcal, cuisine and
	// source URL.
	Filled        int
	Hidden        bool
	SourceEnabled bool
}

// ElectCanonical chooses the main version of every duplicate group among the
// visible entries (not hidden, source enabled): all_matched first, then
// rating_bayes, views, filled fields, id. It returns the canonical id for
// every entry that sits in a group of two or more: an invalid UUID means the
// entry is a main version of its own (or has no group) and stores NULL. It
// replicates the old election SQL exactly.
func ElectCanonical(entries []ElectionEntry) map[pgtype.UUID]pgtype.UUID {
	byKey := map[string][]int{}
	for i, e := range entries {
		if e.Key == nil || *e.Key == "" || e.Hidden || !e.SourceEnabled {
			continue
		}
		byKey[*e.Key] = append(byKey[*e.Key], i)
	}
	out := make(map[pgtype.UUID]pgtype.UUID, len(entries))
	for _, idx := range byKey {
		if len(idx) < 2 {
			continue
		}
		best := idx[0]
		for _, i := range idx[1:] {
			if lessCandidate(entries[i], entries[best]) {
				best = i
			}
		}
		main := entries[best].ID
		for _, i := range idx {
			if i == best {
				continue
			}
			out[entries[i].ID] = main
		}
	}
	return out
}

// lessCandidate reports whether a wins the election over b.
func lessCandidate(a, b ElectionEntry) bool {
	if a.AllMatched != b.AllMatched {
		return a.AllMatched
	}
	if a.RatingBayes != b.RatingBayes {
		return a.RatingBayes > b.RatingBayes
	}
	if a.Views != b.Views {
		return a.Views > b.Views
	}
	if a.Filled != b.Filled {
		return a.Filled > b.Filled
	}
	for i := 0; i < len(a.ID.Bytes); i++ {
		if a.ID.Bytes[i] != b.ID.Bytes[i] {
			return a.ID.Bytes[i] < b.ID.Bytes[i]
		}
	}
	return false
}

// Filled counts the showcase fields of a normalized recipe the way the
// election counts them.
func (n *Normalized) Filled() int {
	f := 0
	if n.Description != "" {
		f++
	}
	if n.ImageURL != nil {
		f++
	}
	if n.TotalMin != nil {
		f++
	}
	if n.Kcal != nil {
		f++
	}
	if n.Cuisine != "" {
		f++
	}
	if n.SourceURL != "" {
		f++
	}
	return f
}

// Unmatched tallies the unknown ingredient names of the recipe for
// food_ingredient_unmatched: the normalized name and an example raw line.
func (n *Normalized) Unmatched() map[string]string {
	out := map[string]string{}
	for _, l := range n.Lines {
		if l.Known || l.Line.Norm == "" {
			continue
		}
		if _, ok := out[l.Line.Norm]; !ok {
			out[l.Line.Norm] = l.Line.Name
		}
	}
	return out
}

// UnmatchedTotals tallies the unknown ingredient names over many normalized
// recipes: the line count and an example raw line per normalized name.
func UnmatchedTotals(all []*Normalized) (counts map[string]int, example map[string]string) {
	counts, example = map[string]int{}, map[string]string{}
	for _, n := range all {
		for _, l := range n.Lines {
			if l.Known || l.Line.Norm == "" {
				continue
			}
			counts[l.Line.Norm]++
			if _, ok := example[l.Line.Norm]; !ok {
				example[l.Line.Norm] = l.Line.Name
			}
		}
	}
	return counts, example
}

// ComputeHash fingerprints the final stored values of the recipe. It is set
// after the cross-recipe values (rating, key, canonical) so a re-run that
// changes nothing stores nothing.
func (n *Normalized) ComputeHash() {
	type lineHash struct {
		Raw        string   `json:"raw"`
		Ingredient *string  `json:"ingredient_id"`
		Qty        *float64 `json:"qty"`
		QtyMax     *float64 `json:"qty_max"`
		Unit       *string  `json:"unit"`
		Grams      *float64 `json:"grams"`
		Optional   bool     `json:"optional"`
		IsMain     bool     `json:"is_main"`
	}
	lines := make([]lineHash, len(n.Lines))
	for i, l := range n.Lines {
		lh := lineHash{Raw: l.Raw, Qty: l.Line.Qty, QtyMax: l.Line.QtyMax, Grams: l.Line.Grams, Optional: l.Line.Optional, IsMain: l.IsMain}
		if l.Known {
			id := uuid.UUID(l.Line.Ingredient.Bytes).String()
			lh.Ingredient = &id
		}
		if l.Line.Unit != "" {
			lh.Unit = &l.Line.Unit
		}
		lines[i] = lh
	}
	var lastMod *int64
	if n.LastMod != nil {
		unix := n.LastMod.Unix()
		lastMod = &unix
	}
	var canonical *string
	if n.CanonicalID.Valid {
		c := uuid.UUID(n.CanonicalID.Bytes).String()
		canonical = &c
	}
	body, err := json.Marshal(struct {
		Source   string   `json:"source"`
		SourceID string   `json:"source_id"`
		URL      string   `json:"source_url"`
		LastMod  *int64   `json:"lastmod"`
		Views    int64    `json:"views"`
		Likes    *int32   `json:"likes"`
		Title    string   `json:"title"`
		Desc     string   `json:"description"`
		Course   []string `json:"course"`
		Rubrics  []string `json:"rubrics"`
		Servings *int32   `json:"servings"`
		TotalMin *int32   `json:"total_min"`
		Steps    []string `json:"steps"`
		Image    *string  `json:"image_url"`
		StepImgs []string `json:"step_images"`
		// omitempty keeps the hash of a recipe without extras identical to
		// the pre-extras hashes, so only recipes that gain extras (or step
		// photos) are rewritten by the next import.
		ExtraImgs []string   `json:"extra_image_urls,omitempty"`
		Dish      string     `json:"dish_type"`
		Cuisine   string     `json:"cuisine"`
		Protein   string     `json:"protein_kind"`
		Kcal      *float64   `json:"kcal"`
		Prot      *float64   `json:"protein"`
		Fat       *float64   `json:"fat"`
		Carbs     *float64   `json:"carbs"`
		Fiber     *float64   `json:"fiber"`
		FibPart   bool       `json:"fiber_partial"`
		Labels    []string   `json:"labels"`
		NutComp   bool       `json:"nutrition_computed"`
		Algs      []string   `json:"allergens"`
		Matched   bool       `json:"all_matched"`
		RVal      *float64   `json:"rating_value"`
		RCount    int32      `json:"rating_count"`
		RBayes    float64    `json:"rating_bayes"`
		Key       *string    `json:"dedupe_key"`
		Canon     *string    `json:"canonical_id"`
		Lines     []lineHash `json:"lines"`
		Equip     []string   `json:"equipment"`
	}{
		n.Source, n.SourceID, n.SourceURL, lastMod, n.Views, n.Likes,
		n.Title, n.Description, nonNil(n.Course), nonNil(n.Rubrics),
		n.Servings, n.TotalMin, nonNil(n.Steps),
		n.ImageURL, nonNil(n.StepImages), nonNil(n.ExtraImages),
		n.DishType, n.Cuisine, n.Protein,
		n.Kcal, n.ProteinG, n.Fat, n.Carbs, n.Fiber, n.FiberPartial,
		nonNil(n.Labels), n.NutritionComputed,
		nonNil(n.Allergens), n.AllMatched,
		n.RatingValue, n.RatingCount, n.RatingBayes,
		n.DedupeKey, canonical, lines, nonNil(n.Equipment),
	})
	if err != nil {
		panic(err)
	}
	sum := sha256.Sum256(body)
	n.Hash = hex.EncodeToString(sum[:])
}

func nonNil(in []string) []string {
	if in == nil {
		return []string{}
	}
	return in
}

// loadClassifier loads the seed dictionaries and builds the dish classifier
// over them. Dictionary changes take effect on the next import: the next run
// rewrites every recipe whose normalized values changed.
func loadClassifier() (*Classifier, error) {
	set, err := seed.Load(seed.Data())
	if err != nil {
		return nil, err
	}
	d, err := seed.LoadDictionaries(seed.Data(), set)
	if err != nil {
		return nil, err
	}
	return NewClassifier(d), nil
}
