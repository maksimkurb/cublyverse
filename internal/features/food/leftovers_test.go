package food_test

import (
	"testing"
	"time"

	"github.com/maksimkurb/cublyverse/internal/features/food"
)

func date(s string) time.Time {
	t, err := time.Parse("2006-01-02", s)
	if err != nil {
		panic(err)
	}
	return t
}

func TestLeftoverTargetDays(t *testing.T) {
	free := func(time.Time) bool { return false }
	strs := func(ts []time.Time) []string {
		var out []string
		for _, d := range ts {
			out = append(out, d.Format("2006-01-02"))
		}
		return out
	}
	equal := func(t *testing.T, got []time.Time, want ...string) {
		t.Helper()
		g := strs(got)
		if len(g) != len(want) {
			t.Fatalf("days = %v, want %v", g, want)
		}
		for i := range want {
			if g[i] != want[i] {
				t.Fatalf("days = %v, want %v", g, want)
			}
		}
	}

	equal(t, food.LeftoverTargetDays(date("2026-12-14"), 2, free), "2026-12-15", "2026-12-16")
	equal(t, food.LeftoverTargetDays(date("2026-12-18"), 3, free), "2026-12-19", "2026-12-20")
	equal(t, food.LeftoverTargetDays(date("2026-12-20"), 2, free))
	equal(t, food.LeftoverTargetDays(date("2026-12-14"), 0, free))
	equal(t, food.LeftoverTargetDays(date("2026-12-14"), -1, free))

	taken := map[string]bool{"2026-12-15": true, "2026-12-17": true}
	equal(t, food.LeftoverTargetDays(date("2026-12-14"), 2, func(d time.Time) bool {
		return taken[d.Format("2006-01-02")]
	}), "2026-12-16", "2026-12-18")

	// A taken week never spills into the next one: only Sunday is left.
	equal(t, food.LeftoverTargetDays(date("2026-12-19"), 3, func(d time.Time) bool {
		return d.Format("2006-01-02") != "2026-12-20"
	}), "2026-12-20")
}
