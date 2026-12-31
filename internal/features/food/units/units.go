// Package units parses, converts, scales and formats ingredient quantities
// (DESIGN §13). The TypeScript twin lives in web/src/features/food/units.ts;
// both are checked against testdata/vectors.json and must stay identical.
//
// The package is pure: piece_grams and ml_grams are passed in, nothing reads a
// database. Unparseable input never fails; it comes back as KindRaw.
package units

import (
	"math"
	"regexp"
	"strconv"
	"strings"
)

// Kind tells how an amount string was understood.
type Kind string

const (
	// KindQty is a number (or range) with a known unit.
	KindQty Kind = "qty"
	// KindToTaste is «по вкусу» in any spelling.
	KindToTaste Kind = "to_taste"
	// KindNone is an empty amount.
	KindNone Kind = "none"
	// KindRaw is anything unparseable; Text holds the original string.
	KindRaw Kind = "raw"
)

// Amount is a parsed quantity. Qty and QtyMax are in the unit named by Unit
// (QtyMax is 0 when there is no range). Unit is a canonical code, "" for a
// bare count. Text is the trimmed original string.
type Amount struct {
	Kind   Kind
	Qty    float64
	QtyMax float64
	Unit   string
	Text   string
}

type dim int

const (
	dimMass dim = iota
	dimVolume
	dimCount
)

type unitDef struct {
	code  string
	dim   dim
	base  float64   // mass/volume: multiplier to g/ml
	ml    float64   // count units that are volumes (spoons, glass): ml per unit
	forms [3]string // full-word forms (one, few, many); empty for abbreviations only
	short string
	syns  []string
}

var defs = []unitDef{
	{code: "g", dim: dimMass, base: 1, short: "г", syns: []string{"г", "гр", "грамм", "грамма", "граммов"}},
	{code: "kg", dim: dimMass, base: 1000, short: "кг", syns: []string{"кг", "килограмм", "килограмма", "килограммов"}},
	{code: "ml", dim: dimVolume, base: 1, short: "мл", syns: []string{"мл", "миллилитр", "миллилитра", "миллилитров", "ml"}},
	{code: "l", dim: dimVolume, base: 1000, short: "л", syns: []string{"л", "литр", "литра", "литров"}},
	{code: "pcs", dim: dimCount, short: "шт", syns: []string{"шт", "штука", "штуки", "штук", "штучка"}},
	{code: "tbsp", dim: dimCount, ml: 15, short: "ст. л.", syns: []string{"стл", "столовая ложка", "столовые ложки", "столовых ложек", "стложка", "столл"}},
	{code: "tsp", dim: dimCount, ml: 5, short: "ч. л.", syns: []string{"чл", "чайная ложка", "чайные ложки", "чайных ложек", "чложка"}},
	{code: "glass", dim: dimCount, ml: 250, forms: [3]string{"стакан", "стакана", "стаканов"}, short: "стак.", syns: []string{"стак", "стакан", "стакана", "стаканов"}},
	{code: "pinch", dim: dimCount, forms: [3]string{"щепотка", "щепотки", "щепоток"}, short: "щепот.", syns: []string{"щепот", "щепотка", "щепотки", "щепоток"}},
	{code: "clove", dim: dimCount, forms: [3]string{"зубчик", "зубчика", "зубчиков"}, short: "зубч.", syns: []string{"зуб", "зубч", "зубчик", "зубчика", "зубчиков", "зубок", "зубка", "зубков"}},
	{code: "bunch", dim: dimCount, forms: [3]string{"пучок", "пучка", "пучков"}, short: "пуч.", syns: []string{"пуч", "пучок", "пучка", "пучков"}},
	{code: "can", dim: dimCount, forms: [3]string{"банка", "банки", "банок"}, short: "бан.", syns: []string{"бан", "банка", "банки", "банок"}},
	{code: "pack", dim: dimCount, forms: [3]string{"упаковка", "упаковки", "упаковок"}, short: "упак.", syns: []string{"упак", "упаковка", "упаковки", "упаковок"}},
	{code: "packet", dim: dimCount, forms: [3]string{"пакет", "пакета", "пакетов"}, short: "пакет.", syns: []string{"пакет", "пакета", "пакетов", "пакетик", "пакетика", "пакетиков"}},
	{code: "box", dim: dimCount, forms: [3]string{"пачка", "пачки", "пачек"}, short: "пач.", syns: []string{"пач", "пачка", "пачки", "пачек"}},
	{code: "head", dim: dimCount, forms: [3]string{"вилок", "вилка", "вилков"}, short: "вилок", syns: []string{"вилок", "вилка", "вилков"}},
	{code: "bottle", dim: dimCount, forms: [3]string{"бутылка", "бутылки", "бутылок"}, short: "бут.", syns: []string{"бут", "бутылка", "бутылки", "бутылок"}},
	{code: "drop", dim: dimCount, forms: [3]string{"капля", "капли", "капель"}, short: "капл.", syns: []string{"капл", "капля", "капли", "капель"}},
	{code: "slice", dim: dimCount, forms: [3]string{"долька", "дольки", "долек"}, short: "дол.", syns: []string{"дол", "долька", "дольки", "долек", "ломтик", "ломтика", "ломтиков"}},
	{code: "sprig", dim: dimCount, forms: [3]string{"веточка", "веточки", "веточек"}, short: "веточ.", syns: []string{"веточ", "веточка", "веточки", "веточек"}},
	{code: "", dim: dimCount, short: ""},
}

var (
	byCode = map[string]*unitDef{}
	bySyn  = map[string]*unitDef{}
)

func init() {
	for i := range defs {
		d := &defs[i]
		byCode[d.code] = d
		for _, s := range d.syns {
			bySyn[compact(s)] = d
		}
	}
}

// compact lowercases, maps «ё» to «е» and drops spaces and dots, so
// «ст. л.», «Ст.л» and «ст л» share one key.
func compact(s string) string {
	s = strings.ToLower(s)
	s = strings.ReplaceAll(s, "ё", "е")
	return strings.NewReplacer(" ", "", ".", "").Replace(s)
}

// Known reports whether code is a canonical unit code ("" counts: a bare
// count). Stored quantities must be canonical; anything else renders as raw
// text instead of panicking the formatter.
func Known(code string) bool {
	_, ok := byCode[code]
	return ok
}

// LookupUnit resolves a unit string (any synonym, with or without dots) to its
// canonical code. A repeated unit («мл мл», «упаковка упак.») resolves too.
func LookupUnit(s string) (code string, ok bool) {
	s = strings.TrimSpace(s)
	if s == "" {
		return "", true
	}
	if d, found := bySyn[compact(s)]; found {
		return d.code, true
	}
	toks := strings.Fields(s)
	if len(toks) < 2 {
		return "", false
	}
	var first *unitDef
	for _, t := range toks {
		d, found := bySyn[compact(t)]
		if !found || (first != nil && d != first) {
			return "", false
		}
		first = d
	}
	return first.code, true
}

var (
	spacesRE   = regexp.MustCompile(`[ \t\r\n\x{a0}\x{2009}\x{202f}]+`)
	entityRE   = regexp.MustCompile(`&(#[0-9]+|#[xX][0-9a-fA-F]+|[a-zA-Z]+);`)
	dotsRangeR = regexp.MustCompile(`(\d) ?\.{2,} ?(\d)`)
	backslashR = regexp.MustCompile(`(\d)\\(\d)`)
	commaGapRE = regexp.MustCompile(`(\d), (\d)`)
	amountRE   = regexp.MustCompile(`^(\d+ \d+/\d+|\d+/\d+|\d+(?:[.,]\d+)?)(?: ?[-\x{2013}\x{2014}] ?(\d+ \d+/\d+|\d+/\d+|\d+(?:[.,]\d+)?))? ?(.*)$`)
)

var namedEntities = map[string]string{
	"nbsp": "\u00a0", "amp": "&", "frac12": "½", "frac14": "¼", "frac34": "¾", "asymp": "≈",
	"ndash": "-", "mdash": "-", "minus": "-",
}

var vulgar = map[rune]string{
	'½': "1/2", '⅓': "1/3", '⅔': "2/3", '¼': "1/4", '¾': "3/4", '⅕': "1/5", '⅖': "2/5",
	'⅗': "3/5", '⅘': "4/5", '⅙': "1/6", '⅚': "5/6", '⅛': "1/8", '⅜': "3/8", '⅝': "5/8", '⅞': "7/8",
}

func decodeEntity(m string) string {
	name := m[1 : len(m)-1]
	if name[0] == '#' {
		var n int64
		var err error
		if len(name) > 1 && (name[1] == 'x' || name[1] == 'X') {
			n, err = strconv.ParseInt(name[2:], 16, 32)
		} else {
			n, err = strconv.ParseInt(name[1:], 10, 32)
		}
		if err != nil || n <= 0 || n > 0x10ffff {
			return m
		}
		return string(rune(n))
	}
	if v, ok := namedEntities[name]; ok {
		return v
	}
	return m
}

// normalize cleans a dirty amount string: entities, vulgar fractions,
// «1...2» and «2\3» typos, «1, 5» gaps, approximation marks.
func normalize(raw string) string {
	s := entityRE.ReplaceAllStringFunc(raw, decodeEntity)
	var b strings.Builder
	for _, r := range s {
		switch {
		case r == '≈' || r == '~':
			b.WriteByte(' ')
		case r == '–' || r == '—':
			b.WriteByte('-')
		default:
			if v, ok := vulgar[r]; ok {
				b.WriteString(" " + v + " ")
			} else {
				b.WriteRune(r)
			}
		}
	}
	s = spacesRE.ReplaceAllString(b.String(), " ")
	s = strings.TrimSpace(s)
	s = dotsRangeR.ReplaceAllString(s, "$1-$2")
	s = backslashR.ReplaceAllString(s, "$1/$2")
	s = commaGapRE.ReplaceAllString(s, "$1,$2")
	return s
}

func parseValue(s string) (float64, bool) {
	if i := strings.IndexByte(s, '/'); i >= 0 {
		whole := 0.0
		num := s[:i]
		if j := strings.IndexByte(num, ' '); j >= 0 {
			w, err := strconv.ParseFloat(num[:j], 64)
			if err != nil {
				return 0, false
			}
			whole = w
			num = num[j+1:]
		}
		n, err1 := strconv.ParseFloat(num, 64)
		d, err2 := strconv.ParseFloat(s[i+1:], 64)
		if err1 != nil || err2 != nil || d == 0 {
			return 0, false
		}
		return whole + n/d, true
	}
	v, err := strconv.ParseFloat(strings.Replace(s, ",", ".", 1), 64)
	return v, err == nil
}

// Parse understands one raw amount string. It never fails: input it cannot
// read comes back as KindRaw with Text set.
func Parse(raw string) Amount {
	text := strings.TrimSpace(raw)
	s := normalize(raw)
	if s == "" {
		return Amount{Kind: KindNone, Text: text}
	}
	if strings.Contains(compact(strings.ReplaceAll(s, "-", "")), "вкусу") {
		return Amount{Kind: KindToTaste, Text: text}
	}
	rawAmount := Amount{Kind: KindRaw, Text: text}
	m := amountRE.FindStringSubmatch(s)
	if m == nil {
		return rawAmount
	}
	qty, ok := parseValue(m[1])
	if !ok {
		return rawAmount
	}
	max := 0.0
	if m[2] != "" {
		max, ok = parseValue(m[2])
		if !ok || max < qty {
			return rawAmount
		}
	}
	code, ok := LookupUnit(m[3])
	if !ok {
		return rawAmount
	}
	return Amount{Kind: KindQty, Qty: qty, QtyMax: max, Unit: code, Text: text}
}

// Scale multiplies a quantity (and the range end) by factor. Other kinds are
// returned unchanged. Use Factor to get the factor for a servings change.
func Scale(a Amount, factor float64) Amount {
	if a.Kind != KindQty {
		return a
	}
	a.Qty *= factor
	if a.QtyMax != 0 {
		a.QtyMax *= factor
	}
	return a
}

// Factor is the scaling factor for moving a recipe from base to target
// servings; a non-positive base gives 1.
func Factor(base, target float64) float64 {
	if base <= 0 || target <= 0 {
		return 1
	}
	return target / base
}

// Millilitres is qty of a volume unit, a spoon or a glass in millilitres.
func Millilitres(qty float64, unit string) (float64, bool) {
	d, ok := byCode[unit]
	switch {
	case !ok:
		return 0, false
	case d.dim == dimVolume:
		return qty * d.base, true
	case d.ml > 0:
		return qty * d.ml, true
	}
	return 0, false
}

// Grams converts qty of unit to grams. pieceGrams is the weight of one piece
// (0 = unknown), mlGrams the weight of one millilitre (0 = unknown).
func Grams(qty float64, unit string, pieceGrams, mlGrams float64) (float64, bool) {
	d, ok := byCode[unit]
	if !ok {
		return 0, false
	}
	switch {
	case d.dim == dimMass:
		return qty * d.base, true
	case d.dim == dimVolume:
		if mlGrams <= 0 {
			return 0, false
		}
		return qty * d.base * mlGrams, true
	case d.ml > 0:
		if mlGrams <= 0 {
			return 0, false
		}
		return qty * d.ml * mlGrams, true
	default:
		if pieceGrams <= 0 {
			return 0, false
		}
		return qty * pieceGrams, true
	}
}

// defaultGrams is the typical weight of one unit that has none of its own, for
// an ingredient with no weight of its own for it (DESIGN §13). Rough Russian
// kitchen values; a per-ingredient weight (food_ingredients.unit_grams) wins.
var defaultGrams = map[string]float64{
	"pinch":  0.4, // щепотка: ~1/3 ml of salt
	"drop":   0.05,
	"sprig":  3,   // веточка зелени
	"bunch":  30,  // пучок зелени
	"packet": 10,  // пакетик: ванильный сахар, разрыхлитель, дрожжи
	"box":    200, // пачка: масло, творог
	"pack":   200, // упаковка
	"can":    350, // банка консервов
	"bottle": 500, // бутылка
}

// DefaultGrams is the typical weight of one unit (pinch, bunch, can, ...) when
// the ingredient has none of its own; false for units that need an ingredient
// weight (pieces, cloves) or are already a mass, volume or spoon.
func DefaultGrams(unit string) (float64, bool) {
	g, ok := defaultGrams[unit]
	return g, ok
}

// OverridableUnit reports whether an ingredient may give its own weight for
// unit: any count unit that is neither a spoon-like volume nor the piece
// (pieces use piece_grams).
func OverridableUnit(unit string) bool {
	d, ok := byCode[unit]
	return ok && d.dim == dimCount && d.ml == 0 && unit != "" && unit != "pcs"
}

// RoundMass rounds grams or millilitres per DESIGN §13: below 20 to a whole
// number (at least 1), 20–50 in steps of 5, from 50 in steps of 10; half goes
// up. Small amounts stay exact: 7 g of gelatin is not 5 g.
func RoundMass(v float64) float64 {
	switch {
	case v < 20:
		return math.Max(1, math.Floor(v+0.5))
	case v < 50:
		return math.Floor(v/5+0.5) * 5
	default:
		return math.Floor(v/10+0.5) * 10
	}
}

// RoundCount rounds a piece-like quantity to the nearest ½, at least ½.
func RoundCount(v float64) float64 {
	return math.Max(0.5, math.Floor(v*2+0.5)/2)
}

// FormatMass renders grams (unit "g") or millilitres (unit "ml") after
// rounding: «470 г», «1 кг», «1,2 л».
func FormatMass(v float64, unit string) string {
	return formatMassRounded(RoundMass(v), unit, RoundMass(v) >= 1000)
}

func formatMassRounded(r float64, unit string, big bool) string {
	short, bigShort := "г", "кг"
	if unit == "ml" {
		short, bigShort = "мл", "л"
	}
	if !big {
		return strconv.FormatInt(int64(r), 10) + " " + short
	}
	return formatTenths(r) + " " + bigShort
}

func formatMassNumber(r float64, big bool) string {
	if !big {
		return strconv.FormatInt(int64(r), 10)
	}
	return formatTenths(r)
}

// formatTenths renders r/1000 with one decimal, dropping «,0».
func formatTenths(r float64) string {
	t := (int64(r) + 50) / 100
	s := strconv.FormatInt(t/10, 10)
	if t%10 != 0 {
		s += "," + strconv.FormatInt(t%10, 10)
	}
	return s
}

func formatCount(v float64) string {
	whole := int64(math.Floor(v))
	half := v-float64(whole) >= 0.5
	switch {
	case whole == 0:
		return "½"
	case half:
		return strconv.FormatInt(whole, 10) + "½"
	default:
		return strconv.FormatInt(whole, 10)
	}
}

// Plural picks the Russian form for n: «1 зубчик», «2 зубчика», «5 зубчиков»;
// a fractional n takes the genitive singular («1½ зубчика»).
func Plural(n float64, forms [3]string) string {
	if n != math.Floor(n) {
		return forms[1]
	}
	i := int64(n)
	m10, m100 := i%10, i%100
	switch {
	case m10 == 1 && m100 != 11:
		return forms[0]
	case m10 >= 2 && m10 <= 4 && (m100 < 12 || m100 > 14):
		return forms[1]
	default:
		return forms[2]
	}
}

// Format renders an amount for display after scaling. short selects
// abbreviations («3 зубч.») over full words («3 зубчика»). Raw amounts come
// back as written; «по вкусу» as «по вкусу».
func Format(a Amount, short bool) string {
	switch a.Kind {
	case KindToTaste:
		return "по вкусу"
	case KindNone:
		return ""
	case KindRaw:
		return a.Text
	}
	d := byCode[a.Unit]
	if d.dim != dimCount {
		base := d.base
		lo, hi := RoundMass(a.Qty*base), RoundMass(a.QtyMax*base)
		unit := "g"
		if d.dim == dimVolume {
			unit = "ml"
		}
		if a.QtyMax == 0 {
			return formatMassRounded(lo, unit, lo >= 1000)
		}
		big := hi >= 1000
		if lo == hi {
			return formatMassRounded(lo, unit, big)
		}
		return formatMassNumber(lo, big) + "–" + formatMassRounded(hi, unit, big)
	}
	lo, hi := RoundCount(a.Qty), 0.0
	num := formatCount(lo)
	last := lo
	if a.QtyMax != 0 {
		hi = RoundCount(a.QtyMax)
		last = hi
		if hi != lo {
			num += "–" + formatCount(hi)
		}
	}
	var word string
	switch {
	case short:
		word = d.short
	case d.forms[0] != "":
		word = Plural(last, d.forms)
	default:
		word = d.short
	}
	if word == "" {
		return num
	}
	return num + " " + word
}

// FormatWithGrams is Format plus the weight in brackets for piece-like units
// when it is known: «3 зубч. (15 г)». Mass and volume units get no brackets.
func FormatWithGrams(a Amount, short bool, pieceGrams, mlGrams float64) string {
	s := Format(a, short)
	if a.Kind != KindQty || byCode[a.Unit].dim != dimCount {
		return s
	}
	lo, ok := Grams(a.Qty, a.Unit, pieceGrams, mlGrams)
	if !ok {
		return s
	}
	g := FormatMass(lo, "g")
	if a.QtyMax != 0 {
		hi, _ := Grams(a.QtyMax, a.Unit, pieceGrams, mlGrams)
		rlo, rhi := RoundMass(lo), RoundMass(hi)
		if rlo != rhi {
			big := rhi >= 1000
			g = formatMassNumber(rlo, big) + "–" + formatMassRounded(rhi, "g", big)
		} else {
			g = FormatMass(hi, "g")
		}
	}
	return s + " (" + g + ")"
}
