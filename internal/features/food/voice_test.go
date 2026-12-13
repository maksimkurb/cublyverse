package food_test

import (
	"encoding/json"
	"testing"

	"github.com/maksimkurb/cublyverse/internal/features/food"
	"github.com/maksimkurb/cublyverse/internal/features/food/agent"
)

// TestSubmitProposalSchema checks the tool the voice agent must call: one
// name, a required Russian reply, at most 30 operations of the known set.
func TestSubmitProposalSchema(t *testing.T) {
	tool := agent.SubmitProposalTool()
	if tool.Name != "submit_proposal" {
		t.Fatalf("tool = %q, want submit_proposal", tool.Name)
	}
	var schema map[string]any
	if err := json.Unmarshal(tool.Parameters, &schema); err != nil {
		t.Fatalf("schema is not JSON: %v", err)
	}
	props, _ := schema["properties"].(map[string]any)
	if props["reply"] == nil || props["ops"] == nil || props["memories"] == nil {
		t.Fatalf("schema properties = %v, want reply, ops, memories", props)
	}
	required, _ := schema["required"].([]any)
	if len(required) != 1 || required[0] != "reply" {
		t.Errorf("required = %v, want [reply]", required)
	}
	ops, _ := props["ops"].(map[string]any)
	if ops["maxItems"] != float64(food.MaxProposalOps) {
		t.Errorf("ops maxItems = %v, want %d", ops["maxItems"], food.MaxProposalOps)
	}
	items, _ := ops["items"].(map[string]any)
	opProps, _ := items["properties"].(map[string]any)
	opField, _ := opProps["op"].(map[string]any)
	gotEnum, _ := opField["enum"].([]any)
	want := map[string]bool{
		"plan.set": true, "plan.clear": true, "shop.add": true, "shop.set_qty": true,
		"shop.hide": true, "pantry.upsert": true, "pantry.level": true, "feedback.set": true,
	}
	if len(gotEnum) != len(want) {
		t.Fatalf("op enum = %v, want the 8 operations", gotEnum)
	}
	for _, e := range gotEnum {
		if !want[e.(string)] {
			t.Errorf("unexpected op %q in the schema", e)
		}
	}
}
