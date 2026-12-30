package food

// Voice dialog tools (DESIGN section 7): the OpenAI tools the voice agent
// may call, executed by this service (never by an external MCP server, so
// switching the chat provider cannot lose them). Each tool is ONE registry
// entry here. Read tools mirror the MCP read tools of mcp.go but answer
// compact JSON (ids, names, quantities, capped rows) so a conversation
// stays cheap; food_propose strictly validates exactly like the legacy
// submit_proposal answer (validateProposalOps via CreateProposal) — nothing
// is written to plan/lists until a person accepts the proposal.
// food_recipe_quick, the timers and food_pantry_update write immediately; the
// latter is undone from its chat card (UndoPantryBatch).

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/maksimkurb/cublyverse/internal/features/food/agent"
	"github.com/maksimkurb/cublyverse/internal/workspace"
)

// voiceToolCall is the execution context of one tool call of a dialog turn.
type voiceToolCall struct {
	svc       *Service
	conv      *voiceConversation
	userText  string // transcript/text of the current user turn (proposal transcript)
	screen    string
	week      string
	userID    string
	workspace string
	// pantryApplied holds the food_pantry_update arguments applied in this
	// turn, so an echoed call does not add or subtract twice.
	pantryApplied map[string]bool
}

// voiceTool is one registry entry of the voice dialog.
type voiceTool struct {
	Name        string
	Description string
	Parameters  string // JSON Schema, kept short for the token budget
	ReadOnly    bool   // changes nothing: runs once per turn for equal arguments
	run         func(ctx context.Context, call *voiceToolCall, args json.RawMessage) (string, *Proposal, error)
}

// voiceToolRegistry is the full tool set in a stable order. The per-screen
// subset (voiceToolsForScreen) filters it without reordering, so the tool
// list of a screen never changes between requests of one conversation
// (prefix caching stays possible).
var voiceToolRegistry = []voiceTool{
	{
		Name:        "food_recipe_search",
		ReadOnly:    true,
		Description: "Search recipes by words, cuisine, time limit, labels, meal or dish type, with required/forbidden products and per-portion fiber/protein/kcal bounds. Returns compact ids, titles, types and nutrition. Read-only.",
		Parameters:  `{"type":"object","additionalProperties":false,"properties":{"query":{"type":"string"},"cuisine":{"type":"string"},"max_min":{"type":"integer"},"labels":{"type":"array","items":{"type":"string"}},"meal":{"type":"string"},"dish_type":{"type":"string"},"include_ingredients":{"type":"array","items":{"type":"string"}},"exclude_ingredients":{"type":"array","items":{"type":"string"}},"fiber_min":{"type":"number"},"fiber_max":{"type":"number"},"protein_min":{"type":"number"},"protein_max":{"type":"number"},"kcal_min":{"type":"number"},"kcal_max":{"type":"number"},"limit":{"type":"integer","minimum":1,"maximum":20}}}`,
		run:         voiceToolRecipeSearch,
	},
	{
		Name:        "food_plan_regenerate_day",
		Description: "Propose rebuilding one whole plan day at once: the deterministic planner re-picks the day and a PENDING proposal of plan.set operations is created (nothing is written until the person confirms it; never say it is done before that). Use it when the user asks to redo a day or dislikes several dishes of it; for one dish use food_propose plan.set instead. Returns the proposal id.",
		Parameters:  `{"type":"object","additionalProperties":false,"required":["day"],"properties":{"day":{"type":"string","description":"Calendar day YYYY-MM-DD."}}}`,
		run:         voiceToolPlanRegenerateDay,
	},
	{
		Name:        "food_recipe_get",
		ReadOnly:    true,
		Description: "One recipe by id: compact ingredients and steps. Read-only.",
		Parameters:  `{"type":"object","additionalProperties":false,"required":["recipe_id"],"properties":{"recipe_id":{"type":"string"},"servings":{"type":"integer"}}}`,
		run:         voiceToolRecipeGet,
	},
	{
		Name:        "food_plan_get",
		ReadOnly:    true,
		Description: "The week plan: entries by day and meal with recipe ids and titles. Read-only.",
		Parameters:  `{"type":"object","additionalProperties":false,"properties":{"week":{"type":"string"}}}`,
		run:         voiceToolPlanGet,
	},
	{
		Name:        "food_plan_suggest",
		ReadOnly:    true,
		Description: "Planner candidates with reasons: for one day+slot, or (without them) for the empty slots of the week. Read-only.",
		Parameters:  `{"type":"object","additionalProperties":false,"properties":{"week":{"type":"string"},"day":{"type":"string"},"slot":{"type":"string"},"limit":{"type":"integer","minimum":1,"maximum":10}}}`,
		run:         voiceToolPlanSuggest,
	},
	{
		Name:        "food_pantry_list",
		ReadOnly:    true,
		Description: "Rows at home (Дома) with ids, quantities, levels and locations. Read-only.",
		Parameters:  `{"type":"object","additionalProperties":false,"properties":{"limit":{"type":"integer","minimum":1,"maximum":100}}}`,
		run:         voiceToolPantryList,
	},
	{
		Name:        toolPantryUpdate,
		Description: "Write what is at home (Дома) at once, without a confirmation card (the person can undo it). Use it for every «есть / осталось / кончилось / купили / съели / в холодильнике …». Names are matched on the server: do not call food_pantry_list first. qty is the total now (change=set, default: «два банана» means 2 even if there were 4); «купили ещё два» is change=add, «съели один» is change=subtract, «кончилось» is level=out. Send unit with every qty (pcs for pieces). location only if said. mode=merge changes only what is named; mode=replace also deletes everything not named — only when the person clearly says that is all («остального нет», «давай заново»), with the top-level location when they mean one place. remove deletes products (merge only). The result has the changes, and after merge the names not mentioned (untouched).",
		Parameters:  voicePantryUpdateSchema,
		run:         voiceToolPantryUpdate,
	},
	{
		Name:        "food_shopping_list",
		ReadOnly:    true,
		Description: "The one user-managed shopping list (Купить) of the space with product keys, quantities, bought marks, at-home marks and the plan week's needed-for dishes. Read-only.",
		Parameters:  `{"type":"object","additionalProperties":false,"properties":{"week":{"type":"string"},"limit":{"type":"integer","minimum":1,"maximum":100}}}`,
		run:         voiceToolShoppingList,
	},
	{
		Name:        "food_prefs_get",
		ReadOnly:    true,
		Description: "Space settings and the speaker's own preferences (allergies, never/dislike, notes). Read-only.",
		Parameters:  `{"type":"object","additionalProperties":false,"properties":{}}`,
		run:         voiceToolPrefsGet,
	},
	{
		Name:        "food_recipe_quick",
		Description: "Create a quick recipe the family cooks from memory: a title and ingredient lines (e.g. \"макароны 300 г\"), no steps. With day+slot it is also put into that plan slot at once. Writes immediately (no confirmation card): an occupied slot or an unsafe dish leaves the recipe created but not placed and says why in place_error. Tell the user it can be completed later in the recipe editor.",
		Parameters:  `{"type":"object","additionalProperties":false,"required":["title","ingredients"],"properties":{"title":{"type":"string"},"ingredients":{"type":"array","minItems":1,"maxItems":60,"items":{"type":"string","description":"Product with optional quantity, e.g. «фарш 400 г»."}},"servings":{"type":"integer","minimum":1,"maximum":24},"day":{"type":"string","description":"Calendar day YYYY-MM-DD; together with slot."},"slot":{"type":"string","enum":["breakfast","lunch","dinner","snack"]},"leftover_days":{"type":"integer","minimum":0,"maximum":3}}}`,
		run:         voiceToolRecipeQuick,
	},
	{
		Name:        "food_timer_start",
		Description: "Start a cooking timer now (no confirmation). The person gets a message and a phone alarm when it is due.",
		Parameters:  `{"type":"object","additionalProperties":false,"required":["seconds"],"properties":{"label":{"type":"string","description":"What is cooking, in Russian."},"seconds":{"type":"integer","minimum":1,"maximum":86400}}}`,
		run:         voiceToolTimerStart,
	},
	{
		Name:        "food_timer_list",
		ReadOnly:    true,
		Description: "Running and freshly rung cooking timers with the seconds left. Read-only.",
		Parameters:  `{"type":"object","additionalProperties":false,"properties":{}}`,
		run:         voiceToolTimerList,
	},
	{
		Name:        "food_timer_cancel",
		Description: "Stop a timer by the id from food_timer_list.",
		Parameters:  `{"type":"object","additionalProperties":false,"required":["id"],"properties":{"id":{"type":"string"}}}`,
		run:         voiceToolTimerCancel,
	},
	{
		Name:        "food_propose",
		Description: "Propose changes (plan.set/clear, shop.add/set_qty/hide, pantry.upsert/level, feedback.set) plus memories. For what is at home use food_pantry_update instead when you have it. Creates a PENDING proposal only, shown to the person as a question: nothing is written until they confirm it, so never say it is done or added before that. Use ids only from tool results. Invalid ops are rejected with an error you can correct.",
		Parameters:  voiceProposeSchema,
		run:         voiceToolPropose,
	},
}

// voiceProposeSchema is the food_propose parameters schema: the same
// operation vocabulary as the legacy submit_proposal tool.
const voiceProposeSchema = `{"type":"object","additionalProperties":false,"required":["explanation","ops"],"properties":{"explanation":{"type":"string","description":"Short Russian explanation shown above the confirmation card."},"ops":{"type":"array","maxItems":48,"items":{"type":"object","required":["op"],"additionalProperties":false,"properties":{"op":{"type":"string","enum":["plan.set","plan.clear","shop.add","shop.set_qty","shop.hide","pantry.upsert","pantry.level","feedback.set"]},"day":{"type":"string"},"slot":{"type":"string"},"recipe_id":{"type":"string"},"servings":{"type":"integer","minimum":1,"maximum":12},"expect_recipe_id":{"type":"string"},"week":{"type":"string"},"name":{"type":"string","description":"Product name only, without quantity or weight (e.g. «Картофель», never «Картофель 3шт»)."},"ingredient_id":{"type":"string"},"qty":{"type":"number","minimum":0,"description":"Quantity as a number (три → 3), separate from the name."},"unit":{"type":"string","description":"Unit code: pcs for pieces, g, kg, ml, l, tbsp, tsp, pack, bunch."},"product_key":{"type":"string"},"hidden":{"type":"boolean"},"pantry_id":{"type":"string"},"level":{"type":"string"},"location":{"type":"string"},"expires_on":{"type":"string"},"stars":{"type":"integer","minimum":1,"maximum":5},"never_suggest":{"type":"boolean"},"reason":{"type":"string"}}}},"memories":{"type":"array","items":{"type":"object","required":["text"],"additionalProperties":false,"properties":{"text":{"type":"string"},"tags":{"type":"array","items":{"type":"string"}}}}}}}`

// toolPantryUpdate writes «Дома» from the dialog without a proposal card.
const toolPantryUpdate = "food_pantry_update"

// voicePantryUpdateSchema is the food_pantry_update parameters schema
// (PantrySyncInput).
const voicePantryUpdateSchema = `{"type":"object","additionalProperties":false,"required":["mode"],"properties":{"mode":{"type":"string","enum":["merge","replace"]},"location":{"type":"string","enum":["fridge","freezer","pantry"],"description":"The one place the message is about; omit for the whole home."},"items":{"type":"array","maxItems":200,"items":{"type":"object","additionalProperties":false,"required":["name"],"properties":{"name":{"type":"string","description":"Product name only, in Russian, without quantity."},"qty":{"type":"number","minimum":0},"unit":{"type":"string","description":"pcs, g, kg, ml, l, pack, box, can, bottle, bunch. Omit when no unit was said: the number is then read in the product's unit (молоко 2 = 2 l, фарш 500 = 500 g, сметана 2 = 2 packs)."},"change":{"type":"string","enum":["set","add","subtract"]},"level":{"type":"string","enum":["have","low","out"]},"location":{"type":"string","enum":["fridge","freezer","pantry"]},"expires_on":{"type":"string","description":"YYYY-MM-DD"},"pantry_id":{"type":"string"}}}},"remove":{"type":"array","maxItems":200,"items":{"type":"string"},"description":"Product names or row ids to delete."}}}`

// voiceScreenTools maps a screen to its tool subset (names, registry order
// preserved by voiceToolsForScreen).
var voiceScreenTools = map[string][]string{
	VoiceScreenHome:    {"food_pantry_list", toolPantryUpdate, "food_shopping_list", "food_recipe_search", "food_recipe_get", "food_prefs_get", "food_recipe_quick", "food_timer_start", "food_timer_list", "food_timer_cancel", "food_propose"},
	VoiceScreenWeek:    {"food_plan_get", "food_plan_suggest", "food_plan_regenerate_day", "food_recipe_search", "food_recipe_get", "food_pantry_list", toolPantryUpdate, "food_shopping_list", "food_prefs_get", "food_recipe_quick", "food_timer_start", "food_timer_list", "food_timer_cancel", "food_propose"},
	VoiceScreenShop:    {"food_shopping_list", "food_pantry_list", toolPantryUpdate, "food_recipe_search", "food_prefs_get", "food_timer_start", "food_timer_list", "food_timer_cancel", "food_propose"},
	VoiceScreenCatalog: {"food_recipe_search", "food_recipe_get", "food_recipe_quick", "food_timer_start", "food_timer_list", "food_timer_cancel", "food_propose"},
	VoiceScreenCook:    {"food_recipe_get", "food_plan_get", toolPantryUpdate, "food_timer_start", "food_timer_list", "food_timer_cancel", "food_propose"},
	// The bot has no screen: the full chat tool set is available.
	VoiceScreenChat: {"food_plan_get", "food_plan_suggest", "food_plan_regenerate_day", "food_recipe_search", "food_recipe_get", "food_pantry_list", toolPantryUpdate, "food_shopping_list", "food_prefs_get", "food_recipe_quick", "food_timer_start", "food_timer_list", "food_timer_cancel", "food_propose"},
}

// voiceToolsForScreen returns the stable tool list of one screen.
func voiceToolsForScreen(screen string) []agent.Tool {
	names := voiceScreenTools[screen]
	want := make(map[string]bool, len(names))
	for _, n := range names {
		want[n] = true
	}
	var out []agent.Tool
	for _, t := range voiceToolRegistry {
		if want[t.Name] {
			out = append(out, agent.Tool{Name: t.Name, Description: t.Description, Parameters: json.RawMessage(t.Parameters)})
		}
	}
	return out
}

func voiceToolByName(name string) *voiceTool {
	for i := range voiceToolRegistry {
		if voiceToolRegistry[i].Name == name {
			return &voiceToolRegistry[i]
		}
	}
	return nil
}

// decodeVoiceToolArgs strictly decodes tool arguments: unknown fields are
// an error the model can correct on the next round.
func decodeVoiceToolArgs(args json.RawMessage, out any) error {
	dec := json.NewDecoder(bytes.NewReader(args))
	dec.DisallowUnknownFields()
	if err := dec.Decode(out); err != nil {
		return fmt.Errorf("неверные аргументы: %w", err)
	}
	return nil
}

// maxVoiceResultBytes bounds one tool result.
const maxVoiceResultBytes = 8000

// compactVoiceResult marshals a tool result; builders cap their rows, and
// this is the last-resort size bound for the conversation history.
func compactVoiceResult(v any) string {
	raw, err := json.Marshal(v)
	if err != nil {
		return `{"error":"результат не собирается"}`
	}
	if len(raw) > maxVoiceResultBytes {
		return `{"error":"результат слишком большой, уточните запрос"}`
	}
	return string(raw)
}

// cutToolResult bounds one tool result and says when it was cut.
func cutToolResult(s string) string {
	if len([]rune(s)) <= VoiceDialogMaxToolRunes {
		return s
	}
	return truncRunes(s, VoiceDialogMaxToolRunes) + "\n[результат обрезан]"
}

// compactListResult is compactVoiceResult for a long list: rows are dropped
// from the end, and marked as truncated, until the result fits.
func compactListResult(out map[string]any, key string, rows []map[string]any) string {
	for {
		out[key] = rows
		raw, err := json.Marshal(out)
		if err != nil || len(raw) <= maxVoiceResultBytes || len(rows) == 0 {
			return compactVoiceResult(out)
		}
		out["truncated"] = true
		rows = rows[:len(rows)*9/10]
	}
}

func clampVoiceLimit(limit, def, max int) int {
	if limit <= 0 {
		return def
	}
	if limit > max {
		return max
	}
	return limit
}

func truncRunes(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n])
}

// --- read tools (mirrors of mcp.go, compact shapes) -------------------------

func (s *Service) runVoiceTool(ctx context.Context, call *voiceToolCall, name string, args json.RawMessage) (string, *Proposal, error) {
	if len(args) == 0 {
		args = json.RawMessage(`{}`)
	}
	if call.conv != nil && call.conv.isModule {
		if name == enableToolsName {
			result, err := runEnableTools(call, args)
			return result, nil, err
		}
		if s.voiceModules == nil {
			return "", nil, fmt.Errorf("ассистент раздела недоступен")
		}
		result, err := s.voiceModules.Run(ctx, call.userID, call.workspace, call.screen, name, args)
		if err != nil {
			return "", nil, err
		}
		return result, nil, nil
	}
	tool := voiceToolByName(name)
	if tool == nil {
		return "", nil, fmt.Errorf("неизвестный инструмент %s", name)
	}
	return tool.run(ctx, call, args)
}

func voiceToolRecipeSearch(ctx context.Context, call *voiceToolCall, args json.RawMessage) (string, *Proposal, error) {
	return voiceToolRecipeSearchSvc(ctx, call, args)
}

// recipeSearchArgs is the criteria set of food_recipe_search, shared by the
// OpenAI tool and the text-protocol ```search block.
type recipeSearchArgs struct {
	Query              string   `json:"query"`
	Cuisine            string   `json:"cuisine"`
	MaxMin             *int     `json:"max_min"`
	Labels             []string `json:"labels"`
	Meal               string   `json:"meal"`
	DishType           string   `json:"dish_type"`
	IncludeIngredients []string `json:"include_ingredients"`
	ExcludeIngredients []string `json:"exclude_ingredients"`
	FiberMin           *float64 `json:"fiber_min"`
	FiberMax           *float64 `json:"fiber_max"`
	ProteinMin         *float64 `json:"protein_min"`
	ProteinMax         *float64 `json:"protein_max"`
	KcalMin            *float64 `json:"kcal_min"`
	KcalMax            *float64 `json:"kcal_max"`
	Limit              int      `json:"limit"`
}

// svc is bound below via receiver wrappers kept next to each tool for
// readability; the registry stores plain funcs, so the service is taken
// from the call context built by the dialog runner.
func voiceToolRecipeSearchSvc(ctx context.Context, call *voiceToolCall, args json.RawMessage) (string, *Proposal, error) {
	var in recipeSearchArgs
	if err := decodeVoiceToolArgs(args, &in); err != nil {
		return "", nil, err
	}
	result, err := call.svc.execRecipeSearch(ctx, call, in, 10, 20)
	if err != nil {
		return "", nil, err
	}
	return result, nil, nil
}

// execRecipeSearch runs one criteria search through SearchRecipes (the same
// safety filters as the catalogue search: unsafe and missing-equipment
// recipes hidden) and renders the compact result of food_recipe_search.
// defLimit/maxLimit bound the page (the text protocol asks for less).
func (s *Service) execRecipeSearch(ctx context.Context, call *voiceToolCall, in recipeSearchArgs, defLimit, maxLimit int) (string, error) {
	list, err := s.SearchRecipes(ctx, call.userID, call.workspace, SearchFilter{
		Q: in.Query, Cuisine: in.Cuisine, MaxMin: in.MaxMin, Labels: in.Labels,
		Meal: strings.TrimSpace(in.Meal), DishType: strings.TrimSpace(in.DishType),
		IncludeIngredients: in.IncludeIngredients, ExcludeIngredients: in.ExcludeIngredients,
		FiberMin: in.FiberMin, FiberMax: in.FiberMax, ProteinMin: in.ProteinMin, ProteinMax: in.ProteinMax,
		KcalMin: in.KcalMin, KcalMax: in.KcalMax,
		Limit: clampVoiceLimit(in.Limit, defLimit, maxLimit),
	})
	if err != nil {
		return "", err
	}
	items := make([]map[string]any, 0, len(list.Items))
	for _, it := range list.Items {
		row := map[string]any{"id": it.ID, "title": it.Title, "servings": it.Servings, "dish_type": it.DishType, "protein_kind": it.ProteinKind}
		if it.TotalMin != nil {
			row["total_min"] = *it.TotalMin
		}
		if it.Fiber != nil {
			row["fiber_g"] = *it.Fiber
		}
		if it.Protein != nil {
			row["protein_g"] = *it.Protein
		}
		if it.Kcal != nil {
			row["kcal"] = *it.Kcal
		}
		if it.Cuisine != nil {
			row["cuisine"] = *it.Cuisine
		}
		if it.RatingValue != nil {
			row["rating"] = *it.RatingValue
		}
		if it.HaveTotal > 0 {
			row["have"], row["have_total"] = it.Have, it.HaveTotal
		}
		items = append(items, row)
	}
	return compactVoiceResult(map[string]any{"items": items}), nil
}

func voiceToolPlanRegenerateDay(ctx context.Context, call *voiceToolCall, args json.RawMessage) (string, *Proposal, error) {
	var in struct {
		Day string `json:"day"`
	}
	if err := decodeVoiceToolArgs(args, &in); err != nil {
		return "", nil, err
	}
	day := strings.TrimSpace(in.Day)
	if day == "" {
		return "", nil, errors.New("day обязателен (YYYY-MM-DD)")
	}
	screen := call.screen
	proposal, err := call.svc.ProposeRegenerateDay(ctx, call.userID, call.workspace, day, "voice", &screen)
	if err != nil {
		return "", nil, err
	}
	result := compactVoiceResult(map[string]any{
		"id": proposal.ID, "status": proposal.Status,
		"ops_count": len(proposal.Ops),
		"note":      "Предложение показано человеку карточкой с вопросом; ещё ничего не записано, он подтвердит или откажется кнопкой. Не говори, что уже сделано. После этого изменения можно вернуть кнопкой на карточке.",
	})
	return result, &proposal, nil
}

func voiceToolRecipeGet(ctx context.Context, call *voiceToolCall, args json.RawMessage) (string, *Proposal, error) {
	var in struct {
		RecipeID string `json:"recipe_id"`
		Servings *int   `json:"servings"`
	}
	if err := decodeVoiceToolArgs(args, &in); err != nil {
		return "", nil, err
	}
	if strings.TrimSpace(in.RecipeID) == "" {
		return "", nil, errors.New("recipe_id обязателен")
	}
	card, err := call.svc.RecipeCard(ctx, call.userID, call.workspace, in.RecipeID, in.Servings)
	if err != nil {
		return "", nil, err
	}
	ingredients := make([]map[string]any, 0, len(card.Ingredients))
	for _, l := range card.Ingredients {
		row := map[string]any{"display": l.Display, "have": string(l.Have)}
		if l.IngredientName != nil {
			row["name"] = *l.IngredientName
		}
		ingredients = append(ingredients, row)
	}
	steps := make([]map[string]any, 0, len(card.Steps))
	for i, st := range card.Steps {
		if i >= 40 {
			break
		}
		steps = append(steps, map[string]any{"pos": st.Pos, "text": truncRunes(st.Text, 600)})
	}
	out := map[string]any{
		"id": card.ID, "title": card.Title, "servings": card.Servings,
		"ingredients": ingredients, "steps": steps,
		"have": card.Have, "have_total": card.HaveTotal,
	}
	if card.TotalMin != nil {
		out["total_min"] = *card.TotalMin
	}
	if len(card.UnsafeFor) > 0 {
		names := make([]string, 0, len(card.UnsafeFor))
		for _, m := range card.UnsafeFor {
			names = append(names, m.DisplayName)
		}
		out["unsafe_for"] = names
	}
	return compactVoiceResult(out), nil, nil
}

func voiceToolRecipeQuick(ctx context.Context, call *voiceToolCall, args json.RawMessage) (string, *Proposal, error) {
	var in struct {
		Title        string   `json:"title"`
		Ingredients  []string `json:"ingredients"`
		Servings     *int     `json:"servings"`
		Day          string   `json:"day"`
		Slot         string   `json:"slot"`
		LeftoverDays *int     `json:"leftover_days"`
	}
	if err := decodeVoiceToolArgs(args, &in); err != nil {
		return "", nil, err
	}
	res, err := call.svc.QuickRecipe(ctx, call.userID, call.workspace, QuickRecipeInput{
		Title: in.Title, Ingredients: in.Ingredients, Servings: in.Servings,
		Day: in.Day, Slot: in.Slot, LeftoverDays: in.LeftoverDays,
	})
	if err != nil {
		return "", nil, err
	}
	out := map[string]any{"recipe_id": res.RecipeID, "title": res.Title, "placed": res.Placed}
	if res.PlaceError != "" {
		out["place_error"] = res.PlaceError
	}
	return compactVoiceResult(out), nil, nil
}

func voiceToolPlanGet(ctx context.Context, call *voiceToolCall, args json.RawMessage) (string, *Proposal, error) {
	var in struct {
		Week string `json:"week"`
	}
	if err := decodeVoiceToolArgs(args, &in); err != nil {
		return "", nil, err
	}
	week := strings.TrimSpace(in.Week)
	if week == "" {
		week = call.week
	}
	plan, err := call.svc.WeekPlan(ctx, call.userID, call.workspace, week)
	if err != nil {
		return "", nil, err
	}
	entries := make([]map[string]any, 0, len(plan.Entries))
	for _, e := range plan.Entries {
		row := map[string]any{
			"day": e.Day, "slot": e.Slot, "title": e.Title,
			"servings": e.Servings, "status": e.Status,
		}
		if e.RecipeID != nil {
			row["recipe_id"] = *e.RecipeID
		}
		entries = append(entries, row)
	}
	return compactVoiceResult(map[string]any{"week": plan.Week, "entries": entries}), nil, nil
}

func voiceToolPlanSuggest(ctx context.Context, call *voiceToolCall, args json.RawMessage) (string, *Proposal, error) {
	var in struct {
		Week  string `json:"week"`
		Day   string `json:"day"`
		Slot  string `json:"slot"`
		Limit int    `json:"limit"`
	}
	if err := decodeVoiceToolArgs(args, &in); err != nil {
		return "", nil, err
	}
	limit := clampVoiceLimit(in.Limit, 3, 10)
	compact := func(items []PlanAlternative) []map[string]any {
		out := make([]map[string]any, 0, len(items))
		for _, a := range items {
			row := map[string]any{"recipe_id": a.RecipeID, "title": a.Title, "reasons": a.Reasons}
			if a.TotalMin != nil {
				row["total_min"] = *a.TotalMin
			}
			out = append(out, row)
		}
		return out
	}
	day := strings.TrimSpace(in.Day)
	slot := strings.TrimSpace(in.Slot)
	if (day == "") != (slot == "") {
		return "", nil, errors.New("day и slot указываются вместе")
	}
	if day != "" {
		alt, err := call.svc.SlotAlternatives(ctx, call.userID, call.workspace, day, slot, nil)
		if err != nil {
			return "", nil, err
		}
		items := alt.Items
		if len(items) > limit {
			items = items[:limit]
		}
		out := map[string]any{"day": day, "slot": slot, "items": compact(items)}
		if alt.Entry != nil && alt.Entry.RecipeID != nil {
			out["current_recipe_id"] = *alt.Entry.RecipeID
			out["current_title"] = alt.Entry.Title
		}
		return compactVoiceResult(out), nil, nil
	}
	week := strings.TrimSpace(in.Week)
	if week == "" {
		week = call.week
	}
	plan, err := call.svc.WeekPlan(ctx, call.userID, call.workspace, week)
	if err != nil {
		return "", nil, err
	}
	prefs, err := call.svc.Prefs(ctx, call.userID, call.workspace)
	if err != nil {
		return "", nil, err
	}
	filled := map[string]bool{}
	for _, e := range plan.Entries {
		filled[e.Day+"/"+e.Slot] = true
	}
	monday, err := time.Parse("2006-01-02", week)
	if err != nil {
		return "", nil, errors.New("week должна быть понедельником YYYY-MM-DD")
	}
	slots := []map[string]any{}
	for d := 0; d < 7; d++ {
		dayTime := monday.AddDate(0, 0, d)
		for _, meal := range mealsOfDay(prefs, dayTime) {
			key := dayTime.Format("2006-01-02") + "/" + meal
			if filled[key] {
				continue
			}
			alt, err := call.svc.SlotAlternatives(ctx, call.userID, call.workspace, dayTime.Format("2006-01-02"), meal, nil)
			if err != nil {
				return "", nil, err
			}
			items := alt.Items
			if len(items) > limit {
				items = items[:limit]
			}
			slots = append(slots, map[string]any{"day": dayTime.Format("2006-01-02"), "slot": meal, "items": compact(items)})
		}
	}
	return compactVoiceResult(map[string]any{"week": week, "slots": slots}), nil, nil
}

func voiceToolPantryList(ctx context.Context, call *voiceToolCall, args json.RawMessage) (string, *Proposal, error) {
	var in struct {
		Limit int `json:"limit"`
	}
	if err := decodeVoiceToolArgs(args, &in); err != nil {
		return "", nil, err
	}
	limit := clampVoiceLimit(in.Limit, 50, 100)
	items, err := call.svc.ListPantry(ctx, call.userID, call.workspace)
	if err != nil {
		return "", nil, err
	}
	rows := make([]map[string]any, 0, len(items))
	truncated := false
	for i, it := range items {
		if i >= limit {
			truncated = true
			break
		}
		row := map[string]any{
			"id": workspace.FormatID(it.ID), "name": it.Name,
			"level": it.Level, "location": it.Location,
		}
		if it.Qty != nil {
			row["qty"] = *it.Qty
		}
		if it.Unit != nil {
			row["unit"] = *it.Unit
		}
		if it.IngredientID.Valid {
			row["ingredient_id"] = workspace.FormatID(it.IngredientID)
		}
		rows = append(rows, row)
	}
	return compactListResult(map[string]any{"total": len(items), "truncated": truncated}, "items", rows), nil, nil
}

// voiceToolPantryUpdate applies a PantrySyncInput. The result is not bounded
// like the read tools: the chat card draws every change, and the history
// keeps its head (counts, notes and leftovers).
func voiceToolPantryUpdate(ctx context.Context, call *voiceToolCall, args json.RawMessage) (string, *Proposal, error) {
	var in PantrySyncInput
	if err := decodeVoiceToolArgs(args, &in); err != nil {
		return "", nil, err
	}
	key, err := json.Marshal(in)
	if err != nil {
		return "", nil, fmt.Errorf("encode pantry update: %w", err)
	}
	if call.pantryApplied[string(key)] {
		return "", nil, errors.New("это изменение уже записано в этом ходе, повторять не нужно")
	}
	res, err := call.svc.SyncPantry(ctx, call.userID, call.workspace, in)
	if err != nil {
		return "", nil, err
	}
	if call.pantryApplied == nil {
		call.pantryApplied = map[string]bool{}
	}
	call.pantryApplied[string(key)] = true
	raw, err := json.Marshal(res)
	if err != nil {
		return "", nil, fmt.Errorf("encode pantry result: %w", err)
	}
	return string(raw), nil, nil
}

func voiceToolShoppingList(ctx context.Context, call *voiceToolCall, args json.RawMessage) (string, *Proposal, error) {
	var in struct {
		Week  string `json:"week"`
		Limit int    `json:"limit"`
	}
	if err := decodeVoiceToolArgs(args, &in); err != nil {
		return "", nil, err
	}
	week := strings.TrimSpace(in.Week)
	if week == "" {
		week = call.week
	}
	limit := clampVoiceLimit(in.Limit, 50, 100)
	list, err := call.svc.ShoppingList(ctx, call.userID, call.workspace, week)
	if err != nil {
		return "", nil, err
	}
	rows := make([]map[string]any, 0, len(list.Lines))
	truncated := false
	for i, l := range list.Lines {
		if i >= limit {
			truncated = true
			break
		}
		row := map[string]any{
			"product_key": l.ProductKey, "name": l.Name,
			"bought": l.Bought, "hidden": l.Hidden,
		}
		if l.Qty != nil {
			row["qty"] = *l.Qty
		}
		if l.Unit != "" {
			row["unit"] = l.Unit
		}
		rows = append(rows, row)
	}
	return compactListResult(map[string]any{"week": list.Week, "total": len(list.Lines), "truncated": truncated}, "lines", rows), nil, nil
}

func voiceToolPrefsGet(ctx context.Context, call *voiceToolCall, args json.RawMessage) (string, *Proposal, error) {
	var in struct{}
	if err := decodeVoiceToolArgs(args, &in); err != nil {
		return "", nil, err
	}
	prefs, err := call.svc.Prefs(ctx, call.userID, call.workspace)
	if err != nil {
		return "", nil, err
	}
	mine, err := call.svc.MemberPrefs(ctx, call.userID, call.workspace)
	if err != nil {
		return "", nil, err
	}
	diets, err := call.svc.MemberDiets(ctx, call.userID, call.workspace)
	if err != nil {
		return "", nil, err
	}
	names := func(refs []IngredientRef) []string {
		out := make([]string, 0, len(refs))
		for _, r := range refs {
			out = append(out, r.Name)
		}
		return out
	}
	notes := make([]map[string]any, 0, len(mine.Notes))
	for i, n := range mine.Notes {
		if i >= 20 {
			break
		}
		notes = append(notes, map[string]any{"text": truncRunes(n.Text, 200), "tags": n.Tags})
	}
	members := make([]map[string]any, 0, len(diets))
	for _, d := range diets {
		members = append(members, map[string]any{
			"name": d.DisplayName, "allergens": d.Allergens,
			"never": names(d.Never), "dislike": names(d.Dislike),
		})
	}
	return compactVoiceResult(map[string]any{
		"timezone": prefs.Timezone, "equipment": prefs.Equipment,
		"servings": prefs.Servings, "cuisines_prefer": prefs.CuisinesPrefer,
		"planner_instructions": prefs.PlannerInstructions,
		"weekday_max_min":      prefs.WeekdayMaxMin, "weekend_max_min": prefs.WeekendMaxMin, "breakfast_max_min": prefs.BreakfastMaxMin,
		"mine": map[string]any{
			"allergens": mine.Allergens, "never": names(mine.Never),
			"dislike": names(mine.Dislike), "notes": notes,
		},
		"members": members,
	}), nil, nil
}

func voiceToolPropose(ctx context.Context, call *voiceToolCall, args json.RawMessage) (string, *Proposal, error) {
	var in struct {
		Explanation string           `json:"explanation"`
		Ops         []ProposalOp     `json:"ops"`
		Memories    []ProposalMemory `json:"memories"`
	}
	if err := decodeVoiceToolArgs(args, &in); err != nil {
		return "", nil, err
	}
	explanation := strings.TrimSpace(in.Explanation)
	if explanation == "" {
		explanation = "Предлагаю изменения."
	}
	screen := call.screen
	transcript := call.userText
	proposal, err := call.svc.CreateProposal(ctx, call.userID, call.workspace, ProposalInput{
		Source: "voice", Screen: &screen, Transcript: &transcript,
		Explanation: explanation, Ops: in.Ops, Memories: in.Memories,
	})
	if err != nil {
		// Validation failures go back to the model as a tool result it
		// can correct; nothing was written (CreateProposal is atomic).
		var verr *ValidationError
		var uerr *UnsafeRecipeError
		if errors.As(err, &verr) || errors.As(err, &uerr) {
			return "", nil, err
		}
		return "", nil, err
	}
	result := compactVoiceResult(map[string]any{
		"id": proposal.ID, "status": proposal.Status,
		"ops_count": len(proposal.Ops), "memories_count": len(proposal.Memories),
		"note": "Предложение показано человеку карточкой с вопросом; ещё ничего не записано, он подтвердит или откажется кнопкой. Не говори, что уже сделано.",
	})
	return result, &proposal, nil
}

func voiceToolTimerStart(ctx context.Context, call *voiceToolCall, args json.RawMessage) (string, *Proposal, error) {
	var in struct {
		Label   string `json:"label"`
		Seconds int    `json:"seconds"`
	}
	if err := decodeVoiceToolArgs(args, &in); err != nil {
		return "", nil, err
	}
	timer, err := call.svc.StartTimer(ctx, call.userID, call.workspace, in.Label, in.Seconds)
	if err != nil {
		return "", nil, err
	}
	item := call.svc.timerItem(timer)
	item.Hint = call.svc.noPhoneHint(ctx, call.userID, call.workspace)
	return compactVoiceResult(item), nil, nil
}

func voiceToolTimerList(ctx context.Context, call *voiceToolCall, _ json.RawMessage) (string, *Proposal, error) {
	timers, err := call.svc.Timers(ctx, call.userID, call.workspace)
	if err != nil {
		return "", nil, err
	}
	items := make([]foodTimerItem, 0, len(timers))
	for _, t := range timers {
		items = append(items, call.svc.timerItem(t))
	}
	return compactVoiceResult(map[string]any{"timers": items}), nil, nil
}

func voiceToolTimerCancel(ctx context.Context, call *voiceToolCall, args json.RawMessage) (string, *Proposal, error) {
	var in struct {
		ID string `json:"id"`
	}
	if err := decodeVoiceToolArgs(args, &in); err != nil {
		return "", nil, err
	}
	if err := call.svc.CancelTimer(ctx, call.userID, call.workspace, in.ID); err != nil {
		return "", nil, err
	}
	return compactVoiceResult(map[string]any{"cancelled": true}), nil, nil
}
