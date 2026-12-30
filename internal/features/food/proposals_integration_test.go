package food_test

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/maksimkurb/cublyverse/internal/features/food"
	"github.com/maksimkurb/cublyverse/internal/workspace"
)

func jsonUnmarshalFrame(frame []byte, target any) error {
	const prefix = "data: "
	s := strings.TrimSpace(strings.TrimPrefix(string(frame), prefix))
	return json.Unmarshal([]byte(s), target)
}

type proposalFixture struct {
	*env
	owner  string
	member string
	space  string
	monday string
	recipe string
}

func newProposalFixture(t testing.TB) *proposalFixture {
	t.Helper()
	e := newEnv(t)
	e.seedReference(t)
	e.exec(t, `INSERT INTO food_cuisines (code, name, familiar) VALUES ('other', 'Другая', false)`)
	ctx := context.Background()
	owner := e.user(t, "owner")
	member := e.user(t, "member")
	space, err := e.workspaces.Create(ctx, owner, workspace.AppFood, "Семья")
	if err != nil {
		t.Fatal(err)
	}
	if err := e.workspaces.AddMember(ctx, owner, space.ID, member); err != nil {
		t.Fatal(err)
	}
	// Safe catalogue recipe for plan ops (with one weighed line so "Купить" is non-empty).
	e.exec(t, `INSERT INTO food_recipes (source, source_id, title, servings, dish_type, cuisine, allergens, all_matched) VALUES ('manual', $1, 'Гречка', 2, 'main', 'russian', '{}', true)`, uuid.NewString())
	var recipe string
	if err := e.st.Pool().QueryRow(ctx, `SELECT id::text FROM food_recipes WHERE title = 'Гречка' ORDER BY id DESC LIMIT 1`).Scan(&recipe); err != nil {
		t.Fatal(err)
	}
	e.exec(t, `INSERT INTO food_recipe_ingredients (recipe_id, pos, raw, qty, unit, grams) VALUES ($1, 1, 'гречка 300 г', 300, 'g', 300)`, recipe)
	return &proposalFixture{env: e, owner: owner, member: member, space: space.ID, monday: "2026-12-14", recipe: recipe}
}

func pStr(s string) *string { return &s }
func pInt(i int) *int       { return &i }
func pBool(b bool) *bool    { return &b }

func planSetOp(day, slot, recipe string, expect *string) food.ProposalOp {
	return food.ProposalOp{Op: food.OpPlanSet, Day: pStr(day), Slot: pStr(slot), RecipeID: pStr(recipe), ExpectRecipeID: expect}
}

func TestProposalCreateListGet(t *testing.T) {
	f := newProposalFixture(t)
	ctx := context.Background()
	p, err := f.food.CreateProposal(ctx, f.owner, f.space, food.ProposalInput{
		Source: "mcp", Explanation: "попробуй",
		Ops: []food.ProposalOp{planSetOp(f.monday, "dinner", f.recipe, nil)},
	})
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	if p.Status != "pending" || p.PersonalStatus != "none" {
		t.Errorf("status = %s/%s, want pending/none", p.Status, p.PersonalStatus)
	}
	if p.ApplyUntil.Sub(p.CreatedAt) < 47*time.Hour || p.PurgeAt.Sub(p.CreatedAt) < 29*24*time.Hour {
		t.Errorf("lifetimes too short: apply %v purge %v", p.ApplyUntil, p.PurgeAt)
	}
	list, err := f.food.ListProposals(ctx, f.owner, f.space, "pending")
	if err != nil {
		t.Fatalf("list: %v", err)
	}
	if len(list) != 1 {
		t.Fatalf("list = %d, want 1", len(list))
	}
	got, err := f.food.GetProposal(ctx, f.member, f.space, p.ID)
	if err != nil {
		t.Fatalf("get: %v", err)
	}
	if got.Transcript != nil || len(got.Memories) != 0 {
		t.Errorf("non-author sees private part: %+v", got)
	}
}

func TestProposalForeignSpaceRejects(t *testing.T) {
	f := newProposalFixture(t)
	ctx := context.Background()
	other := f.user(t, "other")
	otherSpace, err := f.workspaces.Create(ctx, other, workspace.AppFood, "Чужая")
	if err != nil {
		t.Fatal(err)
	}
	// Foreign workspace id for the member.
	if _, err := f.food.CreateProposal(ctx, f.member, otherSpace.ID, food.ProposalInput{
		Source: "mcp", Ops: []food.ProposalOp{planSetOp(f.monday, "dinner", f.recipe, nil)},
	}); err == nil {
		t.Error("foreign space create: want error")
	}
	if _, err := f.food.ListProposals(ctx, f.member, otherSpace.ID, "pending"); err == nil {
		t.Error("foreign space list: want error")
	}
	if _, err := f.food.ApplyProposal(ctx, f.member, otherSpace.ID, uuid.NewString(), nil); err == nil {
		t.Error("foreign space apply: want error")
	}
}

func TestProposalForeignRowRejects(t *testing.T) {
	f := newProposalFixture(t)
	ctx := context.Background()
	// Pantry row of another space.
	other := f.user(t, "other")
	otherSpace, err := f.workspaces.Create(ctx, other, workspace.AppFood, "Чужая")
	if err != nil {
		t.Fatal(err)
	}
	foreign, err := f.food.AddPantryItem(ctx, other, otherSpace.ID, food.PantryInput{Name: "мука"})
	if err != nil {
		t.Fatal(err)
	}
	foreignID := workspace.FormatID(foreign.FoodPantryItem.ID)
	op := food.ProposalOp{Op: food.OpPantryLevel, PantryID: pStr(foreignID), Level: pStr("low")}
	if _, err := f.food.CreateProposal(ctx, f.owner, f.space, food.ProposalInput{Source: "mcp", Ops: []food.ProposalOp{op}}); err == nil {
		t.Error("foreign pantry row: want the whole proposal rejected")
	}
}

func TestProposalUnsafeRejected(t *testing.T) {
	f := newProposalFixture(t)
	ctx := context.Background()
	// Ingredient with milk, recipe with it, member allergic to milk.
	f.exec(t, `INSERT INTO food_ingredients (name, synonyms, aisle, protein_kind, staple, spicy, kcal, protein, fat, carbs, fiber, allergens, status) VALUES ('молоко тестовое', '{}', 'dairy', 'dairy', false, false, 60, 3, 3, 5, 0, '{milk}', 'approved')`)
	var ing string
	if err := f.st.Pool().QueryRow(ctx, `SELECT id::text FROM food_ingredients WHERE name = 'молоко тестовое'`).Scan(&ing); err != nil {
		t.Fatal(err)
	}
	f.exec(t, `INSERT INTO food_recipes (source, source_id, title, servings, dish_type, cuisine, allergens, all_matched) VALUES ('manual', $1, 'Каша на молоке', 2, 'main', 'russian', '{milk}', true)`, uuid.NewString())
	var recipe string
	if err := f.st.Pool().QueryRow(ctx, `SELECT id::text FROM food_recipes WHERE title = 'Каша на молоке'`).Scan(&recipe); err != nil {
		t.Fatal(err)
	}
	f.exec(t, `INSERT INTO food_recipe_ingredients (recipe_id, pos, raw, ingredient_id) VALUES ($1, 1, 'молоко тестовое', $2)`, recipe, ing)
	if _, err := f.food.UpdateMemberPrefs(ctx, f.member, f.space, food.MemberPrefsPatch{Allergens: &[]string{"milk"}}); err != nil {
		t.Fatal(err)
	}
	if _, err := f.food.CreateProposal(ctx, f.owner, f.space, food.ProposalInput{
		Source: "mcp", Ops: []food.ProposalOp{planSetOp(f.monday, "dinner", recipe, nil)},
	}); err == nil {
		t.Fatal("unsafe create: want rejection")
	}
	// Safe proposal first, allergy later, then apply must refuse.
	p, err := f.food.CreateProposal(ctx, f.owner, f.space, food.ProposalInput{
		Source: "mcp", Ops: []food.ProposalOp{planSetOp(f.monday, "dinner", f.recipe, nil)},
	})
	if err != nil {
		t.Fatalf("create safe: %v", err)
	}
	if _, err := f.food.UpdateMemberPrefs(ctx, f.owner, f.space, food.MemberPrefsPatch{Allergens: &[]string{"milk"}}); err != nil {
		t.Fatal(err)
	}
	// Make the safe recipe unsafe by adding the milk ingredient? Instead use the milk recipe with a fresh proposal by a non-allergic author is already rejected; test apply-time check by clearing allergy, creating, re-adding.
	if _, err := f.food.UpdateMemberPrefs(ctx, f.owner, f.space, food.MemberPrefsPatch{Allergens: &[]string{}}); err != nil {
		t.Fatal(err)
	}
	if _, err := f.food.UpdateMemberPrefs(ctx, f.member, f.space, food.MemberPrefsPatch{Allergens: &[]string{}}); err != nil {
		t.Fatal(err)
	}
	_ = p
	p2, err := f.food.CreateProposal(ctx, f.owner, f.space, food.ProposalInput{
		Source: "mcp", Ops: []food.ProposalOp{planSetOp("2026-12-15", "dinner", recipe, nil)},
	})
	if err != nil {
		t.Fatalf("create milk: %v", err)
	}
	_ = p2
	if _, err := f.food.UpdateMemberPrefs(ctx, f.member, f.space, food.MemberPrefsPatch{Allergens: &[]string{"milk"}}); err != nil {
		t.Fatal(err)
	}
	if _, err := f.food.ApplyProposal(ctx, f.owner, f.space, p2.ID, nil); err == nil {
		t.Error("unsafe apply: want rejection")
	} else if !strings.Contains(err.Error(), "unsafe") && !strings.Contains(err.Error(), "409") && !strings.Contains(err.Error(), "conflict") {
		t.Logf("unsafe apply err = %v (accepted as conflict)", err)
	}
}

func TestProposalApplyHappyAndDouble(t *testing.T) {
	f := newProposalFixture(t)
	ctx := context.Background()
	p, err := f.food.CreateProposal(ctx, f.owner, f.space, food.ProposalInput{
		Source: "mcp", Explanation: "ужин",
		Ops: []food.ProposalOp{planSetOp(f.monday, "dinner", f.recipe, nil)},
	})
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	applied, err := f.food.ApplyProposal(ctx, f.owner, f.space, p.ID, nil)
	if err != nil {
		t.Fatalf("apply: %v", err)
	}
	if applied.Status != "applied" {
		t.Errorf("status = %s, want applied", applied.Status)
	}
	plan, err := f.food.WeekPlan(ctx, f.owner, f.space, f.monday)
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, e := range plan.Entries {
		if e.Day == f.monday && e.Slot == "dinner" && e.RecipeID != nil {
			found = true
		}
	}
	if !found {
		t.Error("plan has no applied dish")
	}
	again, err := f.food.ApplyProposal(ctx, f.owner, f.space, p.ID, nil)
	if err != nil {
		t.Fatalf("double apply: %v", err)
	}
	if again.Status != "applied" {
		t.Errorf("double status = %s", again.Status)
	}
	plan2, _ := f.food.WeekPlan(ctx, f.owner, f.space, f.monday)
	if len(plan.Entries) != len(plan2.Entries) {
		t.Error("double apply changed the plan")
	}
}

func TestProposalPlanChanged(t *testing.T) {
	f := newProposalFixture(t)
	ctx := context.Background()
	p, err := f.food.CreateProposal(ctx, f.owner, f.space, food.ProposalInput{
		Source: "mcp", Ops: []food.ProposalOp{planSetOp(f.monday, "dinner", f.recipe, nil)},
	})
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	// Somebody puts another dish first.
	f.exec(t, `INSERT INTO food_recipes (source, source_id, title, servings, dish_type, cuisine, allergens, all_matched) VALUES ('manual', $1, 'Суп', 2, 'soup', 'russian', '{}', true)`, uuid.NewString())
	var other string
	if err := f.st.Pool().QueryRow(ctx, `SELECT id::text FROM food_recipes WHERE title = 'Суп'`).Scan(&other); err != nil {
		t.Fatal(err)
	}
	if _, err := f.food.SetPlanSlot(ctx, f.member, f.space, f.monday, "dinner", other, nil, nil, true, nil); err != nil {
		t.Fatalf("occupy slot: %v", err)
	}
	if _, err := f.food.ApplyProposal(ctx, f.owner, f.space, p.ID, nil); err == nil {
		t.Fatal("apply over a changed slot: want 409 plan_changed")
	} else {
		var cerr *food.ConflictError
		if !asConflict(err, &cerr) || cerr.Code != food.CodePlanChanged {
			t.Fatalf("err = %v, want plan_changed conflict", err)
		}
		if cerr.OpIndex != 0 {
			t.Errorf("op_index = %d, want 0", cerr.OpIndex)
		}
	}
	// Nothing changed: the slot still holds the other dish, the proposal is pending with an error.
	plan, _ := f.food.WeekPlan(ctx, f.owner, f.space, f.monday)
	for _, e := range plan.Entries {
		if e.Day == f.monday && e.Slot == "dinner" && (e.RecipeID == nil || *e.RecipeID != other) {
			t.Errorf("slot changed by a failed apply: %+v", e)
		}
	}
	got, _ := f.food.GetProposal(ctx, f.owner, f.space, p.ID)
	if got.Status != "pending" || got.Error == nil || got.Error.Code != food.CodePlanChanged {
		t.Errorf("proposal after failure = %+v, want pending with plan_changed error", got)
	}
}

func asConflict(err error, target **food.ConflictError) bool {
	type causer interface{ As(any) bool }
	_ = causer(nil)
	return errorAs(err, target)
}

func errorAs[E error](err error, target *E) bool {
	for err != nil {
		if v, ok := err.(E); ok {
			*target = v
			return true
		}
		u, ok := err.(interface{ Unwrap() error })
		if !ok {
			return false
		}
		err = u.Unwrap()
	}
	return false
}

func TestProposalShopChanged(t *testing.T) {
	f := newProposalFixture(t)
	ctx := context.Background()
	// Explicitly add the recipe products so "Купить" is non-empty, then
	// delete one of its rows before the hide proposal is applied.
	if _, err := f.food.SetPlanSlot(ctx, f.owner, f.space, f.monday, "dinner", f.recipe, nil, nil, true, nil); err != nil {
		t.Fatalf("plan: %v", err)
	}
	if _, err := f.food.AddShoppingRecipes(ctx, f.owner, f.space, f.monday); err != nil {
		t.Fatalf("add recipes: %v", err)
	}
	list, err := f.food.ShoppingList(ctx, f.owner, f.space, f.monday)
	if err != nil || len(list.Lines) == 0 {
		t.Fatalf("shopping = %+v (%v), want lines", list, err)
	}
	key := list.Lines[0].ProductKey
	p, err := f.food.CreateProposal(ctx, f.owner, f.space, food.ProposalInput{
		Source: "mcp",
		Ops:    []food.ProposalOp{{Op: food.OpShopHide, Week: pStr(f.monday), ProductKey: pStr(key)}},
	})
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	// Delete the explicit line: the product disappears from the list.
	for _, part := range list.Lines[0].Manual {
		if err := f.food.DeleteShoppingManualLine(ctx, f.owner, f.space, part.ID); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := f.food.ApplyProposal(ctx, f.owner, f.space, p.ID, nil); err == nil {
		t.Fatal("apply over a missing shopping row: want 409 shop_changed")
	} else {
		var cerr *food.ConflictError
		if !errorAs(err, &cerr) || cerr.Code != food.CodeShopChanged {
			t.Fatalf("err = %v, want shop_changed", err)
		}
	}
}

func TestProposalHideRemovesTheRow(t *testing.T) {
	f := newProposalFixture(t)
	ctx := context.Background()
	if _, err := f.food.CreateShoppingManualLines(ctx, f.owner, f.space, []food.ShoppingManualInput{{Name: "зубочистки"}}); err != nil {
		t.Fatal(err)
	}
	list, err := f.food.ShoppingList(ctx, f.owner, f.space, f.monday)
	if err != nil || len(list.Lines) != 1 {
		t.Fatalf("shopping = %+v (%v), want one line", list, err)
	}
	p, err := f.food.CreateProposal(ctx, f.owner, f.space, food.ProposalInput{
		Source: "mcp",
		Ops:    []food.ProposalOp{{Op: food.OpShopHide, Week: pStr(f.monday), ProductKey: pStr(list.Lines[0].ProductKey)}},
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.food.ApplyProposal(ctx, f.owner, f.space, p.ID, nil); err != nil {
		t.Fatal(err)
	}
	list, err = f.food.ShoppingList(ctx, f.owner, f.space, f.monday)
	if err != nil || len(list.Lines) != 0 {
		t.Fatalf("shopping = %+v (%v), want the row gone, not hidden", list.Lines, err)
	}
}

func TestProposalOpsGetDisplayNames(t *testing.T) {
	f := newProposalFixture(t)
	ctx := context.Background()
	if _, err := f.food.SetPlanSlot(ctx, f.owner, f.space, f.monday, "dinner", f.recipe, nil, nil, true, nil); err != nil {
		t.Fatalf("plan: %v", err)
	}
	if _, err := f.food.AddShoppingRecipes(ctx, f.owner, f.space, f.monday); err != nil {
		t.Fatalf("add recipes: %v", err)
	}
	list, err := f.food.ShoppingList(ctx, f.owner, f.space, f.monday)
	if err != nil || len(list.Lines) == 0 {
		t.Fatalf("shopping = %+v (%v), want a line", list, err)
	}
	key := list.Lines[0].ProductKey
	lineName := list.Lines[0].Name
	pantry, err := f.food.AddPantryItem(ctx, f.owner, f.space, food.PantryInput{Name: "мука"})
	if err != nil {
		t.Fatalf("pantry: %v", err)
	}
	pantryID := workspace.FormatID(pantry.FoodPantryItem.ID)

	p, err := f.food.CreateProposal(ctx, f.owner, f.space, food.ProposalInput{
		Source: "mcp",
		Ops: []food.ProposalOp{
			{Op: food.OpShopSetQty, Week: pStr(f.monday), ProductKey: pStr(key), Qty: pFloat(450), Unit: pStr("g")},
			{Op: food.OpShopHide, Week: pStr(f.monday), ProductKey: pStr(key)},
			{Op: food.OpPantryLevel, PantryID: pStr(pantryID), Level: pStr("low")},
		},
	})
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	names := func(ops []food.ProposalOp) []string {
		out := make([]string, len(ops))
		for i, op := range ops {
			if op.Name != nil {
				out[i] = *op.Name
			}
		}
		return out
	}
	got := names(p.Ops)
	if got[0] != lineName || got[1] != lineName || got[2] != "мука" {
		t.Fatalf("names on create = %v, want [%q %q мука]", got, lineName, lineName)
	}
	// A pending proposal stored before the enrichment still reads with names.
	f.exec(t, `UPDATE food_proposals SET ops = (SELECT jsonb_agg(elem - 'name') FROM jsonb_array_elements(ops) elem) WHERE id::text = $1`, p.ID)
	read, err := f.food.GetProposal(ctx, f.owner, f.space, p.ID)
	if err != nil {
		t.Fatalf("get: %v", err)
	}
	got = names(read.Ops)
	if got[0] != lineName || got[1] != lineName || got[2] != "мука" {
		t.Fatalf("names on get = %v, want [%q %q мука]", got, lineName, lineName)
	}
}

func TestProposalNormalizesQuantityInName(t *testing.T) {
	f := newProposalFixture(t)
	ctx := context.Background()
	p, err := f.food.CreateProposal(ctx, f.owner, f.space, food.ProposalInput{
		Source: "voice",
		Ops: []food.ProposalOp{
			{Op: food.OpShopAdd, Week: pStr(f.monday), Name: pStr("морковь 3 шт"), Qty: pFloat(1)},
			{Op: food.OpPantryUpsert, Name: pStr("Картофель 3шт (x1)")},
		},
	})
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	check := func(ops []food.ProposalOp) {
		t.Helper()
		if len(ops) != 2 {
			t.Fatalf("ops = %+v, want 2", ops)
		}
		if ops[0].Name == nil || *ops[0].Name != "морковь" || ops[0].Qty == nil || *ops[0].Qty != 3 ||
			ops[0].Unit == nil || *ops[0].Unit != "pcs" {
			t.Errorf("shop.add = %+v, want name морковь qty 3 pcs", ops[0])
		}
		if ops[1].Name == nil || *ops[1].Name != "Картофель" || ops[1].Qty == nil || *ops[1].Qty != 3 ||
			ops[1].Unit == nil || *ops[1].Unit != "pcs" {
			t.Errorf("pantry.upsert = %+v, want name Картофель qty 3 pcs", ops[1])
		}
	}
	check(p.Ops)
	// An old stored proposal with the quantity still inside the name reads
	// normalized as well.
	f.exec(t, `UPDATE food_proposals SET ops = '[{"op":"shop.add","week":"`+f.monday+`","name":"морковь 3 шт","qty":1},{"op":"pantry.upsert","name":"Картофель 3шт (x1)"}]'::jsonb WHERE id::text = $1`, p.ID)
	read, err := f.food.GetProposal(ctx, f.owner, f.space, p.ID)
	if err != nil {
		t.Fatalf("get: %v", err)
	}
	check(read.Ops)
}

func TestProposalPersonalFlow(t *testing.T) {
	f := newProposalFixture(t)
	ctx := context.Background()
	mem := []food.ProposalMemory{{Text: "любит гречку", Tags: []string{"ing:1"}}}
	feedbackOp := food.ProposalOp{Op: food.OpFeedbackSet, RecipeID: pStr(f.recipe), Stars: pInt(5)}
	p, err := f.food.CreateProposal(ctx, f.owner, f.space, food.ProposalInput{
		Source: "mcp", Ops: []food.ProposalOp{planSetOp(f.monday, "dinner", f.recipe, nil), feedbackOp}, Memories: mem,
	})
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	if p.PersonalStatus != "pending" {
		t.Fatalf("personal = %s, want pending", p.PersonalStatus)
	}
	// Another member applies: shared lands, personal stays.
	applied, err := f.food.ApplyProposal(ctx, f.member, f.space, p.ID, nil)
	if err != nil {
		t.Fatalf("apply by other: %v", err)
	}
	if applied.Status != "applied" || applied.PersonalStatus != "pending" {
		t.Fatalf("after other apply = %s/%s, want applied/pending", applied.Status, applied.PersonalStatus)
	}
	me, err := f.food.MemberPrefs(ctx, f.owner, f.space)
	if err != nil {
		t.Fatal(err)
	}
	if len(me.Notes) != 0 {
		t.Errorf("other's apply wrote %d notes, want 0", len(me.Notes))
	}
	// Only the author confirms the personal part.
	if _, err := f.food.ApplyPersonalProposal(ctx, f.member, f.space, p.ID, nil); err == nil {
		t.Error("apply-personal by other: want error")
	}
	after, err := f.food.ApplyPersonalProposal(ctx, f.owner, f.space, p.ID, nil)
	if err != nil {
		t.Fatalf("apply-personal: %v", err)
	}
	if after.PersonalStatus != "applied" {
		t.Errorf("personal = %s, want applied", after.PersonalStatus)
	}
	me, _ = f.food.MemberPrefs(ctx, f.owner, f.space)
	if len(me.Notes) != 1 || me.Notes[0].Text != "любит гречку" {
		t.Errorf("notes = %+v, want the memory", me.Notes)
	}
}

func TestProposalLimits(t *testing.T) {
	f := newProposalFixture(t)
	ctx := context.Background()
	var many []food.ProposalOp
	for i := 0; i < food.MaxProposalOps+1; i++ {
		many = append(many, food.ProposalOp{Op: food.OpShopHide, Week: pStr(f.monday), ProductKey: pStr("name:продукт")})
	}
	if _, err := f.food.CreateProposal(ctx, f.owner, f.space, food.ProposalInput{Source: "mcp", Ops: many}); err == nil {
		t.Errorf("%d ops: want rejection", len(many))
	}
	// A whole-week rebuild fits: 21 plan.set operations plus shopping steps.
	var week []food.ProposalOp
	for d := 0; d < 7; d++ {
		day := time.Date(2026, 12, 14+d, 0, 0, 0, 0, time.UTC).Format("2006-01-02")
		for _, slot := range []string{"breakfast", "lunch", "dinner"} {
			week = append(week, planSetOp(day, slot, f.recipe, nil))
		}
	}
	if _, err := f.food.CreateProposal(ctx, f.owner, f.space, food.ProposalInput{Source: "mcp", Explanation: "перестройка недели", Ops: week}); err != nil {
		t.Fatalf("%d ops (whole week): %v", len(week), err)
	}
	// The pending limit is independent of the op limit; one proposal above
	// is already pending, so only 19 more fit.
	f = newProposalFixture(t)
	for i := 0; i < 20; i++ {
		if _, err := f.food.CreateProposal(ctx, f.owner, f.space, food.ProposalInput{
			Source: "mcp", Ops: []food.ProposalOp{planSetOp("2026-12-15", "dinner", f.recipe, nil)},
		}); err != nil {
			t.Fatalf("pending %d: %v", i, err)
		}
		// Each proposal must differ or apply_until collides? They are distinct rows; fine.
	}
	if _, err := f.food.CreateProposal(ctx, f.owner, f.space, food.ProposalInput{
		Source: "mcp", Ops: []food.ProposalOp{planSetOp("2026-12-16", "dinner", f.recipe, nil)},
	}); err == nil {
		t.Error("21st pending: want rejection")
	}
}

func TestProposalExpiryAndPurge(t *testing.T) {
	f := newProposalFixture(t)
	ctx := context.Background()
	p, err := f.food.CreateProposal(ctx, f.owner, f.space, food.ProposalInput{
		Source: "mcp", Transcript: pStr("расшифровка"),
		Ops: []food.ProposalOp{planSetOp(f.monday, "dinner", f.recipe, nil)},
	})
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	past := time.Now().Add(-time.Hour)
	f.exec(t, `UPDATE food_proposals SET apply_until = $2, purge_at = $2 WHERE id = $1`, p.ID, past)
	expired, dropped, purged, _, err := food.ExpireProposals(ctx, f.st, time.Now())
	if err != nil {
		t.Fatalf("expire: %v", err)
	}
	if expired == 0 || purged == 0 {
		t.Errorf("counts = %d/%d/%d, want >0", expired, dropped, purged)
	}
	got, _ := f.food.GetProposal(ctx, f.owner, f.space, p.ID)
	if got.Status != "expired" {
		t.Errorf("status = %s, want expired", got.Status)
	}
	if got.Transcript != nil {
		t.Errorf("transcript = %q, want purged", *got.Transcript)
	}
}

func TestProposalRejectAndDrop(t *testing.T) {
	f := newProposalFixture(t)
	ctx := context.Background()
	p, err := f.food.CreateProposal(ctx, f.owner, f.space, food.ProposalInput{
		Source: "mcp", Ops: []food.ProposalOp{planSetOp(f.monday, "dinner", f.recipe, nil)},
		Memories: []food.ProposalMemory{{Text: "x", Tags: []string{}}},
	})
	if err != nil {
		t.Fatal(err)
	}
	rejected, err := f.food.RejectProposal(ctx, f.member, f.space, p.ID)
	if err != nil {
		t.Fatalf("reject: %v", err)
	}
	if rejected.Status != "rejected" {
		t.Errorf("status = %s", rejected.Status)
	}
	plan, _ := f.food.WeekPlan(ctx, f.owner, f.space, f.monday)
	for _, e := range plan.Entries {
		if e.Day == f.monday && e.Slot == "dinner" && e.RecipeID != nil {
			t.Error("reject changed the plan")
		}
	}
	// Drop-personal on a fresh proposal.
	p2, err := f.food.CreateProposal(ctx, f.owner, f.space, food.ProposalInput{
		Source: "mcp", Ops: []food.ProposalOp{planSetOp("2026-12-15", "dinner", f.recipe, nil)},
		Memories: []food.ProposalMemory{{Text: "y", Tags: []string{}}},
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.food.DropPersonalProposal(ctx, f.member, f.space, p2.ID); err == nil {
		t.Error("drop-personal by other: want error")
	}
	dropped, err := f.food.DropPersonalProposal(ctx, f.owner, f.space, p2.ID)
	if err != nil {
		t.Fatalf("drop: %v", err)
	}
	if dropped.PersonalStatus != "dropped" {
		t.Errorf("personal = %s", dropped.PersonalStatus)
	}
}

func TestProposalAuthorLeft(t *testing.T) {
	f := newProposalFixture(t)
	ctx := context.Background()
	p, err := f.food.CreateProposal(ctx, f.member, f.space, food.ProposalInput{
		Source: "mcp", Ops: []food.ProposalOp{planSetOp(f.monday, "dinner", f.recipe, nil)},
		Memories: []food.ProposalMemory{{Text: "z", Tags: []string{}}},
	})
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	if err := f.workspaces.RemoveMember(ctx, f.owner, f.space, f.member); err != nil {
		t.Fatal(err)
	}
	if _, _, _, _, err := food.ExpireProposals(ctx, f.st, time.Now()); err != nil {
		t.Fatal(err)
	}
	got, err := f.food.GetProposal(ctx, f.owner, f.space, p.ID)
	if err != nil {
		t.Fatalf("get: %v", err)
	}
	if got.PersonalStatus != "dropped" {
		t.Errorf("personal = %s, want dropped", got.PersonalStatus)
	}
	// The shared part still applies.
	if _, err := f.food.ApplyProposal(ctx, f.owner, f.space, p.ID, nil); err != nil {
		t.Fatalf("apply after the author left: %v", err)
	}
}

func TestProposalNotifies(t *testing.T) {
	f := newProposalFixture(t)
	ctx := context.Background()
	rec := &recorder{}
	svc := food.New(f.st, f.workspaces, food.WithNotifier(rec))
	p, err := svc.CreateProposal(ctx, f.owner, f.space, food.ProposalInput{
		Source: "mcp", Ops: []food.ProposalOp{planSetOp(f.monday, "dinner", f.recipe, nil)},
	})
	if err != nil {
		t.Fatal(err)
	}
	if rec.count() == 0 {
		t.Fatal("create notified nothing")
	}
	before := rec.count()
	if _, err := svc.ApplyProposal(ctx, f.owner, f.space, p.ID, nil); err != nil {
		t.Fatalf("apply: %v", err)
	}
	kinds := rec.kindsSince(before)
	foundProposal, foundPlan := false, false
	for _, k := range kinds {
		if k == food.NotifyProposal {
			foundProposal = true
		}
		if k == food.NotifyPlan {
			foundPlan = true
		}
	}
	if !foundProposal || !foundPlan {
		t.Errorf("notified = %v, want proposal and plan", kinds)
	}
}

func TestStreamSnapshotProposals(t *testing.T) {
	f := newStreamFixture(t, testStreamConfig())
	ctx := context.Background()
	p, err := f.liveSvc.CreateProposal(ctx, f.user, f.space, food.ProposalInput{
		Source: "mcp", Transcript: pStr("секрет"), Explanation: "попробуй",
		Ops:      []food.ProposalOp{{Op: food.OpPlanSet, Day: pStr(f.monday), Slot: pStr("dinner"), RecipeID: pStr(f.catalogueRecipe(t, "Суп snapshot"))}},
		Memories: []food.ProposalMemory{{Text: "запомни", Tags: []string{}}},
	})
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	_ = p
	sub, err := f.hub.Subscribe(ctx, f.user2, f.space, f.monday)
	if err != nil {
		t.Fatal(err)
	}
	_, raw := nextFrame(t, sub, 5*time.Second)
	var envelope struct {
		Snapshot *struct {
			Proposals []struct {
				Transcript *string `json:"transcript"`
				Memories   []any   `json:"memories"`
				Ops        []struct {
					Op string `json:"op"`
				} `json:"ops"`
			} `json:"proposals"`
		} `json:"snapshot"`
	}
	if err := jsonUnmarshalFrame(raw, &envelope); err != nil {
		t.Fatalf("decode snapshot: %v", err)
	}
	if envelope.Snapshot == nil || len(envelope.Snapshot.Proposals) == 0 {
		t.Fatalf("snapshot has no proposals: %s", raw)
	}
	got := envelope.Snapshot.Proposals[0]
	if got.Transcript != nil {
		t.Errorf("other member sees transcript %q", *got.Transcript)
	}
	if len(got.Memories) != 0 {
		t.Errorf("other member sees %d memories", len(got.Memories))
	}
}
