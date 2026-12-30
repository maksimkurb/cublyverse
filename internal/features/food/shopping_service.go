package food

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/maksimkurb/cublyverse/internal/features/food/importer"
	"github.com/maksimkurb/cublyverse/internal/features/food/shopping"
	"github.com/maksimkurb/cublyverse/internal/features/food/units"
	"github.com/maksimkurb/cublyverse/internal/store/db"
	"github.com/maksimkurb/cublyverse/internal/workspace"
)

// Notifier kinds for shopping changes (DESIGN §6).
const NotifyShopping = "shopping"

// ShoppingSource is a dish that needs the line.
type ShoppingSource struct {
	RecipeID string
	Title    string
	Day      string
}

// ShoppingManualPart is a hand-added part of the line with its author.
type ShoppingManualPart struct {
	ID          string
	Name        string
	Qty         *float64
	Unit        string
	AddedBy     string
	AddedByName string
	Origin      string
}

// ShoppingLine is one row of the user-managed "Купить" list with computed
// annotations.
type ShoppingLine struct {
	ProductKey string
	Name       string
	Aisle      string
	AisleName  string
	Qty        *float64
	Unit       string
	More       []shopping.Amount
	NoQty      bool
	Sources    []ShoppingSource
	Have       string
	Manual     []ShoppingManualPart
	Bought     bool
	BoughtQty  *float64
	BoughtUnit string
	Hidden     bool
	Edited     bool
	// DefaultUnit is the product's default unit for this space, "" for free
	// text.
	DefaultUnit string
}

// ShoppingList is the one explicit list of the space with computed
// annotations. Week is the legacy plan week used for the sources annotation.
type ShoppingList struct {
	Week  string
	Lines []ShoppingLine
}

// ShoppingRecipeAddResult reports what «добавить всё для рецептов» did: the
// number of explicit lines added and the number of already listed products
// left untouched.
type ShoppingRecipeAddResult struct {
	Added   int
	Skipped int
}

// ShoppingManualInput is one hand-added line to create. ID is chosen by the
// client; a retry with the same ID returns the row it made.
type ShoppingManualInput struct {
	ID           string
	Week         string
	IngredientID string
	Name         string
	Qty          *float64
	Unit         string
	Origin       string
}

// ShoppingManualLine is a stored hand-added line with its author.
type ShoppingManualLine struct {
	ID          string
	Week        string
	Ingredient  *string
	Name        string
	Qty         *float64
	Unit        string
	AddedBy     string
	AddedByName string
	Origin      string
}

// ShoppingOverride is a hand edit of a computed row.
type ShoppingOverride struct {
	ProductKey string
	Week       string
	Qty        *float64
	Unit       string
	Hidden     bool
}

// decodeUnitGrams parses the per-unit weights of an ingredient.
func decodeUnitGrams(raw []byte) map[string]float64 {
	if len(raw) == 0 {
		return nil
	}
	var out map[string]float64
	if err := json.Unmarshal(raw, &out); err != nil {
		return nil
	}
	return out
}

// shoppingWeek returns the Monday used in legacy response fields: the given
// week when supplied (validated as a Monday) or the current week of the space.
// The list itself is one per space; the week only names the plan context.
func (s *Service) shoppingWeek(ctx context.Context, userID, workspaceID, week string) (string, error) {
	if strings.TrimSpace(week) == "" {
		return s.DefaultWeek(ctx, userID, workspaceID)
	}
	monday, err := parseShoppingWeek(week)
	if err != nil {
		return "", err
	}
	return formatPlanDay(monday), nil
}

// parseShoppingWeek parses a week date and requires a Monday.
func parseShoppingWeek(week string) (time.Time, error) {
	monday, err := parsePlanDay(week)
	if err != nil {
		return time.Time{}, err
	}
	if monday.Weekday() != time.Monday {
		return time.Time{}, invalid("Неделя должна начинаться с понедельника.")
	}
	return monday, nil
}

// productKeyOfIngredient is the product_key of a reference ingredient.
func productKeyOfIngredient(id pgtype.UUID) string {
	return shopping.KeyForIngredient(workspace.FormatID(id))
}

// checkProductKey validates a product key: ing:<uuid> or name:<text>. A name
// key is normalized to its canonical form.
func checkProductKey(key string) (string, error) {
	if strings.HasPrefix(key, "ing:") {
		if _, err := workspace.ParseID(strings.TrimPrefix(key, "ing:")); err != nil {
			return "", invalid("Неизвестный продукт «%s».", key)
		}
		return key, nil
	}
	if strings.HasPrefix(key, "name:") {
		norm := shopping.NormalizeName(strings.TrimPrefix(key, "name:"))
		if norm == "" {
			return "", invalid("Неизвестный продукт «%s».", key)
		}
		return "name:" + norm, nil
	}
	return "", invalid("Неизвестный продукт «%s».", key)
}

// ShoppingList computes the one user-managed "Купить" list of the workspace
// on read (DESIGN §5). Only explicit lines become rows; the plan of the
// selected week and the pantry annotate them with needed dishes and how they
// are covered at home. The legacy week argument selects the plan week for
// sources; it never splits the stored list. Hidden and bought lines are
// returned so the client can restore and unbought them.
func (s *Service) ShoppingList(ctx context.Context, userID, workspaceID, week string) (ShoppingList, error) {
	wid, monday, err := s.planWeekRange(ctx, userID, workspaceID, week)
	if err != nil {
		return ShoppingList{}, err
	}
	sunday := monday.AddDate(0, 0, 6)
	q := s.st.Queries()

	planLines, err := q.ListFoodShoppingPlanLines(ctx, db.ListFoodShoppingPlanLinesParams{
		WorkspaceID: wid,
		Day:         pgtype.Date{Time: monday, Valid: true},
		Day_2:       pgtype.Date{Time: sunday, Valid: true},
	})
	if err != nil {
		return ShoppingList{}, fmt.Errorf("list plan lines: %w", err)
	}
	manualRows, err := q.ListFoodShoppingManual(ctx, wid)
	if err != nil {
		return ShoppingList{}, fmt.Errorf("list manual lines: %w", err)
	}
	overrideRows, err := q.ListFoodShoppingOverrides(ctx, wid)
	if err != nil {
		return ShoppingList{}, fmt.Errorf("list overrides: %w", err)
	}
	purchaseRows, err := q.ListFoodPurchases(ctx, wid)
	if err != nil {
		return ShoppingList{}, fmt.Errorf("list purchases: %w", err)
	}
	pantryRows, err := q.ListFoodPantryItems(ctx, wid)
	if err != nil {
		return ShoppingList{}, fmt.Errorf("list pantry: %w", err)
	}
	aisles, err := q.ListFoodAisles(ctx)
	if err != nil {
		return ShoppingList{}, fmt.Errorf("list aisles: %w", err)
	}
	prefs, err := s.Prefs(ctx, userID, workspaceID)
	if err != nil {
		return ShoppingList{}, err
	}
	_, today, err := s.spaceToday(ctx, userID, workspaceID)
	if err != nil {
		return ShoppingList{}, err
	}

	// Ingredient info for every product: plan lines, manual lines, pantry.
	var ingIDs []pgtype.UUID
	seenIng := map[pgtype.UUID]bool{}
	addIng := func(id pgtype.UUID) {
		if id.Valid && !seenIng[id] {
			seenIng[id] = true
			ingIDs = append(ingIDs, id)
		}
	}
	for _, l := range planLines {
		addIng(l.IngredientID)
	}
	for _, m := range manualRows {
		addIng(m.IngredientID)
	}
	for _, p := range pantryRows {
		addIng(p.IngredientID)
	}
	info, err := s.ingredientInfo(ctx, ingIDs)
	if err != nil {
		return ShoppingList{}, err
	}

	productUnits, err := s.productUnits(ctx, wid, info)
	if err != nil {
		return ShoppingList{}, err
	}
	defaultUnits := map[string]string{}
	for id, u := range productUnits {
		defaultUnits[productKeyOfIngredient(id)] = u.Effective()
	}
	products, productFor := newShoppingProducts(info)
	pantry := map[string][]shopping.PantryRow{}
	purchaseIDs := map[pgtype.UUID]bool{}
	for _, p := range purchaseRows {
		purchaseIDs[p.ID] = true
	}
	for _, p := range pantryRows {
		if !p.IngredientID.Valid {
			continue
		}
		productFor(p.IngredientID, p.Name)
		key := productKeyOfIngredient(p.IngredientID)
		row := shopping.PantryRow{
			ProductKey:   key,
			Qty:          p.Qty,
			Level:        p.Level,
			Recognised:   true,
			Expired:      false,
			FromPurchase: false,
		}
		if p.Unit != nil {
			row.Unit = *p.Unit
		}
		_, expired := Expiry(p.ExpiresOn, today)
		row.Expired = expired
		if p.PurchaseID.Valid && purchaseIDs[p.PurchaseID] {
			row.FromPurchase = true
		}
		pantry[key] = append(pantry[key], row)
	}

	var manual []shopping.Manual
	for _, m := range manualRows {
		var key string
		if m.IngredientID.Valid {
			in, ok := info[m.IngredientID]
			name := m.Name
			if ok {
				name = in.Name
			}
			productFor(m.IngredientID, name)
			key = productKeyOfIngredient(m.IngredientID)
		} else {
			productFor(pgtype.UUID{}, m.Name)
			key = shopping.KeyForName(m.Name)
		}
		var unit string
		if m.Unit != nil {
			unit = *m.Unit
		}
		addedBy := ""
		if m.AddedBy.Valid {
			addedBy = workspace.FormatID(m.AddedBy)
		}
		manual = append(manual, shopping.Manual{
			ID: workspace.FormatID(m.ID), ProductKey: key, Name: m.Name, Qty: m.Qty, Unit: unit,
			AddedBy: addedBy, AddedByName: m.AddedByName, Origin: m.Origin,
		})
	}

	overrides := map[string]shopping.Override{}
	for _, o := range overrideRows {
		overrides[o.ProductKey] = shopping.Override{Qty: o.Qty, Unit: unitString(o.Unit), Hidden: o.Hidden}
	}
	purchases := map[string]shopping.Purchase{}
	for _, p := range purchaseRows {
		purchases[p.ProductKey] = shopping.Purchase{Qty: p.Qty, Unit: unitString(p.Unit)}
	}

	aisleNames := map[string]string{}
	for _, a := range aisles {
		aisleNames[a.Code] = a.Name
	}

	entries := buildShoppingEntries(planLines, productFor)
	// A product the dictionary counts in pieces stays in pieces («яйца 10»);
	// pieces of any other product still sum by weight.
	for id, row := range info {
		key := productKeyOfIngredient(id)
		if p, ok := products[key]; ok && row.SuggestUnit != nil && *row.SuggestUnit == "pcs" {
			p.KeepPieces = true
			products[key] = p
		}
	}
	lines := shopping.Build(entries, pantry, products, manual, overrides, purchases, prefs.AisleOrder)
	out := ShoppingList{Week: formatPlanDay(monday), Lines: make([]ShoppingLine, 0, len(lines))}
	for _, l := range lines {
		line := shoppingLineFromBuild(l, aisleNames[l.Aisle])
		line.DefaultUnit = defaultUnits[l.ProductKey]
		out.Lines = append(out.Lines, line)
	}
	return out, nil
}

// shoppingLineFromBuild maps one pure line of the shopping package into the
// service shape (the field names of the API converter match).
func shoppingLineFromBuild(l shopping.Line, aisleName string) ShoppingLine {
	sources := make([]ShoppingSource, 0, len(l.Sources))
	for _, sc := range l.Sources {
		sources = append(sources, ShoppingSource{RecipeID: sc.RecipeID, Title: sc.Title, Day: sc.Day})
	}
	parts := make([]ShoppingManualPart, 0, len(l.Manual))
	for _, m := range l.Manual {
		parts = append(parts, ShoppingManualPart{
			ID: m.ID, Name: m.Name, Qty: m.Qty, Unit: m.Unit,
			AddedBy: m.AddedBy, AddedByName: m.AddedByName, Origin: m.Origin,
		})
	}
	return ShoppingLine{
		ProductKey: l.ProductKey, Name: l.Name, Aisle: l.Aisle, AisleName: aisleName,
		Qty: l.Qty, Unit: l.Unit, More: l.More, NoQty: l.NoQty, Sources: sources, Have: l.Have, Manual: parts,
		Bought: l.Bought, BoughtQty: l.BoughtQty, BoughtUnit: l.BoughtUnit,
		Hidden: l.Hidden, Edited: l.Edited,
	}
}

// newShoppingProducts builds the product catalog map and the productFor
// lookup shared by ShoppingList and AddShoppingRecipes.
func newShoppingProducts(info map[pgtype.UUID]db.FoodIngredientsByIDsRow) (map[string]shopping.Product, func(pgtype.UUID, string) shopping.Product) {
	products := map[string]shopping.Product{}
	productFor := func(id pgtype.UUID, raw string) shopping.Product {
		if id.Valid {
			key := productKeyOfIngredient(id)
			if p, ok := products[key]; ok {
				return p
			}
			p := shopping.Product{Key: key}
			if in, ok := info[id]; ok {
				p.Name = in.Name
				p.Aisle = in.Aisle
				p.Staple = in.Staple
				if in.PieceGrams != nil {
					p.PieceGrams = *in.PieceGrams
				}
				if in.MlGrams != nil {
					p.MlGrams = *in.MlGrams
				}
				p.UnitGrams = decodeUnitGrams(in.UnitGrams)
			} else {
				p.Name = strings.TrimSpace(raw)
			}
			products[key] = p
			return p
		}
		key := shopping.KeyForName(raw)
		if p, ok := products[key]; ok {
			return p
		}
		p := shopping.Product{Key: key, Name: strings.TrimSpace(raw), Aisle: "other"}
		products[key] = p
		return p
	}
	return products, productFor
}

// buildShoppingEntries groups the plan lines by dish so annotations carry one
// source per dish and sums the needs with the same portion scaling as the
// shopping list.
func buildShoppingEntries(planLines []db.ListFoodShoppingPlanLinesRow, productFor func(pgtype.UUID, string) shopping.Product) []shopping.Entry {
	type dishGroup struct {
		dish  shopping.Dish
		day   string
		needs []shopping.Need
	}
	groups := map[string]*dishGroup{}
	order := []string{}
	for _, l := range planLines {
		if !l.RecipeID.Valid {
			continue
		}
		rid := workspace.FormatID(l.RecipeID)
		day := formatPlanDay(l.Day.Time)
		groupKey := rid + "\x00" + day
		g := groups[groupKey]
		if g == nil {
			g = &dishGroup{dish: shopping.Dish{RecipeID: rid, Title: l.TitleSnapshot}, day: day}
			groups[groupKey] = g
			order = append(order, groupKey)
		}
		factor := 1.0
		if l.RecipeServings != nil && *l.RecipeServings > 0 {
			factor = float64(l.EntryServings) / float64(*l.RecipeServings)
		}
		qty, unit, grams := l.Qty, l.Unit, l.Grams
		rawName, amountText := importer.SplitLine(l.Raw)
		if !l.IngredientID.Valid {
			// Free-text lines keep the dish name; when the line was stored
			// without parsed quantities, read the amount written in the raw
			// line the same way the importer does, so «Лук — 1 шт» becomes
			// «Лук · 1 шт» rather than a bare «по вкусу» row.
			if qty == nil && grams == nil && amountText != "" {
				a := units.Parse(amountText)
				if a.Kind == units.KindQty {
					q := a.Qty
					qty = &q
					u := a.Unit
					unit = &u
				}
			}
		}
		var key string
		if l.IngredientID.Valid {
			productFor(l.IngredientID, l.Raw)
			key = productKeyOfIngredient(l.IngredientID)
		} else {
			productFor(pgtype.UUID{}, rawName)
			key = shopping.KeyForName(rawName)
		}
		n := shopping.Need{ProductKey: key, Dish: g.dish}
		if unit != nil && *unit != "" {
			n.Unit = *unit
		}
		if qty != nil {
			v := *qty * factor
			n.Qty = &v
		}
		if grams != nil {
			v := *grams * factor
			n.Grams = &v
		}
		g.needs = append(g.needs, n)
	}
	var entries []shopping.Entry
	for _, groupKey := range order {
		g := groups[groupKey]
		entries = append(entries, shopping.Entry{
			Dish: g.dish, Day: g.day, Status: shopping.StatusPlanned, CookMode: shopping.CookModeCook, Needs: g.needs,
		})
	}
	return entries
}

// shoppingKeyOfManual is the product key of a stored explicit line.
func shoppingKeyOfManual(ingredientID pgtype.UUID, name string) string {
	if ingredientID.Valid {
		return productKeyOfIngredient(ingredientID)
	}
	return shopping.KeyForName(name)
}

// AddShoppingRecipes materializes the products of the selected plan week's
// planned recipes as explicit lines of the workspace list («Добавить всё для
// рецептов»). Products that already have a line are left untouched, so the
// button is safe to repeat and a deleted product only comes back when pressed
// again. The added lines have origin "recipe" and behave like hand-added ones.
func (s *Service) AddShoppingRecipes(ctx context.Context, userID, workspaceID, week string) (ShoppingRecipeAddResult, error) {
	wid, monday, err := s.planWeekRange(ctx, userID, workspaceID, week)
	if err != nil {
		return ShoppingRecipeAddResult{}, err
	}
	sunday := monday.AddDate(0, 0, 6)
	q := s.st.Queries()
	planLines, err := q.ListFoodShoppingPlanLines(ctx, db.ListFoodShoppingPlanLinesParams{
		WorkspaceID: wid,
		Day:         pgtype.Date{Time: monday, Valid: true},
		Day_2:       pgtype.Date{Time: sunday, Valid: true},
	})
	if err != nil {
		return ShoppingRecipeAddResult{}, fmt.Errorf("list plan lines: %w", err)
	}
	manualRows, err := q.ListFoodShoppingManual(ctx, wid)
	if err != nil {
		return ShoppingRecipeAddResult{}, fmt.Errorf("list manual lines: %w", err)
	}
	prefs, err := s.Prefs(ctx, userID, workspaceID)
	if err != nil {
		return ShoppingRecipeAddResult{}, err
	}
	var ingIDs []pgtype.UUID
	seenIng := map[pgtype.UUID]bool{}
	for _, l := range planLines {
		if l.IngredientID.Valid && !seenIng[l.IngredientID] {
			seenIng[l.IngredientID] = true
			ingIDs = append(ingIDs, l.IngredientID)
		}
	}
	info, err := s.ingredientInfo(ctx, ingIDs)
	if err != nil {
		return ShoppingRecipeAddResult{}, err
	}
	products, productFor := newShoppingProducts(info)
	entries := buildShoppingEntries(planLines, productFor)
	needed := shopping.PlanNeeds(entries, products, prefs.AisleOrder)
	// Recipe lines may name egg subproducts («желток яичный», «белок
	// куриный»): buying whole eggs is the useful shopping item, so the needs
	// are merged into eggs (one yolk and one white of an egg count once).
	if eggID, ok, err := s.recognize(ctx, "яйцо куриное"); err != nil {
		return ShoppingRecipeAddResult{}, err
	} else if ok {
		eggKey := productKeyOfIngredient(eggID)
		if _, exists := products[eggKey]; !exists {
			extra, err := s.ingredientInfo(ctx, []pgtype.UUID{eggID})
			if err != nil {
				return ShoppingRecipeAddResult{}, err
			}
			for id, row := range extra {
				info[id] = row
			}
		}
		eggProduct := productFor(eggID, "яйцо куриное")
		needed = shopping.MergeEggNeeds(needed, products, eggKey, eggProduct)
	}

	purchaseRows, err := q.ListFoodPurchases(ctx, wid)
	if err != nil {
		return ShoppingRecipeAddResult{}, fmt.Errorf("list purchases: %w", err)
	}
	bought := map[string]bool{}
	for _, p := range purchaseRows {
		bought[p.ProductKey] = true
	}
	// A bought product is not "already listed": it has to be bought again.
	existing := map[string]bool{}
	for _, m := range manualRows {
		if key := shoppingKeyOfManual(m.IngredientID, m.Name); !bought[key] {
			existing[key] = true
		}
	}
	addedKeys := map[string]bool{}
	skippedKeys := map[string]bool{}
	added := 0
	for _, n := range needed {
		key := n.ProductKey
		if existing[key] {
			skippedKeys[key] = true
			continue
		}
		if !addedKeys[key] {
			// First line of this product: the button wins over an old hidden
			// or quantity override and a bought mark, like adding it by hand.
			if err := reopenShoppingProduct(ctx, q, wid, key, pgtype.UUID{}); err != nil {
				return ShoppingRecipeAddResult{}, err
			}
			addedKeys[key] = true
		}
		var ing pgtype.UUID
		if strings.HasPrefix(key, "ing:") {
			if id, err := workspace.ParseID(strings.TrimPrefix(key, "ing:")); err == nil {
				ing = id
			}
		}
		name := strings.TrimSpace(n.Name)
		if name == "" {
			name = strings.TrimPrefix(key, "name:")
		}
		if _, err := q.CreateFoodShoppingManual(ctx, db.CreateFoodShoppingManualParams{
			ID: newUUID(), WorkspaceID: wid,
			IngredientID: ing, Name: name, Qty: n.Qty, Unit: unitOrNil(n.Unit),
			AddedBy: parseUser(userID), Origin: "recipe",
		}); err != nil {
			return ShoppingRecipeAddResult{}, fmt.Errorf("create recipe shopping line: %w", err)
		}
		added++
	}
	if added > 0 {
		s.notify(ctx, workspaceID, NotifyShopping)
	}
	return ShoppingRecipeAddResult{Added: added, Skipped: len(skippedKeys)}, nil
}

func unitString(u *string) string {
	if u == nil {
		return ""
	}
	return *u
}

// validManualOrigin reports whether the origin of a hand-added line is known.
func validManualOrigin(origin string) bool {
	switch origin {
	case "manual", "voice", "agent", "recipe", "":
		return true
	}
	return false
}

// CreateShoppingManualLines adds hand-written lines to the workspace list,
// including a batch for "добавить недостающее". Every name is matched to a
// reference ingredient like a pantry row, so lines of the same product merge
// into one row with the sum. The legacy Week field is validated when supplied
// and otherwise ignored: the list is one per space.
func (s *Service) CreateShoppingManualLines(ctx context.Context, userID, workspaceID string, items []ShoppingManualInput) ([]ShoppingManualLine, error) {
	if len(items) == 0 {
		return nil, invalid("Список строк не может быть пустым.")
	}
	if len(items) > 100 {
		return nil, invalid("За раз можно добавить не больше 100 строк.")
	}
	// A foreign space fails before anything is read or created.
	if _, err := s.Space(ctx, userID, workspaceID); err != nil {
		return nil, err
	}
	wsID, err := workspace.ParseID(workspaceID)
	if err != nil {
		return nil, workspace.ErrNotFound
	}
	// Validate everything before creating anything.
	type prepared struct {
		in     ShoppingManualInput
		ing    pgtype.UUID
		name   string
		unit   *string
		origin string
		id     string
	}
	var ready []prepared
	for _, in := range items {
		if strings.TrimSpace(in.Week) != "" {
			if _, err := parseShoppingWeek(in.Week); err != nil {
				return nil, err
			}
		}
		name := strings.TrimSpace(in.Name)
		if name == "" {
			return nil, invalid("Название не может быть пустым.")
		}
		if in.Qty != nil && *in.Qty < 0 {
			return nil, invalid("Количество не может быть отрицательным.")
		}
		var unit *string
		if in.Unit != "" {
			u, err := normalizeUnit(in.Unit)
			if err != nil {
				return nil, err
			}
			if u != "" {
				unit = &u
			}
		}
		origin := in.Origin
		if origin == "" {
			origin = "manual"
		}
		if !validManualOrigin(origin) || origin == "" {
			return nil, invalid("Неизвестный источник «%s».", in.Origin)
		}
		var ing pgtype.UUID
		if in.IngredientID != "" {
			found, err := s.approvedIngredient(ctx, in.IngredientID)
			if err != nil {
				return nil, err
			}
			ing = found.ID
			if name == "" {
				name = found.Name
			}
		} else {
			id, ok, err := s.recognizeTyped(ctx, name)
			if err != nil {
				return nil, err
			}
			if ok {
				ing = id
			}
		}
		if unit == nil && in.Qty != nil && ing.Valid {
			var err error
			if unit, err = s.bareUnit(ctx, wsID, ing, in.Qty); err != nil {
				return nil, err
			}
		}
		id := in.ID
		if id == "" {
			id = uuid.NewString()
		}
		ready = append(ready, prepared{in: in, ing: ing, name: name, unit: unit, origin: origin, id: id})
	}
	responseWeek, err := s.shoppingWeek(ctx, userID, workspaceID, "")
	if err != nil {
		return nil, err
	}
	out := make([]ShoppingManualLine, 0, len(ready))
	for _, r := range ready {
		row, err := s.CreateManualLine(ctx, userID, workspaceID, ManualLineInput{
			ID:           r.id,
			IngredientID: r.ing, Name: r.name, Qty: r.in.Qty, Unit: r.unit,
			Origin: r.origin,
		})
		if err != nil {
			return nil, err
		}
		out = append(out, manualRowToAPI(row, responseWeek))
	}
	// Fill the author names with one listing of the workspace list.
	if rows, lerr := s.st.Queries().ListFoodShoppingManual(ctx, wsID); lerr == nil {
		names := map[string]string{}
		for _, r := range rows {
			names[workspace.FormatID(r.ID)] = r.AddedByName
		}
		for i, l := range out {
			out[i].AddedByName = names[l.ID]
		}
	}
	for i, l := range out {
		if l.AddedBy == "" {
			// The author is the caller when the row was just created.
			out[i].AddedBy = userID
		}
	}
	return out, nil
}

// manualRowToAPI renders a stored manual line without the author name. The
// legacy Week field carries the current plan week for older clients.
func manualRowToAPI(row db.FoodShoppingManual, week string) ShoppingManualLine {
	out := ShoppingManualLine{
		ID: workspace.FormatID(row.ID), Week: week,
		Name: row.Name, Qty: row.Qty, Origin: row.Origin,
	}
	if row.IngredientID.Valid {
		id := workspace.FormatID(row.IngredientID)
		out.Ingredient = &id
	}
	if row.Unit != nil {
		out.Unit = *row.Unit
	}
	if row.AddedBy.Valid {
		out.AddedBy = workspace.FormatID(row.AddedBy)
	}
	return out
}

// DeleteShoppingManualLine removes a hand-added line; a line that is already
// gone (or an id that was never a row) is not an error.
func (s *Service) DeleteShoppingManualLine(ctx context.Context, userID, workspaceID, lineID string) error {
	if _, err := s.Space(ctx, userID, workspaceID); err != nil {
		return err
	}
	ws, row, err := parseSpaceRow(workspaceID, lineID)
	if errors.Is(err, ErrRowDeleted) {
		return nil
	}
	if err != nil {
		return err
	}
	n, err := s.st.Queries().DeleteFoodShoppingManual(ctx, db.DeleteFoodShoppingManualParams{WorkspaceID: ws, ID: row})
	if err != nil {
		return fmt.Errorf("delete shopping line: %w", err)
	}
	if n > 0 {
		s.notify(ctx, workspaceID, NotifyShopping)
	}
	return nil
}

// ClearShoppingList empties the explicit «Купить» list of the workspace:
// every line (manual, voice, agent or recipe), every row edit and every bought
// mark goes. The plan and recipes never add rows on their own, so the list
// stays empty until someone adds again. The pantry rows made by a bought mark
// stay. The legacy week argument is validated when supplied and ignored. It
// returns the number of explicit lines removed.
func (s *Service) ClearShoppingList(ctx context.Context, userID, workspaceID, week string) (int, error) {
	if _, err := s.Space(ctx, userID, workspaceID); err != nil {
		return 0, err
	}
	if strings.TrimSpace(week) != "" {
		if _, err := parseShoppingWeek(week); err != nil {
			return 0, err
		}
	}
	ws, err := workspace.ParseID(workspaceID)
	if err != nil {
		return 0, workspace.ErrNotFound
	}
	var cleared int64
	removed := false
	err = s.st.InTx(ctx, func(q *db.Queries) error {
		n, err := q.DeleteFoodShoppingManualAll(ctx, ws)
		if err != nil {
			return err
		}
		cleared = n
		if n > 0 {
			removed = true
		}
		if n, err := q.DeleteFoodShoppingOverridesAll(ctx, ws); err != nil {
			return err
		} else if n > 0 {
			removed = true
		}
		if n, err := q.DeleteFoodPurchasesAll(ctx, ws); err != nil {
			return err
		} else if n > 0 {
			removed = true
		}
		return nil
	})
	if err != nil {
		return 0, fmt.Errorf("clear shopping list: %w", err)
	}
	if removed {
		s.notify(ctx, workspaceID, NotifyShopping)
	}
	return int(cleared), nil
}

// SetShoppingOverride edits a computed row's quantity, hides it, or restores
// it. The override is keyed by the product, so it survives recomputation when
// the plan changes. Clearing (no quantity, not hidden) removes the row.
func (s *Service) SetShoppingOverride(ctx context.Context, userID, workspaceID, productKey, week string, qty *float64, unit *string, hidden bool) (ShoppingOverride, error) {
	if _, err := s.Space(ctx, userID, workspaceID); err != nil {
		return ShoppingOverride{}, err
	}
	key, err := checkProductKey(productKey)
	if err != nil {
		return ShoppingOverride{}, err
	}
	responseWeek, err := s.shoppingWeek(ctx, userID, workspaceID, week)
	if err != nil {
		return ShoppingOverride{}, err
	}
	if qty != nil && *qty < 0 {
		return ShoppingOverride{}, invalid("Количество не может быть отрицательным.")
	}
	var u *string
	if unit != nil && *unit != "" {
		nu, err := normalizeUnit(*unit)
		if err != nil {
			return ShoppingOverride{}, err
		}
		if nu != "" {
			u = &nu
		}
	}
	if unit != nil && *unit != "" && qty == nil {
		return ShoppingOverride{}, invalid("Единица без количества не меняется.")
	}
	ws, err := workspace.ParseID(workspaceID)
	if err != nil {
		return ShoppingOverride{}, workspace.ErrNotFound
	}
	if qty == nil && !hidden {
		n, err := s.st.Queries().DeleteFoodShoppingOverride(ctx, db.DeleteFoodShoppingOverrideParams{
			WorkspaceID: ws, ProductKey: key,
		})
		if err != nil {
			return ShoppingOverride{}, fmt.Errorf("delete override: %w", err)
		}
		if n > 0 {
			s.notify(ctx, workspaceID, NotifyShopping)
		}
		return ShoppingOverride{ProductKey: key, Week: responseWeek}, nil
	}
	row, err := s.st.Queries().UpsertFoodShoppingOverride(ctx, db.UpsertFoodShoppingOverrideParams{
		WorkspaceID: ws, ProductKey: key, Qty: qty, Unit: u, Hidden: hidden,
	})
	if err != nil {
		return ShoppingOverride{}, fmt.Errorf("upsert override: %w", err)
	}
	s.notify(ctx, workspaceID, NotifyShopping)
	return ShoppingOverride{
		ProductKey: row.ProductKey, Week: responseWeek,
		Qty: row.Qty, Unit: unitString(row.Unit), Hidden: row.Hidden,
	}, nil
}

// AdjustShoppingManualLine changes a hand-added line's quantity by delta,
// never below zero; a repeated op_id changes nothing.
func (s *Service) AdjustShoppingManualLine(ctx context.Context, userID, workspaceID, lineID, opID string, delta float64) (ShoppingManualLine, error) {
	row, err := s.AdjustManualLineQty(ctx, userID, workspaceID, lineID, opID, delta)
	if err != nil {
		return ShoppingManualLine{}, err
	}
	responseWeek, err := s.shoppingWeek(ctx, userID, workspaceID, "")
	if err != nil {
		return ShoppingManualLine{}, err
	}
	out := manualRowToAPI(row, responseWeek)
	ws, err := workspace.ParseID(workspaceID)
	if err == nil {
		if rows, lerr := s.st.Queries().ListFoodShoppingManual(ctx, ws); lerr == nil {
			for _, r := range rows {
				if r.ID == row.ID {
					out.AddedByName = r.AddedByName
				}
			}
		}
	}
	return out, nil
}
