package a2ui

import (
	"encoding/json"
	"testing"

	"github.com/maksimkurb/cublyverse/internal/features/food"
)

func testProposal() food.Proposal {
	return food.Proposal{
		ID:          "prop-1",
		Explanation: "Предлагаю перенести пятницу на лёгкий ужин и добавить яйца.",
		Ops: []food.ProposalOp{
			{Op: food.OpPlanSet, Day: strPtr("Пятница"), Slot: strPtr("ужин"), RecipeID: strPtr("recipe-pasta"), Servings: intPtr(2)},
			{Op: food.OpShopAdd, Week: strPtr("2026-W24"), Name: strPtr("яйца"), Qty: floatPtr(12), Unit: strPtr("шт.")},
			{Op: food.OpFeedbackSet, RecipeID: strPtr("recipe-pasta"), Stars: intPtr(5), Reason: strPtr("очень вкусно")},
		},
		Memories: []food.ProposalMemory{{Text: "не есть острое", Tags: []string{"аллергия"}}},
	}
}

func strPtr(s string) *string { return &s }
func intPtr(i int) *int       { return &i }
func floatPtr(f float64) *float64 {
	return &f
}

func TestSurfaceShape(t *testing.T) {
	p := testProposal()
	msg := Surface(p)

	if msg["version"] != "1.0" {
		t.Fatalf("version = %q, want 1.0", msg["version"])
	}
	cs, ok := msg["createSurface"].(map[string]any)
	if !ok {
		t.Fatal("createSurface missing")
	}
	if cs["surfaceId"] != "food-proposal-prop-1" {
		t.Fatalf("surfaceId = %q", cs["surfaceId"])
	}
	if cs["catalogId"] != CatalogID {
		t.Fatalf("catalogId = %q", cs["catalogId"])
	}
	comps, ok := cs["components"].([]any)
	if !ok || len(comps) == 0 {
		t.Fatalf("components missing or empty: %v", comps)
	}
	// Root must be a card.
	root := comps[0].(map[string]any)
	if root["component"] != "A2uiCard" {
		t.Fatalf("root component = %q, want A2uiCard", root["component"])
	}
	// Every component must have component + id.
	for _, c := range comps {
		comp := c.(map[string]any)
		if comp["component"] == nil {
			t.Errorf("component %v missing component field", comp["id"])
		}
		if comp["id"] == nil {
			t.Errorf("component %v missing id field", comp["component"])
		}
	}
	// Button actions must carry proposal id.
	foundAccept := false
	for _, c := range comps {
		comp := c.(map[string]any)
		if comp["component"] == "A2uiButton" {
			actions := comp["action"].([]any)
			for _, a := range actions {
				ev := a.(map[string]any)["event"].(map[string]any)
				if ev["name"] == "food.accept" {
					foundAccept = true
					ctx := ev["context"].(map[string]any)
					if ctx["proposal_id"] != "prop-1" {
						t.Errorf("action context proposal_id = %v", ctx["proposal_id"])
					}
				}
			}
		}
	}
	if !foundAccept {
		t.Error("no food.accept action found")
	}
}

func TestSurfaceJSON(t *testing.T) {
	p := testProposal()
	msg := Surface(p)
	data, err := json.Marshal(msg)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	var parsed map[string]any
	if err := json.Unmarshal(data, &parsed); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if parsed["version"] != "1.0" {
		t.Fatalf("version = %v", parsed["version"])
	}
}

func TestSurfaceIDStable(t *testing.T) {
	if SurfaceID("prop-1") != SurfaceID("prop-1") {
		t.Error("surface id not stable")
	}
	if SurfaceID("prop-1") == SurfaceID("prop-2") {
		t.Error("surface id not unique per proposal")
	}
}
