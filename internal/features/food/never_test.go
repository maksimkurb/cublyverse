package food

import "testing"

func TestNeverInTextInflections(t *testing.T) {
	pairs := []struct{ entry, recipe string }{
		{"перец", "перцем"},
		{"перцем", "перец"},
		{"перец", "перца"},
		{"перца", "перец"},
		{"яйцо", "яйца"},
		{"яйца", "яйцо"},
		{"яйцо", "яиц"},
		{"яиц", "яйцо"},
		{"лук", "луком"},
		{"луком", "лук"},
		{"молоко", "молока"},
		{"молока", "молоко"},
		{"орех", "орехами"},
		{"орехами", "орех"},
		{"курица", "курицей"},
		{"курицей", "курица"},
		{"курица", "кур"},
		{"кур", "курица"},
		// Full lines and titles, both directions.
		{"перец", "Курица с перцем"},
		{"курица", "Курица с перцем"},
		{"курица", "треска и курицей 300 г"},
		{"перец черный", "перцем 10 г"},
		{"яйцо куриное", "яиц 5 шт"},
	}
	for _, c := range pairs {
		if !neverInText(c.recipe, []string{c.entry}) {
			t.Errorf("neverInText(%q, [%q]) = false, want true", c.recipe, c.entry)
		}
	}
}

func TestNeverInTextNegative(t *testing.T) {
	neg := []struct{ entry, recipe string }{
		// «лукум» (рахат-лукум) is not onion: the neutralizer.
		{"лук", "лукум"},
		{"лук", "рахат-лукум 100 г"},
		{"лук", "Лукум 200 г"},
		// Different products sharing a prefix.
		{"молоко", "молотый перец 10 г"},
		{"перец", "перловка 100 г"},
		{"курица", "треска 300 г"},
		{"мука", "молоко 500 мл"},
		// Empty and unrelated.
		{"курица", ""},
		{"курица", "соль по вкусу"},
	}
	for _, c := range neg {
		if neverInText(c.recipe, []string{c.entry}) {
			t.Errorf("neverInText(%q, [%q]) = true, want false", c.recipe, c.entry)
		}
	}
}

func TestNeverInTextMultiWordHead(t *testing.T) {
	// Black pepper never-eat flags unspecified «перцем» (noun head matches)
	// but not «черный тмин» (only the adjective matches).
	if !neverInText("перцем 10 г", []string{"перец черный"}) {
		t.Error("перец черный vs перцем = false, want true")
	}
	if neverInText("черный тмин 10 г", []string{"перец черный"}) {
		t.Error("перец черный vs черный тмин = true, want false")
	}
	// Egg never-eat flags «яиц» on the head noun without the modifier.
	if !neverInText("яиц 5 шт", []string{"яйцо куриное"}) {
		t.Error("яйцо куриное vs яиц = false, want true")
	}
	if neverInText("куриное филе 500 г", []string{"яйцо куриное"}) {
		t.Error("яйцо куриное vs куриное филе = true, want false")
	}
}
