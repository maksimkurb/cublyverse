package urlimport

import (
	"os"
	"strings"
	"testing"
)

func readFixture(t *testing.T, name string) []byte {
	t.Helper()
	data, err := os.ReadFile("testdata/" + name)
	if err != nil {
		t.Fatal(err)
	}
	return data
}

func TestParseJSONLDHowToStep(t *testing.T) {
	d, ok := Parse(readFixture(t, "jsonld-howtostep.html"), "https://example.ru/recipe/borscht")
	if !ok {
		t.Fatal("no draft")
	}
	if d.Title != "Борщ классический" {
		t.Errorf("title = %q", d.Title)
	}
	if d.Servings == nil || *d.Servings != 4 {
		t.Errorf("servings = %v", d.Servings)
	}
	if d.TotalMin == nil || *d.TotalMin != 60 {
		t.Errorf("total_min = %v, want prep+cook 60", d.TotalMin)
	}
	if len(d.Ingredients) != 4 || d.Ingredients[3] != "картофель" {
		t.Errorf("ingredients = %v", d.Ingredients)
	}
	wantSteps := []string{"Нарезать овощи.", "Сварить бульон.", "Добавить овощи и варить 20 минут."}
	if strings.Join(d.Steps, "|") != strings.Join(wantSteps, "|") {
		t.Errorf("steps = %v", d.Steps)
	}
	if len(d.ImageURLs) != 2 || d.StepImages[0] != "https://example.ru/step1.jpg" || d.StepImages[1] != "" {
		t.Errorf("images = %v stepImages=%v", d.ImageURLs, d.StepImages)
	}
	if d.Kcal == nil || *d.Kcal != 210 || d.Fiber == nil || *d.Fiber != 4 {
		t.Errorf("nutrition kcal=%v fiber=%v", d.Kcal, d.Fiber)
	}
}

func TestParseJSONLDGraph(t *testing.T) {
	d, ok := Parse(readFixture(t, "jsonld-graph.html"), "https://site.ru/r/1")
	if !ok || d.Title != "Омлет с сыром" {
		t.Fatalf("draft = %+v ok=%v", d, ok)
	}
	if d.Servings == nil || *d.Servings != 2 || d.TotalMin == nil || *d.TotalMin != 15 {
		t.Errorf("servings/total = %v/%v", d.Servings, d.TotalMin)
	}
	if len(d.ImageURLs) != 1 || d.ImageURLs[0] != "https://site.ru/omlet.jpg" {
		t.Errorf("images = %v (relative resolved)", d.ImageURLs)
	}
	if len(d.Steps) != 2 {
		t.Errorf("steps = %v", d.Steps)
	}
}

func TestParseMicrodata(t *testing.T) {
	d, ok := Parse(readFixture(t, "microdata.html"), "https://eda.example/r")
	if !ok || d.Title != "Гречка с грибами" {
		t.Fatalf("draft = %+v ok=%v", d, ok)
	}
	if len(d.Ingredients) != 3 {
		t.Errorf("ingredients = %v", d.Ingredients)
	}
	if d.Servings == nil || *d.Servings != 3 {
		t.Errorf("servings = %v", d.Servings)
	}
	if len(d.ImageURLs) != 1 || d.ImageURLs[0] != "https://eda.example/grechka.jpg" {
		t.Errorf("images = %v", d.ImageURLs)
	}
}

func TestParseNoMarkupAndCleanText(t *testing.T) {
	page := readFixture(t, "nomarkup.html")
	if _, ok := Parse(page, "https://example.ru/a"); ok {
		t.Fatal("plain article parsed as a recipe")
	}
	text := CleanText(page)
	if strings.Contains(text, "tracker") || strings.Contains(text, "color:red") {
		t.Errorf("script/style leaked into text: %q", text)
	}
	if !strings.Contains(text, "Промойте рис") {
		t.Errorf("text lost the article: %q", text)
	}
	images := PageImages(page, "https://example.ru/a/b")
	if len(images) == 0 || images[0] != "https://example.ru/og.jpg" {
		t.Errorf("page images = %v, og:image first", images)
	}
}

func TestParseISODurationMinutes(t *testing.T) {
	for _, tc := range []struct {
		in   string
		want int
	}{
		{"PT1H30M", 90}, {"PT45M", 45}, {"PT2H", 120}, {"P1D", 1440},
		{"PT90S", 2}, {"PT0M", 0}, {"", 0}, {"час", 0}, {"PT15M30S", 16},
	} {
		if got := ParseISODurationMinutes(tc.in); got != tc.want {
			t.Errorf("%q: got %d want %d", tc.in, got, tc.want)
		}
	}
}
