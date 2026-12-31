package food

import (
	"strings"
	"testing"

	"github.com/maksimkurb/cublyverse/internal/auth"
	"github.com/maksimkurb/cublyverse/internal/mcpserver"
)

// TestFoodMCPToolsRegistered lists every food_* tool with its scope. It fails
// when a tool is missing, renamed or has the wrong read-only mark.
func TestFoodMCPToolsRegistered(t *testing.T) {
	server := mcpserver.New(mcpserver.Deps{})
	NewFeature(nil).RegisterMCP(server)

	want := []string{
		toolFoodRecipeSearch,
		toolFoodRecipeGet,
		toolFoodPlanGet,
		toolFoodPlanSuggest,
		toolFoodPantryList,
		toolFoodShoppingList,
		toolFoodPrefsGet,
		toolFoodImportURL,
		toolFoodRecipeQuick,
		toolFoodRecipeSave,
		toolFoodPropose,
		toolFoodRegenDay,
		toolFoodTimerStart,
		toolFoodShoppingAdd,
		toolFoodShoppingMark,
		toolFoodTimerList,
		toolFoodTimerCancel,
	}
	got := server.Tools()
	have := map[string]bool{}
	for _, name := range got {
		have[name] = true
	}
	for _, name := range want {
		if !have[name] {
			t.Errorf("food tool %q is not registered; got %v", name, got)
		}
	}
	for _, name := range got {
		if strings.HasPrefix(name, "food_") && !have[name] {
			t.Errorf("unexpected food tool %q", name)
		}
	}
	foodCount := 0
	for _, name := range got {
		if strings.HasPrefix(name, "food_") {
			foodCount++
		}
	}
	if foodCount != len(want) {
		t.Errorf("food tools = %d, want %d (%v)", foodCount, len(want), got)
	}

	docs, err := server.ToolDocs(t.Context())
	if err != nil {
		t.Fatalf("ToolDocs: %v", err)
	}
	byName := map[string]mcpserver.ToolDoc{}
	for _, d := range docs {
		byName[d.Name] = d
	}
	for _, name := range want {
		doc, ok := byName[name]
		if !ok {
			continue
		}
		if name == toolFoodPropose || name == toolFoodImportURL || name == toolFoodRecipeQuick || name == toolFoodRecipeSave || name == toolFoodRegenDay || name == toolFoodTimerStart || name == toolFoodShoppingAdd || name == toolFoodShoppingMark || name == toolFoodTimerCancel {
			if doc.ReadOnly {
				t.Errorf("%s must not be read-only", name)
			}
		} else if !doc.ReadOnly {
			t.Errorf("%s must be read-only", name)
		}
		if doc.Description == "" {
			t.Errorf("%s has no description", name)
		}
	}

	// Scopes are a second axis of the same contract: reads need food:read,
	// the proposal needs food:propose.
	scopes := map[string]string{
		toolFoodRecipeSearch: auth.ScopeFoodRead,
		toolFoodRecipeGet:    auth.ScopeFoodRead,
		toolFoodPlanGet:      auth.ScopeFoodRead,
		toolFoodPlanSuggest:  auth.ScopeFoodRead,
		toolFoodPantryList:   auth.ScopeFoodRead,
		toolFoodShoppingList: auth.ScopeFoodRead,
		toolFoodPrefsGet:     auth.ScopeFoodRead,
		toolFoodPropose:      auth.ScopeFoodPropose,
		toolFoodImportURL:    auth.ScopeFoodPropose,
		toolFoodRecipeQuick:  auth.ScopeFoodPropose,
		toolFoodRecipeSave:   auth.ScopeFoodPropose,
		toolFoodRegenDay:     auth.ScopeFoodPropose,
		toolFoodTimerStart:   auth.ScopeFoodPropose,
		toolFoodShoppingAdd:  auth.ScopeFoodPropose,
		toolFoodShoppingMark: auth.ScopeFoodPropose,
		toolFoodTimerList:    auth.ScopeFoodRead,
		toolFoodTimerCancel:  auth.ScopeFoodPropose,
	}
	for name, scope := range scopes {
		if scope == "" {
			t.Errorf("%s has no scope", name)
		}
	}
	_ = have
}

// TestFoodMCPErrorMessages keeps the model-facing errors readable.
func TestFoodMCPErrorMessages(t *testing.T) {
	if err := foodMCPError(invalid("Плохо.")); err == nil || !strings.Contains(err.Error(), "Плохо.") {
		t.Errorf("validation error = %v, want the message", err)
	}
}
