package importer

import (
	"context"
	"encoding/json"
	"strings"
	"unicode"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/maksimkurb/cublyverse/internal/features/food/units"
	"github.com/maksimkurb/cublyverse/internal/searchtext"
	"github.com/maksimkurb/cublyverse/internal/store/db"
)

// MatchThreshold is the lowest pg_trgm similarity at which a name is taken for
// a reference ingredient (DESIGN §3). Below it the line goes to
// food_ingredient_unmatched. See TestFuzzyThreshold for what it separates.
const MatchThreshold = 0.5

// minFuzzyLetters keeps one- and two-letter names out of the trigram match: a
// word that short shares trigrams with half the dictionary.
const minFuzzyLetters = 3

// NormalizeName is the matching form of an ingredient name: folded like
// craft_search_text (lower case, «ё» as «е», no diacritics), every run of
// characters that are neither letters nor digits (punctuation, hyphens, dots,
// brackets) becomes one space.
func NormalizeName(s string) string {
	f := searchtext.Fold(s)
	var b strings.Builder
	b.Grow(len(f))
	space := true
	for _, r := range f {
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			b.WriteRune(r)
			space = false
		} else if !space {
			b.WriteByte(' ')
			space = true
		}
	}
	return strings.TrimSuffix(b.String(), " ")
}

// withoutBrackets drops «(...)» parts: «огурцы (маринованные)» -> «огурцы».
func withoutBrackets(s string) string {
	var b strings.Builder
	depth := 0
	for _, r := range s {
		switch {
		case r == '(':
			depth++
			b.WriteByte(' ')
		case r == ')' && depth > 0:
			depth--
			b.WriteByte(' ')
		case depth == 0:
			b.WriteRune(r)
		}
	}
	return b.String()
}

// SplitLine cuts a stored raw line at its last AmountSeparator into the name
// and the free-text amount; a line without a separator is only a name.
func SplitLine(raw string) (name, amount string) {
	if i := strings.LastIndex(raw, AmountSeparator); i >= 0 {
		return strings.TrimSpace(raw[:i]), strings.TrimSpace(raw[i+len(AmountSeparator):])
	}
	return strings.TrimSpace(raw), ""
}

// MatchKind tells how a name found its ingredient.
type MatchKind int

const (
	// MatchNone: no ingredient is close enough.
	MatchNone MatchKind = iota
	// MatchExact: the normalized name equals an ingredient name or synonym (or
	// a name an owner resolved by hand).
	MatchExact
	// MatchFuzzy: the best trigram similarity reached MatchThreshold.
	MatchFuzzy
)

type dictEntry struct {
	id         pgtype.UUID
	pieceGrams float64
	mlGrams    float64
	// unitGrams are the ingredient's own weights of weight-less units.
	unitGrams map[string]float64
	// forms are the trigrams of the name and of every synonym.
	forms []trigrams
	// names are the same forms as text, for the typo search.
	names []string
}

// pieceWeight is the weight of one count unit of the ingredient: its own weight
// for the unit (unit_grams), else the typical weight of a unit that has one
// (pinch, bunch, can, ...; the weight of a piece says nothing about those),
// else the weight of a piece for pieces, cloves, slices and heads; 0 when
// unknown.
func (e *dictEntry) pieceWeight(unit string) float64 {
	if g := e.unitGrams[unit]; g > 0 {
		return g
	}
	if g, ok := units.DefaultGrams(unit); ok {
		return g
	}
	return e.pieceGrams
}

// Matcher matches normalized names to the reference ingredients. It keeps the
// whole dictionary and the answers it gave in memory, so matching a line costs
// a map lookup. It is not safe for concurrent use.
type Matcher struct {
	entries []dictEntry
	// exact maps a normalized name or synonym to an entry index.
	exact map[string]int
	byID  map[pgtype.UUID]int
	memo  map[string]memoEntry
}

type memoEntry struct {
	idx  int
	kind MatchKind
}

// NewMatcher builds a matcher over the approved ingredients (in id order, which
// breaks similarity ties) and the resolved names of food_ingredient_unmatched.
// A name wins over a synonym of another ingredient, and a synonym over a
// resolved name; between equals the smaller id wins.
func NewMatcher(ingredients []db.FoodIngredientDictionaryRow, resolved []db.FoodResolvedUnmatchedRow) *Matcher {
	m := &Matcher{
		entries: make([]dictEntry, len(ingredients)),
		exact:   map[string]int{},
		byID:    map[pgtype.UUID]int{},
		memo:    map[string]memoEntry{},
	}
	for i, in := range ingredients {
		e := dictEntry{id: in.ID}
		if in.PieceGrams != nil {
			e.pieceGrams = *in.PieceGrams
		}
		if in.MlGrams != nil {
			e.mlGrams = *in.MlGrams
		}
		if len(in.UnitGrams) > 0 {
			// A malformed value is dropped: the seed loader validates the file.
			_ = json.Unmarshal(in.UnitGrams, &e.unitGrams)
		}
		m.entries[i] = e
		m.byID[in.ID] = i
	}
	add := func(norm string, i int) {
		if norm == "" {
			return
		}
		if _, ok := m.exact[norm]; !ok {
			m.exact[norm] = i
		}
		m.entries[i].forms = append(m.entries[i].forms, newTrigrams(norm))
		m.entries[i].names = append(m.entries[i].names, norm)
	}
	for i, in := range ingredients {
		add(NormalizeName(in.Name), i)
	}
	for i, in := range ingredients {
		for _, s := range in.Synonyms {
			add(NormalizeName(s), i)
		}
	}
	for _, r := range resolved {
		if i, ok := m.byID[r.IngredientID]; ok && r.RawNorm != "" {
			if _, taken := m.exact[r.RawNorm]; !taken {
				m.exact[r.RawNorm] = i
			}
		}
	}
	return m
}

// Match finds the ingredient of an already normalized name; idx is an index
// for Entry and is meaningless for MatchNone.
func (m *Matcher) Match(norm string) (idx int, kind MatchKind) {
	if i, ok := m.exact[norm]; ok {
		return i, MatchExact
	}
	if e, ok := m.memo[norm]; ok {
		return e.idx, e.kind
	}
	idx, kind = m.fuzzy(norm)
	m.memo[norm] = memoEntry{idx, kind}
	return idx, kind
}

func (m *Matcher) fuzzy(norm string) (int, MatchKind) {
	letters := 0
	for _, r := range norm {
		if unicode.IsLetter(r) {
			letters++
		}
	}
	if letters < minFuzzyLetters {
		return 0, MatchNone
	}
	want := newTrigrams(norm)
	best, bestScore := -1, 0.0
	for i := range m.entries {
		for _, f := range m.entries[i].forms {
			if s := similarity(want, f); s > bestScore {
				best, bestScore = i, s
			}
		}
	}
	if best < 0 || bestScore < MatchThreshold {
		return 0, MatchNone
	}
	return best, MatchFuzzy
}

// matchName is Match with a second chance for names with brackets: a bracket
// often holds a qualifier the dictionary does not have («огурцы (маринованные)»),
// so the name without it is tried before the trigram search.
func (m *Matcher) matchName(name, norm string) (int, MatchKind) {
	if !strings.ContainsRune(name, '(') {
		return m.Match(norm)
	}
	if i, ok := m.exact[norm]; ok {
		return i, MatchExact
	}
	short := NormalizeName(withoutBrackets(name))
	if short == "" || short == norm {
		return m.Match(norm)
	}
	return m.Match(short)
}

// ID is the id of the entry Match returned.
func (m *Matcher) ID(idx int) pgtype.UUID { return m.entries[idx].id }

// Line is the result of the ingredient stage for one stored line.
type Line struct {
	// Norm is the normalized name; Name the name as written.
	Norm, Name string
	// Ingredient is the matched ingredient, invalid when the line is unmatched.
	Ingredient pgtype.UUID
	Match      MatchKind
	// Qty, QtyMax, Unit and Grams are nil/empty when unknown. Unit is the
	// canonical code of the units package, empty for a bare count.
	Qty, QtyMax *float64
	Unit        string
	Grams       *float64
	// Optional is true for «по вкусу».
	Optional bool
}

// Parse runs the stage on one raw line: split, normalize, match, read the
// amount, compute grams.
func (m *Matcher) Parse(raw string) Line {
	name, amountText := SplitLine(raw)
	l := Line{Name: name, Norm: NormalizeName(name)}
	idx, kind := -1, MatchNone
	if l.Norm != "" {
		idx, kind = m.matchName(name, l.Norm)
	}
	l.Match = kind
	var e *dictEntry
	if kind != MatchNone {
		e = &m.entries[idx]
		l.Ingredient = e.id
	}
	a := units.Parse(amountText)
	switch a.Kind {
	case units.KindToTaste:
		l.Optional = true
	case units.KindQty:
		qty := a.Qty
		l.Qty, l.Unit = &qty, a.Unit
		grams := qty
		if a.QtyMax != 0 {
			mx := a.QtyMax
			l.QtyMax = &mx
			// A range weighs its middle.
			grams = (qty + mx) / 2
		}
		var pieceGrams, mlGrams float64
		if e != nil {
			pieceGrams, mlGrams = e.pieceWeight(a.Unit), e.mlGrams
		}
		if g, ok := units.Grams(grams, a.Unit, pieceGrams, mlGrams); ok {
			l.Grams = &g
		}
	}
	return l
}

// loadMatcher reads the dictionary and the resolved names.
func loadMatcher(ctx context.Context, q *db.Queries) (*Matcher, error) {
	ingredients, err := q.FoodIngredientDictionary(ctx)
	if err != nil {
		return nil, err
	}
	resolved, err := q.FoodResolvedUnmatched(ctx)
	if err != nil {
		return nil, err
	}
	return NewMatcher(ingredients, resolved), nil
}

// TrigramSimilarity is the pg_trgm similarity of two normalized names, as the
// matcher computes it.
func TrigramSimilarity(a, b string) float64 { return similarity(newTrigrams(a), newTrigrams(b)) }
