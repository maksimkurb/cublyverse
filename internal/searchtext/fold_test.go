package searchtext

import (
	"testing"
	"unicode/utf8"
)

func TestFold(t *testing.T) {
	if utf8.RuneCountInString(Accented) != utf8.RuneCountInString(Plain) {
		t.Fatal("Accented and Plain must pair letter by letter")
	}
	if got := Fold("Mouliné SPÉCIAL Čerň ёлка"); got != "mouline special cern елка" {
		t.Errorf("Fold = %q", got)
	}
}
