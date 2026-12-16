package food

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/maksimkurb/cublyverse/internal/store/db"
)

// Unit tests of the step markup validation (F2-7, DESIGN §3 "Разметка
// шагов"). Database behaviour lives in markup_integration_test.go.

func markupF64(v float64) *float64 { return &v }
func markupStr(v string) *string   { return &v }

func markupLines() []db.FoodRecipeCardLinesRow {
	return []db.FoodRecipeCardLinesRow{
		{Pos: 0, Raw: "мука 200 г", Qty: markupF64(200), Unit: markupStr("g")},
		{Pos: 1, Raw: "молоко 500 мл", Qty: markupF64(500), Unit: markupStr("ml")},
	}
}

func markupSteps() []db.FoodRecipeCardStepsRow {
	return []db.FoodRecipeCardStepsRow{
		{Pos: 0, Text: "Всыпьте 200 г муки."},
		{Pos: 1, Text: "Влейте 500 мл молока и варите 15 минут."},
	}
}

// runeSpan is the [start, end) span of sub in text, in runes.
func runeSpan(t *testing.T, text, sub string) [2]int {
	t.Helper()
	start := strings.Index(text, sub)
	if start < 0 {
		t.Fatalf("%q not in %q", sub, text)
	}
	rs, re := len([]rune(text[:start])), len([]rune(text[:start+len(sub)]))
	return [2]int{rs, re}
}

func markupJSON(t *testing.T, annotated0, annotated1 string, span0, span1, spanT [2]int) string {
	t.Helper()
	span := func(s [2]int) []int {
		q := make([]int, 2)
		q[0], q[1] = s[0], s[1]
		return q
	}
	steps := []any{
		map[string]any{
			"pos":            0,
			"text_annotated": annotated0,
			"refs": []any{
				map[string]any{
					"ingredient_pos": 0,
					"share":          1.0,
					"span":           span(span0),
				},
			},
			"timers": []any{},
		},
		map[string]any{
			"pos":            1,
			"text_annotated": annotated1,
			"refs": []any{
				map[string]any{
					"ingredient_pos": 1,
					"share":          1.0,
					"span":           span(span1),
				},
			},
			"timers": []any{
				map[string]any{
					"seconds": 900,
					"span":    span(spanT),
				},
			},
		},
	}
	out, err := json.Marshal(map[string]any{"steps": steps})
	if err != nil {
		t.Fatal(err)
	}
	return string(out)
}

func quoteJSON(s string) string {
	out, err := json.Marshal(s)
	if err != nil {
		panic(err)
	}
	return string(out)
}

func TestValidateMarkupOK(t *testing.T) {
	annotated0 := "Всыпьте [200 г] муки."
	annotated1 := "Влейте [500 мл] молока и варите 15 минут."
	// The first ref span is garbage on purpose: span repair assigns the
	// bracketed segment instead of rejecting.
	answer, err := parseMarkupAnswer(markupJSON(t, annotated0, annotated1,
		[2]int{0, 3}, runeSpan(t, annotated1, "[500 мл]"), runeSpan(t, annotated1, "15 минут")))
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	marked, err := validateMarkup(markupLines(), markupSteps(), answer)
	if err != nil {
		t.Fatalf("validate: %v", err)
	}
	if len(marked) != 2 || marked[0].TextAnnotated != annotated0 {
		t.Fatalf("marked = %+v", marked)
	}
	if len(marked[0].Refs) != 1 || marked[0].Refs[0].IngredientPos != 0 || marked[0].Refs[0].Share != 1 {
		t.Fatalf("refs = %+v", marked[0].Refs)
	}
	if want := runeSpan(t, annotated0, "[200 г]"); marked[0].Refs[0].Span != want {
		t.Fatalf("repaired span = %v, want %v", marked[0].Refs[0].Span, want)
	}
	if len(marked[1].Timers) != 1 || marked[1].Timers[0].Seconds != 900 {
		t.Fatalf("timers = %+v", marked[1].Timers)
	}
}

func TestValidateMarkupRepairsTwoRefsSameLine(t *testing.T) {
	annotated := "Всыпьте [100 г] муки и ещё [100 г] сверху — всего 200 г."
	body := `{"steps":[{"pos":0,"text_annotated":"` + annotated + `","refs":[` +
		`{"ingredient_pos":0,"share":0.5,"span":[0,2]},` +
		`{"ingredient_pos":0,"share":0.5,"span":[1,4]}],"timers":[]}]}`
	answer, err := parseMarkupAnswer(body)
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	steps := []db.FoodRecipeCardStepsRow{{Pos: 0, Text: "Всыпьте 200 г муки в два приёма."}}
	marked, err := validateMarkup(markupLines(), steps, answer)
	if err != nil {
		t.Fatalf("validate: %v", err)
	}
	if len(marked[0].Refs) != 2 {
		t.Fatalf("refs = %+v", marked[0].Refs)
	}
	first := runeSpan(t, annotated, "[100 г]")
	if marked[0].Refs[0].Span != first {
		t.Errorf("first span = %v, want %v", marked[0].Refs[0].Span, first)
	}
	runes := []rune(annotated)
	rest := string(runes[first[1]:])
	off := first[1] + len([]rune(rest[:strings.Index(rest, "[")]))
	if want := [2]int{off, off + len([]rune("[100 г]"))}; marked[0].Refs[1].Span != want {
		t.Errorf("second span = %v, want %v (distinct later segment)", marked[0].Refs[1].Span, want)
	}
}

func TestValidateMarkupRejects(t *testing.T) {
	annotated1 := "Влейте [500 мл] молока и варите 15 минут."
	good0 := "Всыпьте [200 г] муки."
	cases := map[string]string{
		"not json":               `{"steps": [`,
		"step count":             `{"steps":[{"pos":0,"text_annotated":"` + good0 + `","refs":[],"timers":[]}]}`,
		"pos mismatch":           `{"steps":[{"pos":5,"text_annotated":"` + good0 + `","refs":[],"timers":[]},{"pos":1,"text_annotated":"` + annotated1 + `","refs":[],"timers":[]}]}`,
		"empty annotated":        `{"steps":[{"pos":0,"text_annotated":"  ","refs":[],"timers":[]},{"pos":1,"text_annotated":"` + annotated1 + `","refs":[],"timers":[]}]}`,
		"too short":              `{"steps":[{"pos":0,"text_annotated":"200 г.","refs":[],"timers":[]},{"pos":1,"text_annotated":"` + annotated1 + `","refs":[],"timers":[]}]}`,
		"too long":               `{"steps":[{"pos":0,"text_annotated":"` + good0 + strings.Repeat(" очень длинное продолжение шага", 10) + `","refs":[],"timers":[]},{"pos":1,"text_annotated":"` + annotated1 + `","refs":[],"timers":[]}]}`,
		"unknown ingredient":     `{"steps":[{"pos":0,"text_annotated":"` + good0 + `","refs":[{"ingredient_pos":7,"share":1,"span":[0,5]}],"timers":[]},{"pos":1,"text_annotated":"` + annotated1 + `","refs":[],"timers":[]}]}`,
		"zero share":             `{"steps":[{"pos":0,"text_annotated":"` + good0 + `","refs":[{"ingredient_pos":0,"share":0,"span":[0,5]}],"timers":[]},{"pos":1,"text_annotated":"` + annotated1 + `","refs":[],"timers":[]}]}`,
		"share over one":         `{"steps":[{"pos":0,"text_annotated":"` + good0 + `","refs":[{"ingredient_pos":0,"share":1.5,"span":[0,5]}],"timers":[]},{"pos":1,"text_annotated":"` + annotated1 + `","refs":[],"timers":[]}]}`,
		"share sum over one":     `{"steps":[{"pos":0,"text_annotated":"` + good0 + `","refs":[{"ingredient_pos":0,"share":0.6,"span":[0,5]}],"timers":[]},{"pos":1,"text_annotated":"` + annotated1 + `","refs":[{"ingredient_pos":0,"share":0.6,"span":[0,5]}],"timers":[]}]}`,
		"span outside no badge":  `{"steps":[{"pos":0,"text_annotated":"Всыпьте 200 г муки.","refs":[{"ingredient_pos":0,"share":1,"span":[0,5000]}],"timers":[]},{"pos":1,"text_annotated":"` + annotated1 + `","refs":[],"timers":[]}]}`,
		"negative span no badge": `{"steps":[{"pos":0,"text_annotated":"Всыпьте 200 г муки.","refs":[{"ingredient_pos":0,"share":1,"span":[-2,1]}],"timers":[]},{"pos":1,"text_annotated":"` + annotated1 + `","refs":[],"timers":[]}]}`,
		"lost number":            `{"steps":[{"pos":0,"text_annotated":"Всыпьте муки.","refs":[],"timers":[]},{"pos":1,"text_annotated":"` + annotated1 + `","refs":[],"timers":[]}]}`,
		"invented number":        `{"steps":[{"pos":0,"text_annotated":"Всыпьте [200 г] муки, ещё 3 ложки.","refs":[],"timers":[]},{"pos":1,"text_annotated":"` + annotated1 + `","refs":[],"timers":[]}]}`,
		"badge qty mismatch":     `{"steps":[{"pos":0,"text_annotated":"Всыпьте [300 г] муки.","refs":[{"ingredient_pos":0,"share":1,"span":[8,15]}],"timers":[]},{"pos":1,"text_annotated":"` + annotated1 + `","refs":[],"timers":[]}]}`,
		"lost unit word":         `{"steps":[{"pos":0,"text_annotated":"Всыпьте 200 муки (100).","refs":[],"timers":[]},{"pos":1,"text_annotated":"` + annotated1 + `","refs":[],"timers":[]}]}`,
		"lost time word":         `{"steps":[{"pos":0,"text_annotated":"` + good0 + `","refs":[],"timers":[]},{"pos":1,"text_annotated":"Влейте 500 мл молока и варите 15 (таймер).","refs":[],"timers":[]}]}`,
		"lost degree":            `{"steps":[{"pos":0,"text_annotated":"Нагрейте до 180 градусов.","refs":[],"timers":[]}]}`,
		"zero timer":             `{"steps":[{"pos":0,"text_annotated":"` + good0 + `","refs":[],"timers":[]},{"pos":1,"text_annotated":"` + annotated1 + `","refs":[],"timers":[{"seconds":0,"span":[0,5]}]}]}`,
		"huge timer":             `{"steps":[{"pos":0,"text_annotated":"` + good0 + `","refs":[],"timers":[]},{"pos":1,"text_annotated":"` + annotated1 + `","refs":[],"timers":[{"seconds":100000,"span":[0,5]}]}]}`,
		"timer span outside":     `{"steps":[{"pos":0,"text_annotated":"` + good0 + `","refs":[],"timers":[]},{"pos":1,"text_annotated":"` + annotated1 + `","refs":[],"timers":[{"seconds":60,"span":[0,5000]}]}]}`,
	}
	// The degree case needs its own steps: the source names 180°.
	degreeSteps := []db.FoodRecipeCardStepsRow{{Pos: 0, Text: "Нагрейте духовку до 180°C."}}
	for name, body := range cases {
		t.Run(name, func(t *testing.T) {
			answer, err := parseMarkupAnswer(body)
			if err != nil {
				return
			}
			steps := markupSteps()
			if name == "lost degree" {
				steps = degreeSteps
			}
			if _, err := validateMarkup(markupLines(), steps, answer); err == nil {
				t.Fatalf("validate accepted %s", body)
			}
		})
	}
}

func TestValidateMarkupBadgesNotCountedInLength(t *testing.T) {
	// A short step with two inserted badges: the full annotated text is
	// well over 1.5x the original, the badge-stripped text is not.
	steps := []db.FoodRecipeCardStepsRow{{Pos: 0, Text: "Посолить."}}
	annotated := "[200 г] Посолить. [перец]"
	body := `{"steps":[{"pos":0,"text_annotated":` + quoteJSON(annotated) +
		`,"refs":[{"ingredient_pos":0,"share":1,"span":[0,7]}],"timers":[]}]}`
	answer, err := parseMarkupAnswer(body)
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	marked, err := validateMarkup(markupLines(), steps, answer)
	if err != nil {
		t.Fatalf("validate short badly badged step: %v", err)
	}
	if len(marked) != 1 || marked[0].TextAnnotated != annotated {
		t.Fatalf("marked = %+v", marked)
	}

	// Dropping a word of the step still fails on the stripped length.
	longSteps := []db.FoodRecipeCardStepsRow{{Pos: 0, Text: "Посолить и поперчить по вкусу."}}
	dropped := "Посолить. [перец]"
	body = `{"steps":[{"pos":0,"text_annotated":` + quoteJSON(dropped) + `,"refs":[],"timers":[]}]}`
	answer, err = parseMarkupAnswer(body)
	if err != nil {
		t.Fatalf("parse dropped: %v", err)
	}
	if _, err := validateMarkup(markupLines(), longSteps, answer); err == nil {
		t.Fatal("validate accepted a step that dropped a word")
	}
}

func TestStripMarkupBadges(t *testing.T) {
	cases := map[string]string{
		"no badges":        "Посолить.",
		"two badges":       " Посолить. ",
		"nested":           "a  b",
		"unclosed":         "a ",
		"stray close kept": "a ] b",
	}
	inputs := map[string]string{
		"no badges":        "Посолить.",
		"two badges":       "[соль] Посолить. [перец]",
		"nested":           "a [x [y] z] b",
		"unclosed":         "a [x y",
		"stray close kept": "a ] b",
	}
	for name, in := range inputs {
		if got := stripMarkupBadges(in, bracketSegments(in)); got != cases[name] {
			t.Errorf("%s: stripMarkupBadges(%q) = %q, want %q", name, in, got, cases[name])
		}
	}
}

func TestMarkupTextSteps(t *testing.T) {
	got := markupTextSteps([]db.FoodRecipeCardStepsRow{
		{Pos: 0, Text: "Шаг."},
		{Pos: 1, Text: ""},
		{Pos: 2, Text: "  "},
		{Pos: 3, Text: "Ещё."},
	})
	if len(got) != 2 || got[0].Pos != 0 || got[1].Pos != 3 {
		t.Fatalf("markupTextSteps = %+v", got)
	}
}

func TestWordsAfterNumbers(t *testing.T) {
	cases := map[string][]string{
		"Возьмите 200 г муки":                {"г", "муки"},
		"Варить 10–15 минут":                 {"минут"},
		"Нагреть до 180°C":                   {},
		"Положите 2 ст. л. масла":            {"ст", "л"},
		"соль по вкусу":                      {},
		"Варить 15 минут на медленном":       {"минут"},
		"Влить 1 стакан молока":              {"стакан"},
		"Добавить 0,5 ч. л. соли и ½ лимона": {"ч", "л", "лимона"},
	}
	for text, want := range cases {
		if got := wordsAfterNumbers(text); !equalStrings(got, want) {
			t.Errorf("wordsAfterNumbers(%q) = %q, want %q", text, got, want)
		}
	}
}

func equalStrings(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

func TestNumbersOf(t *testing.T) {
	if got := numbersOf("Варить 10–15 минут, влить 0,5 л и ½ лимона"); !equalStrings(got, []string{"10", "15", "0,5", "½"}) {
		t.Fatalf("numbersOf = %q", got)
	}
}

func TestDecodeStepMarkupLenient(t *testing.T) {
	if refs := decodeStepRefs([]byte(`[{"ingredient_pos":0,"share":0.5,"span":[1,4]}]`)); len(refs) != 1 || refs[0].Share != 0.5 {
		t.Fatalf("refs = %+v", refs)
	}
	if timers := decodeStepTimers([]byte(`[{"seconds":90,"span":[0,2]}]`)); len(timers) != 1 || timers[0].Seconds != 90 {
		t.Fatalf("timers = %+v", timers)
	}
	// Broken stored values hide the badges instead of breaking the card.
	if refs := decodeStepRefs([]byte(`oops`)); refs != nil {
		t.Fatalf("refs = %+v, want nil", refs)
	}
	if timers := decodeStepTimers([]byte(`oops`)); timers != nil {
		t.Fatalf("timers = %+v, want nil", timers)
	}
	if refs := decodeStepRefs([]byte(`[]`)); len(refs) != 0 {
		t.Fatalf("refs = %+v, want empty", refs)
	}
}

func TestMarkupDayStart(t *testing.T) {
	msk := time.FixedZone("MSK", 3*3600)
	noon := markupDayStart(time.Date(2026, 12, 13, 12, 0, 0, 0, msk))
	if got := noon.Format("2006-01-02 15:04"); got != "2026-12-13 00:00" {
		t.Fatalf("day start = %s", got)
	}
}
