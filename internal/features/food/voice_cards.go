package food

// Cards of read tools in the web chat. The chat can draw the result of a read
// as a card, but a model also reads just to think: two weeks to find out which
// one is meant, then a question. Only the model knows which it is, so every
// read tool with a card has the argument `show`, and the chat draws a card for
// `show: true` only.

import (
	"encoding/json"

	"github.com/maksimkurb/cublyverse/internal/features/food/agent"
)

// showArgName is the argument of a read tool that asks for its card.
const showArgName = "show"

const showArgSchema = `{"type":"boolean","description":"true: the person sees this result as a card, because this very data is the answer they asked for. false: you read it for yourself (to think, compare, check, prepare a change or a question)."}`

// cardReadTools are the read tools the web chat has a card for; the same names
// as READ_TOOL_AREAS in web/src/assistant/cardRules.ts.
var cardReadTools = map[string]bool{
	"food_pantry_list": true, "food_shopping_list": true, "food_recipe_search": true, "food_recipe_get": true,
	"food_plan_get": true, "food_plan_suggest": true,
	"reminders_list": true, "reminders_get": true,
	"craft_inventory_list": true, "craft_stock_check": true, "craft_catalog_search": true,
	"craft_wishlist_list": true, "craft_project_list": true, "craft_project_get": true,
}

// withShowArg adds the required `show` argument to the read tools with a card.
func withShowArg(tools []agent.Tool) []agent.Tool {
	out := append([]agent.Tool(nil), tools...)
	for i, tool := range out {
		if !cardReadTools[tool.Name] {
			continue
		}
		var schema map[string]json.RawMessage
		if json.Unmarshal(tool.Parameters, &schema) != nil || schema == nil {
			continue
		}
		properties := map[string]json.RawMessage{}
		var required []string
		if raw, ok := schema["properties"]; ok && json.Unmarshal(raw, &properties) != nil {
			continue
		}
		if raw, ok := schema["required"]; ok && json.Unmarshal(raw, &required) != nil {
			continue
		}
		properties[showArgName] = json.RawMessage(showArgSchema)
		schema["properties"], _ = json.Marshal(properties)
		schema["required"], _ = json.Marshal(append(required, showArgName))
		if raw, err := json.Marshal(schema); err == nil {
			out[i].Parameters = raw
		}
	}
	return out
}

// cutShowArg takes `show` out of the arguments: the tools themselves do not
// know it. Arguments without it come back as they are.
func cutShowArg(name string, args json.RawMessage) (rest json.RawMessage, show bool) {
	if !cardReadTools[name] {
		return args, false
	}
	var decoded map[string]json.RawMessage
	if json.Unmarshal(args, &decoded) != nil {
		return args, false
	}
	raw, ok := decoded[showArgName]
	if !ok {
		return args, false
	}
	_ = json.Unmarshal(raw, &show)
	delete(decoded, showArgName)
	rest, err := json.Marshal(decoded)
	if err != nil {
		return args, show
	}
	return rest, show
}
