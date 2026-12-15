package urlimport

import (
	"encoding/json"
	"html"
	"net/url"
	"regexp"
	"strconv"
	"strings"
)

// Draft is a recipe extracted from a page, before it is matched against the
// ingredient dictionary. ImageURLs are the main photo first, then the photo
// article order; StepImages[i] is the photo of step i ("" for none).
type Draft struct {
	Title       string
	Description string
	Servings    *int
	TotalMin    *int
	Ingredients []string // raw lines, as written on the page
	Steps       []string
	StepImages  []string
	ImageURLs   []string
	// Nutrition per portion, when the markup carries it.
	Kcal, Protein, Fat, Carbs, Fiber *float64
}

// Complete reports whether the draft carries a title and at least one
// ingredient line — the minimum a review can start from.
func (d Draft) Complete() bool {
	return strings.TrimSpace(d.Title) != "" && len(d.Ingredients) > 0
}

// Parse extracts a schema.org/Recipe draft from page HTML: JSON-LD first
// (deterministic, free), then microdata. The second result is false when the
// page carries no recipe markup at all.
func Parse(page []byte, base string) (Draft, bool) {
	if d, ok := parseJSONLD(page, base); ok {
		return d, true
	}
	if d, ok := parseMicrodata(page, base); ok {
		return d, true
	}
	return Draft{}, false
}

var ldJSONScript = regexp.MustCompile(`(?is)<script[^>]*type\s*=\s*["']application/ld\+json["'][^>]*>(.*?)</script>`)

// parseJSONLD finds the first Recipe object in any ld+json block (top level,
// array, or @graph).
func parseJSONLD(page []byte, base string) (Draft, bool) {
	for _, m := range ldJSONScript.FindAllSubmatch(page, -1) {
		var root any
		if err := json.Unmarshal(m[1], &root); err != nil {
			continue
		}
		if node := findRecipe(root); node != nil {
			return draftFromNode(node, base), true
		}
	}
	return Draft{}, false
}

func findRecipe(v any) map[string]any {
	switch t := v.(type) {
	case map[string]any:
		if isRecipeType(t["@type"]) {
			return t
		}
		if graph, ok := t["@graph"].([]any); ok {
			for _, item := range graph {
				if node := findRecipe(item); node != nil {
					return node
				}
			}
		}
		// A nested Recipe (e.g. mainEntity) still counts.
		for _, key := range []string{"mainEntity", "item", "about"} {
			if node := findRecipe(t[key]); node != nil {
				return node
			}
		}
	case []any:
		for _, item := range t {
			if node := findRecipe(item); node != nil {
				return node
			}
		}
	}
	return nil
}

func isRecipeType(v any) bool {
	switch t := v.(type) {
	case string:
		return t == "Recipe" || strings.HasSuffix(t, "/Recipe")
	case []any:
		for _, item := range t {
			if isRecipeType(item) {
				return true
			}
		}
	}
	return false
}

func str(v any) string {
	if s, ok := v.(string); ok {
		return strings.TrimSpace(s)
	}
	return ""
}

func strList(v any) []string {
	switch t := v.(type) {
	case string:
		if s := strings.TrimSpace(t); s != "" {
			return []string{s}
		}
	case []any:
		out := []string{}
		for _, item := range t {
			if s := str(item); s != "" {
				out = append(out, s)
			}
		}
		return out
	}
	return nil
}

// imageURLsOf reads schema.org image values (string, list, ImageObject).
func imageURLsOf(v any, base string) []string {
	switch t := v.(type) {
	case string:
		if u := resolveURL(t, base); u != "" {
			return []string{u}
		}
	case []any:
		out := []string{}
		for _, item := range t {
			out = append(out, imageURLsOf(item, base)...)
		}
		return out
	case map[string]any:
		if u := resolveURL(str(t["url"]), base); u != "" {
			return []string{u}
		}
	}
	return nil
}

// resolveURL makes raw absolute against base and keeps http(s) only.
func resolveURL(raw, base string) string {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return ""
	}
	if b, err := url.Parse(base); err == nil && b.Scheme != "" {
		if ref, err := url.Parse(raw); err == nil {
			u := b.ResolveReference(ref)
			if WebAddress(u) {
				return u.String()
			}
			return ""
		}
	}
	if u, err := url.Parse(raw); err == nil && WebAddress(u) {
		return raw
	}
	return ""
}

// parseYield reads recipeYield ("4 порции", "4", ["4 servings"]).
func parseYield(v any) *int {
	for _, line := range strList(v) {
		for _, tok := range strings.FieldsFunc(line, func(r rune) bool {
			return !(r >= '0' && r <= '9')
		}) {
			if n, err := strconv.Atoi(tok); err == nil && n >= 1 && n <= 100 {
				return &n
			}
		}
	}
	return nil
}

var isoDuration = regexp.MustCompile(`^P(?:(\d+)D)?(?:T(?:(\d+)H)?(?:(\d+)M)?(?:(\d+)S)?)?$`)

// ParseISODurationMinutes converts an ISO 8601 duration ("PT1H30M") to
// minutes, rounding seconds up; 0 when unparsable.
func ParseISODurationMinutes(s string) int {
	m := isoDuration.FindStringSubmatch(strings.TrimSpace(s))
	if m == nil {
		return 0
	}
	num := func(g string) int { n, _ := strconv.Atoi(g); return n }
	seconds := num(m[1])*86400 + num(m[2])*3600 + num(m[3])*60 + num(m[4])
	minutes := seconds / 60
	if seconds%60 > 0 {
		minutes++ // a started minute counts
	}
	return minutes
}

func totalMinutes(node map[string]any) *int {
	if t := ParseISODurationMinutes(str(node["totalTime"])); t > 0 && t <= 1440 {
		return &t
	}
	sum := ParseISODurationMinutes(str(node["prepTime"])) + ParseISODurationMinutes(str(node["cookTime"]))
	if sum > 0 && sum <= 1440 {
		return &sum
	}
	return nil
}

// flattenSteps reads recipeInstructions: a string, or HowToStep /
// HowToSection items (sections flattened in order, names kept as step text
// prefixes only when the step has no text).
func flattenSteps(v any, base string) (steps []string, images []string) {
	switch t := v.(type) {
	case string:
		for _, line := range strings.Split(t, "\n") {
			if s := strings.TrimSpace(line); s != "" {
				steps = append(steps, s)
				images = append(images, "")
			}
		}
	case []any:
		for _, item := range t {
			switch it := item.(type) {
			case string:
				if s := strings.TrimSpace(it); s != "" {
					steps = append(steps, s)
					images = append(images, "")
				}
			case map[string]any:
				if section, ok := it["itemListElement"].([]any); ok {
					subSteps, subImages := flattenSteps(section, base)
					steps = append(steps, subSteps...)
					images = append(images, subImages...)
					continue
				}
				text := str(it["text"])
				if text == "" {
					text = str(it["name"])
				}
				if text == "" {
					continue
				}
				img := ""
				if urls := imageURLsOf(it["image"], base); len(urls) > 0 {
					img = urls[0]
				}
				steps = append(steps, text)
				images = append(images, img)
			}
		}
	}
	return steps, images
}

var nutritionNum = regexp.MustCompile(`[0-9]+(?:[.,][0-9]+)?`)

func nutritionFloat(v any) *float64 {
	s := str(v)
	m := nutritionNum.FindString(s)
	if m == "" {
		return nil
	}
	f, err := strconv.ParseFloat(strings.Replace(m, ",", ".", 1), 64)
	if err != nil || f < 0 {
		return nil
	}
	return &f
}

func dedupe(in []string) []string {
	seen := map[string]bool{}
	out := in[:0]
	for _, s := range in {
		if s == "" || seen[s] {
			continue
		}
		seen[s] = true
		out = append(out, s)
	}
	return out
}

func draftFromNode(node map[string]any, base string) Draft {
	steps, stepImages := flattenSteps(node["recipeInstructions"], base)
	d := Draft{
		Title:       str(node["name"]),
		Description: str(node["description"]),
		Servings:    parseYield(node["recipeYield"]),
		TotalMin:    totalMinutes(node),
		Ingredients: strList(node["recipeIngredient"]),
		Steps:       steps,
		StepImages:  stepImages,
		ImageURLs:   dedupe(imageURLsOf(node["image"], base)),
	}
	if n, ok := node["nutrition"].(map[string]any); ok {
		d.Kcal = nutritionFloat(n["calories"])
		d.Protein = nutritionFloat(n["proteinContent"])
		d.Fat = nutritionFloat(n["fatContent"])
		d.Carbs = nutritionFloat(n["carbohydrateContent"])
		d.Fiber = nutritionFloat(n["fiberContent"])
	}
	return d
}

// --- microdata ---------------------------------------------------------------

var (
	openTagRe    = regexp.MustCompile(`(?i)<([a-zA-Z][a-zA-Z0-9-]*)\b([^>]*)>`)
	attrRe       = regexp.MustCompile(`(?i)([a-zA-Z-]+)\s*=\s*(?:"([^"]*)"|'([^']*)'|([^\s>]+))`)
	metaImageRe  = regexp.MustCompile(`(?i)<meta[^>]*property\s*=\s*["']og:image["'][^>]*content\s*=\s*["']([^"']+)["']`)
	metaImageRe2 = regexp.MustCompile(`(?i)<meta[^>]*content\s*=\s*["']([^"']+)["'][^>]*property\s*=\s*["']og:image["']`)
	imgTagRe     = regexp.MustCompile(`(?i)<img\b[^>]*\bsrc\s*=\s*(?:"([^"]+)"|'([^']+)')`)
)

func parseAttrs(s string) map[string]string {
	out := map[string]string{}
	for _, m := range attrRe.FindAllStringSubmatch(s, -1) {
		v := m[2]
		if v == "" {
			v = m[3]
		}
		if v == "" {
			v = m[4]
		}
		out[strings.ToLower(m[1])] = html.UnescapeString(v)
	}
	return out
}

func stripTags(s string) string {
	s = regexp.MustCompile(`(?s)<[^>]*>`).ReplaceAllString(s, " ")
	s = html.UnescapeString(s)
	return strings.Join(strings.Fields(s), " ")
}

// parseMicrodata reads itemtype=.../Recipe microdata with a small tag scan:
// the recipe element and the itemprop descendants inside it.
func parseMicrodata(page []byte, base string) (Draft, bool) {
	text := string(page)
	start := -1
	for _, m := range regexp.MustCompile(`(?i)<[a-zA-Z][^>]*itemtype\s*=\s*["'][^"']*/Recipe["']`).FindAllStringIndex(text, -1) {
		start = m[0]
		break
	}
	if start < 0 {
		return Draft{}, false
	}
	rest := text[start:]
	d := Draft{}
	var ingredients, steps []string
	var stepImages []string
	found := false
	lowerRest := strings.ToLower(rest)
	for _, m := range openTagRe.FindAllStringSubmatchIndex(rest, -1) {
		tagName := strings.ToLower(rest[m[2]:m[3]])
		attrs := parseAttrs(rest[m[4]:m[5]])
		prop := attrs["itemprop"]
		if prop == "" {
			continue
		}
		inner := ""
		if !strings.HasSuffix(strings.TrimSpace(rest[m[0]:m[1]]), "/>") {
			if closeIdx := strings.Index(lowerRest[m[1]:], "</"+tagName); closeIdx >= 0 {
				inner = rest[m[1] : m[1]+closeIdx]
			}
		}
		value := strings.TrimSpace(stripTags(inner))
		if value == "" {
			if attrs["content"] != "" {
				value = attrs["content"]
			} else if attrs["src"] != "" {
				value = attrs["src"]
			} else if attrs["href"] != "" && prop == "image" {
				value = attrs["href"]
			}
		}
		switch prop {
		case "name":
			if d.Title == "" {
				d.Title = value
				found = true
			}
		case "description":
			d.Description = value
		case "recipeYield":
			if n := parseYield(value); n != nil {
				d.Servings = n
			}
		case "prepTime", "cookTime", "totalTime":
			if minutes := ParseISODurationMinutes(value); minutes > 0 && prop == "totalTime" {
				d.TotalMin = &minutes
			}
		case "recipeIngredient", "ingredients":
			if value != "" {
				ingredients = append(ingredients, value)
				found = true
			}
		case "recipeInstructions":
			for _, line := range strings.Split(value, "\n") {
				if s := strings.TrimSpace(line); s != "" {
					steps = append(steps, s)
					stepImages = append(stepImages, "")
				}
			}
		case "image":
			if u := resolveURL(value, base); u != "" {
				d.ImageURLs = append(d.ImageURLs, u)
			}
		}
	}
	d.Ingredients = ingredients
	d.Steps = steps
	d.StepImages = stepImages
	d.ImageURLs = dedupe(d.ImageURLs)
	if !found {
		return Draft{}, false
	}
	return d, true
}

// --- page text and images (the agent fallback path) --------------------------

// PageImages returns the page's photos in order: og:image first, then every
// <img src> resolved against base, deduped and capped.
func PageImages(page []byte, base string) []string {
	text := string(page)
	out := []string{}
	add := func(raw string) {
		if u := resolveURL(raw, base); u != "" {
			out = append(out, u)
		}
	}
	if m := metaImageRe.FindStringSubmatch(text); m != nil {
		add(m[1])
	} else if m := metaImageRe2.FindStringSubmatch(text); m != nil {
		add(m[1])
	}
	for _, m := range imgTagRe.FindAllStringSubmatch(text, -1) {
		raw := m[1]
		if raw == "" {
			raw = m[2]
		}
		add(raw)
		if len(out) >= 12 {
			break
		}
	}
	return dedupe(out)
}

var (
	scriptRe     = regexp.MustCompile(`(?is)<script[^>]*>.*?</script\s*>`)
	styleRe      = regexp.MustCompile(`(?is)<style[^>]*>.*?</style\s*>`)
	noscriptRe   = regexp.MustCompile(`(?is)<noscript[^>]*>.*?</noscript\s*>`)
	svgRe        = regexp.MustCompile(`(?is)<svg[^>]*>.*?</svg\s*>`)
	blockTagRe   = regexp.MustCompile(`(?i)</?(?:p|div|li|tr|h[1-6]|section|article|br|ul|ol|table|header|footer|nav|main)[^>]*>`)
	anyTagRe     = regexp.MustCompile(`(?s)<[^>]*>`)
	blankLinesRe = regexp.MustCompile(`\n\s*\n+`)
)

// CleanText reduces a page to readable text for the agent fallback: scripts,
// styles and markup go away, block boundaries become lines, whitespace is
// collapsed. Capped so one page cannot eat the whole prompt.
func CleanText(page []byte) string {
	s := svgRe.ReplaceAllString(styleRe.ReplaceAllString(noscriptRe.ReplaceAllString(scriptRe.ReplaceAllString(string(page), " "), " "), " "), " ")
	s = blockTagRe.ReplaceAllString(s, "\n")
	s = anyTagRe.ReplaceAllString(s, " ")
	s = html.UnescapeString(s)
	lines := []string{}
	for _, line := range strings.Split(s, "\n") {
		line = strings.Join(strings.Fields(line), " ")
		if line != "" {
			lines = append(lines, line)
		}
	}
	out := blankLinesRe.ReplaceAllLiteralString(strings.Join(lines, "\n"), "\n\n")
	const maxRunes = 16000
	if r := []rune(out); len(r) > maxRunes {
		out = string(r[:maxRunes])
	}
	return strings.TrimSpace(out)
}
