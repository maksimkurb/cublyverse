package importer

import (
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/maksimkurb/cublyverse/internal/features/food/seed"
	"github.com/maksimkurb/cublyverse/internal/searchtext"
)

// Dictionary words and codes the classifier compares against.
const (
	dishMain   = "main"
	dishOther  = "other"
	cuisineOth = "other"
	strongHard = "hard"
	matchWord  = "word"

	codeOven = "oven"
)

// Windows (in characters) around an equipment mention in which an optional
// marker ("или", "можно", "если") makes the mention not count
// (docs/food/checks/N-9-dictionaries-review.md).
const (
	optionalBefore = 40
	optionalAfter  = 25
)

// softMentions is how many mentions of "soft" words make a piece of equipment
// required.
const softMentions = 2

// exclusiveAppliances replace the oven: a recipe made in one of them says
// "запекаем" or "режим выпечка" without an oven being involved, so it needs
// an explicit oven word («духовк…») to get `oven` as well.
var exclusiveAppliances = []string{"multicooker", "steamer", "airfryer", "pressure_cooker"}

// Classifier derives dish type, cuisine and equipment of a recipe from the
// dictionaries of N-9. It is immutable and safe for concurrent use.
type Classifier struct {
	rubrics   map[string]seed.RubricRule
	words     []seed.TitleWord
	equipment []seed.EquipmentWord
	markers   []seed.OptionalMarker
}

// NewClassifier builds a classifier over the loaded dictionaries.
func NewClassifier(d *seed.Dictionaries) *Classifier {
	c := &Classifier{
		rubrics:   make(map[string]seed.RubricRule, len(d.Rubrics)),
		words:     d.TitleWords,
		equipment: d.EquipmentWords,
		markers:   d.OptionalMarkers,
	}
	for _, r := range d.Rubrics {
		c.rubrics[r.Rubric] = r
	}
	// The stems were written by hand; compare them in the folded form.
	for i := range c.words {
		c.words[i].Stem = searchtext.Fold(c.words[i].Stem)
	}
	for i := range c.equipment {
		c.equipment[i].Stem = searchtext.Fold(c.equipment[i].Stem)
	}
	for i := range c.markers {
		c.markers[i].Marker = searchtext.Fold(c.markers[i].Marker)
	}
	return c
}

// RubricSeparator joins the levels of a rubric chain in rubric_map.csv.
const RubricSeparator = " > "

// Traits is what the classifier says about a recipe.
type Traits struct {
	DishType  string
	Cuisine   string
	Equipment []string
}

// Classify applies the rules of N-9: the rubric chain gives type, cuisine and
// some equipment; title words refine a generic type and an unknown cuisine;
// equipment words are searched in the title and the steps.
func (c *Classifier) Classify(title string, rubrics, steps []string) Traits {
	rule := c.rubric(rubrics)
	t := Traits{DishType: rule.DishType, Cuisine: rule.Cuisine}
	if t.DishType == "" {
		t.DishType = dishOther
	}
	if t.Cuisine == "" {
		t.Cuisine = cuisineOth
	}
	foldedTitle := searchtext.Fold(title)
	// Own and imported recipes have no rubrics: the title alone gives the type.
	unfiled := len(rubrics) == 0
	if unfiled || t.DishType == dishMain || t.Cuisine == cuisineOth {
		dish, cuisine := c.fromTitle(foldedTitle)
		if (unfiled || t.DishType == dishMain) && dish != "" {
			t.DishType = dish
		}
		if t.Cuisine == cuisineOth && cuisine != "" {
			t.Cuisine = cuisine
		}
	}
	t.Equipment = c.equipmentOf(foldedTitle, steps, rule.EquipmentCodes)
	return t
}

// rubric finds the rule of the longest known prefix of the rubric chain: a
// chain the dictionary has not seen falls back to its parent.
func (c *Classifier) rubric(chain []string) seed.RubricRule {
	for n := len(chain); n > 0; n-- {
		if r, ok := c.rubrics[strings.Join(chain[:n], RubricSeparator)]; ok {
			return r
		}
	}
	return seed.RubricRule{}
}

// fromTitle returns the first dish type and the first cuisine that title words
// suggest ("" for none; a word row with `other` has no opinion).
func (c *Classifier) fromTitle(folded string) (dish, cuisine string) {
	for _, w := range c.words {
		wantsDish := dish == "" && w.DishType != "" && w.DishType != dishOther
		wantsCuisine := cuisine == "" && w.Cuisine != "" && w.Cuisine != cuisineOth
		if !wantsDish && !wantsCuisine {
			continue
		}
		if !hasWord(folded, w.Stem, w.Match) {
			continue
		}
		if wantsDish {
			dish = w.DishType
		}
		if wantsCuisine {
			cuisine = w.Cuisine
		}
		if dish != "" && cuisine != "" {
			break
		}
	}
	return dish, cuisine
}

// isWordRune is a character that continues a word.
func isWordRune(r rune) bool { return unicode.IsLetter(r) || unicode.IsDigit(r) }

// hasWord reports a word of the folded text that starts with stem
// (match "prefix") or equals it (match "word").
func hasWord(folded, stem, match string) bool {
	return len(findWords(folded, stem, match)) > 0
}

// findWords returns the byte offsets of the matches of stem in the folded text.
// A match must start a word; with match "word" it must also end one.
func findWords(folded, stem, match string) []int {
	var out []int
	for from := 0; from < len(folded); {
		i := strings.Index(folded[from:], stem)
		if i < 0 {
			break
		}
		i += from
		from = i + len(stem)
		if i > 0 {
			if r, _ := utf8.DecodeLastRuneInString(folded[:i]); isWordRune(r) {
				continue
			}
		}
		if match == matchWord && from < len(folded) {
			if r, _ := utf8.DecodeRuneInString(folded[from:]); isWordRune(r) {
				continue
			}
		}
		out = append(out, i)
	}
	return out
}

// equipmentOf lists the equipment a recipe needs, sorted. stove is never
// reported. A code is needed when
//   - a hard word is mentioned in the steps (outside optional context),
//   - or soft words are mentioned at least twice in the steps,
//   - or the title mentions any of its words,
//   - or the rubric names it.
//
// A recipe that needs a multicooker, steamer, air fryer or pressure cooker
// gets the oven only through a hard oven word.
func (c *Classifier) equipmentOf(foldedTitle string, steps, rubricCodes []string) []string {
	body := searchtext.Fold(strings.Join(steps, "\n"))
	type tally struct{ hard, soft, title int }
	counts := map[string]*tally{}
	get := func(code string) *tally {
		if counts[code] == nil {
			counts[code] = &tally{}
		}
		return counts[code]
	}
	for _, w := range c.equipment {
		for range findWords(foldedTitle, w.Stem, w.Match) {
			if w.Strength == strongHard {
				get(w.EquipmentCode).hard++
			}
			get(w.EquipmentCode).title++
		}
		for _, at := range findWords(body, w.Stem, w.Match) {
			if c.optionalContext(body, at, at+len(w.Stem)) {
				continue
			}
			if w.Strength == strongHard {
				get(w.EquipmentCode).hard++
			} else {
				get(w.EquipmentCode).soft++
			}
		}
	}
	need := map[string]bool{}
	for code, n := range counts {
		if n.hard > 0 || n.soft >= softMentions || n.title > 0 {
			need[code] = true
		}
	}
	for _, code := range rubricCodes {
		need[code] = true
	}
	if need[codeOven] {
		explicit := false
		for _, w := range c.equipment {
			if w.EquipmentCode != codeOven || w.Strength != strongHard {
				continue
			}
			if len(findWords(foldedTitle, w.Stem, w.Match)) > 0 {
				explicit = true
				break
			}
			for _, at := range findWords(body, w.Stem, w.Match) {
				if !c.optionalContext(body, at, at+len(w.Stem)) {
					explicit = true
					break
				}
			}
			if explicit {
				break
			}
		}
		if !explicit && slices.ContainsFunc(exclusiveAppliances, func(a string) bool { return need[a] }) {
			delete(need, codeOven)
		}
	}
	out := make([]string, 0, len(need))
	for code := range need {
		if code != "stove" {
			out = append(out, code)
		}
	}
	slices.Sort(out)
	return out
}

// optionalContext reports an optional marker in the window around the mention
// at text[start:end] (byte offsets).
func (c *Classifier) optionalContext(text string, start, end int) bool {
	lo, hi := start, end
	for n := 0; n < optionalBefore && lo > 0; n++ {
		_, size := utf8.DecodeLastRuneInString(text[:lo])
		lo -= size
	}
	for n := 0; n < optionalAfter && hi < len(text); n++ {
		_, size := utf8.DecodeRuneInString(text[hi:])
		hi += size
	}
	window := text[lo:hi]
	for _, m := range c.markers {
		if len(findWords(window, m.Marker, m.Match)) > 0 {
			return true
		}
	}
	return false
}

// MainLine is an ingredient line as the main-ingredient rule needs it.
type MainLine struct {
	// Matched is true for a line with an approved reference ingredient.
	Matched bool
	// Staple is a base ingredient (salt, oil, flour): never the main one.
	Staple      bool
	Optional    bool
	Grams       *float64
	ProteinKind string
}

// ProteinNone is the protein_kind of an ingredient without a protein.
const ProteinNone = "none"

// weight orders lines: known grams beat unknown ones.
func (l MainLine) weight() float64 {
	if l.Grams == nil {
		return -1
	}
	return *l.Grams
}

// MainIngredient returns the index of the main ingredient (DESIGN §3): the
// heaviest matched non-staple line; on a tie, or when no grams are known, the
// first one. -1 when there is none.
func MainIngredient(lines []MainLine) int {
	best := -1
	for i, l := range lines {
		if !l.Matched || l.Staple || l.Optional {
			continue
		}
		if best < 0 || l.weight() > lines[best].weight() {
			best = i
		}
	}
	return best
}

// meatAndFish are the protein kinds that name the dish whenever they are in
// it, however little they weigh next to the vegetables.
var meatAndFish = []string{"chicken", "turkey", "duck", "goose", "beef", "pork", "lamb", "rabbit", "game", "fish"}

// ProteinKind is the protein of the recipe (docs/food/DESIGN.md §2: from the
// main ingredient). A borscht has cabbage and potatoes for its main
// ingredient but is a beef dish, and a cake has milk and eggs but no protein
// worth a filter, so:
//   - a meat or fish line decides (the heaviest; ties and unknown grams: the
//     first), whatever the main ingredient is;
//   - otherwise the kind of the main ingredient (a legume, egg or dairy dish
//     is one only when that is what the dish is mostly made of);
//   - otherwise none.
func ProteinKind(lines []MainLine) string {
	best := -1
	for i, l := range lines {
		if !l.Matched || l.Staple || l.Optional || !slices.Contains(meatAndFish, l.ProteinKind) {
			continue
		}
		if best < 0 || l.weight() > lines[best].weight() {
			best = i
		}
	}
	if best >= 0 {
		return lines[best].ProteinKind
	}
	if main := MainIngredient(lines); main >= 0 && lines[main].ProteinKind != "" {
		return lines[main].ProteinKind
	}
	return ProteinNone
}
