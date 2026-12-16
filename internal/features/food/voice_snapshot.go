package food

import (
	"encoding/json"
	"fmt"
	"strings"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/maksimkurb/cublyverse/internal/store/db"
	"github.com/maksimkurb/cublyverse/internal/workspace"
)

// voiceContext is the JSON snapshot the agent reasons over (DESIGN section
// 7). Only the speaker's own notes travel; other members arrive as diets
// (allergies and dislikes are visible to everyone by DESIGN section 6), never
// with notes or notification settings.
type voiceContext struct {
	Screen     string                `json:"screen"`
	Week       string                `json:"week"`
	Speaker    string                `json:"speaker"`
	Plan       []voicePlanEntry      `json:"plan"`
	Pantry     []voicePantryRow      `json:"pantry"`
	Shopping   []voiceShoppingRow    `json:"shopping"`
	Prefs      voicePrefs            `json:"prefs"`
	Mine       voiceMine             `json:"mine"`
	Others     []voiceOther          `json:"others"`
	Comments   []voiceComment        `json:"comments"`
	Candidates []voiceSlotCandidates `json:"candidates,omitempty"`
	Recipe     *string               `json:"recipe_id,omitempty"`
}

type voicePlanEntry struct {
	Day      string  `json:"day"`
	Slot     string  `json:"slot"`
	Title    string  `json:"title"`
	RecipeID *string `json:"recipe_id,omitempty"`
	Servings int32   `json:"servings"`
	Status   string  `json:"status"`
}

type voicePantryRow struct {
	ID        string   `json:"id"`
	Name      string   `json:"name"`
	Qty       *float64 `json:"qty,omitempty"`
	Unit      string   `json:"unit,omitempty"`
	Level     string   `json:"level"`
	Location  string   `json:"location"`
	ExpiresOn string   `json:"expires_on,omitempty"`
}

type voiceShoppingRow struct {
	ProductKey string   `json:"product_key"`
	Name       string   `json:"name"`
	Qty        *float64 `json:"qty,omitempty"`
	Unit       string   `json:"unit,omitempty"`
}

type voicePrefs struct {
	Timezone              string   `json:"timezone"`
	Equipment             []string `json:"equipment"`
	Meals                 Meals    `json:"meals"`
	Servings              int      `json:"servings"`
	Cuisines              []string `json:"cuisines_prefer"`
	PlannerInstructions   string   `json:"planner_instructions,omitempty"`
	WeekdayMaxMin         int      `json:"weekday_max_min,omitempty"`
	WeekendMaxMin         int      `json:"weekend_max_min,omitempty"`
	BreakfastMaxMin       int      `json:"breakfast_max_min,omitempty"`
}

type voiceMine struct {
	Allergens []string    `json:"allergens"`
	Never     []string    `json:"never"`
	Dislike   []string    `json:"dislike"`
	Notes     []voiceNote `json:"notes"`
}

type voiceNote struct {
	Text string   `json:"text"`
	Tags []string `json:"tags"`
}

type voiceOther struct {
	Name      string   `json:"name"`
	Allergens []string `json:"allergens"`
	Never     []string `json:"never"`
	Dislike   []string `json:"dislike"`
}

type voiceComment struct {
	Day  string  `json:"day"`
	Slot *string `json:"slot,omitempty"`
	Text string  `json:"text"`
}

type voiceCandidate struct {
	RecipeID string   `json:"recipe_id"`
	Title    string   `json:"title"`
	TotalMin *int     `json:"total_min,omitempty"`
	Reasons  []string `json:"reasons,omitempty"`
}

type voiceSlotCandidates struct {
	Day   string           `json:"day"`
	Slot  string           `json:"slot"`
	Items []voiceCandidate `json:"items"`
}

// voiceTokenEstimate estimates the snapshot size in tokens as characters / 4
// (DESIGN section 7).
func voiceTokenEstimate(raw []byte) int { return len(raw) / 4 }

// render encodes the snapshot and trims it to the token budget: planner
// candidates go first (three per slot, then one per slot, then none), then
// the at-home rows from the end. Shopping, the plan and the preferences are
// never cut: they are what the operations act on.
func (c voiceContext) render() (string, error) {
	encode := func(v voiceContext) ([]byte, error) { return json.Marshal(v) }
	raw, err := encode(c)
	if err != nil {
		return "", fmt.Errorf("encode voice context: %w", err)
	}
	if voiceTokenEstimate(raw) <= VoiceSnapshotTokenBudget {
		return string(raw), nil
	}
	trimmed := c
	trimmed.Candidates = trimCandidates(trimmed.Candidates, 1)
	if raw, err = encode(trimmed); err != nil {
		return "", fmt.Errorf("encode voice context: %w", err)
	}
	if voiceTokenEstimate(raw) <= VoiceSnapshotTokenBudget {
		return string(raw), nil
	}
	trimmed.Candidates = nil
	if raw, err = encode(trimmed); err != nil {
		return "", fmt.Errorf("encode voice context: %w", err)
	}
	for voiceTokenEstimate(raw) > VoiceSnapshotTokenBudget && len(trimmed.Pantry) > 0 {
		trimmed.Pantry = trimmed.Pantry[:len(trimmed.Pantry)-1]
		if raw, err = encode(trimmed); err != nil {
			return "", fmt.Errorf("encode voice context: %w", err)
		}
	}
	return string(raw), nil
}

// trimCandidates keeps at most n items per slot.
func trimCandidates(slots []voiceSlotCandidates, n int) []voiceSlotCandidates {
	out := make([]voiceSlotCandidates, 0, len(slots))
	for _, s := range slots {
		items := s.Items
		if len(items) > n {
			items = items[:n]
		}
		out = append(out, voiceSlotCandidates{Day: s.Day, Slot: s.Slot, Items: items})
	}
	return out
}

func voiceSpeaker(diets []db.ListFoodMemberDietsRow, userID string) string {
	for _, m := range diets {
		if workspace.FormatID(m.UserID) == userID && m.DisplayName != nil {
			return *m.DisplayName
		}
	}
	return ""
}

func voicePlan(plan WeekPlan) []voicePlanEntry {
	out := make([]voicePlanEntry, 0, len(plan.Entries))
	for _, e := range plan.Entries {
		out = append(out, voicePlanEntry{
			Day: e.Day, Slot: e.Slot, Title: e.Title,
			RecipeID: e.RecipeID, Servings: int32(e.Servings), Status: e.Status,
		})
	}
	return out
}

func voicePantry(items []PantryItem) []voicePantryRow {
	out := make([]voicePantryRow, 0, len(items))
	for _, it := range items {
		row := voicePantryRow{
			ID: workspace.FormatID(it.ID), Name: it.Name, Level: it.Level, Location: it.Location,
		}
		if it.Qty != nil {
			row.Qty = it.Qty
		}
		if it.Unit != nil {
			row.Unit = *it.Unit
		}
		if it.ExpiresOn.Valid {
			row.ExpiresOn = it.ExpiresOn.Time.Format("2006-01-02")
		}
		out = append(out, row)
	}
	return out
}

func voiceShopping(list ShoppingList) []voiceShoppingRow {
	out := make([]voiceShoppingRow, 0, len(list.Lines))
	for _, l := range list.Lines {
		row := voiceShoppingRow{ProductKey: l.ProductKey, Name: l.Name, Unit: l.Unit}
		if l.Qty != nil {
			row.Qty = l.Qty
		}
		out = append(out, row)
	}
	return out
}

func snapPrefs(prefs Prefs) voicePrefs {
	return voicePrefs{
		Timezone: prefs.Timezone, Equipment: prefs.Equipment,
		Meals: prefs.Meals, Servings: prefs.Servings, Cuisines: prefs.CuisinesPrefer,
		PlannerInstructions: prefs.PlannerInstructions,
		WeekdayMaxMin: prefs.WeekdayMaxMin, WeekendMaxMin: prefs.WeekendMaxMin, BreakfastMaxMin: prefs.BreakfastMaxMin,
	}
}

func snapMine(mine MemberPrefs) voiceMine {
	notes := make([]voiceNote, 0, len(mine.Notes))
	for _, n := range mine.Notes {
		notes = append(notes, voiceNote{Text: n.Text, Tags: append([]string{}, n.Tags...)})
	}
	return voiceMine{
		Allergens: append([]string{}, mine.Allergens...),
		Never:     dietNames(mine.Never),
		Dislike:   dietNames(mine.Dislike),
		Notes:     notes,
	}
}

func dietNames(refs []IngredientRef) []string {
	out := make([]string, 0, len(refs))
	for _, r := range refs {
		out = append(out, r.Name)
	}
	return out
}

func voiceOthers(diets []db.ListFoodMemberDietsRow, userID string, names map[pgtype.UUID]string) []voiceOther {
	var out []voiceOther
	for _, m := range diets {
		if workspace.FormatID(m.UserID) == userID {
			continue
		}
		name := ""
		if m.DisplayName != nil {
			name = *m.DisplayName
		}
		out = append(out, voiceOther{
			Name: name, Allergens: append([]string{}, m.Allergens...),
			Never:   uuidNames(m.NeverIngredients, names),
			Dislike: uuidNames(m.DislikeIngredients, names),
		})
	}
	return out
}

// uuidNames resolves ingredient ids to names for the snapshot.
func uuidNames(ids []pgtype.UUID, names map[pgtype.UUID]string) []string {
	out := make([]string, 0, len(ids))
	for _, id := range ids {
		if n, ok := names[id]; ok {
			out = append(out, n)
		}
	}
	return out
}

func voiceComments(comments []PlanComment) []voiceComment {
	out := make([]voiceComment, 0, len(comments))
	for _, c := range comments {
		text := strings.TrimSpace(c.Text)
		if text == "" {
			continue
		}
		out = append(out, voiceComment{Day: c.Day, Slot: c.Slot, Text: text})
	}
	return out
}
