package food

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/maksimkurb/cublyverse/internal/features/food/units"
	"github.com/maksimkurb/cublyverse/internal/store/db"
	"github.com/maksimkurb/cublyverse/internal/workspace"
)

// ShoppingPurchase is the stored mark of one shopping row: the bought quantity
// in the one workspace list, or not bought once the mark is taken back. Week
// is the legacy plan week for older clients.
type ShoppingPurchase struct {
	ProductKey string
	Week       string
	Bought     bool
	Qty        *float64
	Unit       string
}

// SetShoppingBought marks a shopping row bought or takes the mark back
// (DESIGN §5). Marking stores the purchase with the quantity of the row and
// adds the product to "Дома": level have, the bought quantity, the place by
// the aisle of the product and the best-before date from its default shelf
// life (none when unknown). Every value is computed in Go before the insert;
// nothing is fixed up afterwards. A second mark finds the row made by the
// first and makes no duplicate, so two clients tapping "bought" leave a
// single "Дома" row. Unmarking removes the purchase and the "Дома" row, unless
// the row was changed after the purchase: then only its link to the purchase
// is cleared. A repeated op_id changes nothing and answers the current state.
func (s *Service) SetShoppingBought(ctx context.Context, userID, workspaceID, productKey, week string, bought bool, opID string) (ShoppingPurchase, error) {
	if opID == "" {
		return ShoppingPurchase{}, errors.New("food: op_id is required")
	}
	if _, _, err := s.spaceToday(ctx, userID, workspaceID); err != nil {
		return ShoppingPurchase{}, err
	}
	key, err := checkProductKey(productKey)
	if err != nil {
		return ShoppingPurchase{}, err
	}
	weekStr, err := s.shoppingWeek(ctx, userID, workspaceID, week)
	if err != nil {
		return ShoppingPurchase{}, err
	}
	ws, err := workspace.ParseID(workspaceID)
	if err != nil {
		return ShoppingPurchase{}, workspace.ErrNotFound
	}
	current := func(q *db.Queries) (ShoppingPurchase, error) {
		p, err := q.GetFoodPurchase(ctx, db.GetFoodPurchaseParams{
			WorkspaceID: ws, ProductKey: key,
		})
		if errors.Is(err, pgx.ErrNoRows) {
			return ShoppingPurchase{ProductKey: key, Week: weekStr}, nil
		}
		if err != nil {
			return ShoppingPurchase{}, fmt.Errorf("read purchase: %w", err)
		}
		return ShoppingPurchase{ProductKey: p.ProductKey, Week: weekStr,
			Bought: true, Qty: p.Qty, Unit: unitString(p.Unit)}, nil
	}

	if !bought {
		out := ShoppingPurchase{ProductKey: key, Week: weekStr}
		var replay, changed bool
		err := s.st.InTx(ctx, func(q *db.Queries) error {
			var err error
			if replay, err = beginOp(ctx, q, ws, opID, opShoppingBought); err != nil {
				return err
			}
			if replay {
				out, err = current(q)
				return err
			}
			stored, err := q.GetFoodPurchase(ctx, db.GetFoodPurchaseParams{
				WorkspaceID: ws, ProductKey: key,
			})
			if errors.Is(err, pgx.ErrNoRows) {
				return nil
			}
			if err != nil {
				return fmt.Errorf("read purchase: %w", err)
			}
			changed = true
			// Rows changed after the purchase keep their edits and only lose
			// the link; untouched rows go away with the purchase. This runs
			// before the delete below: removing the purchase first would let
			// the foreign key clear every link before we can tell them apart.
			if _, err := q.ClearEditedFoodPantryPurchase(ctx, db.ClearEditedFoodPantryPurchaseParams{
				WorkspaceID: ws, PurchaseID: stored.ID, UpdatedAt: stored.BoughtAt,
			}); err != nil {
				return fmt.Errorf("clear edited pantry rows: %w", err)
			}
			if _, err := q.DeleteUntouchedFoodPantryByPurchase(ctx, db.DeleteUntouchedFoodPantryByPurchaseParams{
				WorkspaceID: ws, PurchaseID: stored.ID, UpdatedAt: stored.BoughtAt,
			}); err != nil {
				return fmt.Errorf("delete untouched pantry rows: %w", err)
			}
			if _, err := rowOrDeleted(q.DeleteFoodPurchase(ctx, db.DeleteFoodPurchaseParams{
				WorkspaceID: ws, ProductKey: key,
			})); err != nil {
				return err
			}
			return nil
		})
		if err != nil {
			return ShoppingPurchase{}, err
		}
		if changed {
			s.notify(ctx, workspaceID, NotifyShopping)
			s.notify(ctx, workspaceID, "pantry")
		}
		return out, nil
	}

	// The quantity of the mark is the quantity of the row: the first line of
	// the product with a number (grams, convertible units and manual lines
	// are already merged into the lines). "по вкусу" marks with no quantity.
	list, err := s.ShoppingList(ctx, userID, workspaceID, weekStr)
	if err != nil {
		return ShoppingPurchase{}, err
	}
	_, today, err := s.spaceToday(ctx, userID, workspaceID)
	if err != nil {
		return ShoppingPurchase{}, err
	}
	var qty *float64
	var unit, name, aisle string
	found := false
	for i := range list.Lines {
		l := &list.Lines[i]
		if l.ProductKey != key {
			continue
		}
		if !found {
			found = true
			name, aisle = l.Name, l.Aisle
		}
		if qty == nil && l.Qty != nil {
			qty, unit = l.Qty, l.Unit
		}
	}
	// The unit of the "Дома" row is the household's only when a person typed it
	// on the list, not when the server summed it up from recipes.
	typed := false
	for i := range list.Lines {
		if l := &list.Lines[i]; l.ProductKey == key {
			for _, m := range l.Manual {
				typed = typed || (m.Origin != "recipe" && unit != "" && m.Unit == unit)
			}
		}
	}
	var ing pgtype.UUID
	var shelf *int32
	if strings.HasPrefix(key, "ing:") {
		if id, perr := workspace.ParseID(strings.TrimPrefix(key, "ing:")); perr == nil {
			if info, ierr := s.ingredientInfo(ctx, []pgtype.UUID{id}); ierr == nil {
				if in, ok := info[id]; ok {
					ing = in.ID
					shelf = in.DefaultShelfDays
					if !found {
						name, aisle = in.Name, in.Aisle
					}
				}
			}
		}
	}
	if name == "" {
		name = strings.TrimPrefix(key, "name:")
	}
	if aisle == "" {
		aisle = "other"
	}
	var expires pgtype.Date
	if shelf != nil {
		expires = pgtype.Date{Time: today.AddDate(0, 0, int(*shelf)), Valid: true}
	}

	out := ShoppingPurchase{ProductKey: key, Week: weekStr}
	var replay bool
	err = s.st.InTx(ctx, func(q *db.Queries) error {
		var err error
		if replay, err = beginOp(ctx, q, ws, opID, opShoppingBought); err != nil {
			return err
		}
		if replay {
			out, err = current(q)
			return err
		}
		purchase, err := q.UpsertFoodPurchase(ctx, db.UpsertFoodPurchaseParams{
			WorkspaceID: ws, ProductKey: key,
			Qty: qty, Unit: unitOrNil(unit), BoughtBy: parseUser(userID),
		})
		if err != nil {
			return fmt.Errorf("upsert purchase: %w", err)
		}
		out = ShoppingPurchase{ProductKey: purchase.ProductKey, Week: weekStr,
			Bought: true, Qty: purchase.Qty, Unit: unitString(purchase.Unit)}
		rows, err := q.ListFoodPantryByPurchase(ctx, db.ListFoodPantryByPurchaseParams{
			WorkspaceID: ws, PurchaseID: purchase.ID,
		})
		if err != nil {
			return fmt.Errorf("list pantry by purchase: %w", err)
		}
		if len(rows) > 0 {
			return nil
		}
		if _, err := q.CreateFoodPantryFromPurchase(ctx, db.CreateFoodPantryFromPurchaseParams{
			WorkspaceID: ws, IngredientID: ing, Name: name, Qty: qty, Unit: unitOrNil(unit),
			Location: LocationForAisle(aisle), ExpiresOn: expires,
			PurchaseID: purchase.ID, UpdatedBy: parseUser(userID), UnitTyped: typed,
		}); err != nil {
			return fmt.Errorf("create pantry from purchase: %w", err)
		}
		return nil
	})
	if err != nil {
		return ShoppingPurchase{}, err
	}
	if !replay {
		s.notify(ctx, workspaceID, NotifyShopping)
		s.notify(ctx, workspaceID, "pantry")
	}
	return out, nil
}

// unitOrNil maps an empty unit to NULL for storage.
func unitOrNil(unit string) *string {
	if unit == "" {
		return nil
	}
	return &unit
}

// ExportShoppingList renders the workspace list as plain text for sharing
// (DESIGN §10): the first line is "Купить", then every aisle with rows gives
// its name and lines like "— морковь 450 г". Bought and hidden rows are
// skipped; rows without a quantity ("по вкусу") give the name only; hand-added
// lines read like the rest. The legacy week argument is validated and ignored.
func (s *Service) ExportShoppingList(ctx context.Context, userID, workspaceID, week string) (string, error) {
	list, err := s.ShoppingList(ctx, userID, workspaceID, week)
	if err != nil {
		return "", err
	}
	var b strings.Builder
	b.WriteString("Купить")
	aisle := ""
	for i := range list.Lines {
		l := &list.Lines[i]
		if l.Bought || l.Hidden {
			continue
		}
		if l.Aisle != aisle {
			aisle = l.Aisle
			name := l.AisleName
			if name == "" {
				name = aisle
			}
			b.WriteString("\n" + name)
		}
		line := "— " + l.Name
		if q := lineQtyText(*l); q != "" {
			line += " " + q
		}
		b.WriteString("\n" + line)
	}
	return b.String(), nil
}

// exportQty renders a shopping quantity for the text export: grams and
// millilitres with the unit rules, countable units short ("2½ ст. л."), a
// bare count as the number alone, and an empty string for "по вкусу".
func exportQty(qty *float64, unit string, noQty bool) string {
	if noQty || qty == nil {
		return ""
	}
	if unit == "g" || unit == "ml" {
		return units.FormatMass(*qty, unit)
	}
	if units.Known(unit) {
		return units.Format(units.Amount{Kind: units.KindQty, Qty: *qty, Unit: unit}, true)
	}
	v := trimFloat(*qty)
	if unit == "" {
		return v
	}
	return v + " " + unit
}

// lineQtyText renders every amount of a row: «225 г + 2 шт».
func lineQtyText(l ShoppingLine) string {
	text := exportQty(l.Qty, l.Unit, l.NoQty)
	for _, a := range l.More {
		qty := a.Qty
		text += " + " + exportQty(&qty, a.Unit, false)
	}
	return text
}

// trimFloat renders a number without trailing zeros and with a decimal comma.
func trimFloat(v float64) string {
	s := strings.TrimRight(strings.TrimRight(fmt.Sprintf("%.2f", v), "0"), ".")
	return strings.Replace(s, ".", ",", 1)
}
