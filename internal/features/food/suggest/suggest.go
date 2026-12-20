package suggest

import (
	"encoding/binary"
	"fmt"
	"hash/fnv"
	"sort"
	"strings"
	"time"
	"unicode"

	"github.com/maksimkurb/cublyverse/internal/searchtext"
)

// Candidate is one recipe the planner may place: the service already applied
// the hard SQL filters (main versions, not hidden, equipment of the space,
// allergens, never-eat ingredients, never-suggest groups), so what is left
// here scores and breaks ties.
type Candidate struct {
	ID       string
	Group    string
	Title    string
	DishType string
	Protein  string
	Cuisine  string
	// Course lists the courses of the recipe.
	Course []string
	// Rubrics is the source rubric chain of the recipe (for povarenok:
	// "Закуски", "Бутерброды", ...). It identifies sandwiches among the
	// snack dish type, which mixes закуски and бутерброды.
	Rubrics []string
	// TotalMin is the cooking time; nil means unknown. It passes any limit
	// except at breakfast, where unknown-time recipes are suggested only
	// when they are favourite or known-liked (see breakfastUnknownOK).
	TotalMin *int
	// RatingBayes is the Bayesian rating (0–5), Views the tie-break.
	RatingBayes float64
	Views       int64
	Labels      []string
	// Fiber is the fiber per portion in grams; nil means unknown. It only
	// scores against a set fiber goal (Input.FiberGoalG).
	Fiber *float64
	// ProteinG is the protein per portion in grams; nil means unknown. It
	// only scores under the protein balance preset (Input.Balance).
	ProteinG *float64
	// Kcal is the energy per portion; nil means unknown. It only scores
	// under the light balance preset (Input.Balance).
	Kcal *float64
	// IngredientIDs are the matched reference ingredients, for the pantry
	// share and the fresh-product boost (computed by the service).
	IngredientIDs []string
	// StarsAvg is the family average (nil when nobody rated).
	StarsAvg *float64
	// Known is +1 for a liked known dish, -1 for an avoided one, else 0.
	Known int
	// Favorite exempts the dish from the repeat window.
	Favorite bool
	// HaveShare is the share of the ingredients at home (0–1).
	HaveShare float64
	// FreshUntil is the earliest best-before day (in the time zone of the
	// space) of a product at home the dish uses that expires in 0–3 days;
	// zero when there is none. Dishes score only on days up to it, so a
	// product "до вт" lands in the plan before Wednesday; an expired one
	// never boosts.
	FreshUntil time.Time
	// DislikeHits counts disliked ingredients of the members in the dish.
	DislikeHits int
	// TagHits counts matches with the reason tags of the members' notes.
	TagHits int
}

// MealDay is one calendar day with the meals planned for it.
type MealDay struct {
	Day   time.Time
	Meals []string
}

// cookMeal is the meal of the cooked dish of a kept leftover.
func (k Kept) cookMeal() string {
	if k.CookMeal != "" {
		return k.CookMeal
	}
	return k.Meal
}

// Kept is a standing plan entry occupying its slot.
type Kept struct {
	Day      time.Time
	Meal     string
	Group    string
	Protein  string
	Status   string
	Leftover bool
	// CookDay is set for leftovers: the day of their cooked dish.
	CookDay time.Time
	// CookMeal is the meal of that cooked dish; empty means the leftover's
	// own meal (the usual cook-ahead).
	CookMeal string
	// RecipeID is set for pinned (agent-accepted) entries: the exact recipe
	// the agent chose for the slot. Empty for ordinary standing entries.
	RecipeID string
	// Pinned marks an agent-accepted assignment (see the agent planner in
	// the food package): the pass emits it verbatim instead of picking, and
	// its dish seeds the weekly balance like a standing cook. Pinned slots
	// are never cook-ahead leftover targets and pinned dishes are never
	// replaced by the fish/legume/soup fixups (they are not cooks).
	Pinned bool
}

// Recent is a planned or cooked entry in the repeat window around the week
// (skipped entries are not passed in).
type Recent struct {
	Group string
	Day   time.Time
}

// Input is everything one planning pass needs.
type Input struct {
	Days []MealDay
	// Today is the date in the time zone of the space: past days are never
	// filled, in any mode.
	Today    time.Time
	Servings int
	// WeekdayMaxMin and WeekendMaxMin are the cooking-time limits of lunch,
	// dinner and snack.
	WeekdayMaxMin int
	WeekendMaxMin int
	// BreakfastMaxMin is the cooking-time limit of breakfasts only; zero
	// means DefaultBreakfastMaxMin.
	BreakfastMaxMin int
	// FiberGoalG is the daily fiber goal in grams this run scores against
	// (the space pref, or the per-run balance override); 0 means no goal:
	// no fiber bonus and breakfasts do not count towards the weekly floury
	// balance.
	FiberGoalG int
	// Balance is the per-run preset of this pass (BalanceFiber,
	// BalanceProtein or BalanceLight; "" is the space default). The fiber
	// preset acts through FiberGoalG; protein and light score the
	// Candidate.ProteinG / Candidate.Kcal values in scoreOne. Unknown
	// values (an unknown preset included) add nothing.
	Balance string
	// CuisinesPrefer and CuisinesAvoid score cuisines up and down.
	CuisinesPrefer []string
	CuisinesAvoid  []string
	Candidates     []Candidate
	Kept           []Kept
	Recent         []Recent
	Seed           int64
	// ReplacePlanned (mode all) makes planned kept entries fillable;
	// otherwise (mode empty) only empty slots are filled.
	ReplacePlanned bool
	// DinnerToLunch makes a freshly cooked dinner leave one portion of
	// leftovers for the lunch of the next day (same week).
	DinnerToLunch bool
}

// Assignment is the decision for one fillable slot: either a recipe (with the
// final servings to write, no post-processing passes) or an empty slot with
// the reason why nothing fit.
type Assignment struct {
	Day      time.Time
	Meal     string
	RecipeID string
	Reasons  []string
	Score    float64
	Cook     bool
	// Leftover marks leftovers of a cooked dish; LeftoverOf is its day.
	Leftover   bool
	LeftoverOf time.Time
	// CookMeal is the meal of the cooked dish of a leftover when it differs
	// from the leftover's own meal (dinner leftovers eaten at lunch); empty
	// means the same meal.
	CookMeal string
	// Servings is the final portions of the written row: a cooked dish keeps
	// the portions of all its days, every other row keeps one day.
	Servings int
}

// CookedMeal is the meal of the dish a leftover comes from: its own meal
// unless the leftover moved to another meal (dinner eaten at lunch).
func (a Assignment) CookedMeal() string {
	if a.CookMeal != "" {
		return a.CookMeal
	}
	return a.Meal
}

// Output is the week the pass produced, in pass order.
type Output struct {
	Slots []Assignment
}

// Alternative is one replacement candidate for a slot.
type Alternative struct {
	Candidate Candidate
	Reasons   []string
	Score     float64
}

// DefaultBreakfastMaxMin is the breakfast cooking-time limit used when the
// input does not carry one.
const DefaultBreakfastMaxMin = 20

// MealDishTypes is the single source of truth mapping a meal to the dish
// types that fit it (DESIGN §4) — the planner, the agent validation and the
// food package (recipe search filter, SQL pool) all read it. Breakfast has
// no выпечка (bake): bread is not a breakfast dish. Lunch and dinner have
// no salads: a meal slot must hold a filling dish (soup, hot dish or stew).
// The snack dish type at breakfast is narrowed to sandwiches by fitsMeal;
// everywhere else it stays the whole «закуски» type.
var MealDishTypes = map[string][]string{
	"breakfast": {"breakfast", "porridge", "snack"},
	"lunch":     {"soup", "stew", "main"},
	"dinner":    {"main", "stew"},
	"snack":     {"snack", "salad", "bake", "dessert", "drink"},
}

// mealDishTypes maps a meal to the dish types that fit it (DESIGN §4).
func mealDishTypes(meal string) []string {
	return MealDishTypes[meal]
}

// breakfastUnknownOK reports whether a recipe with unknown cooking time may
// still be suggested for breakfast: favourites and explicitly liked known
// dishes pass, everything else must demonstrably fit the breakfast limit.
func breakfastUnknownOK(c Candidate) bool {
	return c.Favorite || c.Known > 0
}

// unknownTimeReason explains a breakfast pick whose cooking time is unknown
// (only favourites and known-liked dishes reach it).
func unknownTimeReason(c Candidate) string {
	if c.Favorite {
		return "избранное блюдо без известного времени"
	}
	return "любимое блюдо без известного времени"
}

// withUnknownTimeReason prepends the unknown-time explanation of a breakfast
// pick to its reasons, keeping at most two.
func withUnknownTimeReason(c Candidate, meal string, reasons []string) []string {
	if meal != "breakfast" || c.TotalMin != nil || !breakfastUnknownOK(c) {
		return reasons
	}
	out := append([]string{unknownTimeReason(c)}, reasons...)
	if len(out) > 2 {
		out = out[:2]
	}
	return out
}

// sandwichStems are the title stems of the sandwich words of the title
// dictionary (seed/data/title_words.csv: бутерброд, сэндвич, брускетта,
// канапе all classify as snack). There is no distinct sandwich dish type in
// the taxonomy: snack mixes all закуски with бутерброды, so a snack recipe
// is a breakfast sandwich only when its title or its source rubrics say so.
var sandwichStems = []string{"бутерброд", "сэндвич", "сендвич", "сандвич", "брускетт", "канапе"}

// IsSandwich reports whether a recipe is a sandwich (бутерброд): a sandwich
// word in the title, or the «Бутерброды» rubric of the source.
func IsSandwich(title string, rubrics []string) bool {
	lower := strings.ToLower(title)
	for _, stem := range sandwichStems {
		if strings.Contains(lower, stem) {
			return true
		}
	}
	for _, r := range rubrics {
		if strings.Contains(strings.ToLower(r), "бутерброд") {
			return true
		}
	}
	return false
}

// titleTokens folds a title and splits it into letter tokens (hyphens and
// punctuation separate words), the form every title rule below works on.
func titleTokens(title string) []string {
	return strings.FieldsFunc(searchtext.Fold(title), func(r rune) bool {
		return !unicode.IsLetter(r)
	})
}

// adjectiveTails mirror the adjective endings of the never-eat check in the
// food package (internal/features/food/never.go): a first title word with
// such a tail and a root left is a modifier, so the head word follows it.
var adjectiveTails = []string{
	"ими", "ыми", "его", "ого", "ему", "ому",
	"ее", "ие", "ые", "ое", "ей", "ий", "ый", "ой",
	"ем", "им", "ым", "ом", "их", "ых", "ую", "юю",
	"ая", "яя", "ою", "ею",
}

func isAdjectiveToken(folded string) bool {
	w := []rune(folded)
	for _, e := range adjectiveTails {
		er := []rune(e)
		if len(er) >= len(w) || len(w)-len(er) < 3 {
			continue
		}
		match := true
		for i, r := range er {
			if w[len(w)-len(er)+i] != r {
				match = false
				break
			}
		}
		if match {
			return true
		}
	}
	return false
}

var titlePrepositions = map[string]bool{
	"на": true, "с": true, "со": true, "в": true, "во": true, "к": true,
	"по": true, "под": true, "из": true, "над": true, "для": true, "без": true,
}

// headToken returns the head (dish) word of a title: a leading preposition
// or adjective is skipped, so «Кабачковые оладьи» and «Оладьи на пиве»
// share the head «оладьи», as do «Ленивые вареники» and «Вареники с...».
func headToken(tokens []string) string {
	if len(tokens) == 0 {
		return ""
	}
	if len(tokens) >= 2 && (titlePrepositions[tokens[0]] || isAdjectiveToken(tokens[0])) {
		return tokens[1]
	}
	return tokens[0]
}

// headStem is the snowball stem of the head word (searchtext.StemWord, the
// same stemming as to_tsvector('russian', …) and the known-dish lexemes).
func headStem(title string) string {
	return searchtext.StemWord(headToken(titleTokens(title)))
}

// IsDoughComponent reports whether a recipe is a dough/prep component rather
// than a dish: the head noun of the title is «тесто». The rule is narrow —
// after folding, «тесто» (a token with the «тест» prefix) must be the first
// or second token: «Постное тесто для вареников…», «Заварное тесто на
// пельмени…», «Тонкое тесто для…», «Просто тесто», «Тесто для пиццы…» are
// components, while legit dishes where dough is an ingredient have another
// head word and pass: «Креветки под слоёным тестом», «Жареное куриное филе
// с тестом», «Мясной суп с тестом». The planner and Alternatives never
// suggest components; manual placement in the service is unchanged.
func IsDoughComponent(title string) bool {
	tokens := titleTokens(title)
	for i := 0; i < len(tokens) && i < 2; i++ {
		if strings.HasPrefix(tokens[i], "тест") {
			return true
		}
	}
	return false
}

// genericHeadStems are dish-type words, not dish identities: every «Суп …»
// would otherwise be one family, and two soups a week could never coexist.
// Specific dish words (оладьи, вареники, борщ, сырники) still form families;
// a generic leaf rubric alone («Супы») yields no rubric key either.
var genericHeadStems = map[string]bool{
	"блюд": true, "суп": true, "салат": true, "каш": true,
}

// FamilyKeys returns the weekly family keys of a candidate: the stemmed leaf
// source rubric («r:…», e.g. «Оладьи», «Пельмени, манты, хинкали») and the
// stemmed head title word («h:…», e.g. «оладь»). Both keys are tracked, so
// dishes collide across different rubrics when they share a head word, and
// across different head words when they share the leaf rubric. A generic
// head («блюдо», «суп») carries no dish identity and yields no head key.
func FamilyKeys(c Candidate) []string {
	var out []string
	if n := len(c.Rubrics); n > 0 {
		tokens := titleTokens(c.Rubrics[n-1])
		stems := make([]string, 0, len(tokens))
		generic := true
		for _, t := range tokens {
			s := searchtext.StemWord(t)
			if s == "" {
				continue
			}
			stems = append(stems, s)
			if !genericHeadStems[s] {
				generic = false
			}
		}
		if len(stems) > 0 && !generic {
			out = append(out, "r:"+strings.Join(stems, " "))
		}
	}
	if s := headStem(c.Title); s != "" && !genericHeadStems[s] {
		out = append(out, "h:"+s)
	}
	return out
}

// flourStems are the stems of the floury dish words: пельмени, вареники,
// манты, хинкали, паста, лапша.
var flourStems = map[string]bool{
	"пельмен": true, "вареник": true, "мант": true,
	"хинкал": true, "паст": true, "лапш": true,
}

// IsFloury reports whether a candidate is a floury (мучное) dish for the
// lunch+dinner balance. Rubric-primary: a «Мучные блюда» rubric anywhere in
// the chain, or a floury word among the leaf rubric stems. Title fallback,
// narrow: the head word itself is a floury dish word (so «Суп с лапшой»,
// whose head is «суп», is a soup, not floury).
func IsFloury(c Candidate) bool {
	for _, r := range c.Rubrics {
		if strings.Contains(searchtext.Fold(r), "мучные блюда") {
			return true
		}
	}
	if n := len(c.Rubrics); n > 0 {
		for _, t := range titleTokens(c.Rubrics[n-1]) {
			if flourStems[searchtext.StemWord(t)] {
				return true
			}
		}
	}
	return flourStems[headStem(c.Title)]
}

// FitsMeal reports whether the dish type of a candidate fits the meal
// (DESIGN §4 pools; breakfast snack narrowed to sandwiches). Exported for
// the agent planner validation, which must apply the same pools.
func FitsMeal(c Candidate, meal string) bool {
	types := map[string]bool{}
	for _, t := range mealDishTypes(meal) {
		types[t] = true
	}
	return fitsMeal(c, meal, types)
}

// RankCandidates ranks a pool for agent batches: candidates fitting any of
// the meals (dough components, taken groups and repeats in the window
// excluded; favourites exempt), best deterministic score first, ties by
// smaller id. limit is the widest slot limit of the meals (per-slot limits
// are re-checked by the caller). No week state: the caller validates the
// weekly caps per assignment.
func RankCandidates(cands []Candidate, day time.Time, meals []string, limit int, recent []Recent, taken map[string]bool, preferList, avoidList []string, fiberGoal int, balance string, seed int64) []Candidate {
	prefer := map[string]bool{}
	for _, c := range preferList {
		prefer[c] = true
	}
	avoid := map[string]bool{}
	for _, c := range avoidList {
		avoid[c] = true
	}
	type scored struct {
		c     Candidate
		score float64
	}
	var out []scored
	for _, c := range cands {
		if IsDoughComponent(c.Title) {
			continue
		}
		fits := false
		onlyBreakfast := len(meals) > 0
		for _, m := range meals {
			if FitsMeal(c, m) {
				fits = true
				if m != "breakfast" {
					onlyBreakfast = false
				}
			}
		}
		if !fits {
			continue
		}
		if onlyBreakfast && c.TotalMin == nil && !breakfastUnknownOK(c) {
			continue
		}
		if c.TotalMin != nil && limit > 0 && *c.TotalMin > limit {
			continue
		}
		if !c.Favorite {
			if taken[c.Group] {
				continue
			}
			hit := false
			for _, r := range recent {
				if r.Group != c.Group {
					continue
				}
				d := r.Day.Sub(day)
				if d < 0 {
					d = -d
				}
				if d <= time.Duration(RepeatDays)*24*time.Hour {
					hit = true
					break
				}
			}
			if hit {
				continue
			}
		}
		score, _ := scoreOne(c, day, prefer, avoid, fiberGoal, balance, seed)
		out = append(out, scored{c: c, score: score})
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].score != out[j].score {
			return out[i].score > out[j].score
		}
		return out[i].c.ID < out[j].c.ID
	})
	res := make([]Candidate, 0, len(out))
	for _, s := range out {
		res = append(res, s.c)
	}
	return res
}

// fitsMeal reports whether the dish type of a candidate fits the meal.
// At breakfast the snack type is narrowed to sandwiches only.
func fitsMeal(c Candidate, meal string, types map[string]bool) bool {
	if !types[c.DishType] {
		return false
	}
	if meal == "breakfast" && c.DishType == "snack" {
		return IsSandwich(c.Title, c.Rubrics)
	}
	return true
}

// seedShift is the deterministic jitter of one candidate for one seed, in
// [-SeedJitter, +SeedJitter]. The same seed gives the same week; another seed
// gives another one.
func seedShift(seed int64, id string) float64 {
	h := fnv.New64a()
	var b [8]byte
	binary.LittleEndian.PutUint64(b[:], uint64(seed))
	_, _ = h.Write(b[:])
	_, _ = h.Write([]byte{0})
	_, _ = h.Write([]byte(id))
	const max = float64(^uint64(0))
	return float64(h.Sum64())/max*2*SeedJitter - SeedJitter
}

// contrib is one scored feature with the screen reason it maps to.
type contrib struct {
	points float64
	reason string
}

// clamp01 bounds v to [0, 1]: the saturating share of a balance preset.
func clamp01(v float64) float64 {
	if v < 0 {
		return 0
	}
	if v > 1 {
		return 1
	}
	return v
}

// scoreOne scores a candidate for a slot and reports the breakdown, best
// first. Time and repeat exclusions are applied by the caller per stage;
// the protein chain is a filter, not points. The fresh-product boost applies
// only up to its best-before day.
func scoreOne(c Candidate, day time.Time, prefer, avoid map[string]bool, fiberGoal int, balance string, seed int64) (float64, []contrib) {
	var out []contrib
	total := WeightRating * c.RatingBayes
	out = append(out, contrib{points: WeightRating * c.RatingBayes, reason: fmt.Sprintf("рейтинг ★%.1f", c.RatingBayes)})
	if c.StarsAvg != nil {
		d := *c.StarsAvg - 3
		total += d
		out = append(out, contrib{points: d, reason: fmt.Sprintf("оценка семьи ★%.1f", *c.StarsAvg)})
	}
	switch {
	case c.Known > 0:
		total += KnownLikedBonus
		out = append(out, contrib{points: KnownLikedBonus, reason: "любимое блюдо"})
	case c.Known < 0:
		total += KnownAvoidPenalty
		out = append(out, contrib{points: KnownAvoidPenalty, reason: "нелюбимое блюдо"})
	}
	if c.Cuisine != NeutralCuisine {
		switch {
		case prefer[c.Cuisine]:
			total += CuisinePreferBonus
			out = append(out, contrib{points: CuisinePreferBonus, reason: "любимая кухня"})
		case avoid[c.Cuisine]:
			total += CuisineAvoidPenalty
			out = append(out, contrib{points: CuisineAvoidPenalty, reason: "нелюбимая кухня"})
		}
	}
	for _, l := range c.Labels {
		switch l {
		case "fiber_high":
			total += LabelBonus
			out = append(out, contrib{points: LabelBonus, reason: "много клетчатки"})
		case "low_fat":
			total += LabelBonus
			out = append(out, contrib{points: LabelBonus, reason: "нежирное"})
		}
	}
	// Fiber goal (DESIGN §4): with a goal set, known fiber earns a bonus
	// proportional to its share of the goal; unknown fiber earns nothing
	// and is not punished.
	if fiberGoal > 0 && c.Fiber != nil {
		ratio := clamp01(*c.Fiber / float64(fiberGoal))
		if d := FiberGoalWeight * ratio; d > 0 {
			total += d
			out = append(out, contrib{points: d, reason: fmt.Sprintf("клетчатка %g г", *c.Fiber)})
		}
	}
	// Balance presets (DESIGN §4): protein saturates at ProteinGoalG, light
	// penalises kcal above LightKcalFreeG up to LightKcalFullG. Unknown
	// values earn and lose nothing.
	if balance == BalanceProtein && c.ProteinG != nil {
		ratio := clamp01(*c.ProteinG / ProteinGoalG)
		if d := ProteinGoalWeight * ratio; d > 0 {
			total += d
			out = append(out, contrib{points: d, reason: fmt.Sprintf("белок %g г", *c.ProteinG)})
		}
	}
	if balance == BalanceLight && c.Kcal != nil {
		ratio := clamp01((*c.Kcal - LightKcalFreeG) / (LightKcalFullG - LightKcalFreeG))
		if d := -LightKcalWeight * ratio; d < 0 {
			total += d
			out = append(out, contrib{points: d, reason: "калорийно"})
		}
	}
	if c.HaveShare > 0 {
		d := HaveShareWeight * c.HaveShare
		total += d
		if c.HaveShare >= 0.5 {
			out = append(out, contrib{points: d, reason: "продукты есть дома"})
		}
	}
	if !c.FreshUntil.IsZero() && !day.After(c.FreshUntil) {
		total += FreshBonus
		out = append(out, contrib{points: FreshBonus, reason: "пора использовать скоропортящиеся продукты"})
	}
	if c.DislikeHits > 0 {
		d := DislikePenalty * float64(c.DislikeHits)
		total += d
		out = append(out, contrib{points: d, reason: "есть нелюбимые продукты"})
	}
	if c.TagHits > 0 {
		d := TagPenalty * float64(c.TagHits)
		total += d
		out = append(out, contrib{points: d, reason: "раньше не подошло"})
	}
	shift := seedShift(seed, c.ID)
	total += shift
	sort.Slice(out, func(i, j int) bool { return out[i].points > out[j].points })
	return total, out
}

// reasonsOf keeps the top one or two positive contributors as the screen
// explanation. A dish chosen on bare rating still names it.
func reasonsOf(all []contrib) []string {
	var out []string
	for _, c := range all {
		if c.points <= 0 || strings.HasPrefix(c.reason, "рейтинг ") {
			continue
		}
		out = append(out, c.reason)
		if len(out) == 2 {
			return out
		}
	}
	for _, c := range all {
		if strings.HasPrefix(c.reason, "рейтинг ") {
			out = append([]string{c.reason}, out...)
			break
		}
	}
	if len(out) > 2 {
		out = out[:2]
	}
	if len(out) == 0 {
		out = []string{"лучший вариант из подходящих"}
	}
	return out
}

// mealCategory groups meals for the weekly family tracking: breakfasts are
// tracked among themselves, lunch and dinner share one family pool (a
// вареники lunch blocks a вареники dinner in the primary stage), and other
// meals keep their own pool.
func mealCategory(meal string) string {
	switch meal {
	case "breakfast":
		return "breakfast"
	case "lunch", "dinner":
		return "main"
	default:
		return meal
	}
}

// weekState is the weekly balance Plan tracks while filling slots: counts of
// distinct assigned (and kept standing cook) dishes per family key and meal
// category, floury lunch+dinner mains, and distinct lunch soups. Leftovers
// of a cook do not count again — the cook dish was already counted once.
// A nil state (Alternatives, the protein fixup pool) applies no caps or
// penalties; a zero cap means unlimited.
type weekState struct {
	families    map[string]map[string]int
	floury      int
	soupLunches int
	// countBreakfastFloury extends the floury balance to breakfasts: set
	// only when a fiber goal is in effect for the run. Without a goal the
	// floury count stays lunch+dinner mains, as before; with one, a
	// floury breakfast (оладьи) also pushes later floury dishes down via
	// the flour penalty, while the flour caps themselves stay unchanged
	// (they still only gate lunch+dinner).
	countBreakfastFloury bool
}

func newWeekState(fiberGoal int) *weekState {
	return &weekState{families: map[string]map[string]int{}, countBreakfastFloury: fiberGoal > 0}
}

// flouryCounts reports whether a floury dish of meal counts towards the
// weekly floury balance.
func (s *weekState) flouryCounts(meal string) bool {
	return meal == "lunch" || meal == "dinner" || (s.countBreakfastFloury && meal == "breakfast")
}

func (s *weekState) add(c Candidate, meal string) {
	cat := mealCategory(meal)
	if s.families[cat] == nil {
		s.families[cat] = map[string]int{}
	}
	for _, k := range FamilyKeys(c) {
		s.families[cat][k]++
	}
	if s.flouryCounts(meal) {
		if IsFloury(c) {
			s.floury++
		}
	}
	if meal == "lunch" && c.DishType == "soup" {
		s.soupLunches++
	}
}

func (s *weekState) remove(c Candidate, meal string) {
	cat := mealCategory(meal)
	for _, k := range FamilyKeys(c) {
		if s.families[cat][k] > 0 {
			s.families[cat][k]--
		}
	}
	if s.flouryCounts(meal) {
		if IsFloury(c) && s.floury > 0 {
			s.floury--
		}
	}
	if meal == "lunch" && c.DishType == "soup" && s.soupLunches > 0 {
		s.soupLunches--
	}
}

// familyCount is the highest count over the candidate's family keys in its
// meal category: the rubric and head keys of one previous dish both count
// that dish, so the maximum (not the sum) measures same-family repeats.
func (s *weekState) familyCount(c Candidate, meal string) int {
	best := 0
	for _, k := range FamilyKeys(c) {
		if n := s.families[mealCategory(meal)][k]; n > best {
			best = n
		}
	}
	return best
}

// rankStage returns the candidates of one meal slot for one stage, best
// first. It excludes the wrong dish types, dishes over the time limit,
// repeats in the window (favourites and already exempt), taken groups and
// the protein of the previous slot; ties break by smaller id. Dough
// components are never ranked. With a week state, non-favourite candidates
// also respect the stage family/flour caps and take the family, flour and
// lunch-soup adjustments; favourites are exempt from caps and penalties,
// exactly as they are from the repeat window (DESIGN §4).
func rankStage(cands []Candidate, day time.Time, meal string, limit, window int, excludeProtein string, recent []Recent, taken, assigned map[string]bool, prefer, avoid map[string]bool, fiberGoal int, balance string, seed int64, state *weekState, familyCap, flourCap int) []ranked {
	types := map[string]bool{}
	for _, t := range mealDishTypes(meal) {
		types[t] = true
	}
	var out []ranked
	for _, c := range cands {
		if IsDoughComponent(c.Title) {
			continue
		}
		if !fitsMeal(c, meal, types) {
			continue
		}
		// Unknown cooking time passes any limit except at breakfast: a
		// breakfast must demonstrably fit into the breakfast limit, unless
		// the recipe is a favourite or a known-liked dish.
		if meal == "breakfast" && c.TotalMin == nil && !breakfastUnknownOK(c) {
			continue
		}
		if c.TotalMin != nil && *c.TotalMin > limit {
			continue
		}
		if c.Protein != NoProtein && c.Protein != "" && c.Protein == excludeProtein {
			continue
		}
		if !c.Favorite {
			if taken[c.Group] || assigned[c.Group] {
				continue
			}
			hit := false
			for _, r := range recent {
				if r.Group != c.Group {
					continue
				}
				d := r.Day.Sub(day)
				if d < 0 {
					d = -d
				}
				if d <= time.Duration(window)*24*time.Hour {
					hit = true
					break
				}
			}
			if hit {
				continue
			}
		}
		isMainMeal := meal == "lunch" || meal == "dinner"
		if state != nil && !c.Favorite {
			if familyCap > 0 && state.familyCount(c, meal) >= familyCap {
				continue
			}
			if isMainMeal && flourCap > 0 && state.floury >= flourCap && IsFloury(c) {
				continue
			}
		}
		score, breakdown := scoreOne(c, day, prefer, avoid, fiberGoal, balance, seed)
		if state != nil {
			// Weekly adjustments: they steer below the stage caps but do
			// not restrict favourites. The soup bonus applies to every
			// lunch soup while the week still lacks lunch soups.
			if meal == "lunch" && c.DishType == "soup" && state.soupLunches < MinLunchSoups {
				score += SoupBonus
				breakdown = append(breakdown, contrib{points: SoupBonus, reason: "суп на обед"})
			}
			if !c.Favorite {
				if n := state.familyCount(c, meal); n > 0 {
					d := FamilyPenalty * float64(n)
					score += d
					breakdown = append(breakdown, contrib{points: d, reason: "похожее блюдо уже на неделе"})
				}
				if (isMainMeal || (state.countBreakfastFloury && meal == "breakfast")) && state.floury > 0 && IsFloury(c) {
					d := FlourPenalty * float64(state.floury)
					score += d
					breakdown = append(breakdown, contrib{points: d, reason: "много мучного"})
				}
			}
			sort.Slice(breakdown, func(i, j int) bool { return breakdown[i].points > breakdown[j].points })
		}
		out = append(out, ranked{cand: c, score: score, breakdown: breakdown})
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].score != out[j].score {
			return out[i].score > out[j].score
		}
		return out[i].cand.ID < out[j].cand.ID
	})
	return out
}

// ranked is a candidate with its score for one slot.
type ranked struct {
	cand      Candidate
	score     float64
	breakdown []contrib
}

// dayLimit is the cooking-time limit of a day: weekends use the weekend list.
func dayLimit(day time.Time, weekday, weekend int) int {
	if day.Weekday() == time.Saturday || day.Weekday() == time.Sunday {
		return weekend
	}
	return weekday
}

// slotLimit is the cooking-time limit of one slot: breakfasts always use the
// breakfast limit (weekday and weekend alike), other meals the day limit.
func slotLimit(day time.Time, meal string, in Input) int {
	if meal == "breakfast" {
		if in.BreakfastMaxMin > 0 {
			return in.BreakfastMaxMin
		}
		return DefaultBreakfastMaxMin
	}
	return dayLimit(day, in.WeekdayMaxMin, in.WeekendMaxMin)
}

// relaxed widens the limit by TimeRelaxNum/TimeRelaxDen (45 becomes 67).
func relaxed(limit int) int { return limit * TimeRelaxNum / TimeRelaxDen }

// daysBetween reports whole calendar days from a to b.
func daysBetween(a, b time.Time) int {
	ay, am, ad := a.Date()
	by, bm, bd := b.Date()
	return int(time.Date(by, bm, bd, 0, 0, 0, 0, time.UTC).Sub(time.Date(ay, am, ad, 0, 0, 0, 0, time.UTC)).Hours() / 24)
}

// leftoverTargets returns up to n days after day for the leftovers of the
// same meal, oldest first: fillable days only, never crossing into the next
// week (the walk stops at Monday).
func leftoverTargets(day time.Time, n int, fillable func(time.Time) bool) []time.Time {
	var out []time.Time
	for d := 1; len(out) < n; d++ {
		cand := day.AddDate(0, 0, d)
		if cand.Weekday() == time.Monday {
			break
		}
		if fillable(cand) {
			out = append(out, cand)
		}
	}
	return out
}

// slotKey identifies a slot of the week.
type slotKey struct {
	day  time.Time
	meal string
}

// cookRef is a new plain lunch or dinner cook the fish-and-legume fixup may
// replace: cooks with leftovers are never replaced.
type cookRef struct {
	idx   int
	day   time.Time
	meal  string
	score float64
}

// Plan fills the week greedily: days in order, meals in order, the best
// candidate of every fillable slot. Past days never change; cooked and
// skipped entries are never touched; leftovers are only placed by the
// cook-ahead below.
func Plan(in Input) Output {
	prefer := map[string]bool{}
	for _, c := range in.CuisinesPrefer {
		prefer[c] = true
	}
	avoid := map[string]bool{}
	for _, c := range in.CuisinesAvoid {
		avoid[c] = true
	}
	keptBy := map[slotKey]Kept{}
	for _, k := range in.Kept {
		keptBy[slotKey{day: k.Day, meal: k.Meal}] = k
	}
	// scheduled is every slot the week's schedule asks for; nothing may be
	// placed outside it (cook-ahead leftovers probe future days through
	// fillMemo, which alone would call an unscheduled empty slot fillable).
	scheduled := map[slotKey]bool{}
	for _, d := range in.Days {
		for _, m := range d.Meals {
			scheduled[slotKey{day: d.Day, meal: m}] = true
		}
	}
	fillable := map[slotKey]bool{}
	var fillMemo func(k slotKey) bool
	fillMemo = func(k slotKey) bool {
		if v, ok := fillable[k]; ok {
			return v
		}
		v := fillableUncached(in, keptBy, k, fillMemo)
		fillable[k] = v
		return v
	}
	for _, d := range in.Days {
		for _, m := range d.Meals {
			_ = fillMemo(slotKey{day: d.Day, meal: m})
		}
	}

	// Weekly balance state, seeded with the standing cook dishes that stay
	// (mode empty, cooked/skipped, past days); fillable kept dishes vacate
	// their slot and do not count. Kept leftovers add nothing — their cook
	// was counted. A kept dish absent from the candidate pool (Kept carries
	// no title or rubrics) cannot contribute family/flour/soup counts.
	state := newWeekState(in.FiberGoalG)
	candByID := map[string]Candidate{}
	candByGroup := map[string]Candidate{}
	for _, c := range in.Candidates {
		candByID[c.ID] = c
		if _, ok := candByGroup[c.Group]; !ok && c.Group != "" {
			candByGroup[c.Group] = c
		}
	}
	pinnedSlots := map[slotKey]bool{}
	for _, k := range in.Kept {
		if k.Pinned {
			pinnedSlots[slotKey{day: k.Day, meal: k.Meal}] = true
		}
	}
	for _, k := range in.Kept {
		slot := slotKey{day: k.Day, meal: k.Meal}
		// A pinned entry supersedes the standing entry of its slot: only the
		// pinned dish seeds the balance, not the dish it replaces.
		if !k.Pinned && pinnedSlots[slot] {
			continue
		}
		if k.Leftover || fillMemo(slot) {
			continue
		}
		// Pinned entries seed from their exact recipe; ordinary kept dishes
		// seed from the first candidate of their group (Kept carries no
		// title or rubrics of its own).
		if c, ok := candByID[k.RecipeID]; k.RecipeID != "" && ok {
			state.add(c, k.Meal)
		} else if c, ok := candByGroup[k.Group]; ok {
			state.add(c, k.Meal)
		}
	}

	var out Output
	assigned := map[string]bool{}
	consumed := map[slotKey]bool{}
	consumedProtein := map[slotKey]string{}
	lastProtein := ""
	// weekProteins counts the final week for the fish-and-legume fixup.
	weekProteins := map[string]int{}
	var cooks []cookRef

	for _, d := range in.Days {
		for _, m := range d.Meals {
			k := slotKey{day: d.Day, meal: m}
			kept, hasKept := keptBy[k]
			if consumed[k] {
				// A leftover placed by this pass: its protein counts
				// and the chain runs through it.
				lastProtein = consumedProtein[k]
				weekProteins[lastProtein]++
				continue
			}
			if hasKept && kept.Pinned && kept.RecipeID != "" {
				// An agent-accepted assignment: emit it verbatim. Its dish
				// already seeded the week state above, so it is not added
				// again, and it never becomes a cook-ahead or fixup cook.
				a := Assignment{
					Day: d.Day, Meal: m, RecipeID: kept.RecipeID,
					Reasons:  []string{"ИИ-планировщик"},
					Servings: in.Servings,
				}
				if c, ok := candByID[kept.RecipeID]; ok {
					score, breakdown := scoreOne(c, d.Day, prefer, avoid, in.FiberGoalG, in.Balance, in.Seed)
					a.Score = score
					if reasons := reasonsOf(breakdown); len(reasons) > 0 {
						a.Reasons = append(a.Reasons, reasons[0])
					}
					assigned[c.Group] = true
					lastProtein = c.Protein
				} else {
					assigned[kept.Group] = true
					lastProtein = kept.Protein
				}
				weekProteins[lastProtein]++
				out.Slots = append(out.Slots, a)
				continue
			}
			if !fillMemo(k) {
				if hasKept && kept.Protein != "" {
					lastProtein = kept.Protein
					weekProteins[kept.Protein]++
				} else {
					lastProtein = ""
				}
				continue
			}
			a := pick(in, d.Day, m, lastProtein, assigned, prefer, avoid, state)
			a.Servings = in.Servings
			if a.RecipeID == "" {
				lastProtein = ""
				out.Slots = append(out.Slots, a)
				continue
			}
			// Count the new cook dish once; its leftovers (placed below)
			// do not recount the family/flour/soup balance.
			if c, ok := candByID[a.RecipeID]; ok {
				state.add(c, m)
			}
			assigned[groupOf(in.Candidates, a.RecipeID)] = true
			protein := proteinOf(in.Candidates, a.RecipeID)
			lastProtein = protein
			weekProteins[protein]++
			if m == CookMeal && isCookAheadDish(dishOf(in.Candidates, a.RecipeID)) {
				targets := leftoverTargets(d.Day, MaxLeftovers, func(t time.Time) bool {
					k := slotKey{day: t, meal: m}
					return scheduled[k] && fillMemo(k) && !consumed[k]
				})
				if len(targets) > 0 {
					a.Cook = true
					a.Servings = in.Servings * (1 + len(targets))
					for _, t := range targets {
						ck := slotKey{day: t, meal: m}
						consumed[ck] = true
						consumedProtein[ck] = protein
						out.Slots = append(out.Slots, Assignment{
							Day: t, Meal: m, RecipeID: a.RecipeID,
							Reasons: []string{"остатки с " + d.Day.Format("02.01")},
							Score:   a.Score, Leftover: true, LeftoverOf: d.Day,
							Servings: in.Servings,
						})
					}
				}
			}
			if in.DinnerToLunch && m == DinnerMeal && !a.Cook {
				next := d.Day.AddDate(0, 0, 1)
				lk := slotKey{day: next, meal: CookMeal}
				if next.Weekday() != time.Monday && scheduled[lk] && fillMemo(lk) && !consumed[lk] {
					a.Cook = true
					a.Servings = in.Servings * 2
					consumed[lk] = true
					consumedProtein[lk] = protein
					out.Slots = append(out.Slots, Assignment{
						Day: next, Meal: CookMeal, CookMeal: m, RecipeID: a.RecipeID,
						Reasons: []string{"остатки с ужина " + d.Day.Format("02.01")},
						Score:   a.Score, Leftover: true, LeftoverOf: d.Day,
						Servings: in.Servings,
					})
				}
			}
			if !a.Cook && (m == "lunch" || m == "dinner") {
				cooks = append(cooks, cookRef{idx: len(out.Slots), day: d.Day, meal: m, score: a.Score})
			}
			out.Slots = append(out.Slots, a)
		}
	}

	fixProtein(&out, &cooks, in, prefer, avoid, assigned, "fish", state)
	fixProtein(&out, &cooks, in, prefer, avoid, assigned, "legume", state)
	fixSoup(&out, &cooks, in, prefer, avoid, assigned, state)
	return out
}

// fillableUncached reports whether the slot may be (re)filled by this pass:
// future days only, empty or (mode all) planned, and a leftover only when its
// cooked dish is filled too.
func fillableUncached(in Input, keptBy map[slotKey]Kept, k slotKey, fillMemo func(slotKey) bool) bool {
	if daysBetween(in.Today, k.day) < 0 {
		return false
	}
	kept, ok := keptBy[k]
	if !ok {
		return true
	}
	if kept.Pinned {
		return false
	}
	if kept.Status != "planned" || !in.ReplacePlanned {
		return false
	}
	if !kept.Leftover {
		return true
	}
	return fillMemo(slotKey{day: kept.CookDay, meal: kept.cookMeal()})
}

// pick chooses the dish of one slot through the fallback chain: the repeat
// window of RepeatDays, then RepeatDaysFallback, then the widened time
// limit. The weekly family and flour caps relax along the same chain:
// primary stage family 1 / flour 2, fallback family 2 / flour 3, widened
// time flour unlimited, and the last stage family unlimited too, so a slot
// still fills from a one-family pool. Every stage first tries without the
// protein of the previous slot, then with it; an empty pool leaves the slot
// empty with the reason.
func pick(in Input, day time.Time, meal, excludeProtein string, assigned map[string]bool, prefer, avoid map[string]bool, state *weekState) Assignment {
	limit := slotLimit(day, meal, in)
	// The breakfast limit never relaxes: the widened stage keeps it, so a
	// breakfast demonstrably cooks within BreakfastMaxMin (favourites and
	// known-liked dishes with unknown time are the only exception, and
	// never widen the limit for a dish with a known time).
	widened := relaxed(limit)
	if meal == "breakfast" {
		widened = limit
	}
	excludes := []string{excludeProtein}
	if excludeProtein != "" && excludeProtein != NoProtein {
		excludes = append(excludes, "")
	}
	for _, st := range []struct {
		repeat, limit     int
		familyCap, flourC int
	}{
		{RepeatDays, limit, FamilyCapPrimary, FlourCapPrimary},
		{RepeatDaysFallback, limit, FamilyCapFallback, FlourCapFallback},
		{RepeatDaysFallback, widened, FamilyCapFallback, 0},
		{RepeatDaysFallback, widened, 0, 0},
	} {
		for _, excl := range excludes {
			best := rankStage(in.Candidates, day, meal, st.limit, st.repeat, excl, in.Recent, takenGroups(in.Kept), assigned, prefer, avoid, in.FiberGoalG, in.Balance, in.Seed, state, st.familyCap, st.flourC)
			if len(best) == 0 {
				continue
			}
			return Assignment{
				Day: day, Meal: meal, RecipeID: best[0].cand.ID,
				Reasons: withUnknownTimeReason(best[0].cand, meal, reasonsOf(best[0].breakdown)), Score: best[0].score,
			}
		}
	}
	// The pool is empty even in the narrowed window with the widened limit.
	reason := "нет подходящего блюда: все варианты повторяются или дольше лимита времени"
	return Assignment{Day: day, Meal: meal, Reasons: []string{reason}}
}

// takenGroups lists the groups occupying the week (any status): the planner
// never places a second copy of a standing dish.
func takenGroups(kept []Kept) map[string]bool {
	out := map[string]bool{}
	for _, k := range kept {
		if k.Group != "" {
			out[k.Group] = true
		}
	}
	return out
}

func groupOf(cands []Candidate, id string) string {
	for _, c := range cands {
		if c.ID == id {
			return c.Group
		}
	}
	return id
}

func proteinOf(cands []Candidate, id string) string {
	for _, c := range cands {
		if c.ID == id {
			return c.Protein
		}
	}
	return ""
}

func dishOf(cands []Candidate, id string) string {
	for _, c := range cands {
		if c.ID == id {
			return c.DishType
		}
	}
	return ""
}

// fixProtein keeps the fish-and-legume promise (DESIGN §4): after the pass,
// when the week has no fish (then no legumes), the cook with the lowest score
// among the new plain lunch and dinner cooks becomes the best candidate of
// its slot with the needed protein. Kept dishes count for the check but are
// never replaced; without a candidate the rule is skipped.
func fixProtein(out *Output, cooks *[]cookRef, in Input, prefer, avoid map[string]bool, assigned map[string]bool, protein string, state *weekState) {
	for _, p := range weekProteinList(out, in) {
		if p == protein {
			return
		}
	}
	if len(*cooks) == 0 {
		return
	}
	best := 0
	for i := range *cooks {
		if (*cooks)[i].score < (*cooks)[best].score {
			best = i
		}
	}
	ref := (*cooks)[best]
	limit := relaxed(dayLimit(ref.day, in.WeekdayMaxMin, in.WeekendMaxMin))
	cands := make([]Candidate, 0, len(in.Candidates))
	for _, c := range in.Candidates {
		if c.Protein == protein {
			cands = append(cands, c)
		}
	}
	// The fixup ranks with unlimited caps (it must find its protein), but
	// the weekly penalties and the soup bonus still steer the choice.
	ranked := rankStage(cands, ref.day, ref.meal, limit, RepeatDaysFallback, "", in.Recent, takenGroups(in.Kept), assigned, prefer, avoid, in.FiberGoalG, in.Balance, in.Seed, state, 0, 0)
	if len(ranked) == 0 {
		return
	}
	top := ranked[0]
	a := &out.Slots[ref.idx]
	if state != nil {
		for _, c := range in.Candidates {
			if c.ID == a.RecipeID {
				state.remove(c, ref.meal)
			}
		}
		state.add(top.cand, ref.meal)
	}
	delete(assigned, groupOf(in.Candidates, a.RecipeID))
	assigned[top.cand.Group] = true
	a.RecipeID = top.cand.ID
	a.Score = top.score
	a.Reasons = append([]string{proteinReason(protein)}, reasonsOf(top.breakdown)...)
	if len(a.Reasons) > 2 {
		a.Reasons = a.Reasons[:2]
	}
}

// fixSoup guarantees the lunch soups the in-loop bonus steers towards: while
// the week has fewer than MinLunchSoups distinct lunch soups, the lowest-score
// plain lunch cook becomes the best soup candidate of its slot. Plain means
// a new non-cook lunch assignment that is neither a favourite nor a
// known-liked dish, and not the week's fish/legume dish just fixed above —
// strong user signals are never overridden. Without an eligible cook or a
// soup candidate the rule is skipped.
func fixSoup(out *Output, cooks *[]cookRef, in Input, prefer, avoid map[string]bool, assigned map[string]bool, state *weekState) {
	if state == nil {
		return
	}
	byID := map[string]Candidate{}
	for _, c := range in.Candidates {
		byID[c.ID] = c
	}
	for state.soupLunches < MinLunchSoups {
		best := -1
		for i, ref := range *cooks {
			if ref.meal != "lunch" {
				continue
			}
			c, ok := byID[out.Slots[ref.idx].RecipeID]
			if !ok || c.Favorite || c.Known > 0 || c.DishType == "soup" {
				continue
			}
			if c.Protein == "fish" || c.Protein == "legume" {
				continue
			}
			if best == -1 || ref.score < (*cooks)[best].score {
				best = i
			}
		}
		if best == -1 {
			return
		}
		ref := (*cooks)[best]
		limit := relaxed(dayLimit(ref.day, in.WeekdayMaxMin, in.WeekendMaxMin))
		cands := make([]Candidate, 0, len(in.Candidates))
		for _, c := range in.Candidates {
			if c.DishType == "soup" {
				cands = append(cands, c)
			}
		}
		ranked := rankStage(cands, ref.day, ref.meal, limit, RepeatDaysFallback, "", in.Recent, takenGroups(in.Kept), assigned, prefer, avoid, in.FiberGoalG, in.Balance, in.Seed, state, 0, 0)
		if len(ranked) == 0 {
			return
		}
		top := ranked[0]
		a := &out.Slots[ref.idx]
		if old, ok := byID[a.RecipeID]; ok {
			state.remove(old, ref.meal)
		}
		state.add(top.cand, ref.meal)
		delete(assigned, groupOf(in.Candidates, a.RecipeID))
		assigned[top.cand.Group] = true
		a.RecipeID = top.cand.ID
		a.Score = top.score
		(*cooks)[best].score = top.score
		a.Reasons = append([]string{"суп на обед"}, reasonsOf(top.breakdown)...)
		if len(a.Reasons) > 2 {
			a.Reasons = a.Reasons[:2]
		}
	}
}

func proteinReason(protein string) string {
	switch protein {
	case "fish":
		return "рыба раз в неделю"
	case "legume":
		return "бобовые раз в неделю"
	}
	return protein + " раз в неделю"
}

// weekProteinList lists the proteins of the final week: kept entries and the
// new assignments (leftovers share their cook's protein through the recipe).
func weekProteinList(out *Output, in Input) []string {
	byID := map[string]string{}
	for _, c := range in.Candidates {
		byID[c.ID] = c.Protein
	}
	seen := map[string]bool{}
	var proteins []string
	keptBy := map[slotKey]Kept{}
	for _, k := range in.Kept {
		keptBy[slotKey{day: k.Day, meal: k.Meal}] = k
	}
	for _, s := range out.Slots {
		var p string
		if s.RecipeID != "" {
			p = byID[s.RecipeID]
		} else if k, ok := keptBy[slotKey{day: s.Day, meal: s.Meal}]; ok {
			p = k.Protein
		}
		if p != "" && !seen[p] {
			seen[p] = true
			proteins = append(proteins, p)
		}
	}
	// Kept slots the pass did not visit (past days, cooked, skipped) still
	// feed the family: their proteins count for the fish promise.
	for _, k := range in.Kept {
		if k.Protein != "" && !seen[k.Protein] {
			seen[k.Protein] = true
			proteins = append(proteins, k.Protein)
		}
	}
	return proteins
}

// Alternatives ranks the replacements of one slot: the same filters as the
// pass, without the fallback chain at first, the standing dish excluded, the
// best three with different proteins when possible.
func Alternatives(cands []Candidate, day time.Time, meal string, limit int, recent []Recent, taken map[string]bool, excludeGroup string, preferList, avoidList []string, fiberGoal int, balance string, seed int64) []Alternative {
	return AlternativesN(cands, day, meal, limit, recent, taken, excludeGroup, preferList, avoidList, fiberGoal, balance, seed, 3)
}

// AlternativesN is Alternatives with a caller-chosen count: different
// proteins first, then the rest in ranked order, up to count.
func AlternativesN(cands []Candidate, day time.Time, meal string, limit int, recent []Recent, taken map[string]bool, excludeGroup string, preferList, avoidList []string, fiberGoal int, balance string, seed int64, count int) []Alternative {
	if count <= 0 {
		count = 3
	}
	prefer := map[string]bool{}
	for _, c := range preferList {
		prefer[c] = true
	}
	avoid := map[string]bool{}
	for _, c := range avoidList {
		avoid[c] = true
	}
	pool := make([]Candidate, 0, len(cands))
	for _, c := range cands {
		if c.Group == excludeGroup {
			continue
		}
		pool = append(pool, c)
	}
	// Like pick, the breakfast limit never relaxes.
	widened := relaxed(limit)
	if meal == "breakfast" {
		widened = limit
	}
	var ranked []ranked
	for _, st := range []struct {
		repeat int
		limit  int
	}{{RepeatDays, limit}, {RepeatDaysFallback, limit}, {RepeatDaysFallback, widened}} {
		// No week state: Alternatives do not apply the weekly family/flour
		// caps (out of scope, DESIGN §4), but dough components stay excluded.
		ranked = rankStage(pool, day, meal, st.limit, st.repeat, "", recent, taken, map[string]bool{}, prefer, avoid, fiberGoal, balance, seed, nil, 0, 0)
		if len(ranked) >= count {
			break
		}
	}
	var out []Alternative
	seenProtein := map[string]bool{}
	for _, r := range ranked {
		if seenProtein[r.cand.Protein] {
			continue
		}
		seenProtein[r.cand.Protein] = true
		out = append(out, Alternative{Candidate: r.cand, Reasons: withUnknownTimeReason(r.cand, meal, reasonsOf(r.breakdown)), Score: r.score})
		if len(out) == count {
			return out
		}
	}
	for _, r := range ranked {
		if len(out) == count {
			break
		}
		dup := false
		for _, a := range out {
			if a.Candidate.ID == r.cand.ID {
				dup = true
				break
			}
		}
		if !dup {
			out = append(out, Alternative{Candidate: r.cand, Reasons: withUnknownTimeReason(r.cand, meal, reasonsOf(r.breakdown)), Score: r.score})
		}
	}
	return out
}
