package food

import (
	"context"
	"io"
	"log/slog"
	"strings"
	"testing"

	"github.com/maksimkurb/cublyverse/internal/auth"
	"github.com/maksimkurb/cublyverse/internal/mcpserver"
	"github.com/maksimkurb/cublyverse/internal/store"
	"github.com/maksimkurb/cublyverse/internal/store/db"
	"github.com/maksimkurb/cublyverse/internal/store/testdb"
	"github.com/maksimkurb/cublyverse/internal/workspace"
)

type mcpEnv struct {
	t       *testing.T
	st      *store.Store
	ws      *workspace.Service
	svc     *Service
	feature *Feature
	owner   string
	member  string
	space   string
	safe    string
	unsafe  string
	monday  string
}

func newMCPEnv(t *testing.T) *mcpEnv {
	t.Helper()
	ctx := context.Background()
	url := testdb.StartMigrated(t)
	if err := store.Migrate(ctx, url, slog.New(slog.NewTextHandler(io.Discard, nil))); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	st, err := store.Open(ctx, url)
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	t.Cleanup(st.Close)
	ws := workspace.New(st)
	svc := New(st, ws)
	e := &mcpEnv{t: t, st: st, ws: ws, svc: svc, feature: NewFeature(svc), monday: "2026-12-14"}
	e.exec(`INSERT INTO food_sources (code, name) VALUES ('manual', 'Свои рецепты'), ('povarenok', 'Поварёнок') ON CONFLICT (code) DO NOTHING`)
	e.exec(`INSERT INTO food_aisles (code, name, sort) VALUES ('produce', 'Овощи', 1), ('dairy', 'Молочное', 2), ('grocery', 'Бакалея', 3), ('other', 'Прочее', 9) ON CONFLICT (code) DO NOTHING`)
	e.exec(`INSERT INTO food_cuisines (code, name, familiar) VALUES ('russian', 'Русская', true), ('other', 'Другая', false) ON CONFLICT (code) DO NOTHING`)
	e.exec(`INSERT INTO food_equipment (code, name, sort) VALUES ('stove', 'Плита', 1), ('oven', 'Духовка', 2), ('blender', 'Блендер', 3), ('mixer', 'Миксер', 4) ON CONFLICT (code) DO NOTHING`)
	e.exec(`INSERT INTO food_ingredients (name, synonyms, aisle, allergens, ml_grams) VALUES ('гречка', '{гречка,гречки}', 'grocery', '{}', 1) ON CONFLICT DO NOTHING`)
	e.exec(`INSERT INTO food_ingredients (name, synonyms, aisle, allergens, ml_grams) VALUES ('молоко', '{молоко,молока}', 'dairy', '{milk}', 1) ON CONFLICT DO NOTHING`)

	e.owner = e.user("mcp-owner")
	e.member = e.user("mcp-member")
	space, err := ws.Create(ctx, e.owner, workspace.AppFood, "Семья")
	if err != nil {
		t.Fatal(err)
	}
	e.space = space.ID
	if err := ws.AddMember(ctx, e.owner, e.space, e.member); err != nil {
		t.Fatal(err)
	}

	// Safe catalogue recipe: гречка, no allergens, stove, dinner-friendly.
	e.safe = e.recipe("Гречка с овощами", "main", nil, true)
	e.exec(`INSERT INTO food_recipe_ingredients (recipe_id, pos, raw, qty, unit, grams) VALUES ($1::uuid, 1, 'гречка 300 г', 300, 'g', 300)`, e.safe)
	e.exec(`INSERT INTO food_recipe_steps (recipe_id, pos, text) VALUES ($1::uuid, 0, 'Сварить.')`, e.safe)
	e.exec(`INSERT INTO food_recipe_equipment (recipe_id, equipment_code) VALUES ($1::uuid, 'stove')`, e.safe)
	// Unsafe catalogue recipe: молоко, allergen milk.
	e.unsafe = e.recipe("Молочная каша", "porridge", []string{"milk"}, true)
	e.exec(`INSERT INTO food_recipe_ingredients (recipe_id, pos, ingredient_id, raw, qty, unit, grams)
		SELECT $1::uuid, 1, id, 'молоко 500 мл', 500, 'ml', 500 FROM food_ingredients WHERE name = 'молоко'`, e.unsafe)
	e.exec(`INSERT INTO food_recipe_steps (recipe_id, pos, text) VALUES ($1::uuid, 0, 'Сварить.')`, e.unsafe)
	e.exec(`INSERT INTO food_recipe_equipment (recipe_id, equipment_code) VALUES ($1::uuid, 'stove')`, e.unsafe)

	return e
}

func (e *mcpEnv) exec(query string, args ...any) {
	e.t.Helper()
	if _, err := e.st.Pool().Exec(context.Background(), query, args...); err != nil {
		e.t.Fatalf("%s: %v", query, err)
	}
}

func (e *mcpEnv) user(subject string) string {
	e.t.Helper()
	email := subject + "@example.com"
	name := subject
	u, err := e.st.Queries().CreateUser(context.Background(), db.CreateUserParams{
		OidcIssuer: "https://idp.example.com", OidcSubject: subject, Email: &email, DisplayName: &name,
	})
	if err != nil {
		e.t.Fatalf("create user: %v", err)
	}
	return workspace.FormatID(u.ID)
}

func (e *mcpEnv) recipe(title, dish string, allergens []string, matched bool) string {
	e.t.Helper()
	if allergens == nil {
		allergens = []string{}
	}
	var id string
	err := e.st.Pool().QueryRow(context.Background(),
		`INSERT INTO food_recipes (source, source_id, title, servings, cuisine, dish_type, rating_bayes, rating_count, allergens, all_matched)
		 VALUES ('povarenok', $1, $2, 2, 'russian', $3, 4.5, 10, $4, $5) RETURNING id::text`,
		"mcp-"+title, title, dish, allergens, matched).Scan(&id)
	if err != nil {
		e.t.Fatalf("insert recipe: %v", err)
	}
	e.exec(`UPDATE food_recipes SET dedupe_key = 'k-' || $1 WHERE id = $2::uuid`, "mcp-"+title, id)
	return id
}

func (e *mcpEnv) ctxWith(user string, scopes ...string) context.Context {
	return mcpserver.WithPrincipal(context.Background(), mcpserver.Principal{ID: user, Scopes: scopes})
}

func (e *mcpEnv) count(table string) int {
	e.t.Helper()
	var n int
	if err := e.st.Pool().QueryRow(context.Background(), "SELECT count(*) FROM "+table).Scan(&n); err != nil {
		e.t.Fatalf("count %s: %v", table, err)
	}
	return n
}

func strPtr(s string) *string { return &s }

// Every read tool needs food:read and the propose tool needs food:propose.
func TestFoodMCPScopeEnforcement(t *testing.T) {
	e := newMCPEnv(t)
	read := e.ctxWith(e.owner, auth.ScopeFoodRead)
	proposeOnly := e.ctxWith(e.owner, auth.ScopeFoodPropose)
	none := e.ctxWith(e.owner)

	if _, _, err := e.feature.mcpRecipeSearch(none, nil, foodRecipeSearchInput{}); err == nil || !strings.Contains(err.Error(), "insufficient scope") {
		t.Errorf("search without scope = %v, want insufficient scope", err)
	}
	if _, _, err := e.feature.mcpRecipeSearch(proposeOnly, nil, foodRecipeSearchInput{}); err == nil || !strings.Contains(err.Error(), "insufficient scope") {
		t.Errorf("search with propose scope = %v, want insufficient scope", err)
	}
	if _, _, err := e.feature.mcpRecipeSearch(read, nil, foodRecipeSearchInput{}); err != nil {
		t.Errorf("search with read scope = %v, want nil", err)
	}
	if _, _, err := e.feature.mcpRecipeGet(read, nil, foodRecipeGetInput{RecipeID: e.safe}); err != nil {
		t.Errorf("get with read scope = %v, want nil", err)
	}
	if _, _, err := e.feature.mcpPlanGet(read, nil, foodPlanGetInput{}); err != nil {
		t.Errorf("plan get with read scope = %v, want nil", err)
	}
	if _, _, err := e.feature.mcpPlanSuggest(read, nil, foodPlanSuggestInput{Day: e.monday, Slot: "dinner"}); err != nil {
		t.Errorf("suggest with read scope = %v, want nil", err)
	}
	if _, _, err := e.feature.mcpPantryList(read, nil, foodPantryListInput{}); err != nil {
		t.Errorf("pantry with read scope = %v, want nil", err)
	}
	if _, _, err := e.feature.mcpShoppingList(read, nil, foodShoppingListInput{}); err != nil {
		t.Errorf("shopping with read scope = %v, want nil", err)
	}
	if _, _, err := e.feature.mcpPrefsGet(read, nil, foodPrefsGetInput{}); err != nil {
		t.Errorf("prefs with read scope = %v, want nil", err)
	}
	if _, _, err := e.feature.mcpPropose(read, nil, foodProposeInput{
		Explanation: "x",
		Ops:         []foodProposalOp{{Op: OpPlanClear, Day: strPtr(e.monday), Slot: strPtr("dinner")}},
	}); err == nil || !strings.Contains(err.Error(), "insufficient scope") {
		t.Errorf("propose with read scope = %v, want insufficient scope", err)
	}
	if _, _, err := e.feature.mcpPropose(none, nil, foodProposeInput{
		Explanation: "x",
		Ops:         []foodProposalOp{{Op: OpPlanClear, Day: strPtr(e.monday), Slot: strPtr("dinner")}},
	}); err == nil || !strings.Contains(err.Error(), "insufficient scope") {
		t.Errorf("propose without scope = %v, want insufficient scope", err)
	}
}

// Read tools change nothing: no proposals, no plan rows, no pantry rows.
func TestFoodMCPReadsDoNotMutate(t *testing.T) {
	e := newMCPEnv(t)
	ctx := e.ctxWith(e.owner, auth.ScopeFoodRead)

	before := map[string]int{
		"food_proposals":       e.count("food_proposals"),
		"food_plan_entries":    e.count("food_plan_entries"),
		"food_pantry_items":    e.count("food_pantry_items"),
		"food_shopping_manual": e.count("food_shopping_manual"),
	}
	if _, _, err := e.feature.mcpRecipeSearch(ctx, nil, foodRecipeSearchInput{Query: "гречка"}); err != nil {
		t.Fatalf("search: %v", err)
	}
	if _, _, err := e.feature.mcpRecipeGet(ctx, nil, foodRecipeGetInput{RecipeID: e.safe}); err != nil {
		t.Fatalf("get: %v", err)
	}
	if _, _, err := e.feature.mcpPlanGet(ctx, nil, foodPlanGetInput{Week: e.monday}); err != nil {
		t.Fatalf("plan: %v", err)
	}
	if _, _, err := e.feature.mcpPlanSuggest(ctx, nil, foodPlanSuggestInput{Day: e.monday, Slot: "dinner"}); err != nil {
		t.Fatalf("suggest: %v", err)
	}
	if _, _, err := e.feature.mcpPantryList(ctx, nil, foodPantryListInput{}); err != nil {
		t.Fatalf("pantry: %v", err)
	}
	if _, _, err := e.feature.mcpShoppingList(ctx, nil, foodShoppingListInput{Week: e.monday}); err != nil {
		t.Fatalf("shopping: %v", err)
	}
	if _, _, err := e.feature.mcpPrefsGet(ctx, nil, foodPrefsGetInput{}); err != nil {
		t.Fatalf("prefs: %v", err)
	}
	for table, n := range before {
		if got := e.count(table); got != n {
			t.Errorf("%s grew %d -> %d after reads", table, n, got)
		}
	}
}

// food_propose creates a pending proposal and nothing else.
func TestFoodMCPProposeCreatesOnlyProposal(t *testing.T) {
	e := newMCPEnv(t)
	ctx := e.ctxWith(e.owner, auth.ScopeFoodPropose)

	plansBefore := e.count("food_plan_entries")
	pantryBefore := e.count("food_pantry_items")

	day := e.monday
	_, out, err := e.feature.mcpPropose(ctx, nil, foodProposeInput{
		Space:       e.space,
		Explanation: "Поставить гречку на ужин",
		Ops:         []foodProposalOp{{Op: OpPlanSet, Day: &day, Slot: strPtr("dinner"), RecipeID: &e.safe}},
		Memories:    []foodProposalMemory{{Text: "любит гречку"}},
	})
	if err != nil {
		t.Fatalf("propose: %v", err)
	}
	if out.Status != "pending" || out.OpsCount != 1 || out.MemoriesCount != 1 {
		t.Errorf("proposal = %+v, want pending with 1 op and 1 memory", out)
	}
	if got := e.count("food_proposals"); got != 1 {
		t.Errorf("proposals = %d, want 1", got)
	}
	if got := e.count("food_plan_entries"); got != plansBefore {
		t.Errorf("plan entries changed %d -> %d, propose must not apply", plansBefore, got)
	}
	if got := e.count("food_pantry_items"); got != pantryBefore {
		t.Errorf("pantry changed %d -> %d, propose must not apply", pantryBefore, got)
	}
	if !strings.HasPrefix(out.ID, "") || len(out.ID) == 0 {
		t.Errorf("proposal id is empty")
	}
}

// Search and suggest hide the unsafe dish; the card shows it with unsafe_for.
func TestFoodMCPSearchSuggestFilterUnsafe(t *testing.T) {
	e := newMCPEnv(t)
	ctx := context.Background()
	if _, err := e.svc.UpdateMemberPrefs(ctx, e.member, e.space, MemberPrefsPatch{Allergens: &[]string{"milk"}}); err != nil {
		t.Fatalf("set allergy: %v", err)
	}
	read := e.ctxWith(e.owner, auth.ScopeFoodRead)

	_, searchOut, err := e.feature.mcpRecipeSearch(read, nil, foodRecipeSearchInput{Query: "каша"})
	if err != nil {
		t.Fatalf("search: %v", err)
	}
	for _, item := range searchOut.Items {
		if item.ID == e.unsafe {
			t.Errorf("search returned the unsafe recipe %q", item.Title)
		}
	}
	_, cardOut, err := e.feature.mcpRecipeGet(read, nil, foodRecipeGetInput{RecipeID: e.unsafe})
	if err != nil {
		t.Fatalf("get unsafe: %v", err)
	}
	if len(cardOut.UnsafeFor) == 0 {
		t.Errorf("unsafe card has no unsafe_for, want the allergic member")
	}
	_, suggestOut, err := e.feature.mcpPlanSuggest(read, nil, foodPlanSuggestInput{Day: e.monday, Slot: "dinner"})
	if err != nil {
		t.Fatalf("suggest: %v", err)
	}
	for _, item := range suggestOut.Items {
		if item.RecipeID == e.unsafe {
			t.Errorf("suggest returned the unsafe recipe %q", item.Title)
		}
	}
}

// prefs_get exposes no foreign notes or notify settings.
func TestFoodMCPPrefsPrivacy(t *testing.T) {
	e := newMCPEnv(t)
	ctx := context.Background()
	if _, err := e.svc.UpdateMemberPrefs(ctx, e.owner, e.space, MemberPrefsPatch{Allergens: &[]string{"milk"}}); err != nil {
		t.Fatalf("owner prefs: %v", err)
	}
	// Owner note via a proposal memory (source mcp lands in notes).
	ownerCtx := e.ctxWith(e.owner, auth.ScopeFoodPropose, auth.ScopeFoodRead)
	day := e.monday
	if _, _, err := e.feature.mcpPropose(ownerCtx, nil, foodProposeInput{
		Space: e.space, Explanation: "заметка",
		Ops:      []foodProposalOp{{Op: OpPlanClear, Day: &day, Slot: strPtr("dinner")}},
		Memories: []foodProposalMemory{{Text: "секрет владельца"}},
	}); err != nil {
		t.Fatalf("propose memory: %v", err)
	}
	read := e.ctxWith(e.member, auth.ScopeFoodRead)
	_, out, err := e.feature.mcpPrefsGet(read, nil, foodPrefsGetInput{Space: e.space})
	if err != nil {
		t.Fatalf("prefs get: %v", err)
	}
	for _, m := range out.Members {
		if m.UserID == e.owner && len(m.Allergens) == 0 {
			t.Errorf("owner allergens are hidden, want them visible")
		}
	}
	if len(out.Mine.Notes) != 0 {
		t.Errorf("member mine.notes = %v, want empty", out.Mine.Notes)
	}
	// The caller's own notes are visible to them.
	ownerRead := e.ctxWith(e.owner, auth.ScopeFoodRead)
	_, mine, err := e.feature.mcpPrefsGet(ownerRead, nil, foodPrefsGetInput{Space: e.space})
	if err != nil {
		t.Fatalf("owner prefs get: %v", err)
	}
	if len(mine.Mine.Notes) != 0 {
		t.Errorf("owner mine.notes = %v, want empty (memories wait for apply)", mine.Mine.Notes)
	}
}

// Validation happens before any write: bad input never creates a proposal.
func TestFoodMCPProposeValidation(t *testing.T) {
	e := newMCPEnv(t)
	ctx := e.ctxWith(e.owner, auth.ScopeFoodPropose)
	day := e.monday

	cases := map[string]foodProposeInput{
		"empty explanation":      {Space: e.space, Ops: []foodProposalOp{{Op: OpPlanClear, Day: &day, Slot: strPtr("dinner")}}},
		"empty ops and memories": {Space: e.space, Explanation: "x"},
		"unknown op":             {Space: e.space, Explanation: "x", Ops: []foodProposalOp{{Op: "plan.fly"}}},
		"unsafe recipe":          {Space: e.space, Explanation: "x", Ops: []foodProposalOp{{Op: OpPlanSet, Day: &day, Slot: strPtr("dinner"), RecipeID: &e.unsafe}}},
	}
	// The unsafe case needs an allergy in the space.
	if _, err := e.svc.UpdateMemberPrefs(context.Background(), e.member, e.space, MemberPrefsPatch{Allergens: &[]string{"milk"}}); err != nil {
		t.Fatalf("set allergy: %v", err)
	}
	for name, in := range cases {
		if name == "empty explanation" {
			in.Explanation = "   "
		}
		if _, _, err := e.feature.mcpPropose(ctx, nil, in); err == nil {
			t.Errorf("%s: want error, got nil", name)
		}
	}
	// Too many operations.
	var many []foodProposalOp
	for i := 0; i < MaxProposalOps+1; i++ {
		many = append(many, foodProposalOp{Op: OpPlanClear, Day: &day, Slot: strPtr("dinner")})
	}
	if _, _, err := e.feature.mcpPropose(ctx, nil, foodProposeInput{Space: e.space, Explanation: "x", Ops: many}); err == nil {
		t.Errorf("too many ops: want error")
	}
	if n := e.count("food_proposals"); n != 0 {
		t.Errorf("proposals = %d after rejected inputs, want 0", n)
	}

	// A foreign warehouse id never opens food data.
	warehouse, err := e.ws.Create(context.Background(), e.owner, workspace.AppWarehouse, "Склад")
	if err != nil {
		t.Fatalf("warehouse: %v", err)
	}
	if _, _, err := e.feature.mcpRecipeSearch(e.ctxWith(e.owner, auth.ScopeFoodRead), nil, foodRecipeSearchInput{Space: warehouse.ID}); err == nil {
		t.Errorf("warehouse id: want error")
	}
}

// Output limits keep answers small.
func TestFoodMCPOutputLimits(t *testing.T) {
	e := newMCPEnv(t)
	read := e.ctxWith(e.owner, auth.ScopeFoodRead)
	if _, _, err := e.feature.mcpRecipeSearch(read, nil, foodRecipeSearchInput{Limit: foodMCPSearchMaxLimit + 1}); err == nil {
		t.Errorf("search over limit: want error")
	}
	if _, _, err := e.feature.mcpPlanSuggest(read, nil, foodPlanSuggestInput{Day: e.monday, Slot: "dinner", Limit: foodMCPSuggestMax + 1}); err == nil {
		t.Errorf("suggest over limit: want error")
	}
	if _, _, err := e.feature.mcpPantryList(read, nil, foodPantryListInput{Limit: foodMCPListMaxLimit + 1}); err == nil {
		t.Errorf("pantry over limit: want error")
	}
	if _, _, err := e.feature.mcpShoppingList(read, nil, foodShoppingListInput{Limit: foodMCPListMaxLimit + 1}); err == nil {
		t.Errorf("shopping over limit: want error")
	}
}

// food_import_url starts an import job and returns ids (scope food:propose).
func TestFoodMCPImportURL(t *testing.T) {
	e := newMCPEnv(t)
	e.svc.importFetch = fakeImportFetcher{}
	e.svc.importAsync = false
	ctx := e.ctxWith(e.owner, auth.ScopeFoodPropose)

	_, out, err := e.feature.mcpImportURL(ctx, nil, foodImportURLInput{
		Space: e.space,
		URL:   "https://example.ru/recipe",
	})
	if err != nil {
		t.Fatalf("import_url: %v", err)
	}
	if out.JobID == "" || out.RecipeID == nil || *out.RecipeID == "" {
		t.Fatalf("import out = %+v", out)
	}
	if out.State != "pending" {
		t.Errorf("state = %q, want pending (async off in tests)", out.State)
	}
	if out.ReviewURL != nil {
		t.Errorf("review_url = %v, want nil without a web app URL", *out.ReviewURL)
	}
	// A read-only token cannot start imports.
	if _, _, err := e.feature.mcpImportURL(e.ctxWith(e.owner, auth.ScopeFoodRead), nil, foodImportURLInput{
		Space: e.space, URL: "https://example.ru/recipe",
	}); err == nil {
		t.Error("food:read token started an import")
	}
	// A bad URL is a readable error, not a crash.
	if _, _, err := e.feature.mcpImportURL(ctx, nil, foodImportURLInput{
		Space: e.space, URL: "not a url",
	}); err == nil {
		t.Error("bad URL accepted")
	}
}

type fakeImportFetcher struct{}

func (fakeImportFetcher) FetchPage(context.Context, string) ([]byte, error) {
	return []byte("<html></html>"), nil
}

func (fakeImportFetcher) FetchImage(context.Context, string) ([]byte, error) {
	return nil, context.DeadlineExceeded
}

// food_shopping_add takes a number in the name and a number without a unit in
// the product's default unit.
func TestFoodMCPShoppingAddDefaultUnit(t *testing.T) {
	e := newMCPEnv(t)
	e.exec(`UPDATE food_ingredients SET suggest_qty = 1, suggest_unit = 'l' WHERE name = 'молоко'`)
	ctx := e.ctxWith(e.owner, auth.ScopeFoodPropose)
	qty := 3.0
	if _, _, err := e.feature.mcpShoppingAdd(ctx, nil, foodShoppingAddInput{
		foodSpace: foodSpace{Space: e.space},
		Items:     []foodShoppingAddItem{{Name: "Молоко 2"}, {Name: "молоко", Qty: &qty}},
	}); err != nil {
		t.Fatalf("shopping add: %v", err)
	}
	var n int
	if err := e.st.Pool().QueryRow(context.Background(),
		`SELECT count(*) FROM food_shopping_manual WHERE unit = 'l' AND name IN ('Молоко', 'молоко') AND qty IN (2, 3)`).Scan(&n); err != nil {
		t.Fatal(err)
	}
	if n != 2 {
		t.Errorf("lines in litres = %d, want 2", n)
	}
}

// food_recipe_save creates a whole recipe, then changes only the sent fields.
func TestFoodMCPRecipeSave(t *testing.T) {
	e := newMCPEnv(t)
	ctx := e.ctxWith(e.owner, auth.ScopeFoodPropose)
	space := foodSpace{Space: e.space}

	_, created, err := e.feature.mcpRecipeSave(ctx, nil, foodRecipeSaveInput{
		foodSpace: space, Title: strPtr("Каша бабушки"),
		Ingredients: []string{"гречка 200 г", "неведомая приправа 1 г"},
		Steps:       []string{"Сварить гречку.", "Подать."},
	})
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	if !created.Created || created.Steps != 2 || len(created.Unrecognized) != 1 {
		t.Fatalf("created = %+v", created)
	}

	_, renamed, err := e.feature.mcpRecipeSave(ctx, nil, foodRecipeSaveInput{
		foodSpace: space, RecipeID: created.RecipeID, Title: strPtr("Каша"),
	})
	if err != nil {
		t.Fatalf("rename: %v", err)
	}
	if renamed.Created || renamed.Title != "Каша" || renamed.Steps != 2 {
		t.Errorf("renamed = %+v", renamed)
	}

	_, cleared, err := e.feature.mcpRecipeSave(ctx, nil, foodRecipeSaveInput{
		foodSpace: space, RecipeID: created.RecipeID, Steps: []string{},
	})
	if err != nil {
		t.Fatalf("clear steps: %v", err)
	}
	if cleared.Steps != 0 {
		t.Errorf("steps = %d, want 0", cleared.Steps)
	}

	// A catalogue recipe cannot be changed, a read-only token cannot write.
	if _, _, err := e.feature.mcpRecipeSave(ctx, nil, foodRecipeSaveInput{
		foodSpace: space, RecipeID: e.safe, Title: strPtr("Чужой"),
	}); err == nil {
		t.Error("catalogue recipe changed")
	}
	if _, _, err := e.feature.mcpRecipeSave(e.ctxWith(e.owner, auth.ScopeFoodRead), nil, foodRecipeSaveInput{
		foodSpace: space, RecipeID: created.RecipeID, Title: strPtr("Нет"),
	}); err == nil {
		t.Error("food:read token saved a recipe")
	}
}

// A cake is filed as a dessert by its title and opens with its own portions,
// with small amounts left exact.
func TestFoodRecipeCardWholeDishServings(t *testing.T) {
	e := newMCPEnv(t)
	ctx := e.ctxWith(e.owner, auth.ScopeFoodPropose, auth.ScopeFoodRead)
	space := foodSpace{Space: e.space}
	servings := 4
	_, saved, err := e.feature.mcpRecipeSave(ctx, nil, foodRecipeSaveInput{
		foodSpace: space, Title: strPtr("Торт бабушки"), Servings: &servings,
		Ingredients: []string{"гречка 7 г"},
	})
	if err != nil {
		t.Fatalf("save: %v", err)
	}
	card, err := e.svc.RecipeCard(ctx, e.owner, e.space, saved.RecipeID, nil)
	if err != nil {
		t.Fatalf("card: %v", err)
	}
	if card.DishType != "dessert" || card.Servings != 4 || card.Ingredients[0].Display != "7 г" {
		t.Errorf("card = %s, %d servings, %q", card.DishType, card.Servings, card.Ingredients[0].Display)
	}
}
