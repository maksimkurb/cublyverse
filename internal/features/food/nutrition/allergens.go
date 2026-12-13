// Package nutrition holds the pure food rules that need no database: the
// allergen dictionary (F2-8) and, later, fibre and labels.
package nutrition

import (
	"slices"
	"strings"
	"unicode"

	"github.com/maksimkurb/cublyverse/internal/searchtext"
)

// The 14 EU allergen codes (DESIGN §2), the closed list stored in
// food_ingredients.allergens, food_recipes.allergens and food_member_prefs.
const (
	Gluten      = "gluten"
	Crustaceans = "crustaceans"
	Eggs        = "eggs"
	Fish        = "fish"
	Peanuts     = "peanuts"
	Soy         = "soy"
	Milk        = "milk"
	Nuts        = "nuts"
	Celery      = "celery"
	Mustard     = "mustard"
	Sesame      = "sesame"
	Sulphites   = "sulphites"
	Lupin       = "lupin"
	Molluscs    = "molluscs"
)

// AllergenCodes lists every allergen code in the order the database check
// constraint uses.
var AllergenCodes = []string{
	Gluten, Crustaceans, Eggs, Fish, Peanuts, Soy, Milk, Nuts, Celery,
	Mustard, Sesame, Sulphites, Lupin, Molluscs,
}

// A term fires when every one of its parts is found among the words of a
// normalized line. A part is a word stem (the word starts with it); a part
// with a leading "=" must equal a whole word, which keeps short roots from
// firing inside other words («сыр» must not fire on «сырой»).
type term []string

type rule struct {
	allergens []string
	terms     []term
}

func t(parts ...string) term { return parts }

// rules maps words and composite products to the allergens they carry. The
// text is folded like the search text: lower case, «ё» as «е».
var rules = []rule{
	{[]string{Gluten}, []term{
		t("мук"), t("пшениц"), t("=рожь"), t("=ржи"), t("ржан"), t("ячмен"), t("перлов"), t("овес"), t("овся"),
		t("манк"), t("манн"), t("булгур"), t("кускус"), t("семолин"), t("полб"), t("спельт"), t("отруб"), t("солод"),
		t("сухар"), t("панировоч"), t("макарон"), t("спагетти"), t("лапш"), t("вермишел"), t("=паста"), t("=пасты"),
		t("фузилли"), t("пенне"), t("тальятелле"), t("лазан"), t("равиол"), t("=хлеб"), t("хлеба"), t("хлебн"), t("батон"), t("багет"),
		t("лаваш"), t("лепешк"), t("тортилья"), t("булк"), t("=тесто"), t("=теста"), t("=тесту"), t("=тестом"), t("=тесте"), t("пельмен"), t("вареник"), t("манты"), t("хинкали"),
		t("печенье"), t("печенья"), t("галет"), t("крекер"), t("сейтан"), t("пиво"), t("пива"), t("пивн"),
		t("гренк"), t("круассан"), t("пирог"), t("блин"), t("оладь"), t("вафл"),
	}},
	{[]string{Gluten, Soy}, []term{t("соев", "соус"), t("терияки")}},
	{[]string{Gluten, Celery, Soy}, []term{t("бульонн", "кубик"), t("кубик", "магги")}},
	{[]string{Crustaceans}, []term{
		t("креветк"), t("краб"), t("лангуст"), t("омар"), t("=рак"), t("=рака"), t("=раки"), t("=раков"), t("=раку"),
		t("лобстер"), t("криль"),
	}},
	{[]string{Fish, Crustaceans}, []term{t("краб", "палоч")}},
	{[]string{Crustaceans, Molluscs}, []term{t("морепродукт"), t("морск", "коктейл")}},
	{[]string{Molluscs}, []term{
		t("кальмар"), t("мидии"), t("мидия"), t("мидий"), t("устриц"), t("осьминог"), t("гребешк"), t("улитк"),
		t("каракатиц"), t("рапан"), t("моллюск"), t("вонголе"),
	}},
	{[]string{Eggs}, []term{
		t("яйц"), t("яиц"), t("яичн"), t("желтк"), t("=белок"), t("=белка"), t("=белки"), t("=белков"), t("майонез"), t("меренг"), t("безе"),
		t("омлет"), t("яичниц"), t("меланж"), t("айоли"), t("кляр"),
	}},
	{[]string{Eggs, Mustard}, []term{t("майонез")}},
	{[]string{Fish}, []term{
		t("рыб"), t("лосос"), t("семг"), t("форел"), t("тунец"), t("тунц"), t("=сельдь"), t("=сельди"), t("=сельдью"), t("=сельдей"), t("селед"), t("скумбр"),
		t("треск"), t("минта"), t("судак"), t("щук"), t("=карп"), t("карпа"), t("горбуш"), t("=кета"), t("=кеты"), t("сардин"),
		t("шпрот"), t("анчоус"), t("килк"), t("=хек"), t("=хека"), t("камбал"), t("сайр"), t("окун"), t("осетр"), t("=сом"),
		t("=сома"), t("нерк"), t("палтус"), t("угор"), t("хамс"), t("тилапи"), t("дорад"), t("сибас"), t("пангасиус"),
		t("мойв"), t("ставрид"), t("навага"), t("зубатк"), t("икр"), t("вустерск"), t("сурими"), t("лещ"), t("плотв"),
		t("кефал"), t("бычк"), t("рыбн"),
	}},
	{[]string{Peanuts}, []term{t("арахис"), t("земляной", "орех"), t("земляного", "орех")}},
	{[]string{Soy}, []term{
		t("=соя"), t("=сои"), t("=соей"), t("=сое"), t("соев"), t("тофу"), t("=мисо"), t("эдамаме"), t("темпе"), t("лецитин"),
	}},
	{[]string{Milk}, []term{
		t("молок"), t("молоч"), t("сливк"), t("сливочн"), t("сметан"), t("творог"), t("творож"), t("кефир"), t("йогурт"),
		t("ряженк"), t("простокваш"), t("айран"), t("катык"), t("мацони"), t("сгущ"), t("сыворотк"), t("казеин"),
		t("=сыр"), t("=сыра"), t("=сыру"), t("=сыром"), t("=сыре"), t("=сыры"), t("=сыров"), t("=сырами"), t("сырн"),
		t("=сырок"), t("=сырки"), t("плавлен"), t("брынз"), t("=фета"), t("=феты"), t("адыгейск"), t("сулугуни"),
		t("чеддер"), t("гауда"), t("пармез"), t("моцарел"), t("рикотт"), t("маскарпоне"), t("камамбер"), t("горгонзол"),
		t("мороженое"), t("мороженого"), t("пломбир"), t("крем", "фреш"), t("=гхи"), t("топлен", "масл"), t("масл", "топлен"),
		t("кислосливочн"), t("кумыс"), t("творожн"), t("=сливки"), t("сухое", "молок"), t("лактоз"), t("глазированн", "сырок"),
		t("бешамель"), t("=бри"), t("эмменталь"), t("маасдам"), t("халуми"), t("филадельфия"),
	}},
	{[]string{Nuts}, []term{
		t("орех"), t("орешк"), t("миндал"), t("фундук"), t("грецк"), t("кешью"), t("фисташк"), t("пекан"), t("макадам"),
		t("бразильск"), t("лесн", "орех"), t("кедров"), t("пралине"), t("марципан"), t("нутелла"), t("амаретто"),
		t("ореховая"), t("ореховое"), t("ореховый"),
	}},
	{[]string{Celery}, []term{t("сельдер"), t("=сельдерея")}},
	{[]string{Mustard}, []term{t("горчиц"), t("горчичн"), t("дижонск")}},
	{[]string{Sesame}, []term{t("кунжут"), t("тахин"), t("тахини"), t("сезам"), t("кунжутн")}},
	{[]string{Sulphites}, []term{
		t("=вино"), t("=вина"), t("=вину"), t("=вином"), t("=вине"), t("винн"), t("курага"), t("кураг"), t("изюм"), t("сухофрукт"),
		t("бальзамич"), t("шерри"), t("херес"), t("вермут"), t("сидр"), t("пиво"), t("пива"), t("пивн"), t("глинтвейн"),
	}},
	{[]string{Lupin}, []term{t("люпин")}},
}

// neutralizers are phrases that look like an allergen word but are not: the
// first word matched by each part is dropped from the line before the rules
// run. adds lists the allergens the phrase carries itself.
var neutralizers = []struct {
	phrase term
	// adds are allergens the neutralized phrase still carries.
	adds []string
}{
	{t("кокосов", "молок"), nil},
	{t("молок", "кокосов"), nil},
	{t("кокосов", "сливк"), nil},
	{t("миндальн", "молок"), []string{Nuts}},
	{t("мускатн", "орех"), nil},
	{t("орех", "мускатн"), nil},
	{t("кабачков", "икр"), nil},
	{t("баклажанн", "икр"), nil},
	{t("икр", "кабачков"), nil},
	{t("икр", "баклажанн"), nil},
	{t("томатн", "паст"), nil},
	{t("арахисов", "паст"), []string{Peanuts}},
	{t("орехов", "паст"), []string{Nuts}},
	{t("кунжутн", "паст"), []string{Sesame}},
	{t("миндальн", "паст"), []string{Nuts}},
	{t("фисташков", "паст"), []string{Nuts}},
	{t("чесночн", "паст"), nil},
	{t("паст", "чили"), nil},
	{t("паст", "карри"), nil},
	{t("паст", "томатн"), nil},
	{t("рисов", "лапш"), nil},
	{t("рисов", "мук"), nil},
	{t("кукурузн", "мук"), nil},
	{t("гречнев", "лапш"), nil},
	{t("картофельн", "мук"), nil},
	{t("миндальн", "мук"), []string{Nuts}},
}

// Normalize folds a text into the form the dictionary works on: lower case,
// «ё» as «е», every run of non-letters and non-digits one space.
func Normalize(s string) string {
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

// partIndex returns the index of the first word the part matches, -1 if none.
func partIndex(words []string, p string) int {
	if exact, ok := strings.CutPrefix(p, "="); ok {
		return slices.Index(words, exact)
	}
	return slices.IndexFunc(words, func(w string) bool { return strings.HasPrefix(w, p) })
}

// termHits returns the indexes of the words matching every part of the term
// (distinct words), or nil when some part is missing.
func termHits(words []string, tm term) []int {
	idx := make([]int, 0, len(tm))
	for _, p := range tm {
		i := -1
		for j, w := range words {
			if slices.Contains(idx, j) {
				continue
			}
			if exact, ok := strings.CutPrefix(p, "="); ok {
				if w == exact {
					i = j
					break
				}
			} else if strings.HasPrefix(w, p) {
				i = j
				break
			}
		}
		if i < 0 {
			return nil
		}
		idx = append(idx, i)
	}
	return idx
}

// FromText returns the allergens (sorted, without repeats) that the words of
// a line point to: a stem of the closed list or a composite product. The line
// may be raw; it is normalized first. «соль, перец по вкусу» gives none.
func FromText(text string) []string {
	words := strings.Fields(Normalize(text))
	if len(words) == 0 {
		return nil
	}
	found := map[string]bool{}
	for _, n := range neutralizers {
		if hits := termHits(words, n.phrase); hits != nil {
			for _, a := range n.adds {
				found[a] = true
			}
			rest := make([]string, 0, len(words))
			for j, w := range words {
				if !slices.Contains(hits, j) {
					rest = append(rest, w)
				}
			}
			words = rest
		}
	}
	for _, r := range rules {
		for _, tm := range r.terms {
			if termHits(words, tm) != nil {
				for _, a := range r.allergens {
					found[a] = true
				}
				break
			}
		}
	}
	out := make([]string, 0, len(found))
	for _, a := range AllergenCodes {
		if found[a] {
			out = append(out, a)
		}
	}
	return out
}

// AllergenLine is one ingredient line of a recipe, as the safety check sees it.
type AllergenLine struct {
	// Raw is the line as stored.
	Raw string
	// Known is true when the line is matched to an approved reference
	// ingredient; Allergens are that ingredient's allergens.
	Known     bool
	Allergens []string
}

// AllergenResult is what the allergen check stores on a recipe.
type AllergenResult struct {
	// Allergens is the union of the matched ingredients' allergens and those
	// found in the text of every line.
	Allergens []string
	// AllMatched is false when any line is unmatched or matched to a draft,
	// or the recipe has no lines: such a recipe is unsafe for anyone with an
	// allergy (DESIGN §4).
	AllMatched bool
}

// Recipe computes the allergen result of one recipe from its lines.
func Recipe(lines []AllergenLine) AllergenResult {
	have := map[string]bool{}
	res := AllergenResult{AllMatched: len(lines) > 0}
	for _, l := range lines {
		if !l.Known {
			res.AllMatched = false
		} else {
			for _, a := range l.Allergens {
				have[a] = true
			}
		}
		for _, a := range FromText(l.Raw) {
			have[a] = true
		}
	}
	res.Allergens = make([]string, 0, len(have))
	for _, a := range AllergenCodes {
		if have[a] {
			res.Allergens = append(res.Allergens, a)
		}
	}
	return res
}

// Unsafe reports whether a recipe with the given result must not be offered
// to a person with the given allergies: it carries one of them, or it has an
// ingredient nobody recognised (DESIGN §4). It is the one check every path
// into the plan uses; an empty allergies list is never unsafe.
func Unsafe(r AllergenResult, allergies []string) bool {
	if len(allergies) == 0 {
		return false
	}
	if !r.AllMatched {
		return true
	}
	return slices.ContainsFunc(allergies, func(a string) bool { return slices.Contains(r.Allergens, a) })
}
