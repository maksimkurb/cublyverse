package craft

import (
	"testing"
)

func TestSearchFold(t *testing.T) {
	if got := searchFold("Mouliné SPÉCIAL Čerň ёлка"); got != "mouline special cern елка" {
		t.Errorf("searchFold = %q", got)
	}
}
