package food

import (
	"strings"
	"testing"
)

func TestCheckOwnTitle(t *testing.T) {
	if got, err := checkOwnTitle("  Борщ  "); err != nil || got != "Борщ" {
		t.Errorf("title = %q, %v, want trimmed Борщ", got, err)
	}
	for _, title := range []string{"", "   "} {
		if _, err := checkOwnTitle(title); err == nil {
			t.Errorf("title %q was accepted", title)
		} else if _, ok := err.(*ValidationError); !ok {
			t.Errorf("title %q: err = %T, want a ValidationError", title, err)
		}
	}
	if _, err := checkOwnTitle(strings.Repeat("я", maxOwnTitleRunes+1)); err == nil {
		t.Error("an overlong title was accepted")
	}
}

func TestCheckOwnLines(t *testing.T) {
	got, err := checkOwnLines([]string{"  свекла 300 г ", "", "соль по вкусу"}, 1, 3, 500, "ингредиентов")
	if err != nil {
		t.Fatalf("lines: %v", err)
	}
	if len(got) != 2 || got[0] != "свекла 300 г" {
		t.Errorf("lines = %q, want the trimmed non-empty ones", got)
	}
	if _, err := checkOwnLines([]string{"", "  "}, 1, 3, 500, "ингредиентов"); err == nil {
		t.Error("only empty lines were accepted")
	}
	if _, err := checkOwnLines(nil, 1, 3, 500, "ингредиентов"); err == nil {
		t.Error("no lines were accepted")
	}
	if _, err := checkOwnLines([]string{"a", "b", "c", "d"}, 1, 3, 500, "ингредиентов"); err == nil {
		t.Error("too many lines were accepted")
	}
	if _, err := checkOwnLines([]string{strings.Repeat("я", 501)}, 1, 3, 500, "ингредиентов"); err == nil {
		t.Error("an overlong line was accepted")
	}
	if _, err := checkOwnLines(nil, 0, 2, 500, "шагов"); err != nil {
		t.Errorf("no steps: %v, want no error", err)
	}
}

func TestCheckOwnServings(t *testing.T) {
	if got, err := checkOwnServings(nil, 2); err != nil || got != 2 {
		t.Errorf("servings = %d, %v, want the fallback 2", got, err)
	}
	if got, err := checkOwnServings(ptr(4), 2); err != nil || got != 4 {
		t.Errorf("servings = %d, %v, want 4", got, err)
	}
	for _, n := range []int{0, -1, maxOwnServings + 1} {
		if _, err := checkOwnServings(ptr(n), 2); err == nil {
			t.Errorf("servings %d were accepted", n)
		}
	}
}

func TestCheckOwnTotalMin(t *testing.T) {
	if got, err := checkOwnTotalMin(nil); err != nil || got != nil {
		t.Errorf("total = %v, %v, want nil", got, err)
	}
	if got, err := checkOwnTotalMin(ptr(45)); err != nil || got == nil || *got != 45 {
		t.Errorf("total = %v, %v, want 45", got, err)
	}
	for _, n := range []int{0, -5, maxOwnTotalMin + 1} {
		if _, err := checkOwnTotalMin(ptr(n)); err == nil {
			t.Errorf("total %d was accepted", n)
		}
	}
}

func TestOwnContentHash(t *testing.T) {
	a := ownContentHash("Борщ", "", 4, ptr32(60), []string{"свекла 300 г"}, []string{"Сварить."}, nil)
	b := ownContentHash("Борщ", "", 4, ptr32(60), []string{"свекла 300 г"}, []string{"Сварить."}, nil)
	if a == "" || a != b {
		t.Errorf("hash = %q and %q, want one stable value", a, b)
	}
	for _, other := range []string{
		ownContentHash("Щи", "", 4, ptr32(60), []string{"свекла 300 г"}, []string{"Сварить."}, nil),
		ownContentHash("Борщ", "", 2, ptr32(60), []string{"свекла 300 г"}, []string{"Сварить."}, nil),
		ownContentHash("Борщ", "", 4, ptr32(60), []string{"свекла 200 г"}, []string{"Сварить."}, nil),
	} {
		if other == a {
			t.Error("a changed record kept the hash")
		}
	}
}

func TestSplitOwnLine(t *testing.T) {
	cases := []struct{ line, name, amount string }{
		{"свекла 300 г", "свекла", "300 г"},
		{"соль по вкусу", "соль", "по вкусу"},
		{"молоко 500 мл", "молоко", "500 мл"},
		{"2 зубчика чеснока", "чеснока", "2 зубчика"},
		{"мука 2-3 ст. л.", "мука", "2-3 ст. л."},
		{"перец", "перец", ""},
		{"соус — острый", "соус", "острый"},
		{"свекла — 300 г", "свекла", "300 г"},
	}
	for _, c := range cases {
		if name, amount := splitOwnLine(c.line); name != c.name || amount != c.amount {
			t.Errorf("splitOwnLine(%q) = (%q, %q), want (%q, %q)", c.line, name, amount, c.name, c.amount)
		}
	}
	if got := normalizeOwnLines([]string{"свекла 300 г"}); len(got) != 1 || got[0] != "свекла — 300 г" {
		t.Errorf("normalizeOwnLines = %q, want the catalogue form", got)
	}
	// Normalising twice changes nothing.
	if got := normalizeOwnLines([]string{"свекла — 300 г"}); len(got) != 1 || got[0] != "свекла — 300 г" {
		t.Errorf("renormalised = %q, want it stable", got)
	}
}

func ptr(n int) *int { return &n }

func ptr32(n int32) *int32 { return &n }
