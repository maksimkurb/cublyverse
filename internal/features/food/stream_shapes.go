package food

import (
	"time"

	openapi_types "github.com/oapi-codegen/runtime/types"

	"github.com/maksimkurb/cublyverse/internal/httpapi/gen"
	"github.com/maksimkurb/cublyverse/internal/workspace"
)

// REST shapes of the live-update stream (DESIGN §6).
//
// The snapshot and the throttled shopping message must match the REST
// responses byte for byte, so the WebApp drops them straight into the
// react-query cache. The converters below are the single source of truth:
// the HTTP handlers delegate to them too.

// NonNilStrings makes a nil list an empty one so it encodes as [] and not null.
func NonNilStrings(list []string) []string {
	if list == nil {
		return []string{}
	}
	return list
}

// PlanEntryToAPI renders one plan slot in the GET /plan shape.
func PlanEntryToAPI(e PlanEntry) gen.FoodPlanEntry {
	day, _ := time.Parse("2006-01-02", e.Day)
	unsafeFor := make([]gen.FoodRecipeUnsafeMember, 0, len(e.UnsafeFor))
	for _, m := range e.UnsafeFor {
		unsafeFor = append(unsafeFor, gen.FoodRecipeUnsafeMember{UserId: m.UserID, DisplayName: m.DisplayName})
	}
	alts := make([]gen.FoodPlanSwapOption, 0, len(e.Alternatives))
	for _, a := range e.Alternatives {
		alts = append(alts, gen.FoodPlanSwapOption{
			RecipeId: a.RecipeID, Title: a.Title, TotalMin: a.TotalMin, Photo: a.Photo,
		})
	}
	return gen.FoodPlanEntry{
		Id: e.ID, Day: openapi_types.Date{Time: day}, Slot: gen.FoodMeal(e.Slot),
		RecipeId: e.RecipeID, Title: e.Title, Servings: e.Servings,
		CookMode: gen.FoodCookMode(e.CookMode), LeftoverOf: e.LeftoverOf,
		Status: gen.FoodPlanEntryStatus(e.Status), Version: e.Version,
		OffSchedule: e.OffSchedule, UnsafeFor: unsafeFor,
		MissingEquipment: append([]string{}, e.MissingEquipment...), Warning: e.Warning,
		Photo: e.Photo, Kcal: e.Kcal, Protein: e.Protein, Fat: e.Fat, Carbs: e.Carbs, Alternatives: alts,
	}
}

// WeekPlanToAPI renders the dishes of one week in the GET /plan shape.
func WeekPlanToAPI(w WeekPlan) gen.FoodPlan {
	monday, _ := time.Parse("2006-01-02", w.Week)
	out := gen.FoodPlan{
		Week:    openapi_types.Date{Time: monday},
		Entries: make([]gen.FoodPlanEntry, 0, len(w.Entries)),
		Summary: gen.FoodPlanSummary{
			Total: w.Summary.Total, FiberHigh: w.Summary.FiberHigh, LowFat: w.Summary.LowFat,
			Fish: w.Summary.Fish, Legume: w.Summary.Legume,
		},
	}
	for _, e := range w.Entries {
		out.Entries = append(out.Entries, PlanEntryToAPI(e))
	}
	return out
}

// PlanCommentToAPI renders one comment in the GET /plan/comments shape.
func PlanCommentToAPI(c PlanComment) gen.FoodPlanComment {
	day, _ := time.Parse("2006-01-02", c.Day)
	var slot *gen.FoodMeal
	if c.Slot != nil {
		v := gen.FoodMeal(*c.Slot)
		slot = &v
	}
	return gen.FoodPlanComment{
		Id: c.ID, Day: openapi_types.Date{Time: day}, Slot: slot, Text: c.Text,
		Author:    gen.FoodPlanCommentAuthor{UserId: c.Author.UserID, DisplayName: c.Author.DisplayName},
		CreatedAt: c.CreatedAt,
	}
}

// PlanCommentsToAPI wraps the comments of one week like GET /plan/comments.
func PlanCommentsToAPI(comments []PlanComment) gen.FoodPlanCommentList {
	out := gen.FoodPlanCommentList{Items: make([]gen.FoodPlanComment, 0, len(comments))}
	for _, c := range comments {
		out.Items = append(out.Items, PlanCommentToAPI(c))
	}
	return out
}

// PantryItemToAPI renders one «Дома» row in the GET /pantry shape.
func PantryItemToAPI(it PantryItem) gen.FoodPantryItem {
	out := gen.FoodPantryItem{
		Id:             workspace.FormatID(it.ID),
		IngredientName: it.IngredientName,
		Name:           it.Name,
		Qty:            it.Qty,
		Unit:           it.Unit,
		DefaultUnit:    it.DefaultUnit,
		Level:          gen.FoodPantryItemLevel(it.Level),
		Location:       gen.FoodPantryItemLocation(it.Location),
		ExpiringSoon:   it.ExpiringSoon,
		Expired:        it.Expired,
		UpdatedAt:      it.UpdatedAt,
	}
	if it.IngredientID.Valid {
		id := workspace.FormatID(it.IngredientID)
		out.IngredientId = &id
	}
	if it.PurchaseID.Valid {
		id := workspace.FormatID(it.PurchaseID)
		out.PurchaseId = &id
	}
	if it.ExpiresOn.Valid {
		out.ExpiresOn = &openapi_types.Date{Time: it.ExpiresOn.Time}
	}
	return out
}

// PantryListToAPI wraps every row like GET /pantry.
func PantryListToAPI(items []PantryItem) gen.FoodPantryList {
	out := gen.FoodPantryList{Items: make([]gen.FoodPantryItem, len(items))}
	for i, it := range items {
		out.Items[i] = PantryItemToAPI(it)
	}
	return out
}

// ShoppingLineToAPI renders one computed row in the GET /shopping shape.
func ShoppingLineToAPI(l ShoppingLine) gen.FoodShoppingLine {
	sources := make([]gen.FoodShoppingSource, 0, len(l.Sources))
	for _, s := range l.Sources {
		day, _ := time.Parse("2006-01-02", s.Day)
		sources = append(sources, gen.FoodShoppingSource{
			RecipeId: s.RecipeID, Title: s.Title, Day: openapi_types.Date{Time: day},
		})
	}
	parts := make([]gen.FoodShoppingManualPart, 0, len(l.Manual))
	for _, m := range l.Manual {
		p := gen.FoodShoppingManualPart{
			Id: m.ID, Name: m.Name, Qty: m.Qty, AddedBy: m.AddedBy,
			AddedByName: m.AddedByName, Origin: m.Origin,
		}
		if m.Unit != "" {
			unit := m.Unit
			p.Unit = &unit
		}
		parts = append(parts, p)
	}
	more := make([]gen.FoodShoppingAmount, 0, len(l.More))
	for _, a := range l.More {
		more = append(more, gen.FoodShoppingAmount{Qty: a.Qty, Unit: a.Unit})
	}
	have := gen.FoodShoppingLineHaveNone
	if l.Have != "" {
		have = gen.FoodShoppingLineHave(l.Have)
	}
	out := gen.FoodShoppingLine{
		ProductKey: l.ProductKey, Name: l.Name, Aisle: l.Aisle, AisleName: l.AisleName,
		Qty: l.Qty, Unit: nil, More: more, NoQty: l.NoQty, Sources: sources, Have: have, Manual: parts,
		Bought: l.Bought, BoughtQty: l.BoughtQty, Hidden: l.Hidden, Edited: l.Edited,
		DefaultUnit: unitOrNil(l.DefaultUnit),
	}
	if l.Unit != "" {
		unit := l.Unit
		out.Unit = &unit
	}
	if l.BoughtUnit != "" {
		unit := l.BoughtUnit
		out.BoughtUnit = &unit
	}
	return out
}

// ShoppingListToAPI renders the computed list like GET /shopping.
func ShoppingListToAPI(list ShoppingList) gen.FoodShoppingList {
	day, _ := time.Parse("2006-01-02", list.Week)
	out := gen.FoodShoppingList{Week: openapi_types.Date{Time: day}, Lines: make([]gen.FoodShoppingLine, 0, len(list.Lines))}
	for _, l := range list.Lines {
		out.Lines = append(out.Lines, ShoppingLineToAPI(l))
	}
	return out
}

// ShoppingManualToAPI renders one hand-added line in the POST /shopping/manual shape.
func ShoppingManualToAPI(m ShoppingManualLine) gen.FoodShoppingManual {
	out := gen.FoodShoppingManual{
		Id: m.ID, Name: m.Name, Qty: m.Qty,
		AddedBy: m.AddedBy, AddedByName: m.AddedByName, Origin: m.Origin,
	}
	day, _ := time.Parse("2006-01-02", m.Week)
	out.Week = openapi_types.Date{Time: day}
	if m.Ingredient != nil {
		out.IngredientId = m.Ingredient
	}
	if m.Unit != "" {
		unit := m.Unit
		out.Unit = &unit
	}
	return out
}

// MealsToAPI renders one day's scheduled meals.
func MealsToAPI(meals []string) []gen.FoodMeal {
	out := make([]gen.FoodMeal, 0, len(meals))
	for _, meal := range meals {
		out = append(out, gen.FoodMeal(meal))
	}
	return out
}

// MealsDaysToAPI renders the per-day meal schedule (Monday..Sunday).
func MealsDaysToAPI(days [][]string) [][]gen.FoodPlannedMeal {
	out := make([][]gen.FoodPlannedMeal, 0, len(days))
	for _, day := range days {
		row := make([]gen.FoodPlannedMeal, 0, len(day))
		for _, meal := range day {
			row = append(row, gen.FoodPlannedMeal(meal))
		}
		out = append(out, row)
	}
	for len(out) < 7 {
		out = append(out, []gen.FoodPlannedMeal{})
	}
	return out
}

// MemberDietToAPI renders one member diet (no notes, no notify).
func MemberDietToAPI(diet MemberDiet) gen.FoodMemberDiet {
	return gen.FoodMemberDiet{
		UserId:             diet.UserID,
		DisplayName:        diet.DisplayName,
		Allergens:          NonNilStrings(diet.Allergens),
		NeverIngredients:   NonNilStrings(diet.NeverIngredients),
		DislikeIngredients: NonNilStrings(diet.DislikeIngredients),
		Never:              IngredientRefsToAPI(diet.Never),
		Dislike:            IngredientRefsToAPI(diet.Dislike),
	}
}

// IngredientRefsToAPI maps dictionary entries for display; nil becomes [].
func IngredientRefsToAPI(refs []IngredientRef) []gen.FoodIngredientRef {
	out := make([]gen.FoodIngredientRef, 0, len(refs))
	for _, ref := range refs {
		out = append(out, gen.FoodIngredientRef{
			Id: ref.ID, Name: ref.Name, Aisle: ref.Aisle,
			DefaultUnit: ref.DefaultUnit, Suggestions: []gen.FoodIngredientSuggestion{},
		})
	}
	return out
}

// FoodPrefsToAPI renders the shared settings like GET /prefs (diets included).
func FoodPrefsToAPI(prefs Prefs, diets []MemberDiet) gen.FoodPrefs {
	out := gen.FoodPrefs{
		Timezone:            prefs.Timezone,
		Equipment:           NonNilStrings(prefs.Equipment),
		Meals:               gen.FoodMeals{Days: MealsDaysToAPI(prefs.Meals.Days)},
		Servings:            prefs.Servings,
		ServingsAuto:        prefs.ServingsAuto,
		WeekdayMaxMin:       prefs.WeekdayMaxMin,
		WeekendMaxMin:       prefs.WeekendMaxMin,
		BreakfastMaxMin:     prefs.BreakfastMaxMin,
		FiberGoalG:          prefs.FiberGoalG,
		CuisinesPrefer:      NonNilStrings(prefs.CuisinesPrefer),
		CuisinesAvoid:       NonNilStrings(prefs.CuisinesAvoid),
		AisleOrder:          NonNilStrings(prefs.AisleOrder),
		OnboardedAt:         prefs.OnboardedAt,
		DinnerToLunch:       prefs.DinnerToLunch,
		AgentPlanner:        prefs.AgentPlanner,
		PlannerInstructions: prefs.PlannerInstructions,
		AgentConfigured:     prefs.AgentConfigured,
		Members:             make([]gen.FoodMemberDiet, 0, len(diets)),
	}
	for _, diet := range diets {
		out.Members = append(out.Members, MemberDietToAPI(diet))
	}
	return out
}

// MemberPrefsToAPI renders the caller's own settings like GET /prefs/me.
func MemberPrefsToAPI(prefs MemberPrefs) gen.FoodMemberPrefs {
	out := gen.FoodMemberPrefs{
		Allergens:          NonNilStrings(prefs.Allergens),
		NeverIngredients:   NonNilStrings(prefs.NeverIngredients),
		DislikeIngredients: NonNilStrings(prefs.DislikeIngredients),
		Never:              IngredientRefsToAPI(prefs.Never),
		Dislike:            IngredientRefsToAPI(prefs.Dislike),
		Notes:              make([]gen.FoodNote, 0, len(prefs.Notes)),
		Notify: gen.FoodNotify{
			Weekly: prefs.Notify.Weekly, WeeklyAt: prefs.Notify.WeeklyAt,
			Morning: prefs.Notify.Morning, MorningAt: prefs.Notify.MorningAt,
		},
		OnboardedAt: prefs.OnboardedAt,
	}
	for _, note := range prefs.Notes {
		item := gen.FoodNote{Id: note.ID, Text: note.Text, Tags: NonNilStrings(note.Tags), Source: note.Source, At: note.At}
		if note.RecipeID != "" {
			recipe := note.RecipeID
			item.RecipeId = &recipe
		}
		out.Notes = append(out.Notes, item)
	}
	return out
}

// ProposalOpToAPI renders one operation in the GET /proposals shape.
func ProposalOpToAPI(op ProposalOp) gen.FoodProposalOp {
	out := gen.FoodProposalOp{Op: op.Op}
	if op.Day != nil {
		if t, err := time.Parse("2006-01-02", *op.Day); err == nil {
			out.Day = &openapi_types.Date{Time: t}
		}
	}
	if op.Slot != nil {
		out.Slot = op.Slot
	}
	if op.RecipeID != nil {
		out.RecipeId = op.RecipeID
	}
	if op.Servings != nil {
		out.Servings = op.Servings
	}
	if op.ExpectRecipeID != nil {
		out.ExpectRecipeId = op.ExpectRecipeID
	}
	if op.Week != nil {
		if t, err := time.Parse("2006-01-02", *op.Week); err == nil {
			out.Week = &openapi_types.Date{Time: t}
		}
	}
	if op.Name != nil {
		out.Name = op.Name
	}
	if op.IngredientID != nil {
		out.IngredientId = op.IngredientID
	}
	if op.Qty != nil {
		out.Qty = op.Qty
	}
	if op.Unit != nil {
		out.Unit = op.Unit
	}
	if op.ProductKey != nil {
		out.ProductKey = op.ProductKey
	}
	if op.Hidden != nil {
		out.Hidden = op.Hidden
	}
	if op.PantryID != nil {
		out.PantryId = op.PantryID
	}
	if op.Level != nil {
		out.Level = op.Level
	}
	if op.Location != nil {
		out.Location = op.Location
	}
	if op.ExpiresOn != nil {
		if t, err := time.Parse("2006-01-02", *op.ExpiresOn); err == nil {
			out.ExpiresOn = &openapi_types.Date{Time: t}
		}
	}
	if op.Stars != nil {
		out.Stars = op.Stars
	}
	if op.NeverSuggest != nil {
		out.NeverSuggest = op.NeverSuggest
	}
	if op.Reason != nil {
		out.Reason = op.Reason
	}
	return out
}

// ProposalToAPI renders one proposal in the GET /proposals shape.
func ProposalToAPI(p Proposal) gen.FoodProposal {
	ops := make([]gen.FoodProposalOp, 0, len(p.Ops))
	for _, op := range p.Ops {
		ops = append(ops, ProposalOpToAPI(op))
	}
	memories := make([]gen.FoodProposalMemory, 0, len(p.Memories))
	for _, m := range p.Memories {
		memories = append(memories, gen.FoodProposalMemory{Text: m.Text, Tags: append([]string{}, m.Tags...)})
	}
	var perr gen.FoodProposalError
	if p.Error != nil {
		perr = gen.FoodProposalError{Code: p.Error.Code, Reason: p.Error.Reason}
		if p.Error.OpIndex != nil && *p.Error.OpIndex >= 0 {
			v := *p.Error.OpIndex
			perr.OpIndex = &v
		}
	}
	return gen.FoodProposal{
		Id: p.ID, WorkspaceId: p.WorkspaceID, AuthorId: p.AuthorID, AuthorName: p.AuthorName,
		Source: p.Source, Screen: p.Screen, Transcript: p.Transcript, Explanation: p.Explanation,
		Ops: ops, Memories: memories, Status: p.Status, PersonalStatus: p.PersonalStatus,
		Error: perr, CreatedAt: p.CreatedAt, ApplyUntil: p.ApplyUntil, PurgeAt: p.PurgeAt, UpdatedAt: p.UpdatedAt,
		CanUndo: p.CanUndo, UndoRestored: p.UndoRestored, UndoSkipped: append([]string{}, p.UndoSkipped...),
	}
}

// ProposalsToAPI wraps pending proposals like GET /proposals; nil reads as empty.
func ProposalsToAPI(list []Proposal) []gen.FoodProposal {
	out := make([]gen.FoodProposal, 0, len(list))
	for _, p := range list {
		out = append(out, ProposalToAPI(p))
	}
	return out
}
