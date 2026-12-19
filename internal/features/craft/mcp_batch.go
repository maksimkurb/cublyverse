package craft

import (
	"context"
	"strings"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/maksimkurb/cublyverse/internal/auth"
	"github.com/maksimkurb/cublyverse/internal/mcpserver"
)

// Batch tools: one call covers a whole list of items, so a client (a voice
// assistant above all) does not spend one round trip per thread colour.
const (
	toolStockCheck      = "craft_stock_check"
	toolWishlistAddMany = "craft_wishlist_add_many"

	// maxBatchItems bounds one batch call.
	maxBatchItems = 50
)

func (f *Feature) registerBatchMCP(server *mcpserver.Server) {
	mcpserver.AddTool(server, &mcp.Tool{
		Name: toolStockCheck, Title: "Check stock of many items",
		Description: "Check a list of items at once (for example every thread colour of a pattern): each " +
			"entry is named by item_id or by manufacturer + article (+ category when ambiguous). The " +
			"answer is compact: per entry a status (in_stock, out_of_stock, ambiguous, not_found), the " +
			"item id, name, quantity and unit. Use it instead of one search per item.",
		Annotations: readAnnotations("Check stock of many items"),
	}, f.mcpStockCheck)

	mcpserver.AddTool(server, &mcp.Tool{
		Name: toolWishlistAddMany, Title: "Add many items to the wish list",
		Description: "Add several catalogue items to the wish list in one call. Each entry is named by " +
			"item_id or by manufacturer + article and may carry qty_wanted. Items that are already " +
			"wanted are reported as already_wanted, unresolved ones as not_found or ambiguous; the " +
			"others are added. Nothing is rolled back: every entry has its own status.",
		Annotations: writeAnnotations("Add many items to the wish list", false, false),
	}, f.mcpWishlistAddMany)
}

type mcpBatchRef struct {
	mcpItemRef
	QtyWanted *float64 `json:"qty_wanted,omitempty" jsonschema:"quantity to buy, positive; only for the wish list"`
}

type mcpStockCheckInput struct {
	mcpSpace
	Items []mcpItemRef `json:"items" jsonschema:"items to check, 1..50"`
}

type mcpBatchResult struct {
	Ref          string  `json:"ref" jsonschema:"the entry as given: item_id or manufacturer article"`
	Status       string  `json:"status" jsonschema:"in_stock, out_of_stock, not_found, ambiguous, added, already_wanted or error"`
	ItemID       string  `json:"item_id,omitempty" jsonschema:"resolved catalogue item"`
	Name         string  `json:"name,omitempty" jsonschema:"item name"`
	Manufacturer string  `json:"manufacturer,omitempty" jsonschema:"manufacturer"`
	Article      string  `json:"article,omitempty" jsonschema:"article number"`
	Qty          float64 `json:"qty,omitempty" jsonschema:"stock held, in unit"`
	Unit         string  `json:"unit,omitempty" jsonschema:"unit of qty"`
	ColorName    string  `json:"color_name,omitempty" jsonschema:"colour name"`
	ColorHex     string  `json:"color_hex,omitempty" jsonschema:"colour as #RRGGBB"`
	ImageURL     string  `json:"image_url,omitempty" jsonschema:"link to a photo of the item"`
	Detail       string  `json:"detail,omitempty" jsonschema:"why the entry did not resolve"`
}

type mcpBatchOutput struct {
	Results []mcpBatchResult `json:"results" jsonschema:"one result per entry, in order"`
}

type mcpWishlistAddManyInput struct {
	mcpSpace
	Items []mcpBatchRef `json:"items" jsonschema:"items to add, 1..50"`
}

func refLabel(ref mcpItemRef) string {
	if ref.ItemID != "" {
		return ref.ItemID
	}
	return strings.TrimSpace(ref.Manufacturer + " " + ref.Article)
}

// resolveItem looks one reference up and returns the item or a ready result
// for the failure cases.
func (f *Feature) resolveItem(ctx context.Context, user, ws string, ref mcpItemRef) (Item, *mcpBatchResult) {
	res := &mcpBatchResult{Ref: refLabel(ref)}
	id, err := f.resolve(ctx, user, ws, ref)
	if err != nil {
		res.Status, res.Detail = "not_found", err.Error()
		if strings.Contains(err.Error(), "ambiguous") {
			res.Status = "ambiguous"
		}
		return Item{}, res
	}
	found, err := f.service.SearchCatalog(ctx, user, ws, CatalogFilter{Query: ref.Article, Limit: MaxLimit})
	if err == nil {
		for _, i := range found {
			if i.ID == id {
				return i, nil
			}
		}
	}
	// item_id given directly (or the search missed it): read the stock row.
	rows, err := f.service.ListInventory(ctx, user, ws, CatalogFilter{Limit: MaxLimit})
	if err == nil {
		for _, r := range rows {
			if r.Item.ID == id {
				it := r.Item
				it.StockQty, it.InInventory = r.Qty, true
				return it, nil
			}
		}
	}
	return Item{ID: id}, nil
}

func fillItem(res *mcpBatchResult, i Item) {
	res.ItemID, res.Name, res.Manufacturer, res.Article = i.ID, i.Name, i.Manufacturer, i.Article
	res.Qty, res.Unit = i.StockQty, i.Unit
	res.ColorName, res.ColorHex, res.ImageURL = i.ColorName, i.ColorHex, i.ImageURL
}

func (f *Feature) mcpStockCheck(ctx context.Context, _ *mcp.CallToolRequest, in mcpStockCheckInput) (*mcp.CallToolResult, mcpBatchOutput, error) {
	user, ws, err := f.access(ctx, auth.ScopeCraftRead, in.Space)
	if err != nil {
		return nil, mcpBatchOutput{}, err
	}
	if len(in.Items) == 0 || len(in.Items) > maxBatchItems {
		return nil, mcpBatchOutput{}, mcpError(invalid("items: pass 1 to %d entries", maxBatchItems))
	}
	out := mcpBatchOutput{Results: make([]mcpBatchResult, 0, len(in.Items))}
	for _, ref := range in.Items {
		item, fail := f.resolveItem(ctx, user, ws, ref)
		if fail != nil {
			out.Results = append(out.Results, *fail)
			continue
		}
		res := mcpBatchResult{Ref: refLabel(ref), Status: "out_of_stock"}
		fillItem(&res, item)
		if item.StockQty > 0 {
			res.Status = "in_stock"
		}
		out.Results = append(out.Results, res)
	}
	return nil, out, nil
}

func (f *Feature) mcpWishlistAddMany(ctx context.Context, _ *mcp.CallToolRequest, in mcpWishlistAddManyInput) (*mcp.CallToolResult, mcpBatchOutput, error) {
	user, ws, err := f.access(ctx, auth.ScopeCraftWrite, in.Space)
	if err != nil {
		return nil, mcpBatchOutput{}, err
	}
	if len(in.Items) == 0 || len(in.Items) > maxBatchItems {
		return nil, mcpBatchOutput{}, mcpError(invalid("items: pass 1 to %d entries", maxBatchItems))
	}
	wanted := map[string]bool{}
	if existing, err := f.service.ListWishes(ctx, user, ws, WishFilter{Status: "wanted"}); err == nil {
		for _, w := range existing {
			if w.CatalogItemID != "" {
				wanted[w.CatalogItemID] = true
			}
		}
	}
	out := mcpBatchOutput{Results: make([]mcpBatchResult, 0, len(in.Items))}
	for _, ref := range in.Items {
		item, fail := f.resolveItem(ctx, user, ws, ref.mcpItemRef)
		if fail != nil {
			out.Results = append(out.Results, *fail)
			continue
		}
		res := mcpBatchResult{Ref: refLabel(ref.mcpItemRef)}
		fillItem(&res, item)
		if wanted[item.ID] {
			res.Status = "already_wanted"
			out.Results = append(out.Results, res)
			continue
		}
		if _, err := f.service.AddWish(ctx, user, ws, WishInput{CatalogItemID: item.ID, QtyWanted: ref.QtyWanted}); err != nil {
			res.Status, res.Detail = "error", mcpError(err).Error()
		} else {
			res.Status = "added"
			wanted[item.ID] = true
		}
		out.Results = append(out.Results, res)
	}
	return nil, out, nil
}
