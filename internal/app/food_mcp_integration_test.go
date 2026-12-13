package app_test

import (
	"context"
	"strings"
	"testing"

	"github.com/maksimkurb/cublyverse/internal/auth"
	"github.com/maksimkurb/cublyverse/internal/workspace"
)

// TestFoodMCP covers the food tools on the single endpoint: tool list,
// reads, a proposal that changes nothing until a person applies it, scopes
// and isolation between users.
func TestFoodMCP(t *testing.T) {
	env := newMCPTestApp(t)
	ctx := context.Background()

	spaces := workspace.New(env.app.Store())
	foodSpace, err := spaces.Create(ctx, env.user.ID, workspace.AppFood, "Семья")
	if err != nil {
		t.Fatal(err)
	}
	const monday = "2026-12-14"
	env.app.Store().Pool().Exec(ctx, `INSERT INTO food_sources (code, name) VALUES ('manual', 'Свои рецепты') ON CONFLICT (code) DO NOTHING`)
	var recipeID string
	err = env.app.Store().Pool().QueryRow(ctx,
		`INSERT INTO food_recipes (source, source_id, title, servings, dish_type, rating_bayes, rating_count, allergens, all_matched)
		 VALUES ('manual', 'mcp-grechka', 'Гречка', 2, 'main', 4.5, 10, '{}', true)
		 RETURNING id::text`).Scan(&recipeID)
	if err != nil {
		t.Fatalf("insert recipe: %v", err)
	}

	const path = "/mcp"
	full := env.issueToken(auth.ScopeFoodRead, auth.ScopeFoodPropose)
	session, err := env.connectAt(path, full)
	if err != nil {
		t.Fatalf("connect mcp endpoint: %v", err)
	}
	tools, err := session.ListTools(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	have := map[string]bool{}
	for _, tool := range tools.Tools {
		have[tool.Name] = true
	}
	for _, want := range []string{
		"food_recipe_search", "food_recipe_get", "food_plan_get", "food_plan_suggest",
		"food_pantry_list", "food_shopping_list", "food_prefs_get", "food_propose",
	} {
		if !have[want] {
			t.Errorf("endpoint lacks %s; has %v", want, tools.Tools)
		}
	}

	searched := env.call(session, "food_recipe_search", map[string]any{"query": "гречка"})
	if searched.IsError {
		t.Fatalf("food_recipe_search: %s", toolText(searched))
	}
	if !strings.Contains(toolText(searched), "Гречка") {
		t.Errorf("food_recipe_search does not show the recipe: %s", toolText(searched))
	}
	got := env.call(session, "food_recipe_get", map[string]any{"recipe_id": recipeID})
	if got.IsError {
		t.Fatalf("food_recipe_get: %s", toolText(got))
	}
	planned := env.call(session, "food_plan_get", map[string]any{"week": monday})
	if planned.IsError {
		t.Fatalf("food_plan_get: %s", toolText(planned))
	}
	suggested := env.call(session, "food_plan_suggest", map[string]any{"day": monday, "slot": "dinner"})
	if suggested.IsError {
		t.Fatalf("food_plan_suggest: %s", toolText(suggested))
	}
	if pantried := env.call(session, "food_pantry_list", map[string]any{}); pantried.IsError {
		t.Fatalf("food_pantry_list: %s", toolText(pantried))
	}
	if shopped := env.call(session, "food_shopping_list", map[string]any{"week": monday}); shopped.IsError {
		t.Fatalf("food_shopping_list: %s", toolText(shopped))
	}
	if prefs := env.call(session, "food_prefs_get", map[string]any{}); prefs.IsError {
		t.Fatalf("food_prefs_get: %s", toolText(prefs))
	}

	// A proposal is created, but the plan stays empty until a person applies it.
	proposed := env.call(session, "food_propose", map[string]any{
		"explanation": "Поставить гречку на ужин",
		"ops":         []any{map[string]any{"op": "plan.set", "day": monday, "slot": "dinner", "recipe_id": recipeID}},
	})
	if proposed.IsError {
		t.Fatalf("food_propose: %s", toolText(proposed))
	}
	after := env.call(session, "food_plan_get", map[string]any{"week": monday})
	if after.IsError {
		t.Fatalf("food_plan_get after propose: %s", toolText(after))
	}
	if strings.Contains(toolText(after), "Гречка") {
		t.Errorf("propose applied directly: plan shows the recipe before a person confirms: %s", toolText(after))
	}
	var proposals int
	if err := env.app.Store().Pool().QueryRow(ctx, `SELECT count(*) FROM food_proposals`).Scan(&proposals); err != nil {
		t.Fatalf("count proposals: %v", err)
	}
	if proposals != 1 {
		t.Errorf("food_proposals = %d, want 1", proposals)
	}

	// A read-only token cannot propose; a token without food scopes cannot read.
	readOnly, err := env.connectAt(path, env.issueToken(auth.ScopeFoodRead))
	if err != nil {
		t.Fatal(err)
	}
	if denied := env.call(readOnly, "food_propose", map[string]any{
		"explanation": "x",
		"ops":         []any{map[string]any{"op": "plan.clear", "day": monday, "slot": "dinner"}},
	}); !denied.IsError {
		t.Fatal("read-only token must not propose")
	}
	bare, err := env.connectAt(path, env.issueToken(auth.ScopeProfileRead))
	if err != nil {
		t.Fatal(err)
	}
	if denied := env.call(bare, "food_recipe_search", map[string]any{}); !denied.IsError {
		t.Fatal("token without food:read must not search")
	}

	// A user outside the space cannot reach it.
	stranger := env.createUser("food-stranger")
	other, err := env.connectAt(path, env.issueTokenFor(stranger, auth.ScopeFoodRead, auth.ScopeFoodPropose))
	if err != nil {
		t.Fatal(err)
	}
	if denied := env.call(other, "food_recipe_search", map[string]any{"space": foodSpace.ID}); !denied.IsError {
		t.Fatal("non-member must not search the space")
	}
	if denied := env.call(other, "food_propose", map[string]any{
		"space":       foodSpace.ID,
		"explanation": "x",
		"ops":         []any{map[string]any{"op": "plan.clear", "day": monday, "slot": "dinner"}},
	}); !denied.IsError {
		t.Fatal("non-member must not propose into the space")
	}
}
