package agent

import "encoding/json"

// SubmitProposalTool describes the single function the voice agent may call.
// The answer is strictly validated in Go (food.Service) before anything is
// written: an unknown operation, a missing field or a mistyped value rejects
// the whole answer and nothing is stored.
func SubmitProposalTool() Tool {
	return Tool{
		Name:        "submit_proposal",
		Description: "Propose changes to the family meal plan and lists. Reply in Russian. Only use the listed operations; never invent new ones.",
		Parameters:  json.RawMessage(submitProposalSchema),
	}
}

const submitProposalSchema = `{
  "$schema": "https://json-schema.org/draft/2020-12/schema",
  "type": "object",
  "required": ["reply"],
  "additionalProperties": false,
  "properties": {
    "reply": {
      "type": "string",
      "description": "Short answer to the speaker in Russian, shown above the confirmation screen."
    },
    "ops": {
      "type": "array",
      "maxItems": 48,
      "items": {
        "type": "object",
        "required": ["op"],
        "additionalProperties": false,
        "properties": {
          "op": {
            "type": "string",
            "enum": ["plan.set", "plan.clear", "shop.add", "shop.set_qty", "shop.hide", "pantry.upsert", "pantry.level", "feedback.set"]
          },
          "day": {"type": "string", "description": "Plan day, YYYY-MM-DD."},
          "slot": {"type": "string", "description": "Meal slot: breakfast, lunch, dinner or snack."},
          "recipe_id": {"type": "string"},
          "servings": {"type": "integer", "minimum": 1, "maximum": 12},
          "expect_recipe_id": {"type": "string", "description": "Recipe id expected in the slot (absent means an empty slot)."},
          "week": {"type": "string", "description": "Monday of the shopping week, YYYY-MM-DD."},
          "name": {"type": "string", "description": "Product name only, without quantity or weight («Картофель», not «Картофель 3шт»)."},
          "ingredient_id": {"type": "string"},
          "qty": {"type": "number", "minimum": 0, "description": "Quantity as a number (три → 3), separate from name."},
          "unit": {"type": "string", "description": "Unit code: pcs for pieces, g, kg, ml, l, tbsp, tsp, pack, bunch."},
          "product_key": {"type": "string"},
          "hidden": {"type": "boolean"},
          "pantry_id": {"type": "string"},
          "level": {"type": "string", "description": "At-home level: have, low or out."},
          "location": {"type": "string", "description": "Storage: fridge, freezer or pantry."},
          "expires_on": {"type": "string", "description": "Best-before date, YYYY-MM-DD."},
          "stars": {"type": "integer", "minimum": 1, "maximum": 5},
          "never_suggest": {"type": "boolean"},
          "reason": {"type": "string", "description": "fatty, long, spicy or dislike:<ingredient_id>."}
        }
      }
    },
    "memories": {
      "type": "array",
      "items": {
        "type": "object",
        "required": ["text"],
        "additionalProperties": false,
        "properties": {
          "text": {"type": "string"},
          "tags": {"type": "array", "items": {"type": "string"}}
        }
      }
    }
  }
}`
