package importer

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"math"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"
)

// SourcePovarenok is the food_sources code of the povarenok dataset.
const SourcePovarenok = "povarenok"

// AmountSeparator joins an ingredient name and its amount in
// food_recipe_ingredients.raw ("Яйцо куриное — 2 шт"). The amount is the free
// text of the dataset; the ingredient stage (F2-4) splits the line at the last
// separator and parses the amount with the units package. A line without an
// amount is only the name.
const AmountSeparator = " — "

// Plausibility limits for nutrition per serving (docs/food/SOURCES.md: 3 % of
// the recipes with a serving carry absurd values, one of them 7340 kcal).
const (
	maxPortionKcal  = 2500
	maxPortionGrams = 500 // each of protein, fat, carbs
	maxMinutes      = 14 * 24 * 60
	maxServings     = 100
)

// Mapped is a povarenok recipe in the shape of the food tables.
type Mapped struct {
	SourceID    string
	SourceURL   string
	LastMod     *time.Time
	Views       int64
	Likes       *int32
	Title       string
	Description string
	// Course holds the purposes and tags of the source, lower case.
	Course []string
	// Rubrics is the rubric chain of the source (kroshki), general to specific.
	Rubrics []string
	// Servings and TotalMin are nil when the source does not say.
	Servings *int32
	TotalMin *int32
	// Nutrition per serving; all four are set or none.
	Kcal, Protein, Fat, Carbs *float64
	// Ingredients are the raw lines, in order; Steps the cleaned step texts.
	// A step may be a photo-only step: empty text with a photo in the
	// parallel StepImages slot.
	Ingredients []string
	Steps       []string
	// ImageURL is the main photo of the dataset row, cleaned by photoURL:
	// nil when the row carries none. StepImages runs parallel to Steps
	// ("" means that step has no photo), aligned by raw index before any
	// cleaning drops a step (see alignSteps).
	ImageURL   *string
	StepImages []string
	// ExtraImages are the article photos that belong to no kept step: photos
	// of dropped steps (closers and chatter, see alignSteps) and the photos
	// past the last raw step, in order, without exact repeats. Stored in
	// food_recipes.extra_image_urls and shown as «Ещё фото».
	ExtraImages []string
	// Hash identifies the content: an unchanged hash means nothing to write.
	Hash string `json:"-"`
}

// Unparsed is why a source row did not become a recipe.
type Unparsed struct{ Reason string }

func (u *Unparsed) Error() string { return "recipe not imported: " + u.Reason }

// Reasons a row is not imported (the keys of the unparsed counts in the
// import report).
const (
	ReasonNoID          = "no_id"
	ReasonNoTitle       = "no_title"
	ReasonNoIngredients = "no_ingredients"
	ReasonNoSteps       = "no_steps"
	// ReasonDuplicate is a repeat of a source id seen earlier in the dataset.
	ReasonDuplicate = "duplicate"
)

var (
	idRe       = regexp.MustCompile(`/recipes/show/(\d+)`)
	durationRe = regexp.MustCompile(`(\d+)\s*(дн|сут|д|час|ч|мин|м)?`)
)

// MapPovarenok turns a dataset row into a recipe. likes is the URL -> likes
// map of dim/povarenok. A row that cannot be a recipe (no id, no title, no
// ingredients, no steps) returns *Unparsed.
func MapPovarenok(r PovarenokRecipe, likes map[string]int64) (Mapped, error) {
	url := strings.TrimSpace(deref(r.PageURL))
	m := idRe.FindStringSubmatch(url)
	if m == nil {
		return Mapped{}, &Unparsed{ReasonNoID}
	}
	out := Mapped{SourceID: m[1], SourceURL: url, Views: max(deref(r.Views), 0)}
	if out.Title = collapse(deref(r.Title)); out.Title == "" {
		return Mapped{}, &Unparsed{ReasonNoTitle}
	}
	out.Description = strings.TrimSpace(deref(r.Description))
	out.LastMod = parseTime(deref(r.CreationDatetime))
	if l, ok := likes[url]; ok {
		l32 := int32(min(max(l, 0), math.MaxInt32))
		out.Likes = &l32
	}

	for _, in := range r.Ingredients {
		name, count := collapse(deref(in.Name)), collapse(deref(in.Count))
		switch {
		case name == "":
		case count == "":
			out.Ingredients = append(out.Ingredients, name)
		default:
			out.Ingredients = append(out.Ingredients, name+AmountSeparator+count)
		}
	}
	if len(out.Ingredients) == 0 {
		return Mapped{}, &Unparsed{ReasonNoIngredients}
	}
	var textSteps int
	out.Steps, out.StepImages, out.ExtraImages, textSteps = alignSteps(r.CookingSteps, r.CookingStepsImagesURLs)
	if textSteps == 0 {
		return Mapped{}, &Unparsed{ReasonNoSteps}
	}
	out.ImageURL = photoURL(deref(r.MainImageURL))

	out.Course = distinct(append(lowerAll(r.Purposes), lowerAll(r.Tags)...))
	out.Rubrics = distinct(trimAll(r.Kroshki))
	out.TotalMin = parseMinutes(deref(r.CookingTime))
	out.Servings = parseServings(deref(r.PortionsCount))
	out.Kcal, out.Protein, out.Fat, out.Carbs = portionNutrition(r.NAEValue, out.Servings)

	b, err := json.Marshal(out)
	if err != nil {
		return Mapped{}, err
	}
	sum := sha256.Sum256(b)
	out.Hash = hex.EncodeToString(sum[:])
	return out, nil
}

func deref[T any](p *T) T {
	var zero T
	if p == nil {
		return zero
	}
	return *p
}

// collapse trims a string and folds every run of whitespace into one space.
func collapse(s string) string {
	return strings.Join(strings.Fields(strings.ReplaceAll(s, " ", " ")), " ")
}

// photoURL cleans one dataset photo address for storage: only an https
// address on the povarenok.ru host is kept (anything else — a relative path,
// another scheme or host — becomes nil, never stored). The site answers 403
// to non-browser User-Agents but 200 to a browser one, and the imageproxy
// fetches with a browser User-Agent, so these addresses stay viewable through
// the proxy; robots.txt (read with a browser User-Agent) allows the image
// paths. The client never sees this address directly: the API serves it
// through the signed proxy.
func photoURL(raw string) *string {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return nil
	}
	u, err := url.Parse(raw)
	if err != nil || u.Scheme != "https" {
		return nil
	}
	switch strings.ToLower(u.Hostname()) {
	case "povarenok.ru", "www.povarenok.ru":
	default:
		return nil
	}
	out := raw
	return &out
}

// alignSteps pairs the raw dataset steps with the raw step photos BY INDEX
// before any cleaning drops a step, then builds the stored shape in order:
//
//   - a closer/farewell step (isCloserStep: «Приятного аппетита!», praise
//     sign-offs) is dropped; its photo, when valid, becomes an extra
//     article photo instead of a step;
//   - an empty step with a valid photo is KEPT as a photo-only step (empty
//     text, its photo in the parallel images slot); without a valid photo
//     it is dropped;
//   - a text step that is not a cooking action (isMeaningfulStep: author
//     chatter like «Они не текут, не плывут») is dropped; its photo also
//     becomes an extra;
//   - any other step is kept with its paired photo ("" when the photo is
//     missing or rejected by photoURL).
//
// Raw photos past the last raw step are trailing article photos and also go
// to the extras. The extras keep their order and lose exact repeats (first
// occurrence wins). textSteps counts the kept text steps: a recipe needs
// at least one, photo-only steps alone do not make a recipe.
//
// The previous rule — photos only when their count matched the cleaned
// steps one-to-one — dropped every step photo of the many recipes whose
// counts differ by a farewell step or a photo-only step.
func alignSteps(rawSteps, rawPhotos []string) (steps, images, extras []string, textSteps int) {
	photoAt := func(i int) string {
		if i < len(rawPhotos) {
			if p := photoURL(rawPhotos[i]); p != nil {
				return *p
			}
		}
		return ""
	}
	extra := func(photo string) {
		if photo != "" {
			extras = append(extras, photo)
		}
	}
	for i, raw := range rawSteps {
		text := collapse(raw)
		photo := photoAt(i)
		switch {
		case isCloserStep(text):
			extra(photo)
		case text == "":
			if photo != "" {
				steps = append(steps, "")
				images = append(images, photo)
			}
		case !isMeaningfulStep(text):
			extra(photo)
		default:
			steps = append(steps, text)
			images = append(images, photo)
			textSteps++
		}
	}
	for i := len(rawSteps); i < len(rawPhotos); i++ {
		extra(photoAt(i))
	}
	// No valid step photo at all: nil, exactly as a recipe without photos
	// meant before, so its content hash does not move for nothing.
	if slices.IndexFunc(images, func(p string) bool { return p != "" }) < 0 {
		images = nil
	}
	return steps, images, distinctOrNil(extras), textSteps
}

// distinctOrNil is distinct for the extras accumulator: nil stays nil so a
// recipe without extras hashes and stores like before ([], never null, is
// enforced at the storage boundary).
func distinctOrNil(in []string) []string {
	if in == nil {
		return nil
	}
	return distinct(in)
}

// isFarewell reports a step that is only "Приятного аппетита!".
func isFarewell(s string) bool {
	s = strings.ToLower(strings.Trim(collapse(s), " .!…"))
	return s == "приятного аппетита" || s == "bon appetit" || s == "bon appétit"
}

// closerPatterns match praise/farewell sign-offs wherever they stand in the
// step («Приятного аппетита!», «Надеюсь, вам понравился рецепт»,
// «Готовьте с удовольствием»). A matched step is dropped even when it also
// carries a cooking verb or a number.
var closerPatterns = []*regexp.Regexp{
	regexp.MustCompile(`приятн[а-яё]*\s+аппетит`),
	regexp.MustCompile(`приятн[а-яё]*\s+готовк`),
	regexp.MustCompile(`надеюсь.*понравил`),
	regexp.MustCompile(`объеден`),
	regexp.MustCompile(`готов[а-яё]*\s+с\s+удовольствием`),
}

// normalizeStepText lowercases a step and folds «ё» to «е» for the stem and
// closer matching.
func normalizeStepText(s string) string {
	s = strings.ToLower(s)
	s = strings.ReplaceAll(s, "ё", "е")
	return strings.Join(strings.Fields(s), " ")
}

// isCloserStep reports a farewell/praise step, dropped before any other
// check.
func isCloserStep(s string) bool {
	if isFarewell(s) {
		return true
	}
	norm := normalizeStepText(s)
	for _, re := range closerPatterns {
		if re.MatchString(norm) {
			return true
		}
	}
	return false
}

// cookingVerbStems are the Russian cooking-action verb stems: a step is an
// instruction when it contains one, as a substring of the normalized
// (lower-case, «ё»→«е») text — substring matching catches the prefixed
// forms («обжарить», «сварить», «накрыть») that a word-prefix rule misses.
// The list is biased toward keeping: a false keep leaves a chatter step, a
// false drop loses a real instruction. An ingredient name alone never
// keeps a step («А это с двойным сыром» has no stem and drops).
var cookingVerbStems = []string{
	"жар",                          // жарить, обжарить
	"вар",                          // варить, сварить, проварить
	"туш",                          // тушить, потушить
	"запек", "печ", "пек", "испеч", // запечь, печь, испечь
	"нареза", "нареж", "реж", // нарезать, нарезать/режьте
	"добав",       // добавить
	"всып",        // всыпать
	"насып",       // насыпать
	"вли",         // влить
	"зали",        // залить, залейте
	"залей",       // залей
	"лож",         // положить, выложить, переложить
	"клад",        // класть forms: кладите, кладут
	"класть",      // класть
	"перемеш",     // перемешать
	"помеш",       // помешать, помешивая
	"смеш", "меш", // смешать, мешать, перемешать
	"соедини",        // соединить
	"взби",           // взбивать, взбить
	"взбей",          // взбейте
	"взбалт",         // взболтать
	"разогрев",       // разогреть
	"нагре",          // нагреть
	"постав",         // поставить
	"убер",           // убрать
	"достан",         // достать
	"вынут",          // вынуть
	"посыпа",         // посыпать
	"смаз",           // смазать
	"поли",           // полить
	"накр",           // накрыть, накройте
	"измельч",        // измельчить
	"натр",           // натереть, натирать
	"остуд",          // остудить
	"охлад",          // охладить
	"процед",         // процедить
	"вымес", "вымеш", // вымесить, вымешивать
	"замес",    // замесить
	"остав",    // оставить
	"настоя",   // настояться
	"подожд",   // подождать
	"подава",   // подавать
	"подать",   // подать
	"украс",    // украсить
	"сформир",  // сформировать
	"ската",    // скатать
	"слепи",    // слепить
	"заверн",   // завернуть
	"кип",      // кипятить, закипеть
	"томи",     // томить
	"сним",     // снять с огня: снимите
	"сня",      // сняв, сняла
	"включ",    // включить
	"выключ",   // выключить
	"переверн", // перевернуть
	"попробу",  // попробовать на соль
	"провер",   // проверить готовность
	"отправ",   // отправить в духовку
	"раскат",   // раскатать
	"обмак",    // обмакнуть
	"пассер",   // пассеровать
	"бланшир",  // бланшировать
	"марин",    // мариновать, замариновать
	"размороз", // разморозить
	"промы",    // промыть
	"замоч",    // замочить
	"растол",   // растолочь
	"отдели",   // отделить белок
}

// timeTempMarkers keep a step that carries a spelled-out time or
// temperature even without a digit or a listed verb («через час»,
// «до 180°»).
var timeTempMarkers = []string{"минут", "час", "градус", "°", "секунд"}

// isMeaningfulStep reports whether a (non-closer) step is a cooking
// instruction: a cooking-action verb stem, a digit, or a spelled
// time/temperature marker. The digit rule keeps fragments whose verb is
// not listed («180 градусов, 25 минут», «Дайте постоять 5 минут»).
func isMeaningfulStep(s string) bool {
	norm := normalizeStepText(s)
	for _, r := range norm {
		if unicode.IsDigit(r) {
			return true
		}
	}
	for _, m := range timeTempMarkers {
		if strings.Contains(norm, m) {
			return true
		}
	}
	for _, stem := range cookingVerbStems {
		if strings.Contains(norm, stem) {
			return true
		}
	}
	return false
}

func trimAll(in []string) []string {
	var out []string
	for _, s := range in {
		if s = collapse(s); s != "" {
			out = append(out, s)
		}
	}
	return out
}

func lowerAll(in []string) []string {
	out := trimAll(in)
	for i, s := range out {
		out[i] = strings.ToLower(s)
	}
	return out
}

// distinct drops repeats, keeping the first occurrences in order. It never
// returns nil, so the column gets an empty array.
func distinct(in []string) []string {
	out := make([]string, 0, len(in))
	seen := map[string]bool{}
	for _, s := range in {
		if !seen[s] {
			seen[s] = true
			out = append(out, s)
		}
	}
	return out
}

var timeLayouts = []string{
	time.RFC3339, "2006-01-02T15:04:05", "2006-01-02 15:04:05", "2006-01-02 15:04", "2006-01-02", "02.01.2006 15:04", "02.01.2006",
}

// parseTime reads the creation date; an unknown format is nil, not an error.
func parseTime(s string) *time.Time {
	s = strings.TrimSpace(s)
	for _, layout := range timeLayouts {
		if t, err := time.ParseInLocation(layout, s, time.UTC); err == nil {
			return &t
		}
	}
	return nil
}

// parseMinutes reads "45 минут", "1 час 30 минут", "2 дня". A bare number is
// minutes. Zero, unreadable and absurd (over two weeks) values are nil.
func parseMinutes(s string) *int32 {
	total := 0
	found := false
	for _, m := range durationRe.FindAllStringSubmatch(strings.ToLower(s), -1) {
		n, err := strconv.Atoi(m[1])
		if err != nil || n > maxMinutes {
			return nil
		}
		unit := 1
		switch {
		case strings.HasPrefix(m[2], "д") || strings.HasPrefix(m[2], "сут"):
			unit = 24 * 60
		case strings.HasPrefix(m[2], "ч"):
			unit = 60
		}
		total += n * unit
		found = true
	}
	if !found || total <= 0 || total > maxMinutes {
		return nil
	}
	v := int32(total)
	return &v
}

// parseServings reads the portions count; unreadable and absurd values are nil.
func parseServings(s string) *int32 {
	n, err := strconv.Atoi(strings.TrimSpace(s))
	if err != nil || n < 1 || n > maxServings {
		return nil
	}
	v := int32(n)
	return &v
}

// portionNutrition picks the nutrition of one serving. The "Порции" block
// wins; when it is missing or absurd, the whole-dish block divided by the
// servings is used. Both go through the same plausibility check; failing it
// leaves the nutrition empty for the later stage to compute from ingredients.
func portionNutrition(n *NAEValue, servings *int32) (kcal, protein, fat, carbs *float64) {
	if n == nil {
		return nil, nil, nil, nil
	}
	if p := n.PerPortion; plausiblePortion(p) {
		return p.Kcal, p.Protein, p.Fats, p.Carb
	}
	if w := n.WholeDish; w != nil && servings != nil && w.Kcal != nil && w.Protein != nil && w.Fats != nil && w.Carb != nil {
		d := float64(*servings)
		p := &Nutrition{Kcal: div(w.Kcal, d), Protein: div(w.Protein, d), Fats: div(w.Fats, d), Carb: div(w.Carb, d)}
		if plausiblePortion(p) {
			return p.Kcal, p.Protein, p.Fats, p.Carb
		}
	}
	return nil, nil, nil, nil
}

func div(v *float64, d float64) *float64 {
	r := *v / d
	return &r
}

// plausiblePortion accepts a complete block with 0 < kcal <= 2500 and every
// macro between 0 and 500 g.
func plausiblePortion(p *Nutrition) bool {
	if p == nil || p.Kcal == nil || p.Protein == nil || p.Fats == nil || p.Carb == nil {
		return false
	}
	if k := *p.Kcal; math.IsNaN(k) || k <= 0 || k > maxPortionKcal {
		return false
	}
	for _, g := range []float64{*p.Protein, *p.Fats, *p.Carb} {
		if math.IsNaN(g) || g < 0 || g > maxPortionGrams {
			return false
		}
	}
	return true
}
