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

	"github.com/maksimkurb/cublyverse/internal/features/food/shopping"
	"github.com/maksimkurb/cublyverse/internal/store/db"
	"github.com/maksimkurb/cublyverse/internal/workspace"
)

// Notifier kinds for shopping changes (DESIGN §6).
const NotifyShopping = "shopping"

// ShoppingSource is a dish that needs the line.
type ShoppingSource struct {
	RecipeID string
	Title    string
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
	NoQty      bool
	Sources    []ShoppingSource
	Have       string
	Manual     []ShoppingManualPart
	Bought     bool
	BoughtQty  *float64
	BoughtUnit string
	Hidden     bool
	Edited     bool
}

// ShoppingList is the explicit list of one week with computed annotations.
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

// ShoppingList computes the user-managed "Купить" list of the week on read
// (DESIGN §5). Only explicit lines become rows; the plan and pantry annotate
// them with needed dishes and how they are covered at home. Hidden and bought
// lines are returned so the client can restore and unbought them.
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
	manualRows, err := q.ListFoodShoppingManual(ctx, db.ListFoodShoppingManualParams{
		WorkspaceID: wid, Week: pgtype.Date{Time: monday, Valid: true},
	})
	if err != nil {
		return ShoppingList{}, fmt.Errorf("list manual lines: %w", err)
	}
	overrideRows, err := q.ListFoodShoppingOverrides(ctx, db.ListFoodShoppingOverridesParams{
		WorkspaceID: wid, Week: pgtype.Date{Time: monday, Valid: true},
	})
	if err != nil {
		return ShoppingList{}, fmt.Errorf("list overrides: %w", err)
	}
	purchaseRows, err := q.ListFoodPurchases(ctx, db.ListFoodPurchasesParams{
		WorkspaceID: wid, Week: pgtype.Date{Time: monday, Valid: true},
	})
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
	lines := shopping.Build(entries, pantry, products, manual, overrides, purchases, prefs.AisleOrder)
	out := ShoppingList{Week: formatPlanDay(monday), Lines: make([]ShoppingLine, 0, len(lines))}
	for _, l := range lines {
		out.Lines = append(out.Lines, shoppingLineFromBuild(l, aisleNames[l.Aisle]))
	}
	return out, nil
}

// shoppingLineFromBuild maps one pure line of the shopping package into the
// service shape (the field names of the API converter match).
func shoppingLineFromBuild(l shopping.Line, aisleName string) ShoppingLine {
	sources := make([]ShoppingSource, 0, len(l.Sources))
	for _, sc := range l.Sources {
		sources = append(sources, ShoppingSource{RecipeID: sc.RecipeID, Title: sc.Title})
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
		Qty: l.Qty, Unit: l.Unit, NoQty: l.NoQty, Sources: sources, Have: l.Have, Manual: parts,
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
		needs []shopping.Need
	}
	groups := map[string]*dishGroup{}
	order := []string{}
	for _, l := range planLines {
		if !l.RecipeID.Valid {
			continue
		}
		rid := workspace.FormatID(l.RecipeID)
		g := groups[rid]
		if g == nil {
			g = &dishGroup{dish: shopping.Dish{RecipeID: rid, Title: l.TitleSnapshot}}
			groups[rid] = g
			order = append(order, rid)
		}
		factor := 1.0
		if l.RecipeServings != nil && *l.RecipeServings > 0 {
			factor = float64(l.EntryServings) / float64(*l.RecipeServings)
		}
		var key string
		if l.IngredientID.Valid {
			productFor(l.IngredientID, l.Raw)
			key = productKeyOfIngredient(l.IngredientID)
		} else {
			productFor(pgtype.UUID{}, l.Raw)
			key = shopping.KeyForName(l.Raw)
		}
		n := shopping.Need{ProductKey: key, Dish: g.dish}
		if l.Unit != nil {
			n.Unit = *l.Unit
		}
		if l.Qty != nil {
			v := *l.Qty * factor
			n.Qty = &v
		}
		if l.Grams != nil {
			v := *l.Grams * factor
			n.Grams = &v
		}
		g.needs = append(g.needs, n)
	}
	var entries []shopping.Entry
	for _, rid := range order {
		g := groups[rid]
		entries = append(entries, shopping.Entry{
			Dish: g.dish, Status: shopping.StatusPlanned, CookMode: shopping.CookModeCook, Needs: g.needs,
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

// AddShoppingRecipes materializes the products the week's planned recipes
// need as explicit shopping lines («Добавить всё для рецептов»). Products that
// already have a line are left untouched, so the button is safe to repeat and
// a deleted product only comes back when pressed again. The added lines have
// origin "recipe" and behave like hand-added ones.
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
	manualRows, err := q.ListFoodShoppingManual(ctx, db.ListFoodShoppingManualParams{
		WorkspaceID: wid, Week: pgtype.Date{Time: monday, Valid: true},
	})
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

	existing := map[string]bool{}
	for _, m := range manualRows {
		existing[shoppingKeyOfManual(m.IngredientID, m.Name)] = true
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
			// or quantity override, exactly like adding it by hand.
			if _, err := q.DeleteFoodShoppingOverride(ctx, db.DeleteFoodShoppingOverrideParams{
				WorkspaceID: wid, Week: pgtype.Date{Time: monday, Valid: true}, ProductKey: key,
			}); err != nil {
				return ShoppingRecipeAddResult{}, fmt.Errorf("clear shopping override: %w", err)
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
			Week:         pgtype.Date{Time: monday, Valid: true},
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

// CreateShoppingManualLines adds hand-written lines to the week's list,
// including a batch for "добавить недостающее". Every name is matched to a
// reference ingredient like a pantry row, so a manual line of the same
// product merges with the plan line into one row with the sum.
func (s *Service) CreateShoppingManualLines(ctx context.Context, userID, workspaceID string, items []ShoppingManualInput) ([]ShoppingManualLine, error) {
	if len(items) == 0 {
		return nil, invalid("Список строк не может быть пустым.")
	}
	if len(items) > 100 {
		return nil, invalid("За раз можно добавить не больше 100 строк.")
	}
	// Validate everything before creating anything.
	type prepared struct {
		in     ShoppingManualInput
		monday time.Time
		ing    pgtype.UUID
		name   string
		unit   *string
		origin string
		id     string
	}
	var ready []prepared
	for _, in := range items {
		monday, err := parseShoppingWeek(in.Week)
		if err != nil {
			return nil, err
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
			id, ok, err := s.recognize(ctx, name)
			if err != nil {
				return nil, err
			}
			if ok {
				ing = id
			}
		}
		id := in.ID
		if id == "" {
			id = uuid.NewString()
		}
		ready = append(ready, prepared{in: in, monday: monday, ing: ing, name: name, unit: unit, origin: origin, id: id})
	}
	// The space check happens in CreateManualLine per row; check once here so
	// a foreign space fails before anything is created.
	if _, err := s.Space(ctx, userID, workspaceID); err != nil {
		return nil, err
	}
	out := make([]ShoppingManualLine, 0, len(ready))
	for _, r := range ready {
		row, err := s.CreateManualLine(ctx, userID, workspaceID, ManualLineInput{
			ID: r.id, Week: pgtype.Date{Time: r.monday, Valid: true},
			IngredientID: r.ing, Name: r.name, Qty: r.in.Qty, Unit: r.unit,
			Origin: r.origin,
		})
		if err != nil {
			return nil, err
		}
		out = append(out, manualRowToAPI(row))
	}
	// Fill the author names with one listing per week.
	byWeek := map[string][]pgtype.UUID{}
	for _, l := range out {
		byWeek[l.Week] = append(byWeek[l.Week], mustParseID(l.ID))
	}
	names := map[string]string{}
	for weekStr := range byWeek {
		monday, _ := parseShoppingWeek(weekStr)
		ws, err := workspace.ParseID(workspaceID)
		if err != nil {
			continue
		}
		rows, err := s.st.Queries().ListFoodShoppingManual(ctx, db.ListFoodShoppingManualParams{
			WorkspaceID: ws, Week: pgtype.Date{Time: monday, Valid: true},
		})
		if err != nil {
			continue
		}
		for _, r := range rows {
			names[workspace.FormatID(r.ID)] = r.AddedByName
		}
	}
	for i, l := range out {
		out[i].AddedByName = names[l.ID]
		if l.AddedBy == "" {
			// The author is the caller when the row was just created.
			out[i].AddedBy = userID
		}
	}
	return out, nil
}

// mustParseID parses an id produced by the service itself.
func mustParseID(id string) pgtype.UUID {
	parsed, err := workspace.ParseID(id)
	if err != nil {
		return pgtype.UUID{}
	}
	return parsed
}

// manualRowToAPI renders a stored manual line without the author name.
func manualRowToAPI(row db.FoodShoppingManual) ShoppingManualLine {
	out := ShoppingManualLine{
		ID: workspace.FormatID(row.ID), Week: formatPlanDay(row.Week.Time),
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

// ClearShoppingList empties the explicit «Купить» list of one week: every line
// (manual, voice, agent or recipe), every row edit and every bought mark goes.
// The plan and recipes never add rows on their own, so the week stays empty
// until someone adds again. The pantry rows made by a bought mark stay. It
// returns the number of explicit lines removed.
func (s *Service) ClearShoppingList(ctx context.Context, userID, workspaceID, week string) (int, error) {
	if _, err := s.Space(ctx, userID, workspaceID); err != nil {
		return 0, err
	}
	monday, err := parseShoppingWeek(week)
	if err != nil {
		return 0, err
	}
	ws, err := workspace.ParseID(workspaceID)
	if err != nil {
		return 0, workspace.ErrNotFound
	}
	day := pgtype.Date{Time: monday, Valid: true}
	var cleared int64
	removed := false
	err = s.st.InTx(ctx, func(q *db.Queries) error {
		n, err := q.DeleteFoodShoppingManualForWeek(ctx, db.DeleteFoodShoppingManualForWeekParams{WorkspaceID: ws, Week: day})
		if err != nil {
			return err
		}
		cleared = n
		if n > 0 {
			removed = true
		}
		if n, err := q.DeleteFoodShoppingOverridesForWeek(ctx, db.DeleteFoodShoppingOverridesForWeekParams{WorkspaceID: ws, Week: day}); err != nil {
			return err
		} else if n > 0 {
			removed = true
		}
		if n, err := q.DeleteFoodPurchasesForWeek(ctx, db.DeleteFoodPurchasesForWeekParams{WorkspaceID: ws, Week: day}); err != nil {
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
	monday, err := parseShoppingWeek(week)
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
			WorkspaceID: ws, Week: pgtype.Date{Time: monday, Valid: true}, ProductKey: key,
		})
		if err != nil {
			return ShoppingOverride{}, fmt.Errorf("delete override: %w", err)
		}
		if n > 0 {
			s.notify(ctx, workspaceID, NotifyShopping)
		}
		return ShoppingOverride{ProductKey: key, Week: formatPlanDay(monday)}, nil
	}
	row, err := s.st.Queries().UpsertFoodShoppingOverride(ctx, db.UpsertFoodShoppingOverrideParams{
		WorkspaceID: ws, Week: pgtype.Date{Time: monday, Valid: true},
		ProductKey: key, Qty: qty, Unit: u, Hidden: hidden,
	})
	if err != nil {
		return ShoppingOverride{}, fmt.Errorf("upsert override: %w", err)
	}
	s.notify(ctx, workspaceID, NotifyShopping)
	return ShoppingOverride{
		ProductKey: row.ProductKey, Week: formatPlanDay(row.Week.Time),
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
	out := manualRowToAPI(row)
	ws, err := workspace.ParseID(workspaceID)
	if err == nil {
		if rows, lerr := s.st.Queries().ListFoodShoppingManual(ctx, db.ListFoodShoppingManualParams{
			WorkspaceID: ws, Week: row.Week,
		}); lerr == nil {
			for _, r := range rows {
				if r.ID == row.ID {
					out.AddedByName = r.AddedByName
				}
			}
		}
	}
	return out, nil
}
