package food

import (
	"context"

	"github.com/google/uuid"
	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/maksimkurb/cublyverse/internal/auth"
)

type foodShoppingAddItem struct {
	Name string   `json:"name" jsonschema:"название без количества: «Картофель»"`
	Qty  *float64 `json:"qty,omitempty" jsonschema:"количество числом"`
	Unit string   `json:"unit,omitempty" jsonschema:"единица: pcs, g, kg, ml, l, pack, bunch и т. п.; без неё число берётся в единице продукта (молоко 2 — это 2 л, фарш 500 — 500 г, сметана 2 — 2 шт)"`
}

type foodShoppingAddInput struct {
	foodSpace
	Items []foodShoppingAddItem `json:"items" jsonschema:"что купить, от 1 до 100"`
}

type foodShoppingAddOutput struct {
	Added []string `json:"added" jsonschema:"добавленные названия"`
}

type foodShoppingMarkInput struct {
	foodSpace
	ProductKeys []string `json:"product_keys" jsonschema:"product_key строк из food_shopping_list"`
	Bought      bool     `json:"bought" jsonschema:"true — куплено, false — снять отметку"`
}

type foodShoppingMarkOutput struct {
	Changed []string `json:"changed" jsonschema:"ключи, у которых выставлена отметка"`
}

func (f *Feature) mcpShoppingAdd(ctx context.Context, _ *mcp.CallToolRequest, in foodShoppingAddInput) (*mcp.CallToolResult, foodShoppingAddOutput, error) {
	user, ws, err := f.foodAccess(ctx, auth.ScopeFoodPropose, in.Space)
	if err != nil {
		return nil, foodShoppingAddOutput{}, err
	}
	items := make([]ShoppingManualInput, 0, len(in.Items))
	for _, it := range in.Items {
		name, qty, unit := it.Name, it.Qty, it.Unit
		// «Молоко 2» in the name is the quantity, like the quick add of the app.
		if qty == nil && unit == "" {
			var u *string
			name, qty, u = splitTrailingQuantity(name, nil, nil)
			unit = unitString(u)
		}
		items = append(items, ShoppingManualInput{Name: name, Qty: qty, Unit: unit, Origin: "agent"})
	}
	lines, err := f.service.CreateShoppingManualLines(ctx, user, ws, items)
	if err != nil {
		return nil, foodShoppingAddOutput{}, foodMCPError(err)
	}
	out := foodShoppingAddOutput{Added: make([]string, 0, len(lines))}
	for _, l := range lines {
		out.Added = append(out.Added, l.Name)
	}
	return nil, out, nil
}

func (f *Feature) mcpShoppingMark(ctx context.Context, _ *mcp.CallToolRequest, in foodShoppingMarkInput) (*mcp.CallToolResult, foodShoppingMarkOutput, error) {
	user, ws, err := f.foodAccess(ctx, auth.ScopeFoodPropose, in.Space)
	if err != nil {
		return nil, foodShoppingMarkOutput{}, err
	}
	list, err := f.service.ShoppingList(ctx, user, ws, "")
	if err != nil {
		return nil, foodShoppingMarkOutput{}, foodMCPError(err)
	}
	known := make(map[string]bool, len(list.Lines))
	for _, l := range list.Lines {
		known[l.ProductKey] = true
	}
	// Check every key first, so a typo changes nothing.
	for _, key := range in.ProductKeys {
		if !known[key] {
			return nil, foodShoppingMarkOutput{}, foodMCPError(invalid("Нет в списке покупок: «%s».", key))
		}
	}
	out := foodShoppingMarkOutput{Changed: []string{}}
	for _, key := range in.ProductKeys {
		if _, err := f.service.SetShoppingBought(ctx, user, ws, key, "", in.Bought, uuid.NewString()); err != nil {
			return nil, foodShoppingMarkOutput{}, foodMCPError(err)
		}
		out.Changed = append(out.Changed, key)
	}
	return nil, out, nil
}
