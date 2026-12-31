package food

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/maksimkurb/cublyverse/internal/auth"
	"github.com/maksimkurb/cublyverse/internal/mcpserver"
	"github.com/maksimkurb/cublyverse/internal/workspace"
)

// MCP tool names. They are stable: a client stores them in its configuration.
const (
	toolFoodRecipeSearch = "food_recipe_search"
	toolFoodRecipeGet    = "food_recipe_get"
	toolFoodPlanGet      = "food_plan_get"
	toolFoodPlanSuggest  = "food_plan_suggest"
	toolFoodPantryList   = "food_pantry_list"
	toolFoodShoppingList = "food_shopping_list"
	toolFoodPrefsGet     = "food_prefs_get"
	toolFoodShoppingAdd  = "food_shopping_add"
	toolFoodShoppingMark = "food_shopping_mark"
	toolFoodPropose      = "food_propose"
	toolFoodImportURL    = "food_import_url"
	toolFoodRecipeQuick  = "food_recipe_quick"
	toolFoodRecipeSave   = "food_recipe_save"
	toolFoodTimerStart   = "food_timer_start"
	toolFoodTimerList    = "food_timer_list"
	toolFoodTimerCancel  = "food_timer_cancel"
	toolFoodRegenDay     = "food_plan_regenerate_day"
)

// Output limits of the read tools (DESIGN §9). They keep one answer small
// enough for a model context: search pages like the HTTP API, suggest returns
// a few candidates per slot, pantry and shopping truncate long lists.
const (
	foodMCPSearchDefaultLimit = 20
	foodMCPSearchMaxLimit     = 50
	foodMCPSuggestDefault     = 3
	foodMCPSuggestMax         = 10
	foodMCPListDefaultLimit   = 100
	foodMCPListMaxLimit       = 200
	// foodMCPMaxMemories caps the memories of one proposal at the MCP edge;
	// the service caps operations and pending proposals.
	foodMCPMaxMemories = 20
	// foodMCPMaxExplanationRunes caps the free text stored with a proposal.
	foodMCPMaxExplanationRunes = 2000
)

func foodBoolPtr(v bool) *bool { return &v }

// foodReadAnnotations marks a tool that only reads data.
func foodReadAnnotations(title string) *mcp.ToolAnnotations {
	return &mcp.ToolAnnotations{Title: title, ReadOnlyHint: true, OpenWorldHint: foodBoolPtr(false)}
}

// foodProposeAnnotations marks the only writing tool: it creates a proposal
// and never changes data directly.
func foodProposeAnnotations(title string) *mcp.ToolAnnotations {
	return &mcp.ToolAnnotations{Title: title, DestructiveHint: foodBoolPtr(false), IdempotentHint: false, OpenWorldHint: foodBoolPtr(false)}
}

// registerMCP adds the food tools to the MCP server. Every tool calls the
// same service as the HTTP API, so business rules never diverge.
func (f *Feature) registerMCP(server *mcpserver.Server) {
	mcpserver.AddTool(server, &mcp.Tool{
		Name: toolFoodRecipeSearch, Title: "Search recipes",
		Description: "Search the recipes of the user by name and ingredients to decide what to cook, with filters for cuisine, " +
			"time, equipment, labels and what is at home. Recipes unsafe for a member are not returned. Changes " +
			"nothing. Read the candidates here before a proposal and make changes only through food_propose.",
		Annotations: foodReadAnnotations("Search recipes"),
	}, f.mcpRecipeSearch)

	mcpserver.AddTool(server, &mcp.Tool{
		Name: toolFoodRecipeGet, Title: "Get a recipe",
		Description: "A whole recipe for the given number of servings: ingredients with quantities, steps, equipment, " +
			"nutrition, labels and variants. A recipe unsafe for a member comes with unsafe_for and a warning. Changes " +
			"nothing.",
		Annotations: foodReadAnnotations("Get a recipe"),
	}, f.mcpRecipeGet)

	mcpserver.AddTool(server, &mcp.Tool{
		Name: toolFoodPlanGet, Title: "Get the meal plan",
		Description: "The meal plan of a week, what is for breakfast, lunch and dinner: dishes by day and meal with statuses, " +
			"safety notes, the summary of the week and comments. Dates are YYYY-MM-DD, a week starts on Monday. " +
			"Changes nothing.",
		Annotations: foodReadAnnotations("Get the meal plan"),
	}, f.mcpPlanGet)

	mcpserver.AddTool(server, &mcp.Tool{
		Name: toolFoodPlanSuggest, Title: "Suggest dishes for the plan",
		Description: "Candidates for the meal plan with reasons: for one slot (day and slot) or for the empty slots of the " +
			"week. Recipes unsafe for a member are not returned. Changes and stores nothing; enter the choice through " +
			"food_propose.",
		Annotations: foodReadAnnotations("Suggest dishes for the plan"),
	}, f.mcpPlanSuggest)

	mcpserver.AddTool(server, &mcp.Tool{
		Name: toolFoodPantryList, Title: "List food at home",
		Description: "What food is at home, in the fridge, freezer and pantry: items with quantity, place and expiry date. " +
			"Changes nothing.",
		Annotations: foodReadAnnotations("List food at home"),
	}, f.mcpPantryList)

	mcpserver.AddTool(server, &mcp.Tool{
		Name: toolFoodShoppingList, Title: "Get the shopping list",
		Description: "The grocery shopping list, what to buy: items with quantity, shop department, bought marks and the dishes " +
			"of the chosen plan week they are for. Changes nothing.",
		Annotations: foodReadAnnotations("Get the shopping list"),
	}, f.mcpShoppingList)

	mcpserver.AddTool(server, &mcp.Tool{
		Name: toolFoodShoppingAdd, Title: "Add to the shopping list",
		Description: "Add groceries and household goods to the shopping list. Writes at once, without approval. " +
			"Everything to buy in a shop goes here, not to a to-do list. A product already marked bought becomes not bought again.",
		Annotations: foodProposeAnnotations("Add to the shopping list"),
	}, f.mcpShoppingAdd)

	mcpserver.AddTool(server, &mcp.Tool{
		Name: toolFoodShoppingMark, Title: "Mark shopping rows",
		Description: "Set or clear the bought mark of shopping list rows by product_key from food_shopping_list. " +
			"Writes at once, without approval.",
		Annotations: foodProposeAnnotations("Mark shopping rows"),
	}, f.mcpShoppingMark)

	mcpserver.AddTool(server, &mcp.Tool{
		Name: toolFoodPrefsGet, Title: "Get food preferences",
		Description: "Settings of the food space and preferences of its members: allergies, foods they do not eat or do not " +
			"like, and the notes and notifications of the caller only. Notes and notifications of others are not " +
			"returned. Changes nothing.",
		Annotations: foodReadAnnotations("Get food preferences"),
	}, f.mcpPrefsGet)

	mcpserver.AddTool(server, &mcp.Tool{
		Name: toolFoodImportURL, Title: "Import a recipe from a link",
		Description: "Import a recipe from a link: the server downloads the page itself (through a browser if needed), reads " +
			"the schema.org/Recipe markup or the text, downloads photos and links the ingredients to the reference. " +
			"The result is a private recipe of the space that waits for a review: give the person the review_url and " +
			"do not parse the page yourself. The import runs in the background; follow it with food_recipe_get by " +
			"recipe_id (import_status).",
		Annotations: foodProposeAnnotations("Import a recipe from a link"),
	}, f.mcpImportURL)

	mcpserver.AddTool(server, &mcp.Tool{
		Name: toolFoodRecipeQuick, Title: "Add a quick recipe",
		Description: "Create a quick recipe of a dish the family cooks from memory: a name and ingredients, no steps. With day " +
			"and slot the dish also goes into the plan. Writes at once, without approval: with a taken slot or an " +
			"unsafe dish the recipe is created but not placed (place_error). For a recipe with steps use " +
			"food_recipe_save.",
		Annotations: foodProposeAnnotations("Add a quick recipe"),
	}, f.mcpRecipeQuick)

	mcpserver.AddTool(server, &mcp.Tool{
		Name: toolFoodRecipeSave, Title: "Save a whole recipe",
		Description: "Create or change a whole own recipe of the space: title, description, servings, time, ingredients, steps " +
			"and equipment. Without recipe_id a new recipe is created (title and ingredients are required). With recipe_id " +
			"only the sent fields change, and a sent list replaces the whole list: read the recipe with food_recipe_get first. " +
			"Catalogue recipes cannot be changed. Writes at once, without approval. unrecognized lists ingredient lines " +
			"that were not linked to the reference.",
		Annotations: &mcp.ToolAnnotations{Title: "Save a whole recipe", DestructiveHint: foodBoolPtr(true), OpenWorldHint: foodBoolPtr(false)},
	}, f.mcpRecipeSave)

	mcpserver.AddTool(server, &mcp.Tool{
		Name: toolFoodTimerStart, Title: "Start a timer",
		Description: "Start a kitchen timer. When it ends, the person who started it gets a message and an alarm on the phone " +
			"(if a phone is chosen in the settings).",
		Annotations: foodProposeAnnotations("Start a timer"),
	}, f.mcpTimerStart)

	mcpserver.AddTool(server, &mcp.Tool{
		Name: toolFoodTimerList, Title: "List timers",
		Description: "Kitchen timers of the space that are running or have just ended.",
		Annotations: foodReadAnnotations("List timers"),
	}, f.mcpTimerList)

	mcpserver.AddTool(server, &mcp.Tool{
		Name: toolFoodTimerCancel, Title: "Stop a timer",
		Description: "Stop a running timer or dismiss an ended one by its id from food_timer_list.",
		Annotations: foodProposeAnnotations("Stop a timer"),
	}, f.mcpTimerCancel)

	mcpserver.AddTool(server, &mcp.Tool{
		Name: toolFoodRegenDay, Title: "Rebuild a day of the plan",
		Description: "Propose a new menu for a whole day of the plan: dishes are picked again and a pending proposal of " +
			"plan.set operations is created (nothing is applied until the person approves it, as with food_propose). " +
			"For one slot use food_propose with plan.set.",
		Annotations: foodProposeAnnotations("Rebuild a day of the plan"),
	}, f.mcpRegenerateDay)

	mcpserver.AddTool(server, &mcp.Tool{
		Name: toolFoodPropose, Title: "Propose changes",
		Description: "Create a proposal of operations: meal plan, shopping list, food at home, ratings and notes. Applies " +
			"nothing: the proposal waits for the approval of the person in the app, so do not tell them it is done. " +
			"An operation on a foreign space or " +
			"a missing row, or an unsafe recipe, rejects the whole proposal.",
		Annotations: foodProposeAnnotations("Propose changes"),
	}, f.mcpPropose)
}

// --- shared shapes ---------------------------------------------------------

// foodSpace names the food space of a call.
type foodSpace struct {
	Space string `json:"space,omitempty" jsonschema:"id или название пространства «Покушать» (см. spaces_list); можно не указывать, если оно одно"`
}

// --- recipe_search ----------------------------------------------------------

type foodRecipeSearchInput struct {
	foodSpace
	Query              string   `json:"query,omitempty" jsonschema:"слова поиска по названию и продуктам; пусто — лучшие по рейтингу"`
	Cuisine            string   `json:"cuisine,omitempty" jsonschema:"код кухни (russian, georgian, italian, asian, other); пусто — любая"`
	MaxMin             *int     `json:"max_min,omitempty" jsonschema:"готовить не дольше стольких минут; пусто — без ограничения"`
	Labels             []string `json:"labels,omitempty" jsonschema:"ярлыки: fiber_high, low_fat; нужны все сразу"`
	Meal               string   `json:"meal,omitempty" jsonschema:"приём пищи: breakfast, lunch, dinner, snack; пусто — любой"`
	DishType           string   `json:"dish_type,omitempty" jsonschema:"тип блюда: soup, stew, main, side, salad, porridge, breakfast, bake, dessert, drink, snack, other; пусто — любой"`
	IncludeIngredients []string `json:"include_ingredients,omitempty" jsonschema:"продукты, которые обязаны быть в рецепте (названия справочника); пусто — любые"`
	ExcludeIngredients []string `json:"exclude_ingredients,omitempty" jsonschema:"продукты, которых не должно быть в рецепте; пусто — без запрета"`
	FiberMin           *float64 `json:"fiber_min,omitempty" jsonschema:"минимум клетчатки на порцию, г"`
	FiberMax           *float64 `json:"fiber_max,omitempty" jsonschema:"максимум клетчатки на порцию, г"`
	ProteinMin         *float64 `json:"protein_min,omitempty" jsonschema:"минимум белков на порцию, г"`
	ProteinMax         *float64 `json:"protein_max,omitempty" jsonschema:"максимум белков на порцию, г"`
	KcalMin            *float64 `json:"kcal_min,omitempty" jsonschema:"минимум килокалорий на порцию"`
	KcalMax            *float64 `json:"kcal_max,omitempty" jsonschema:"максимум килокалорий на порцию"`
	ShowAllEquipment   bool     `json:"all_equipment,omitempty" jsonschema:"показать рецепты без нужной посуды с пометкой; по умолчанию скрыты"`
	HaveMin            *float64 `json:"have_min,omitempty" jsonschema:"доля продуктов «есть дома» от 0 до 1; пусто — без фильтра"`
	FavoritesOnly      bool     `json:"favorites_only,omitempty" jsonschema:"только избранное пространства"`
	RatedByMe          bool     `json:"rated_by_me,omitempty" jsonschema:"только рецепты, которые вызывающий оценил звёздами"`
	Mine               bool     `json:"mine,omitempty" jsonschema:"только свои рецепты пространства, без общего каталога"`
	Cursor             string   `json:"cursor,omitempty" jsonschema:"курсор следующей страницы из прошлого ответа; пусто — первая страница"`
	Limit              int      `json:"limit,omitempty" jsonschema:"размер страницы 1..50, по умолчанию 20"`
}

type foodRecipeSummary struct {
	ID               string   `json:"id" jsonschema:"id рецепта (UUID)"`
	Title            string   `json:"title" jsonschema:"название"`
	TotalMin         *int     `json:"total_min,omitempty" jsonschema:"минут на приготовление"`
	Servings         int      `json:"servings" jsonschema:"порций в рецепте"`
	Cuisine          *string  `json:"cuisine,omitempty" jsonschema:"код кухни"`
	DishType         string   `json:"dish_type" jsonschema:"тип блюда"`
	ProteinKind      string   `json:"protein_kind" jsonschema:"вид белка"`
	RatingBayes      float64  `json:"rating_bayes" jsonschema:"байесовский рейтинг"`
	RatingCount      int      `json:"rating_count" jsonschema:"число голосов"`
	Views            int64    `json:"views" jsonschema:"число просмотров"`
	Kcal             *float64 `json:"kcal,omitempty" jsonschema:"ккал на порцию"`
	Protein          *float64 `json:"protein,omitempty" jsonschema:"белки на порцию, г"`
	Fat              *float64 `json:"fat,omitempty" jsonschema:"жиры на порцию, г"`
	Carbs            *float64 `json:"carbs,omitempty" jsonschema:"углеводы на порцию, г"`
	Fiber            *float64 `json:"fiber,omitempty" jsonschema:"клетчатка на порцию, г"`
	FiberPartial     bool     `json:"fiber_partial" jsonschema:"клетчатка посчитана частично"`
	Labels           []string `json:"labels" jsonschema:"ярлыки"`
	SourceName       string   `json:"source_name" jsonschema:"название источника"`
	SourceURL        *string  `json:"source_url,omitempty" jsonschema:"ссылка на оригинал"`
	Have             int      `json:"have" jsonschema:"продуктов есть дома"`
	HaveTotal        int      `json:"have_total" jsonschema:"всего продуктов в рецепте"`
	HaveShare        *float64 `json:"have_share,omitempty" jsonschema:"доля продуктов дома"`
	VariantsCount    int64    `json:"variants_count" jsonschema:"число версий блюда"`
	MissingEquipment []string `json:"missing_equipment,omitempty" jsonschema:"посуда, которой нет в пространстве"`
}

type foodRecipeSearchOutput struct {
	Items              []foodRecipeSummary `json:"items" jsonschema:"найденные рецепты, лучшие первые"`
	NextCursor         string              `json:"next_cursor,omitempty" jsonschema:"курсор следующей страницы; пусто — страниц больше нет"`
	HiddenByEquipment  int64               `json:"hidden_by_equipment" jsonschema:"сколько скрыто из-за посуды"`
	HasHiddenEquipment bool                `json:"has_hidden_equipment" jsonschema:"есть скрытые из-за посуды"`
}

func foodSummaryToMCP(s RecipeSummary) foodRecipeSummary {
	return foodRecipeSummary{
		ID: s.ID, Title: s.Title, TotalMin: s.TotalMin, Servings: s.Servings,
		Cuisine: s.Cuisine, DishType: s.DishType, ProteinKind: s.ProteinKind,
		RatingBayes: s.RatingBayes, RatingCount: s.RatingCount, Views: s.Views,
		Kcal: s.Kcal, Protein: s.Protein, Fat: s.Fat, Carbs: s.Carbs, Fiber: s.Fiber,
		FiberPartial: s.FiberPartial, Labels: append([]string{}, s.Labels...),
		SourceName: s.SourceName, SourceURL: s.SourceURL,
		Have: s.Have, HaveTotal: s.HaveTotal, HaveShare: s.HaveShare,
		VariantsCount: s.VariantsCount, MissingEquipment: append([]string{}, s.MissingEquipment...),
	}
}

// --- recipe_get -------------------------------------------------------------

type foodRecipeGetInput struct {
	foodSpace
	RecipeID string `json:"recipe_id" jsonschema:"id рецепта (UUID) из поиска или плана"`
	Servings *int   `json:"servings,omitempty" jsonschema:"порций 1..24; по умолчанию порции пространства"`
}

type foodRecipeIngredient struct {
	Pos            int      `json:"pos" jsonschema:"порядок строки"`
	Raw            string   `json:"raw" jsonschema:"строка как в рецепте"`
	Qty            *float64 `json:"qty,omitempty" jsonschema:"количество"`
	QtyMax         *float64 `json:"qty_max,omitempty" jsonschema:"верх диапазона"`
	Unit           *string  `json:"unit,omitempty" jsonschema:"единица"`
	Grams          *float64 `json:"grams,omitempty" jsonschema:"вес, г"`
	Optional       bool     `json:"optional" jsonschema:"по вкусу"`
	IsMain         bool     `json:"is_main" jsonschema:"основной продукт"`
	IngredientID   *string  `json:"ingredient_id,omitempty" jsonschema:"id продукта справочника"`
	IngredientName *string  `json:"ingredient_name,omitempty" jsonschema:"название продукта"`
	Display        string   `json:"display" jsonschema:"строка для экрана"`
	Have           string   `json:"have" jsonschema:"have, low или none"`
}

type foodRecipeStep struct {
	Pos  int    `json:"pos" jsonschema:"порядок шага"`
	Text string `json:"text" jsonschema:"текст шага"`
}

type foodUnsafeMember struct {
	UserID      string `json:"user_id" jsonschema:"id участника"`
	DisplayName string `json:"display_name" jsonschema:"имя участника"`
}

type foodRecipeGetOutput struct {
	ID               string                 `json:"id" jsonschema:"id рецепта"`
	Title            string                 `json:"title" jsonschema:"название"`
	Description      string                 `json:"description" jsonschema:"описание"`
	TotalMin         *int                   `json:"total_min,omitempty" jsonschema:"минут на приготовление"`
	Servings         int                    `json:"servings" jsonschema:"порций в ответе"`
	BaseServings     int                    `json:"base_servings" jsonschema:"порций в рецепте"`
	Cuisine          *string                `json:"cuisine,omitempty" jsonschema:"код кухни"`
	DishType         string                 `json:"dish_type" jsonschema:"тип блюда"`
	ProteinKind      string                 `json:"protein_kind" jsonschema:"вид белка"`
	RatingBayes      float64                `json:"rating_bayes" jsonschema:"байесовский рейтинг"`
	RatingCount      int                    `json:"rating_count" jsonschema:"число голосов"`
	Kcal             *float64               `json:"kcal,omitempty" jsonschema:"ккал на порцию"`
	Protein          *float64               `json:"protein,omitempty" jsonschema:"белки на порцию, г"`
	Fat              *float64               `json:"fat,omitempty" jsonschema:"жиры на порцию, г"`
	Carbs            *float64               `json:"carbs,omitempty" jsonschema:"углеводы на порцию, г"`
	Fiber            *float64               `json:"fiber,omitempty" jsonschema:"клетчатка на порцию, г"`
	FiberPartial     bool                   `json:"fiber_partial" jsonschema:"клетчатка посчитана частично"`
	Labels           []string               `json:"labels" jsonschema:"ярлыки"`
	Allergens        []string               `json:"allergens" jsonschema:"аллергены"`
	SourceName       string                 `json:"source_name" jsonschema:"название источника"`
	SourceURL        *string                `json:"source_url,omitempty" jsonschema:"ссылка на оригинал"`
	SourceDisabled   bool                   `json:"source_disabled" jsonschema:"источник отключён"`
	SourceNote       *string                `json:"source_note,omitempty" jsonschema:"заметка об отключённом источнике"`
	Equipment        []string               `json:"equipment" jsonschema:"нужная посуда"`
	MissingEquipment []string               `json:"missing_equipment" jsonschema:"посуда, которой нет"`
	Ingredients      []foodRecipeIngredient `json:"ingredients" jsonschema:"продукты под порции"`
	Steps            []foodRecipeStep       `json:"steps" jsonschema:"шаги"`
	Have             int                    `json:"have" jsonschema:"продуктов есть дома"`
	HaveTotal        int                    `json:"have_total" jsonschema:"всего продуктов"`
	HaveShare        *float64               `json:"have_share,omitempty" jsonschema:"доля продуктов дома"`
	UnsafeFor        []foodUnsafeMember     `json:"unsafe_for" jsonschema:"участники, для которых рецепт небезопасен"`
	Warning          *string                `json:"warning,omitempty" jsonschema:"предупреждение для экрана"`
	VariantsCount    int                    `json:"variants_count" jsonschema:"число версий блюда"`
	Favorite         bool                   `json:"favorite" jsonschema:"в избранном пространства"`
}

func foodCardToMCP(c RecipeCard) foodRecipeGetOutput {
	ingredients := make([]foodRecipeIngredient, 0, len(c.Ingredients))
	for _, l := range c.Ingredients {
		ingredients = append(ingredients, foodRecipeIngredient{
			Pos: l.Pos, Raw: l.Raw, Qty: l.Qty, QtyMax: l.QtyMax, Unit: l.Unit,
			Grams: l.Grams, Optional: l.Optional, IsMain: l.IsMain,
			IngredientID: l.IngredientID, IngredientName: l.IngredientName,
			Display: l.Display, Have: string(l.Have),
		})
	}
	steps := make([]foodRecipeStep, 0, len(c.Steps))
	for _, s := range c.Steps {
		steps = append(steps, foodRecipeStep{Pos: s.Pos, Text: s.Text})
	}
	unsafeFor := make([]foodUnsafeMember, 0, len(c.UnsafeFor))
	for _, m := range c.UnsafeFor {
		unsafeFor = append(unsafeFor, foodUnsafeMember{UserID: m.UserID, DisplayName: m.DisplayName})
	}
	return foodRecipeGetOutput{
		ID: c.ID, Title: c.Title, Description: c.Description, TotalMin: c.TotalMin,
		Servings: c.Servings, BaseServings: c.BaseServings,
		Cuisine: c.Cuisine, DishType: c.DishType, ProteinKind: c.ProteinKind,
		RatingBayes: c.RatingBayes, RatingCount: c.RatingCount,
		Kcal: c.Kcal, Protein: c.Protein, Fat: c.Fat, Carbs: c.Carbs, Fiber: c.Fiber,
		FiberPartial: c.FiberPartial, Labels: append([]string{}, c.Labels...),
		Allergens:  append([]string{}, c.Allergens...),
		SourceName: c.SourceName, SourceURL: c.SourceURL,
		SourceDisabled: c.SourceDisabled, SourceNote: c.SourceNote,
		Equipment:        append([]string{}, c.Equipment...),
		MissingEquipment: append([]string{}, c.MissingEquipment...),
		Ingredients:      ingredients, Steps: steps,
		Have: c.Have, HaveTotal: c.HaveTotal, HaveShare: c.HaveShare,
		UnsafeFor: unsafeFor, Warning: c.Warning,
		VariantsCount: c.VariantsCount, Favorite: c.Favorite,
	}
}

// --- plan_get ---------------------------------------------------------------

type foodPlanGetInput struct {
	foodSpace
	Week string `json:"week,omitempty" jsonschema:"понедельник недели YYYY-MM-DD; пусто — текущая неделя"`
}

type foodPlanSwapOption struct {
	RecipeID string `json:"recipe_id" jsonschema:"id запасного рецепта"`
	Title    string `json:"title" jsonschema:"название запасного блюда"`
	TotalMin *int   `json:"total_min,omitempty" jsonschema:"минут на приготовление"`
}

type foodPlanEntry struct {
	Day          string               `json:"day" jsonschema:"день YYYY-MM-DD"`
	Slot         string               `json:"slot" jsonschema:"приём пищи"`
	RecipeID     *string              `json:"recipe_id,omitempty" jsonschema:"id рецепта"`
	Title        string               `json:"title" jsonschema:"название блюда"`
	Servings     int                  `json:"servings" jsonschema:"порций"`
	CookMode     string               `json:"cook_mode" jsonschema:"cook или leftover"`
	Status       string               `json:"status" jsonschema:"planned, cooked или skipped"`
	Version      int                  `json:"version" jsonschema:"версия записи"`
	OffSchedule  bool                 `json:"off_schedule" jsonschema:"слот вне расписания"`
	UnsafeFor    []foodUnsafeMember   `json:"unsafe_for" jsonschema:"участники, для которых запись небезопасна"`
	Warning      *string              `json:"warning,omitempty" jsonschema:"предупреждение для экрана"`
	Alternatives []foodPlanSwapOption `json:"alternatives,omitempty" jsonschema:"готовые запасные варианты слота (до двух): замена в один тап, заменённое блюдо становится первым вариантом"`
}

type foodPlanComment struct {
	ID       string  `json:"id" jsonschema:"id комментария"`
	Day      string  `json:"day" jsonschema:"день YYYY-MM-DD"`
	Slot     *string `json:"slot,omitempty" jsonschema:"приём пищи"`
	Text     string  `json:"text" jsonschema:"текст"`
	AuthorID string  `json:"author_id" jsonschema:"id автора"`
	Author   string  `json:"author_name" jsonschema:"имя автора"`
}

type foodPlanSummary struct {
	Total     int `json:"total" jsonschema:"всего записей"`
	FiberHigh int `json:"fiber_high" jsonschema:"блюд с клетчаткой"`
	LowFat    int `json:"low_fat" jsonschema:"блюд с малым жиром"`
	Fish      int `json:"fish" jsonschema:"блюд с рыбой"`
	Legume    int `json:"legume" jsonschema:"блюд с бобовыми"`
}

type foodPlanGetOutput struct {
	Week     string            `json:"week" jsonschema:"понедельник недели YYYY-MM-DD"`
	Entries  []foodPlanEntry   `json:"entries" jsonschema:"блюда недели"`
	Summary  foodPlanSummary   `json:"summary" jsonschema:"итог недели"`
	Comments []foodPlanComment `json:"comments" jsonschema:"комментарии недели"`
}

func foodPlanToMCP(plan WeekPlan, comments []PlanComment) foodPlanGetOutput {
	entries := make([]foodPlanEntry, 0, len(plan.Entries))
	for _, e := range plan.Entries {
		unsafeFor := make([]foodUnsafeMember, 0, len(e.UnsafeFor))
		for _, m := range e.UnsafeFor {
			unsafeFor = append(unsafeFor, foodUnsafeMember{UserID: m.UserID, DisplayName: m.DisplayName})
		}
		alts := make([]foodPlanSwapOption, 0, len(e.Alternatives))
		for _, a := range e.Alternatives {
			alts = append(alts, foodPlanSwapOption{RecipeID: a.RecipeID, Title: a.Title, TotalMin: a.TotalMin})
		}
		entries = append(entries, foodPlanEntry{
			Day: e.Day, Slot: e.Slot, RecipeID: e.RecipeID, Title: e.Title,
			Servings: e.Servings, CookMode: e.CookMode, Status: e.Status,
			Version: e.Version, OffSchedule: e.OffSchedule,
			UnsafeFor: unsafeFor, Warning: e.Warning, Alternatives: alts,
		})
	}
	items := make([]foodPlanComment, 0, len(comments))
	for _, c := range comments {
		items = append(items, foodPlanComment{
			ID: c.ID, Day: c.Day, Slot: c.Slot, Text: c.Text,
			AuthorID: c.Author.UserID, Author: c.Author.DisplayName,
		})
	}
	return foodPlanGetOutput{
		Week: plan.Week, Entries: entries,
		Summary: foodPlanSummary{
			Total: plan.Summary.Total, FiberHigh: plan.Summary.FiberHigh,
			LowFat: plan.Summary.LowFat, Fish: plan.Summary.Fish, Legume: plan.Summary.Legume,
		},
		Comments: items,
	}
}

// --- plan_suggest -----------------------------------------------------------

type foodPlanSuggestInput struct {
	foodSpace
	Week  string `json:"week,omitempty" jsonschema:"понедельник недели YYYY-MM-DD для подсчёта повторов; пусто — неделя дня или текущая"`
	Day   string `json:"day,omitempty" jsonschema:"день YYYY-MM-DD; вместе со slot — кандидаты на слот, без них — на пустые слоты недели"`
	Slot  string `json:"slot,omitempty" jsonschema:"приём пищи: breakfast, lunch, dinner, snack; только вместе с day"`
	Seed  *int64 `json:"seed,omitempty" jsonschema:"зерно для воспроизводимости; пусто — случайно"`
	Limit int    `json:"limit,omitempty" jsonschema:"кандидатов на слот 1..10, по умолчанию 3"`
}

type foodPlanAlternative struct {
	RecipeID    string   `json:"recipe_id" jsonschema:"id рецепта"`
	Title       string   `json:"title" jsonschema:"название"`
	TotalMin    *int     `json:"total_min,omitempty" jsonschema:"минут на приготовление"`
	Servings    int      `json:"servings" jsonschema:"порций в рецепте"`
	DishType    string   `json:"dish_type" jsonschema:"тип блюда"`
	ProteinKind string   `json:"protein_kind" jsonschema:"вид белка"`
	Cuisine     *string  `json:"cuisine,omitempty" jsonschema:"код кухни"`
	Labels      []string `json:"labels" jsonschema:"ярлыки"`
	RatingBayes float64  `json:"rating_bayes" jsonschema:"байесовский рейтинг"`
	Views       int64    `json:"views" jsonschema:"число просмотров"`
	Reasons     []string `json:"reasons" jsonschema:"почему подходит, 1–2 строки"`
}

type foodPlanSuggestSlot struct {
	Day   string                `json:"day" jsonschema:"день YYYY-MM-DD"`
	Slot  string                `json:"slot" jsonschema:"приём пищи"`
	Items []foodPlanAlternative `json:"items" jsonschema:"лучшие кандидаты слота"`
}

type foodPlanSuggestOutput struct {
	Week  string         `json:"week" jsonschema:"понедельник недели YYYY-MM-DD"`
	Day   string         `json:"day,omitempty" jsonschema:"день слота; только в режиме слота"`
	Slot  string         `json:"slot,omitempty" jsonschema:"приём пищи; только в режиме слота"`
	Entry *foodPlanEntry `json:"entry,omitempty" jsonschema:"что сейчас в слоте; только в режиме слота"`
	// Items holds the slot candidates; Slots the week ones. Only one is set.
	Items []foodPlanAlternative `json:"items,omitempty" jsonschema:"кандидаты слота"`
	Slots []foodPlanSuggestSlot `json:"slots,omitempty" jsonschema:"кандидаты пустых слотов недели"`
}

func foodAlternativeToMCP(a PlanAlternative) foodPlanAlternative {
	return foodPlanAlternative{
		RecipeID: a.RecipeID, Title: a.Title, TotalMin: a.TotalMin,
		Servings: a.Servings, DishType: a.DishType, ProteinKind: a.ProteinKind,
		Cuisine: a.Cuisine, Labels: append([]string{}, a.Labels...),
		RatingBayes: a.RatingBayes, Views: a.Views, Reasons: append([]string{}, a.Reasons...),
	}
}

// --- pantry_list ------------------------------------------------------------

type foodPantryListInput struct {
	foodSpace
	Limit int `json:"limit,omitempty" jsonschema:"строк не больше 1..200, по умолчанию 100"`
}

type foodPantryItem struct {
	ID             string   `json:"id" jsonschema:"id строки"`
	Name           string   `json:"name" jsonschema:"название"`
	IngredientID   *string  `json:"ingredient_id,omitempty" jsonschema:"id продукта справочника"`
	IngredientName *string  `json:"ingredient_name,omitempty" jsonschema:"название продукта"`
	Qty            *float64 `json:"qty,omitempty" jsonschema:"количество"`
	Unit           *string  `json:"unit,omitempty" jsonschema:"единица"`
	Level          string   `json:"level" jsonschema:"have, low или out"`
	Location       string   `json:"location" jsonschema:"fridge, freezer или pantry"`
	ExpiringSoon   bool     `json:"expiring_soon" jsonschema:"скоро испортится"`
	Expired        bool     `json:"expired" jsonschema:"просрочено"`
}

type foodPantryListOutput struct {
	Items     []foodPantryItem `json:"items" jsonschema:"строки «Дома»"`
	Total     int              `json:"total" jsonschema:"всего строк"`
	Truncated bool             `json:"truncated" jsonschema:"список обрезан лимитом"`
}

// --- shopping_list ----------------------------------------------------------

type foodShoppingListInput struct {
	foodSpace
	Week  string `json:"week,omitempty" jsonschema:"legacy week YYYY-MM-DD for plan sources annotations; empty — current week; the list is one per space"`
	Limit int    `json:"limit,omitempty" jsonschema:"строк не больше 1..200, по умолчанию 100"`
}

type foodShoppingLine struct {
	ProductKey string   `json:"product_key" jsonschema:"ключ продукта ing:<id> или name:<название>"`
	Name       string   `json:"name" jsonschema:"название строки"`
	Aisle      string   `json:"aisle" jsonschema:"код отдела"`
	AisleName  string   `json:"aisle_name" jsonschema:"название отдела"`
	Qty        *float64 `json:"qty,omitempty" jsonschema:"количество"`
	Unit       string   `json:"unit" jsonschema:"единица"`
	More       []string `json:"more,omitempty" jsonschema:"остальные количества в несводимых единицах"`
	NoQty      bool     `json:"no_qty" jsonschema:"без количества (по вкусу)"`
	Bought     bool     `json:"bought" jsonschema:"куплено"`
	Hidden     bool     `json:"hidden" jsonschema:"скрыто правкой"`
	Edited     bool     `json:"edited" jsonschema:"есть ручная правка"`
	Sources    []string `json:"sources" jsonschema:"блюда-источники"`
}

type foodShoppingListOutput struct {
	Week      string             `json:"week" jsonschema:"legacy plan week YYYY-MM-DD (current week at response); the list is one per space"`
	Lines     []foodShoppingLine `json:"lines" jsonschema:"строки «Купить»"`
	Total     int                `json:"total" jsonschema:"всего строк"`
	Truncated bool               `json:"truncated" jsonschema:"список обрезан лимитом"`
}

// --- prefs_get --------------------------------------------------------------

type foodPrefsGetInput struct {
	foodSpace
}

type foodIngredientRef struct {
	ID    string `json:"id" jsonschema:"id продукта"`
	Name  string `json:"name" jsonschema:"название"`
	Aisle string `json:"aisle" jsonschema:"код отдела"`
}

type foodMemberDiet struct {
	UserID             string              `json:"user_id" jsonschema:"id участника"`
	DisplayName        string              `json:"display_name" jsonschema:"имя участника"`
	Allergens          []string            `json:"allergens" jsonschema:"аллергены"`
	NeverIngredients   []string            `json:"never_ingredients" jsonschema:"id продуктов «не ем»"`
	DislikeIngredients []string            `json:"dislike_ingredients" jsonschema:"id продуктов «не люблю»"`
	Never              []foodIngredientRef `json:"never" jsonschema:"продукты «не ем» с названиями"`
	Dislike            []foodIngredientRef `json:"dislike" jsonschema:"продукты «не люблю» с названиями"`
}

type foodNote struct {
	ID     string   `json:"id" jsonschema:"id заметки"`
	Text   string   `json:"text" jsonschema:"текст"`
	Tags   []string `json:"tags" jsonschema:"теги"`
	Source string   `json:"source" jsonschema:"источник: voice, ui или mcp"`
	At     string   `json:"at" jsonschema:"когда запомнили"`
}

type foodNotify struct {
	Weekly    bool   `json:"weekly" jsonschema:"еженедельное включено"`
	WeeklyAt  string `json:"weekly_at" jsonschema:"день и время еженедельного"`
	Morning   bool   `json:"morning" jsonschema:"утреннее включено"`
	MorningAt string `json:"morning_at" jsonschema:"время утреннего"`
}

type foodMyPrefs struct {
	Allergens          []string            `json:"allergens" jsonschema:"аллергены вызывающего"`
	NeverIngredients   []string            `json:"never_ingredients" jsonschema:"id продуктов «не ем»"`
	DislikeIngredients []string            `json:"dislike_ingredients" jsonschema:"id продуктов «не люблю»"`
	Never              []foodIngredientRef `json:"never" jsonschema:"продукты «не ем» с названиями"`
	Dislike            []foodIngredientRef `json:"dislike" jsonschema:"продукты «не люблю» с названиями"`
	Notes              []foodNote          `json:"notes" jsonschema:"запомненные заметки вызывающего"`
	Notify             foodNotify          `json:"notify" jsonschema:"уведомления вызывающего"`
}

type foodPrefsGetOutput struct {
	Timezone            string           `json:"timezone" jsonschema:"пояс пространства"`
	Equipment           []string         `json:"equipment" jsonschema:"посуда пространства"`
	MealsByDay          [][]string       `json:"meals_by_day" jsonschema:"приёмы пищи по дням недели: ровно 7 списков, понедельник..воскресенье, каждый — подмножество breakfast/lunch/dinner; перекус (snack) расписанием не планируется, пустой список — выходной день"`
	Servings            int              `json:"servings" jsonschema:"порций планируется"`
	ServingsAuto        bool             `json:"servings_auto" jsonschema:"порции равны числу участников"`
	WeekdayMaxMin       int              `json:"weekday_max_min" jsonschema:"лимит минут в будни"`
	WeekendMaxMin       int              `json:"weekend_max_min" jsonschema:"лимит минут в выходные"`
	BreakfastMaxMin     int              `json:"breakfast_max_min" jsonschema:"лимит минут на завтрак; рецепты без известного времени на завтрак предлагаются только если избранные или любимые известные"`
	FiberGoalG          *int             `json:"fiber_goal_g" jsonschema:"цель по клетчатке в день, г на порцию; null — цели нет, подбор клетчатку не учитывает"`
	PlannerInstructions string           `json:"planner_instructions" jsonschema:"пожелания семьи для ИИ-планировщика свободным текстом; пусто — нет"`
	DinnerToLunch       bool             `json:"dinner_to_lunch" jsonschema:"ужин доедаем на обед: приготовленный ужин оставляет порцию на обед следующего дня той же недели"`
	AgentPlanner        bool             `json:"agent_planner" jsonschema:"ИИ-планировщик включён для пространства: Hermes распределяет блюда по неделе, Go проверяет каждое назначение"`
	AgentConfigured     bool             `json:"agent_configured" jsonschema:"агент настроен на сервере (FOOD_AGENT_*); иначе ИИ-планировщик не действует"`
	CuisinesPrefer      []string         `json:"cuisines_prefer" jsonschema:"предпочитаемые кухни"`
	CuisinesAvoid       []string         `json:"cuisines_avoid" jsonschema:"нежелательные кухни"`
	AisleOrder          []string         `json:"aisle_order" jsonschema:"порядок отделов"`
	Members             []foodMemberDiet `json:"members" jsonschema:"предпочтения участников без чужих заметок и уведомлений"`
	Mine                foodMyPrefs      `json:"mine" jsonschema:"личные настройки вызывающего"`
}

// --- propose ----------------------------------------------------------------

type foodProposalMemory struct {
	Text string   `json:"text" jsonschema:"что запомнить, до 1000 символов"`
	Tags []string `json:"tags,omitempty" jsonschema:"теги (fatty, long, spicy, ing:<id>)"`
}

type foodProposalOp struct {
	Op string `json:"op" jsonschema:"операция: plan.set, plan.clear, shop.add, shop.set_qty, shop.hide, pantry.upsert, pantry.level, feedback.set"`
	// plan.set / plan.clear
	Day            *string `json:"day,omitempty" jsonschema:"день YYYY-MM-DD для plan.set и plan.clear"`
	Slot           *string `json:"slot,omitempty" jsonschema:"приём пищи для plan.set и plan.clear"`
	RecipeID       *string `json:"recipe_id,omitempty" jsonschema:"id рецепта для plan.set и feedback.set"`
	Servings       *int    `json:"servings,omitempty" jsonschema:"порций для plan.set (1..24)"`
	ExpectRecipeID *string `json:"expect_recipe_id,omitempty" jsonschema:"что было в слоте (id или null); пусто — не проверять"`
	// shop.add / shop.set_qty / shop.hide
	Week         *string  `json:"week,omitempty" jsonschema:"понедельник недели YYYY-MM-DD; для shop.* — legacy, список один на пространство"`
	Name         *string  `json:"name,omitempty" jsonschema:"название продукта без количества и веса («Картофель», не «Картофель 3шт») для shop.add и pantry.upsert"`
	IngredientID *string  `json:"ingredient_id,omitempty" jsonschema:"id продукта справочника"`
	Qty          *float64 `json:"qty,omitempty" jsonschema:"количество числом (три → 3) отдельно от названия, 0 или больше"`
	Unit         *string  `json:"unit,omitempty" jsonschema:"единица: pcs для штук, g, kg, ml, l, tbsp, tsp, glass, pinch, clove, bunch, can, pack, packet, box, head, bottle, drop, slice, sprig; без неё число берётся в единице продукта"`
	ProductKey   *string  `json:"product_key,omitempty" jsonschema:"ключ продукта для shop.set_qty и shop.hide"`
	Hidden       *bool    `json:"hidden,omitempty" jsonschema:"скрыть строку (только чтение операции, всегда true)"`
	// pantry.upsert / pantry.level
	PantryID  *string `json:"pantry_id,omitempty" jsonschema:"id строки «Дома» для pantry.level"`
	Level     *string `json:"level,omitempty" jsonschema:"have, low или out"`
	Location  *string `json:"location,omitempty" jsonschema:"fridge, freezer или pantry"`
	ExpiresOn *string `json:"expires_on,omitempty" jsonschema:"срок годности YYYY-MM-DD"`
	// feedback.set
	Stars        *int    `json:"stars,omitempty" jsonschema:"оценка 1..5"`
	NeverSuggest *bool   `json:"never_suggest,omitempty" jsonschema:"больше не предлагать"`
	Reason       *string `json:"reason,omitempty" jsonschema:"причина: fatty, long, spicy или dislike:<ingredient_id>"`
}

type foodProposeInput struct {
	foodSpace
	Explanation string               `json:"explanation" jsonschema:"что и зачем меняется, для экрана подтверждения"`
	Ops         []foodProposalOp     `json:"ops" jsonschema:"операции, не больше 48; пусто только вместе с заметками"`
	Memories    []foodProposalMemory `json:"memories,omitempty" jsonschema:"заметки предпочтений говорящего, не больше 20"`
}

type foodProposeOutput struct {
	ID             string `json:"id" jsonschema:"id предложения"`
	Status         string `json:"status" jsonschema:"статус: pending"`
	PersonalStatus string `json:"personal_status" jsonschema:"личная часть: none, pending, applied, dropped или undone"`
	ApplyUntil     string `json:"apply_until" jsonschema:"подтвердить до (RFC 3339)"`
	OpsCount       int    `json:"ops_count" jsonschema:"число операций"`
	MemoriesCount  int    `json:"memories_count" jsonschema:"число заметок"`
}

func foodProposalOpToService(op foodProposalOp) ProposalOp {
	return ProposalOp{
		Op: op.Op, Day: op.Day, Slot: op.Slot, RecipeID: op.RecipeID,
		Servings: op.Servings, ExpectRecipeID: op.ExpectRecipeID,
		Week: op.Week, Name: op.Name, IngredientID: op.IngredientID,
		Qty: op.Qty, Unit: op.Unit, ProductKey: op.ProductKey, Hidden: op.Hidden,
		PantryID: op.PantryID, Level: op.Level, Location: op.Location,
		ExpiresOn: op.ExpiresOn, Stars: op.Stars,
		NeverSuggest: op.NeverSuggest, Reason: op.Reason,
	}
}

// --- handlers ---------------------------------------------------------------

// foodAccess authorises one call: the token scope and the food space it names.
func (f *Feature) foodAccess(ctx context.Context, scope, space string) (userID, workspaceID string, err error) {
	principal, ok := mcpserver.PrincipalFromContext(ctx)
	if !ok {
		return "", "", mcpserver.ErrUnauthenticated
	}
	if err := mcpserver.RequireScope(principal, scope); err != nil {
		return "", "", err
	}
	if f.service == nil {
		return "", "", errors.New("food service is not configured")
	}
	resolved, err := f.service.ResolveSpace(ctx, principal.ID, space)
	if err != nil {
		return "", "", foodMCPError(err)
	}
	return principal.ID, resolved, nil
}

func (f *Feature) mcpRecipeSearch(ctx context.Context, _ *mcp.CallToolRequest, in foodRecipeSearchInput) (*mcp.CallToolResult, foodRecipeSearchOutput, error) {
	user, ws, err := f.foodAccess(ctx, auth.ScopeFoodRead, in.Space)
	if err != nil {
		return nil, foodRecipeSearchOutput{}, err
	}
	limit := in.Limit
	if limit == 0 {
		limit = foodMCPSearchDefaultLimit
	}
	if limit < 1 || limit > foodMCPSearchMaxLimit {
		return nil, foodRecipeSearchOutput{}, fmt.Errorf("limit must be 1..%d", foodMCPSearchMaxLimit)
	}
	list, err := f.service.SearchRecipes(ctx, user, ws, SearchFilter{
		Q: in.Query, Cuisine: strings.TrimSpace(in.Cuisine), MaxMin: in.MaxMin,
		Labels: in.Labels, Meal: strings.TrimSpace(in.Meal), DishType: strings.TrimSpace(in.DishType),
		IncludeIngredients: in.IncludeIngredients, ExcludeIngredients: in.ExcludeIngredients,
		FiberMin: in.FiberMin, FiberMax: in.FiberMax, ProteinMin: in.ProteinMin, ProteinMax: in.ProteinMax,
		KcalMin: in.KcalMin, KcalMax: in.KcalMax,
		ShowAllEquipment: in.ShowAllEquipment, HaveMin: in.HaveMin,
		FavoritesOnly: in.FavoritesOnly, RatedByMe: in.RatedByMe, Mine: in.Mine,
		Cursor: strings.TrimSpace(in.Cursor), Limit: limit,
	})
	if err != nil {
		return nil, foodRecipeSearchOutput{}, foodMCPError(err)
	}
	out := foodRecipeSearchOutput{
		Items:      make([]foodRecipeSummary, 0, len(list.Items)),
		NextCursor: list.NextCursor, HiddenByEquipment: list.HiddenByEquipment,
		HasHiddenEquipment: list.HasHiddenEquipment,
	}
	for _, s := range list.Items {
		out.Items = append(out.Items, foodSummaryToMCP(s))
	}
	return nil, out, nil
}

func (f *Feature) mcpRecipeGet(ctx context.Context, _ *mcp.CallToolRequest, in foodRecipeGetInput) (*mcp.CallToolResult, foodRecipeGetOutput, error) {
	user, ws, err := f.foodAccess(ctx, auth.ScopeFoodRead, in.Space)
	if err != nil {
		return nil, foodRecipeGetOutput{}, err
	}
	recipeID := strings.TrimSpace(in.RecipeID)
	if recipeID == "" {
		return nil, foodRecipeGetOutput{}, errors.New("recipe_id is required")
	}
	card, err := f.service.RecipeCard(ctx, user, ws, recipeID, in.Servings)
	if err != nil {
		return nil, foodRecipeGetOutput{}, foodMCPError(err)
	}
	return nil, foodCardToMCP(card), nil
}

func (f *Feature) mcpPlanGet(ctx context.Context, _ *mcp.CallToolRequest, in foodPlanGetInput) (*mcp.CallToolResult, foodPlanGetOutput, error) {
	user, ws, err := f.foodAccess(ctx, auth.ScopeFoodRead, in.Space)
	if err != nil {
		return nil, foodPlanGetOutput{}, err
	}
	week := strings.TrimSpace(in.Week)
	plan, err := f.service.WeekPlan(ctx, user, ws, week)
	if err != nil {
		return nil, foodPlanGetOutput{}, foodMCPError(err)
	}
	comments, err := f.service.PlanComments(ctx, user, ws, plan.Week)
	if err != nil {
		return nil, foodPlanGetOutput{}, foodMCPError(err)
	}
	return nil, foodPlanToMCP(plan, comments), nil
}

func (f *Feature) mcpPlanSuggest(ctx context.Context, _ *mcp.CallToolRequest, in foodPlanSuggestInput) (*mcp.CallToolResult, foodPlanSuggestOutput, error) {
	user, ws, err := f.foodAccess(ctx, auth.ScopeFoodRead, in.Space)
	if err != nil {
		return nil, foodPlanSuggestOutput{}, err
	}
	limit := in.Limit
	if limit == 0 {
		limit = foodMCPSuggestDefault
	}
	if limit < 1 || limit > foodMCPSuggestMax {
		return nil, foodPlanSuggestOutput{}, fmt.Errorf("limit must be 1..%d", foodMCPSuggestMax)
	}
	day := strings.TrimSpace(in.Day)
	slot := strings.TrimSpace(in.Slot)
	week := strings.TrimSpace(in.Week)
	if (day == "") != (slot == "") {
		return nil, foodPlanSuggestOutput{}, errors.New("day and slot go together: give both or neither")
	}
	if day != "" {
		if _, err := time.Parse("2006-01-02", day); err != nil {
			return nil, foodPlanSuggestOutput{}, errors.New("day must be YYYY-MM-DD")
		}
		if !validSlot(slot) {
			return nil, foodPlanSuggestOutput{}, fmt.Errorf("unknown slot %q", slot)
		}
		if week != "" {
			monday, err := time.Parse("2006-01-02", week)
			if err != nil || monday.Weekday() != time.Monday {
				return nil, foodPlanSuggestOutput{}, errors.New("week must be a Monday YYYY-MM-DD")
			}
			dayTime, _ := time.Parse("2006-01-02", day)
			for dayTime.Weekday() != time.Monday {
				dayTime = dayTime.AddDate(0, 0, -1)
			}
			if dayTime.Format("2006-01-02") != monday.Format("2006-01-02") {
				return nil, foodPlanSuggestOutput{}, errors.New("day is not in the week")
			}
		}
		alt, err := f.service.SlotAlternatives(ctx, user, ws, day, slot, in.Seed)
		if err != nil {
			return nil, foodPlanSuggestOutput{}, foodMCPError(err)
		}
		items := make([]foodPlanAlternative, 0, limit)
		for i, a := range alt.Items {
			if i >= limit {
				break
			}
			items = append(items, foodAlternativeToMCP(a))
		}
		out := foodPlanSuggestOutput{Day: day, Slot: slot, Items: items}
		if alt.Entry != nil {
			e := foodPlanEntry{
				Day: alt.Entry.Day, Slot: alt.Entry.Slot, RecipeID: alt.Entry.RecipeID,
				Title: alt.Entry.Title, Servings: alt.Entry.Servings,
				CookMode: alt.Entry.CookMode, Status: alt.Entry.Status,
				Version: alt.Entry.Version, OffSchedule: alt.Entry.OffSchedule,
				Warning: alt.Entry.Warning,
			}
			for _, m := range alt.Entry.UnsafeFor {
				e.UnsafeFor = append(e.UnsafeFor, foodUnsafeMember{UserID: m.UserID, DisplayName: m.DisplayName})
			}
			for _, a := range alt.Entry.Alternatives {
				e.Alternatives = append(e.Alternatives, foodPlanSwapOption{RecipeID: a.RecipeID, Title: a.Title, TotalMin: a.TotalMin})
			}
			out.Entry = &e
		}
		monday := day
		if t, err := time.Parse("2006-01-02", day); err == nil {
			for t.Weekday() != time.Monday {
				t = t.AddDate(0, 0, -1)
			}
			monday = t.Format("2006-01-02")
		}
		out.Week = monday
		return nil, out, nil
	}
	// Week mode: candidates for the empty slots of the week.
	if week != "" {
		if monday, err := time.Parse("2006-01-02", week); err != nil || monday.Weekday() != time.Monday {
			return nil, foodPlanSuggestOutput{}, errors.New("week must be a Monday YYYY-MM-DD")
		}
	} else {
		var err error
		week, err = f.service.DefaultWeek(ctx, user, ws)
		if err != nil {
			return nil, foodPlanSuggestOutput{}, foodMCPError(err)
		}
	}
	plan, err := f.service.WeekPlan(ctx, user, ws, week)
	if err != nil {
		return nil, foodPlanSuggestOutput{}, foodMCPError(err)
	}
	prefs, err := f.service.Prefs(ctx, user, ws)
	if err != nil {
		return nil, foodPlanSuggestOutput{}, foodMCPError(err)
	}
	filled := map[string]bool{}
	for _, e := range plan.Entries {
		filled[e.Day+"/"+e.Slot] = true
	}
	monday, _ := time.Parse("2006-01-02", week)
	out := foodPlanSuggestOutput{Week: week, Slots: []foodPlanSuggestSlot{}}
	for d := 0; d < 7; d++ {
		dayTime := monday.AddDate(0, 0, d)
		for _, meal := range mealsOfDay(prefs, dayTime) {
			key := dayTime.Format("2006-01-02") + "/" + meal
			if filled[key] {
				continue
			}
			alt, err := f.service.SlotAlternatives(ctx, user, ws, dayTime.Format("2006-01-02"), meal, in.Seed)
			if err != nil {
				return nil, foodPlanSuggestOutput{}, foodMCPError(err)
			}
			items := make([]foodPlanAlternative, 0, limit)
			for i, a := range alt.Items {
				if i >= limit {
					break
				}
				items = append(items, foodAlternativeToMCP(a))
			}
			out.Slots = append(out.Slots, foodPlanSuggestSlot{
				Day: dayTime.Format("2006-01-02"), Slot: meal, Items: items,
			})
		}
	}
	return nil, out, nil
}

func (f *Feature) mcpPantryList(ctx context.Context, _ *mcp.CallToolRequest, in foodPantryListInput) (*mcp.CallToolResult, foodPantryListOutput, error) {
	user, ws, err := f.foodAccess(ctx, auth.ScopeFoodRead, in.Space)
	if err != nil {
		return nil, foodPantryListOutput{}, err
	}
	limit := in.Limit
	if limit == 0 {
		limit = foodMCPListDefaultLimit
	}
	if limit < 1 || limit > foodMCPListMaxLimit {
		return nil, foodPantryListOutput{}, fmt.Errorf("limit must be 1..%d", foodMCPListMaxLimit)
	}
	items, err := f.service.ListPantry(ctx, user, ws)
	if err != nil {
		return nil, foodPantryListOutput{}, foodMCPError(err)
	}
	out := foodPantryListOutput{Items: make([]foodPantryItem, 0, len(items)), Total: len(items)}
	for i, it := range items {
		if i >= limit {
			out.Truncated = true
			break
		}
		var ingID, ingName *string
		if it.IngredientID.Valid {
			v := workspace.FormatID(it.IngredientID)
			ingID = &v
		}
		ingName = it.IngredientName
		out.Items = append(out.Items, foodPantryItem{
			ID: workspace.FormatID(it.ID), Name: it.Name,
			IngredientID: ingID, IngredientName: ingName,
			Qty: it.Qty, Unit: it.Unit, Level: it.Level, Location: it.Location,
			ExpiringSoon: it.ExpiringSoon, Expired: it.Expired,
		})
	}
	return nil, out, nil
}

func (f *Feature) mcpShoppingList(ctx context.Context, _ *mcp.CallToolRequest, in foodShoppingListInput) (*mcp.CallToolResult, foodShoppingListOutput, error) {
	user, ws, err := f.foodAccess(ctx, auth.ScopeFoodRead, in.Space)
	if err != nil {
		return nil, foodShoppingListOutput{}, err
	}
	limit := in.Limit
	if limit == 0 {
		limit = foodMCPListDefaultLimit
	}
	if limit < 1 || limit > foodMCPListMaxLimit {
		return nil, foodShoppingListOutput{}, fmt.Errorf("limit must be 1..%d", foodMCPListMaxLimit)
	}
	week := strings.TrimSpace(in.Week)
	if week == "" {
		var err error
		week, err = f.service.DefaultWeek(ctx, user, ws)
		if err != nil {
			return nil, foodShoppingListOutput{}, foodMCPError(err)
		}
	}
	list, err := f.service.ShoppingList(ctx, user, ws, week)
	if err != nil {
		return nil, foodShoppingListOutput{}, foodMCPError(err)
	}
	out := foodShoppingListOutput{Week: list.Week, Lines: make([]foodShoppingLine, 0, len(list.Lines)), Total: len(list.Lines)}
	for i, l := range list.Lines {
		if i >= limit {
			out.Truncated = true
			break
		}
		sources := make([]string, 0, len(l.Sources))
		for _, s := range l.Sources {
			sources = append(sources, s.Title)
		}
		var more []string
		for _, a := range l.More {
			qty := a.Qty
			more = append(more, exportQty(&qty, a.Unit, false))
		}
		out.Lines = append(out.Lines, foodShoppingLine{
			ProductKey: l.ProductKey, Name: l.Name, Aisle: l.Aisle, AisleName: l.AisleName,
			Qty: l.Qty, Unit: l.Unit, More: more, NoQty: l.NoQty,
			Bought: l.Bought, Hidden: l.Hidden, Edited: l.Edited, Sources: sources,
		})
	}
	return nil, out, nil
}

func (f *Feature) mcpPrefsGet(ctx context.Context, _ *mcp.CallToolRequest, in foodPrefsGetInput) (*mcp.CallToolResult, foodPrefsGetOutput, error) {
	user, ws, err := f.foodAccess(ctx, auth.ScopeFoodRead, in.Space)
	if err != nil {
		return nil, foodPrefsGetOutput{}, err
	}
	prefs, err := f.service.Prefs(ctx, user, ws)
	if err != nil {
		return nil, foodPrefsGetOutput{}, foodMCPError(err)
	}
	diets, err := f.service.MemberDiets(ctx, user, ws)
	if err != nil {
		return nil, foodPrefsGetOutput{}, foodMCPError(err)
	}
	mine, err := f.service.MemberPrefs(ctx, user, ws)
	if err != nil {
		return nil, foodPrefsGetOutput{}, foodMCPError(err)
	}
	members := make([]foodMemberDiet, 0, len(diets))
	for _, d := range diets {
		never := make([]foodIngredientRef, 0, len(d.Never))
		for _, r := range d.Never {
			never = append(never, foodIngredientRef{ID: r.ID, Name: r.Name, Aisle: r.Aisle})
		}
		dislike := make([]foodIngredientRef, 0, len(d.Dislike))
		for _, r := range d.Dislike {
			dislike = append(dislike, foodIngredientRef{ID: r.ID, Name: r.Name, Aisle: r.Aisle})
		}
		members = append(members, foodMemberDiet{
			UserID: d.UserID, DisplayName: d.DisplayName,
			Allergens:          append([]string{}, d.Allergens...),
			NeverIngredients:   append([]string{}, d.NeverIngredients...),
			DislikeIngredients: append([]string{}, d.DislikeIngredients...),
			Never:              never, Dislike: dislike,
		})
	}
	myNever := make([]foodIngredientRef, 0, len(mine.Never))
	for _, r := range mine.Never {
		myNever = append(myNever, foodIngredientRef{ID: r.ID, Name: r.Name, Aisle: r.Aisle})
	}
	myDislike := make([]foodIngredientRef, 0, len(mine.Dislike))
	for _, r := range mine.Dislike {
		myDislike = append(myDislike, foodIngredientRef{ID: r.ID, Name: r.Name, Aisle: r.Aisle})
	}
	notes := make([]foodNote, 0, len(mine.Notes))
	for _, n := range mine.Notes {
		notes = append(notes, foodNote{
			ID: n.ID, Text: n.Text, Tags: append([]string{}, n.Tags...),
			Source: n.Source, At: n.At,
		})
	}
	out := foodPrefsGetOutput{
		Timezone: prefs.Timezone, Equipment: append([]string{}, prefs.Equipment...),
		MealsByDay: func() [][]string {
			out := make([][]string, 0, len(prefs.Meals.Days))
			for _, day := range prefs.Meals.Days {
				out = append(out, append([]string{}, day...))
			}
			return out
		}(),
		Servings: prefs.Servings, ServingsAuto: prefs.ServingsAuto,
		WeekdayMaxMin: prefs.WeekdayMaxMin, WeekendMaxMin: prefs.WeekendMaxMin, BreakfastMaxMin: prefs.BreakfastMaxMin, FiberGoalG: prefs.FiberGoalG,
		PlannerInstructions: prefs.PlannerInstructions,
		DinnerToLunch:       prefs.DinnerToLunch, AgentPlanner: prefs.AgentPlanner, AgentConfigured: prefs.AgentConfigured,
		CuisinesPrefer: append([]string{}, prefs.CuisinesPrefer...),
		CuisinesAvoid:  append([]string{}, prefs.CuisinesAvoid...),
		AisleOrder:     append([]string{}, prefs.AisleOrder...),
		Members:        members,
		Mine: foodMyPrefs{
			Allergens:          append([]string{}, mine.Allergens...),
			NeverIngredients:   append([]string{}, mine.NeverIngredients...),
			DislikeIngredients: append([]string{}, mine.DislikeIngredients...),
			Never:              myNever, Dislike: myDislike, Notes: notes,
			Notify: foodNotify{
				Weekly: mine.Notify.Weekly, WeeklyAt: mine.Notify.WeeklyAt,
				Morning: mine.Notify.Morning, MorningAt: mine.Notify.MorningAt,
			},
		},
	}
	return nil, out, nil
}

type foodRegenerateDayInput struct {
	foodSpace
	Day string `json:"day" jsonschema:"день YYYY-MM-DD, который пересобираем"`
}

func (f *Feature) mcpRegenerateDay(ctx context.Context, _ *mcp.CallToolRequest, in foodRegenerateDayInput) (*mcp.CallToolResult, foodProposeOutput, error) {
	user, ws, err := f.foodAccess(ctx, auth.ScopeFoodPropose, in.Space)
	if err != nil {
		return nil, foodProposeOutput{}, err
	}
	day := strings.TrimSpace(in.Day)
	if day == "" {
		return nil, foodProposeOutput{}, errors.New("day is required (YYYY-MM-DD)")
	}
	proposal, err := f.service.ProposeRegenerateDay(ctx, user, ws, day, "mcp", nil)
	if err != nil {
		return nil, foodProposeOutput{}, foodMCPError(err)
	}
	return nil, foodProposeOutput{
		ID: proposal.ID, Status: proposal.Status, PersonalStatus: proposal.PersonalStatus,
		ApplyUntil: proposal.ApplyUntil.Format(time.RFC3339),
		OpsCount:   len(proposal.Ops), MemoriesCount: len(proposal.Memories),
	}, nil
}

func (f *Feature) mcpPropose(ctx context.Context, _ *mcp.CallToolRequest, in foodProposeInput) (*mcp.CallToolResult, foodProposeOutput, error) {
	user, ws, err := f.foodAccess(ctx, auth.ScopeFoodPropose, in.Space)
	if err != nil {
		return nil, foodProposeOutput{}, err
	}
	explanation := strings.TrimSpace(in.Explanation)
	if explanation == "" {
		return nil, foodProposeOutput{}, errors.New("explanation is required: tell the person what and why changes")
	}
	if len([]rune(explanation)) > foodMCPMaxExplanationRunes {
		return nil, foodProposeOutput{}, fmt.Errorf("explanation must be %d characters or fewer", foodMCPMaxExplanationRunes)
	}
	if len(in.Ops) == 0 && len(in.Memories) == 0 {
		return nil, foodProposeOutput{}, errors.New("give at least one operation or memory")
	}
	if len(in.Ops) > MaxProposalOps {
		return nil, foodProposeOutput{}, fmt.Errorf("no more than %d operations", MaxProposalOps)
	}
	if len(in.Memories) > foodMCPMaxMemories {
		return nil, foodProposeOutput{}, fmt.Errorf("no more than %d memories", foodMCPMaxMemories)
	}
	ops := make([]ProposalOp, 0, len(in.Ops))
	for _, op := range in.Ops {
		if strings.TrimSpace(op.Op) == "" {
			return nil, foodProposeOutput{}, errors.New("every operation needs an op")
		}
		ops = append(ops, foodProposalOpToService(op))
	}
	memories := make([]ProposalMemory, 0, len(in.Memories))
	for _, m := range in.Memories {
		text := strings.TrimSpace(m.Text)
		if text == "" {
			return nil, foodProposeOutput{}, errors.New("every memory needs text")
		}
		memories = append(memories, ProposalMemory{Text: text, Tags: append([]string{}, m.Tags...)})
	}
	proposal, err := f.service.CreateProposal(ctx, user, ws, ProposalInput{
		Source: "mcp", Explanation: explanation, Ops: ops, Memories: memories,
	})
	if err != nil {
		return nil, foodProposeOutput{}, foodMCPError(err)
	}
	return nil, foodProposeOutput{
		ID: proposal.ID, Status: proposal.Status, PersonalStatus: proposal.PersonalStatus,
		ApplyUntil: proposal.ApplyUntil.UTC().Format("2006-01-02T15:04:05Z"),
		OpsCount:   len(proposal.Ops), MemoriesCount: len(proposal.Memories),
	}, nil
}

// foodMCPError turns a service error into a message the model can act on.
func foodMCPError(err error) error {
	var invalidErr *ValidationError
	switch {
	case errors.As(err, &invalidErr):
		return errors.New(invalidErr.Message)
	case errors.As(err, new(*UnsafeRecipeError)):
		var unsafeErr *UnsafeRecipeError
		_ = errors.As(err, &unsafeErr)
		if unsafeErr != nil && len(unsafeErr.Members) > 0 {
			names := make([]string, 0, len(unsafeErr.Members))
			for _, m := range unsafeErr.Members {
				if m.DisplayName != "" {
					names = append(names, m.DisplayName)
				} else {
					names = append(names, m.UserID)
				}
			}
			return fmt.Errorf("recipe is unsafe for %s: pick another dish", strings.Join(names, ", "))
		}
		return errors.New("recipe is unsafe for a member of the space: pick another dish")
	case errors.Is(err, workspace.ErrNotFound):
		return errors.New("not found: the object does not exist or is not visible to this workspace")
	case errors.As(err, new(*workspace.ValidationError)):
		var spaceErr *workspace.ValidationError
		_ = errors.As(err, &spaceErr)
		if spaceErr != nil {
			return errors.New(spaceErr.Message)
		}
		return errors.New("unknown workspace")
	default:
		return fmt.Errorf("food operation failed: %w", err)
	}
}

// --- import_url --------------------------------------------------------------

type foodImportURLInput struct {
	foodSpace
	URL string `json:"url" jsonschema:"ссылка на страницу рецепта (http или https)"`
}

type foodImportURLOutput struct {
	JobID     string  `json:"job_id" jsonschema:"id задания импорта"`
	RecipeID  *string `json:"recipe_id,omitempty" jsonschema:"id созданного рецепта пространства"`
	State     string  `json:"state" jsonschema:"состояние задания: pending, running, awaiting_review, failed или done"`
	Step      string  `json:"step" jsonschema:"текущий шаг: fetch, parse, photos, match или review"`
	ReviewURL *string `json:"review_url,omitempty" jsonschema:"ссылка на экран проверки рецепта в приложении; пусто, если адрес приложения не настроен"`
}

func (f *Feature) mcpImportURL(ctx context.Context, _ *mcp.CallToolRequest, in foodImportURLInput) (*mcp.CallToolResult, foodImportURLOutput, error) {
	user, ws, err := f.foodAccess(ctx, auth.ScopeFoodPropose, in.Space)
	if err != nil {
		return nil, foodImportURLOutput{}, err
	}
	job, err := f.service.ImportRecipeURL(ctx, user, ws, in.URL)
	if err != nil {
		return nil, foodImportURLOutput{}, foodMCPError(err)
	}
	out := foodImportURLOutput{JobID: job.ID, RecipeID: job.RecipeID, State: job.State, Step: job.Step}
	if job.RecipeID != nil && f.service.webAppURL != "" {
		link := f.service.webAppURL + "food/recipe/" + *job.RecipeID + "?review=1"
		out.ReviewURL = &link
	}
	return nil, out, nil
}

type foodRecipeQuickInput struct {
	foodSpace
	Title        string   `json:"title" jsonschema:"название блюда"`
	Ingredients  []string `json:"ingredients" jsonschema:"ингредиенты строками с необязательным количеством, например «фарш 400 г»"`
	Servings     *int     `json:"servings,omitempty" jsonschema:"порций (1..24); по умолчанию порции пространства"`
	Day          string   `json:"day,omitempty" jsonschema:"день плана YYYY-MM-DD; вместе с slot ставит блюдо в слот"`
	Slot         string   `json:"slot,omitempty" jsonschema:"приём пищи: breakfast, lunch, dinner или snack; вместе с day"`
	LeftoverDays *int     `json:"leftover_days,omitempty" jsonschema:"варим ещё на N дней (0..3), только вместе с day и slot"`
}

type foodRecipeQuickOutput struct {
	RecipeID   string `json:"recipe_id" jsonschema:"id созданного рецепта пространства"`
	Title      string `json:"title" jsonschema:"название рецепта"`
	Placed     bool   `json:"placed" jsonschema:"блюдо стоит в слоте плана"`
	PlaceError string `json:"place_error,omitempty" jsonschema:"почему блюдо не поставлено в слот (рецепт при этом создан)"`
}

func (f *Feature) mcpRecipeQuick(ctx context.Context, _ *mcp.CallToolRequest, in foodRecipeQuickInput) (*mcp.CallToolResult, foodRecipeQuickOutput, error) {
	user, ws, err := f.foodAccess(ctx, auth.ScopeFoodPropose, in.Space)
	if err != nil {
		return nil, foodRecipeQuickOutput{}, err
	}
	res, err := f.service.QuickRecipe(ctx, user, ws, QuickRecipeInput{
		Title: in.Title, Ingredients: in.Ingredients, Servings: in.Servings,
		Day: in.Day, Slot: in.Slot, LeftoverDays: in.LeftoverDays,
	})
	if err != nil {
		return nil, foodRecipeQuickOutput{}, foodMCPError(err)
	}
	return nil, foodRecipeQuickOutput{RecipeID: res.RecipeID, Title: res.Title, Placed: res.Placed, PlaceError: res.PlaceError}, nil
}

type foodRecipeSaveInput struct {
	foodSpace
	RecipeID    string   `json:"recipe_id,omitempty" jsonschema:"id своего рецепта, который меняем; пусто — создать новый"`
	Title       *string  `json:"title,omitempty" jsonschema:"название блюда; обязательно для нового рецепта"`
	Description *string  `json:"description,omitempty" jsonschema:"описание"`
	Servings    *int     `json:"servings,omitempty" jsonschema:"на сколько порций даны количества (1..24); для нового по умолчанию порции пространства"`
	TotalMin    *int     `json:"total_min,omitempty" jsonschema:"всё время приготовления в минутах (1..1440)"`
	Ingredients []string `json:"ingredients,omitempty" jsonschema:"ингредиенты, по одному в строке, с количеством: «мука 440 г»; обязательны для нового рецепта"`
	Steps       []string `json:"steps,omitempty" jsonschema:"шаги приготовления по порядку, по одному действию в строке"`
	Equipment   []string `json:"equipment,omitempty" jsonschema:"коды посуды: stove, oven, microwave, multicooker, blender, mixer, kazan, grill, airfryer, pressure_cooker, steamer, deep_fryer, food_processor, wok, bread_maker; не указана — определяется по тексту у нового рецепта и сохраняется у старого"`
}

type foodRecipeSaveOutput struct {
	RecipeID     string   `json:"recipe_id" jsonschema:"id рецепта"`
	Title        string   `json:"title" jsonschema:"название рецепта"`
	Created      bool     `json:"created" jsonschema:"рецепт создан этим вызовом"`
	Steps        int      `json:"steps" jsonschema:"число шагов в сохранённом рецепте"`
	Unrecognized []string `json:"unrecognized,omitempty" jsonschema:"строки ингредиентов, не найденные в справочнике"`
}

func (f *Feature) mcpRecipeSave(ctx context.Context, _ *mcp.CallToolRequest, in foodRecipeSaveInput) (*mcp.CallToolResult, foodRecipeSaveOutput, error) {
	user, ws, err := f.foodAccess(ctx, auth.ScopeFoodPropose, in.Space)
	if err != nil {
		return nil, foodRecipeSaveOutput{}, err
	}
	var card RecipeCard
	created := in.RecipeID == ""
	if created {
		create := OwnRecipeInput{
			Servings: in.Servings, TotalMin: in.TotalMin, Ingredients: in.Ingredients, Steps: in.Steps,
			Equipment: in.Equipment, HasEquipment: in.Equipment != nil,
		}
		if in.Title != nil {
			create.Title = *in.Title
		}
		if in.Description != nil {
			create.Description = *in.Description
		}
		card, err = f.service.CreateOwnRecipe(ctx, user, ws, create)
	} else {
		patch := OwnRecipePatch{Title: in.Title, Description: in.Description, Servings: in.Servings, TotalMin: in.TotalMin}
		// An omitted list is nil and stays; an empty one clears the list.
		if in.Ingredients != nil {
			patch.Ingredients = &in.Ingredients
		}
		if in.Steps != nil {
			patch.Steps = &in.Steps
		}
		if in.Equipment != nil {
			patch.Equipment = &in.Equipment
		}
		card, err = f.service.UpdateOwnRecipe(ctx, user, ws, in.RecipeID, patch)
	}
	if err != nil {
		return nil, foodRecipeSaveOutput{}, foodMCPError(err)
	}
	out := foodRecipeSaveOutput{RecipeID: card.ID, Title: card.Title, Created: created, Steps: len(card.Steps)}
	for _, line := range card.Ingredients {
		if line.IngredientID == nil {
			out.Unrecognized = append(out.Unrecognized, line.Raw)
		}
	}
	return nil, out, nil
}

type foodTimerStartInput struct {
	foodSpace
	Label   string `json:"label,omitempty" jsonschema:"что готовится, например «паста»"`
	Seconds int    `json:"seconds" jsonschema:"длительность в секундах (1..86400)"`
}

type foodTimerItem struct {
	ID          string `json:"id" jsonschema:"id таймера"`
	Label       string `json:"label" jsonschema:"подпись"`
	SecondsLeft int    `json:"seconds_left" jsonschema:"сколько секунд осталось"`
	Rung        bool   `json:"rung" jsonschema:"уже сработал"`
	Hint        string `json:"hint,omitempty" jsonschema:"что сказать пользователю"`
}

type foodTimerListOutput struct {
	Timers []foodTimerItem `json:"timers"`
}

type foodTimerCancelInput struct {
	foodSpace
	ID string `json:"id" jsonschema:"id таймера"`
}

type foodTimerCancelOutput struct {
	Cancelled bool `json:"cancelled"`
}

// timerItem renders a timer relative to now, so a model needs no clock.
func (s *Service) timerItem(t Timer) foodTimerItem {
	left := int(t.EndsAt.Sub(s.now()).Round(time.Second) / time.Second)
	if left < 0 || t.Rung {
		left = 0
	}
	return foodTimerItem{ID: t.ID, Label: t.Label, SecondsLeft: left, Rung: t.Rung}
}

func (f *Feature) mcpTimerStart(ctx context.Context, _ *mcp.CallToolRequest, in foodTimerStartInput) (*mcp.CallToolResult, foodTimerItem, error) {
	user, ws, err := f.foodAccess(ctx, auth.ScopeFoodPropose, in.Space)
	if err != nil {
		return nil, foodTimerItem{}, err
	}
	timer, err := f.service.StartTimer(ctx, user, ws, in.Label, in.Seconds)
	if err != nil {
		return nil, foodTimerItem{}, foodMCPError(err)
	}
	item := f.service.timerItem(timer)
	item.Hint = f.service.noPhoneHint(ctx, user, ws)
	return nil, item, nil
}

func (f *Feature) mcpTimerList(ctx context.Context, _ *mcp.CallToolRequest, in foodSpace) (*mcp.CallToolResult, foodTimerListOutput, error) {
	user, ws, err := f.foodAccess(ctx, auth.ScopeFoodRead, in.Space)
	if err != nil {
		return nil, foodTimerListOutput{}, err
	}
	timers, err := f.service.Timers(ctx, user, ws)
	if err != nil {
		return nil, foodTimerListOutput{}, foodMCPError(err)
	}
	out := foodTimerListOutput{Timers: []foodTimerItem{}}
	for _, t := range timers {
		out.Timers = append(out.Timers, f.service.timerItem(t))
	}
	return nil, out, nil
}

func (f *Feature) mcpTimerCancel(ctx context.Context, _ *mcp.CallToolRequest, in foodTimerCancelInput) (*mcp.CallToolResult, foodTimerCancelOutput, error) {
	user, ws, err := f.foodAccess(ctx, auth.ScopeFoodPropose, in.Space)
	if err != nil {
		return nil, foodTimerCancelOutput{}, err
	}
	if err := f.service.CancelTimer(ctx, user, ws, in.ID); err != nil {
		return nil, foodTimerCancelOutput{}, foodMCPError(err)
	}
	return nil, foodTimerCancelOutput{Cancelled: true}, nil
}
