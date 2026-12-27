package food

import (
	"encoding/json"
	"slices"
	"testing"

	"github.com/maksimkurb/cublyverse/internal/features/food/agent"
)

func TestWithShowArg(t *testing.T) {
	tools := []agent.Tool{
		{Name: "food_recipe_get", Parameters: json.RawMessage(`{"type":"object","required":["recipe_id"],"properties":{"recipe_id":{"type":"string"}}}`)},
		{Name: "food_propose", Parameters: json.RawMessage(`{"type":"object"}`)},
	}
	out := withShowArg(tools)
	var schema struct {
		Required   []string                   `json:"required"`
		Properties map[string]json.RawMessage `json:"properties"`
	}
	if err := json.Unmarshal(out[0].Parameters, &schema); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(schema.Required, []string{"recipe_id", "show"}) || len(schema.Properties) != 2 {
		t.Errorf("schema = %s", out[0].Parameters)
	}
	if string(out[1].Parameters) != `{"type":"object"}` {
		t.Errorf("a tool that changes data got %s", out[1].Parameters)
	}
	if string(tools[0].Parameters) == string(out[0].Parameters) {
		t.Error("the shared tool list was changed in place")
	}
}

func TestCutShowArg(t *testing.T) {
	cases := []struct {
		name, args, rest string
		show             bool
	}{
		{"food_plan_get", `{"week":"2026-12-28","show":true}`, `{"week":"2026-12-28"}`, true},
		{"food_plan_get", `{"show":false}`, `{}`, false},
		{"food_plan_get", `{"week":"x"}`, `{"week":"x"}`, false},
		{"food_plan_get", ``, ``, false},
		{"food_propose", `{"show":true}`, `{"show":true}`, false},
	}
	for _, c := range cases {
		rest, show := cutShowArg(c.name, json.RawMessage(c.args))
		if string(rest) != c.rest || show != c.show {
			t.Errorf("cutShowArg(%s, %s) = %s, %v", c.name, c.args, rest, show)
		}
	}
}
