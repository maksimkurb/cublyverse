package food_test

import (
	"context"
	"errors"
	"slices"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/maksimkurb/cublyverse/internal/features/food"
	"github.com/maksimkurb/cublyverse/internal/workspace"
)

// value reads one value as text; NULL and no row read as "".
func (f *proposalFixture) value(t *testing.T, query string, args ...any) string {
	t.Helper()
	var out string
	if err := f.st.Pool().QueryRow(context.Background(),
		`SELECT coalesce((`+query+`)::text, '')`, args...).Scan(&out); err != nil {
		t.Fatalf("%s: %v", query, err)
	}
	return out
}

func (f *proposalFixture) shopping(t *testing.T) string {
	t.Helper()
	return f.value(t, `SELECT string_agg(name || ' ' || coalesce(qty::float8::text, '-') || coalesce(unit, ''), ', ' ORDER BY created_at, id)
		FROM food_shopping_manual WHERE workspace_id = $1`, f.space)
}

func (f *proposalFixture) addLine(t *testing.T, name string, qty float64, unit string) {
	t.Helper()
	if _, err := f.food.CreateShoppingManualLines(context.Background(), f.owner, f.space,
		[]food.ShoppingManualInput{{Name: name, Qty: &qty, Unit: unit}}); err != nil {
		t.Fatal(err)
	}
}

func (f *proposalFixture) propose(t *testing.T, ops []food.ProposalOp, memories ...food.ProposalMemory) food.Proposal {
	t.Helper()
	p, err := f.food.CreateProposal(context.Background(), f.owner, f.space,
		food.ProposalInput{Source: "mcp", Ops: ops, Memories: memories})
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	return p
}

func (f *proposalFixture) apply(t *testing.T, userID string, p food.Proposal) food.Proposal {
	t.Helper()
	out, err := f.food.ApplyProposal(context.Background(), userID, f.space, p.ID, nil)
	if err != nil {
		t.Fatalf("apply: %v", err)
	}
	return out
}

func (f *proposalFixture) undo(t *testing.T, userID string, p food.Proposal) food.Proposal {
	t.Helper()
	out, err := f.food.UndoProposal(context.Background(), userID, f.space, p.ID)
	if err != nil {
		t.Fatalf("undo: %v", err)
	}
	return out
}

func shopAddOp(name string, qty float64, unit string) food.ProposalOp {
	return food.ProposalOp{Op: food.OpShopAdd, Week: pStr("2026-12-14"), Name: pStr(name), Qty: &qty, Unit: pStr(unit)}
}

func TestUndoProposalMergedShoppingLine(t *testing.T) {
	f := newProposalFixture(t)
	f.addLine(t, "Молоко", 1, "l")
	before := f.shopping(t)
	p := f.propose(t, []food.ProposalOp{shopAddOp("Молоко", 2, "l"), shopAddOp("Хлеб", 1, "pcs")})
	applied := f.apply(t, f.owner, p)
	if !applied.CanUndo {
		t.Fatalf("applied proposal offers no undo: %+v", applied)
	}

	undone := f.undo(t, f.member, p)
	if undone.Status != "undone" || undone.CanUndo || undone.UndoRestored != 2 || len(undone.UndoSkipped) != 0 {
		t.Fatalf("undone = %s can=%v restored=%d skipped=%v", undone.Status, undone.CanUndo, undone.UndoRestored, undone.UndoSkipped)
	}
	if got := f.shopping(t); got != before {
		t.Errorf("shopping = %q, want %q", got, before)
	}

	again := f.undo(t, f.owner, p)
	if again.Status != "undone" || again.UndoRestored != 2 {
		t.Errorf("second undo = %s restored=%d", again.Status, again.UndoRestored)
	}
	if got := f.shopping(t); got != before {
		t.Errorf("shopping after the second undo = %q, want %q", got, before)
	}
	// Applying an undone proposal again is refused.
	if _, err := f.food.ApplyProposal(context.Background(), f.owner, f.space, p.ID, nil); err == nil {
		t.Error("apply after undo: want error")
	}
}

func TestUndoProposalShoppingReopenEditAndHide(t *testing.T) {
	f := newProposalFixture(t)
	ctx := context.Background()
	f.addLine(t, "Молоко", 1, "l")
	f.addLine(t, "Соль", 1, "kg")
	f.addLine(t, "Сахар", 1, "kg")
	list, err := f.food.ShoppingList(ctx, f.owner, f.space, "")
	if err != nil {
		t.Fatal(err)
	}
	keys := map[string]string{}
	for _, l := range list.Lines {
		keys[l.Name] = l.ProductKey
	}
	if _, err := f.food.SetShoppingBought(ctx, f.owner, f.space, keys["Молоко"], "", true, uuid.NewString()); err != nil {
		t.Fatal(err)
	}
	state := func() string {
		return f.shopping(t) + " | " +
			f.value(t, `SELECT string_agg(product_key || ' ' || coalesce(qty::float8::text, '-') || ' ' || bought_at::text, ',') FROM food_purchases WHERE workspace_id = $1`, f.space) + " | " +
			f.value(t, `SELECT string_agg(name || ' ' || coalesce(purchase_id::text, 'none') || ' ' || updated_at::text, ',') FROM food_pantry_items WHERE workspace_id = $1`, f.space) + " | " +
			f.value(t, `SELECT string_agg(product_key || ' ' || coalesce(qty::float8::text, '-') || ' ' || hidden::text, ',' ORDER BY product_key) FROM food_shopping_overrides WHERE workspace_id = $1`, f.space)
	}
	before := state()

	five := 5.0
	p := f.propose(t, []food.ProposalOp{
		shopAddOp("Молоко", 2, "l"), // starts the bought product over
		{Op: food.OpShopSetQty, Week: pStr(f.monday), ProductKey: pStr(keys["Соль"]), Qty: &five, Unit: pStr("kg")},
		{Op: food.OpShopHide, Week: pStr(f.monday), ProductKey: pStr(keys["Сахар"])},
	})
	f.apply(t, f.owner, p)
	if state() == before {
		t.Fatal("apply changed nothing")
	}
	undone := f.undo(t, f.owner, p)
	if undone.UndoRestored != 3 || len(undone.UndoSkipped) != 0 {
		t.Fatalf("restored=%d skipped=%v", undone.UndoRestored, undone.UndoSkipped)
	}
	if got := state(); got != before {
		t.Errorf("state = %q, want %q", got, before)
	}
}

func TestUndoProposalSkipsChangedRows(t *testing.T) {
	f := newProposalFixture(t)
	ctx := context.Background()
	f.addLine(t, "Соль", 1, "kg")
	p := f.propose(t, []food.ProposalOp{
		planSetOp(f.monday, "dinner", f.recipe, nil),
		shopAddOp("Молоко", 2, "l"),
		{Op: food.OpShopHide, Week: pStr(f.monday), ProductKey: pStr("name:соль")},
	})
	f.apply(t, f.owner, p)
	// Somebody changes the dish and puts salt back.
	f.exec(t, `UPDATE food_plan_entries SET servings = servings + 1 WHERE workspace_id = $1`, f.space)
	f.addLine(t, "Соль", 3, "kg")

	undone := f.undo(t, f.owner, p)
	if undone.Status != "undone" || undone.UndoRestored != 1 {
		t.Fatalf("status=%s restored=%d", undone.Status, undone.UndoRestored)
	}
	for _, want := range []string{"Гречка", "соль"} {
		if !slices.ContainsFunc(undone.UndoSkipped, func(s string) bool { return s == want || s == "Соль" && want == "соль" }) {
			t.Errorf("skipped = %v, want %q in it", undone.UndoSkipped, want)
		}
	}
	if got := f.shopping(t); got != "Соль 3kg" {
		t.Errorf("shopping = %q, want only the new salt", got)
	}
	week, err := f.food.WeekPlan(ctx, f.owner, f.space, f.monday)
	if err != nil {
		t.Fatal(err)
	}
	if week.Week == "" || f.count(t, "food_plan_entries") != 1 {
		t.Errorf("changed dish was touched: %d entries", f.count(t, "food_plan_entries"))
	}
}

func TestUndoProposalPlanWithLeftovers(t *testing.T) {
	f := newProposalFixture(t)
	ctx := context.Background()
	days := 1
	if _, err := f.food.SetPlanSlot(ctx, f.owner, f.space, f.monday, "dinner", f.recipe, nil, nil, false, &days); err != nil {
		t.Fatal(err)
	}
	state := func() string {
		return f.value(t, `SELECT string_agg(day::text || ' ' || slot || ' ' || id::text || ' ' || cook_mode || ' ' || coalesce(leftover_of::text, '-') || ' ' || servings::text, ',' ORDER BY day, slot)
			FROM food_plan_entries WHERE workspace_id = $1`, f.space)
	}
	before := state()
	if f.count(t, "food_plan_entries") != 2 {
		t.Fatalf("want a dish and its leftover: %s", before)
	}
	p := f.propose(t, []food.ProposalOp{{
		Op: food.OpPlanClear, Day: pStr(f.monday), Slot: pStr("dinner"), ExpectRecipeID: pStr(f.recipe),
	}})
	f.apply(t, f.owner, p)
	if f.count(t, "food_plan_entries") != 1 {
		t.Fatalf("clear did not apply: %s", state())
	}
	undone := f.undo(t, f.owner, p)
	if undone.UndoRestored != 1 || len(undone.UndoSkipped) != 0 {
		t.Fatalf("restored=%d skipped=%v", undone.UndoRestored, undone.UndoSkipped)
	}
	if got := state(); got != before {
		t.Errorf("plan = %q, want %q", got, before)
	}
}

func TestUndoProposalPantry(t *testing.T) {
	f := newProposalFixture(t)
	ctx := context.Background()
	one := 1.0
	flour, err := f.food.AddPantryItem(ctx, f.owner, f.space, food.PantryInput{Name: "мука", Qty: &one, Unit: "kg"})
	if err != nil {
		t.Fatal(err)
	}
	state := func() string {
		return f.value(t, `SELECT string_agg(name || ' ' || coalesce(qty::float8::text, '-') || ' ' || level || ' ' || location, ',' ORDER BY name)
			FROM food_pantry_items WHERE workspace_id = $1`, f.space)
	}
	before := state()
	three := 3.0
	p := f.propose(t, []food.ProposalOp{
		{Op: food.OpPantryUpsert, Name: pStr("мука"), Qty: &three, Unit: pStr("kg"), Location: pStr(flour.Location)},
		{Op: food.OpPantryUpsert, Name: pStr("рис"), Location: pStr("pantry")},
		{Op: food.OpPantryLevel, PantryID: pStr(workspace.FormatID(flour.ID)), Level: pStr("low")},
	})
	f.apply(t, f.owner, p)
	undone := f.undo(t, f.owner, p)
	if undone.UndoRestored != 3 || len(undone.UndoSkipped) != 0 {
		t.Fatalf("restored=%d skipped=%v", undone.UndoRestored, undone.UndoSkipped)
	}
	if got := state(); got != before {
		t.Errorf("pantry = %q, want %q", got, before)
	}
}

func TestUndoProposalPersonalPart(t *testing.T) {
	f := newProposalFixture(t)
	ctx := context.Background()
	p := f.propose(t, []food.ProposalOp{
		shopAddOp("Молоко", 2, "l"),
		{Op: food.OpFeedbackSet, RecipeID: pStr(f.recipe), Stars: pInt(5)},
	}, food.ProposalMemory{Text: "люблю гречку"})
	// The member applies the shared part, the author confirms their own.
	f.apply(t, f.member, p)
	if _, err := f.food.ApplyPersonalProposal(ctx, f.owner, f.space, p.ID, nil); err != nil {
		t.Fatalf("apply personal: %v", err)
	}
	notes := func() int {
		prefs, err := f.food.MemberPrefs(ctx, f.owner, f.space)
		if err != nil {
			t.Fatal(err)
		}
		return len(prefs.Notes)
	}
	if notes() != 1 || f.count(t, "food_recipe_feedback") != 1 {
		t.Fatalf("personal part not applied: notes=%d feedback=%d", notes(), f.count(t, "food_recipe_feedback"))
	}

	// Another member reverts the shared part only.
	got := f.undo(t, f.member, p)
	if got.Status != "undone" || got.CanUndo {
		t.Fatalf("member undo = %s can=%v", got.Status, got.CanUndo)
	}
	if f.shopping(t) != "" || notes() != 1 || f.count(t, "food_recipe_feedback") != 1 {
		t.Fatalf("shopping=%q notes=%d feedback=%d", f.shopping(t), notes(), f.count(t, "food_recipe_feedback"))
	}
	mine, err := f.food.GetProposal(ctx, f.owner, f.space, p.ID)
	if err != nil {
		t.Fatal(err)
	}
	if !mine.CanUndo || mine.PersonalStatus != "applied" {
		t.Fatalf("author: can=%v personal=%s", mine.CanUndo, mine.PersonalStatus)
	}
	got = f.undo(t, f.owner, p)
	if got.PersonalStatus != "undone" || got.CanUndo || len(got.UndoSkipped) != 0 {
		t.Fatalf("author undo = %s can=%v skipped=%v", got.PersonalStatus, got.CanUndo, got.UndoSkipped)
	}
	if notes() != 0 || f.count(t, "food_recipe_feedback") != 0 {
		t.Errorf("notes=%d feedback=%d, want none", notes(), f.count(t, "food_recipe_feedback"))
	}
}

func TestUndoProposalRefused(t *testing.T) {
	f := newProposalFixture(t)
	ctx := context.Background()
	p := f.propose(t, []food.ProposalOp{shopAddOp("Молоко", 2, "l")})

	var invalid *food.ValidationError
	if _, err := f.food.UndoProposal(ctx, f.owner, f.space, p.ID); !errors.As(err, &invalid) {
		t.Errorf("undo of a pending proposal = %v, want a validation error", err)
	}
	f.apply(t, f.owner, p)

	other := f.user(t, "other")
	otherSpace, err := f.workspaces.Create(ctx, other, workspace.AppFood, "Чужая")
	if err != nil {
		t.Fatal(err)
	}
	for name, call := range map[string][2]string{
		"outsider":             {other, f.space},
		"other space, same id": {other, otherSpace.ID},
	} {
		if _, err := f.food.UndoProposal(ctx, call[0], call[1], p.ID); !errors.Is(err, workspace.ErrNotFound) {
			t.Errorf("%s: err = %v, want not found", name, err)
		}
	}

	// Applied before changes were recorded.
	f.exec(t, `UPDATE food_proposals SET undo = NULL`)
	got, err := f.food.GetProposal(ctx, f.owner, f.space, p.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.CanUndo {
		t.Error("old proposal offers undo")
	}
	var conflict *food.ConflictError
	if _, err := f.food.UndoProposal(ctx, f.owner, f.space, p.ID); !errors.As(err, &conflict) || conflict.Code != food.CodeUndoUnavailable {
		t.Errorf("old proposal undo = %v, want %s", err, food.CodeUndoUnavailable)
	}
	if f.shopping(t) != "Молоко 2l" {
		t.Errorf("shopping = %q, want it kept", f.shopping(t))
	}
}

func TestGetProposalReportsExpired(t *testing.T) {
	f := newProposalFixture(t)
	p := f.propose(t, []food.ProposalOp{shopAddOp("Молоко", 2, "l")})
	f.exec(t, `UPDATE food_proposals SET apply_until = $1`, time.Now().Add(-time.Hour))
	got, err := f.food.GetProposal(context.Background(), f.owner, f.space, p.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.Status != "expired" {
		t.Errorf("status = %s, want expired", got.Status)
	}
}
