package suggest

import "testing"

// With a fiber goal the weekly floury balance also counts breakfasts;
// without one it stays lunch+dinner only (caps unchanged either way).
func TestWeekStateFlouryCountsBreakfastOnlyWithGoal(t *testing.T) {
	vareniki := Candidate{ID: "v", Group: "g-v", Title: "Вареники с творогом", DishType: "breakfast", Protein: "none"}
	if !IsFloury(vareniki) {
		t.Fatal("вареники must be floury")
	}
	withGoal := newWeekState(30)
	withGoal.add(vareniki, "breakfast")
	if withGoal.floury != 1 {
		t.Fatalf("with goal floury = %d, want breakfast counted", withGoal.floury)
	}
	withGoal.remove(vareniki, "breakfast")
	if withGoal.floury != 0 {
		t.Fatalf("after remove floury = %d, want 0", withGoal.floury)
	}
	without := newWeekState(0)
	without.add(vareniki, "breakfast")
	if without.floury != 0 {
		t.Fatalf("without goal floury = %d, want breakfast ignored", without.floury)
	}
	without.add(vareniki, "dinner")
	if without.floury != 1 {
		t.Fatalf("without goal dinner floury = %d, want 1", without.floury)
	}
}
