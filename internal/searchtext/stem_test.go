package searchtext

import "testing"

func TestStemWord(t *testing.T) {
	cases := []struct{ in, want string }{
		{"перец", "перец"},
		{"перцем", "перц"},
		{"перца", "перц"},
		{"яйцо", "яиц"},
		{"яйца", "яиц"},
		{"яиц", "яиц"},
		{"лук", "лук"},
		{"луком", "лук"},
		{"лукум", "лукум"},
		{"молоко", "молок"},
		{"молока", "молок"},
		{"орех", "орех"},
		{"орехами", "орех"},
		{"курица", "куриц"},
		{"курицей", "куриц"},
		{"кур", "кур"},
		{"Ёлка", "елк"},
	}
	for _, c := range cases {
		if got := StemWord(c.in); got != c.want {
			t.Errorf("StemWord(%q) = %q, want %q", c.in, got, c.want)
		}
	}
}

func TestStripFleeting(t *testing.T) {
	if got := StripFleeting("перец"); got != "прц" {
		t.Errorf("StripFleeting(перец) = %q, want прц", got)
	}
	if got := StripFleeting("перц"); got != "прц" {
		t.Errorf("StripFleeting(перц) = %q, want прц", got)
	}
	if a, b := StripFleeting(StemWord("перец")), StripFleeting(StemWord("перцем")); a != b {
		t.Errorf("fleeting mismatch: %q vs %q", a, b)
	}
}
