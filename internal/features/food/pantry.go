package food

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/maksimkurb/cublyverse/internal/features/food/importer"
	"github.com/maksimkurb/cublyverse/internal/features/food/units"
	"github.com/maksimkurb/cublyverse/internal/store/db"
	"github.com/maksimkurb/cublyverse/internal/workspace"
)

// Pantry levels and places (DESIGN §2).
const (
	LevelHave = "have"
	LevelLow  = "low"
	LevelOut  = "out"

	LocationFridge  = "fridge"
	LocationFreezer = "freezer"
	LocationPantry  = "pantry"
)

// SoonDays is how many days before the date a product counts as "expires soon".
const SoonDays = 3

const recognizerTTL = 5 * time.Minute

const opPantryPatch = "pantry.patch"

// LocationForAisle is the default place of a product by its aisle: frozen goes
// to the freezer, produce, dairy and meat_fish to the fridge, the rest
// (bread and groceries included) to the pantry.
func LocationForAisle(aisle string) string {
	switch aisle {
	case "frozen":
		return LocationFreezer
	case "produce", "dairy", "meat_fish":
		return LocationFridge
	}
	return LocationPantry
}

// Expiry classifies a best-before date against today: soon is 0 to SoonDays
// days left, expired is a date in the past. Both are false without a date.
func Expiry(expires pgtype.Date, today time.Time) (soon, expired bool) {
	if !expires.Valid {
		return false, false
	}
	days := int(expires.Time.Sub(today).Hours() / 24)
	if expires.Time.Before(today) {
		return false, true
	}
	return days <= SoonDays, false
}

// PantryItem is a pantry row with the flags computed against today.
type PantryItem struct {
	db.FoodPantryItem
	// IngredientName is the name of the matched ingredient; nil when the row
	// is not recognised.
	IngredientName *string
	// DefaultUnit is the product's default unit for this space; nil when the
	// row is not recognised.
	DefaultUnit  *string
	ExpiringSoon bool
	Expired      bool
}

// PantryInput is a new row typed by a person.
type PantryInput struct {
	// ID is chosen by the client; empty gets a new one.
	ID   string
	Name string
	// IngredientID pins the ingredient; empty matches Name.
	IngredientID string
	Qty          *float64
	Unit         string
	Level        string
	Location     string
	ExpiresOn    pgtype.Date
	// AutoUnit marks a Unit the server chose, see PantryItemInput.AutoUnit.
	AutoUnit bool
}

// PantryUpdate changes a row; nil and invalid fields stay as they are.
type PantryUpdate struct {
	// OpID makes a retry harmless; empty means a fresh random operation.
	OpID         string
	Name         *string
	IngredientID string
	Qty          *float64
	Unit         *string
	Level        *string
	Location     *string
	ExpiresOn    pgtype.Date
	ClearQty     bool
	ClearUnit    bool
	ClearExpires bool
	// AutoUnit marks a Unit the server chose (a receipt), see
	// PantryItemInput.AutoUnit.
	AutoUnit bool
}

var canonicalUnits = map[string]bool{
	"g": true, "kg": true, "ml": true, "l": true, "pcs": true, "tbsp": true, "tsp": true, "glass": true,
	"pinch": true, "clove": true, "bunch": true, "can": true, "pack": true, "packet": true, "box": true,
	"head": true, "bottle": true, "drop": true, "slice": true, "sprig": true,
}

// normalizeUnit turns a unit code or a Russian word into the canonical code;
// an empty string is a bare count.
func normalizeUnit(raw string) (string, error) {
	raw = strings.TrimSpace(raw)
	if canonicalUnits[raw] {
		return raw, nil
	}
	code, ok := units.LookupUnit(raw)
	if !ok {
		return "", invalid("Неизвестная единица измерения «%s»", raw)
	}
	return code, nil
}

func validLevel(level string) bool {
	return level == LevelHave || level == LevelLow || level == LevelOut
}

func validLocation(loc string) bool {
	return loc == LocationFridge || loc == LocationFreezer || loc == LocationPantry
}

// nameRecognizer caches the in-memory ingredient matcher (not safe for
// concurrent use, so every call holds the lock) and rebuilds it every
// recognizerTTL.
type nameRecognizer struct {
	mu     sync.Mutex
	m      *importer.Matcher
	loaded time.Time
}

// recognize finds the reference ingredient of a free-text name.
func (s *Service) recognize(ctx context.Context, name string) (pgtype.UUID, bool, error) {
	r := &s.names
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.m == nil || s.now().Sub(r.loaded) > recognizerTTL {
		m, err := importer.LoadMatcher(ctx, s.st.Queries())
		if err != nil {
			return pgtype.UUID{}, false, fmt.Errorf("load matcher: %w", err)
		}
		r.m, r.loaded = m, s.now()
	}
	id, ok := r.m.Recognize(name)
	return id, ok, nil
}

// recognizeTyped is recognize for a name typed by a person: when nothing
// matches, a small typo is forgiven.
func (s *Service) recognizeTyped(ctx context.Context, name string) (pgtype.UUID, bool, error) {
	id, ok, err := s.recognize(ctx, name)
	if err != nil || ok {
		return id, ok, err
	}
	s.names.mu.Lock()
	defer s.names.mu.Unlock()
	id, ok = s.names.m.RecognizeTypo(name)
	return id, ok, nil
}

// spaceToday checks the space and returns today's date in its time zone.
func (s *Service) spaceToday(ctx context.Context, userID, workspaceID string) (pgtype.UUID, time.Time, error) {
	if _, err := s.Space(ctx, userID, workspaceID); err != nil {
		return pgtype.UUID{}, time.Time{}, err
	}
	ws, err := workspace.ParseID(workspaceID)
	if err != nil {
		return pgtype.UUID{}, time.Time{}, workspace.ErrNotFound
	}
	tz := DefaultTimezone
	row, err := s.st.Queries().GetFoodPrefs(ctx, ws)
	switch {
	case err == nil:
		tz = row.Timezone
	case !errors.Is(err, pgx.ErrNoRows):
		return pgtype.UUID{}, time.Time{}, fmt.Errorf("read food prefs: %w", err)
	}
	loc, err := time.LoadLocation(tz)
	if err != nil {
		loc = time.UTC
	}
	y, m, d := s.now().In(loc).Date()
	return ws, time.Date(y, m, d, 0, 0, 0, 0, time.UTC), nil
}

func (s *Service) ingredientInfo(ctx context.Context, ids []pgtype.UUID) (map[pgtype.UUID]db.FoodIngredientsByIDsRow, error) {
	out := map[pgtype.UUID]db.FoodIngredientsByIDsRow{}
	if len(ids) == 0 {
		return out, nil
	}
	rows, err := s.st.Queries().FoodIngredientsByIDs(ctx, ids)
	if err != nil {
		return nil, fmt.Errorf("read ingredients: %w", err)
	}
	for _, r := range rows {
		out[r.ID] = r
	}
	return out, nil
}

func (s *Service) pantryItems(ctx context.Context, rows []db.FoodPantryItem, today time.Time) ([]PantryItem, error) {
	var ids []pgtype.UUID
	for _, r := range rows {
		if r.IngredientID.Valid {
			ids = append(ids, r.IngredientID)
		}
	}
	info, err := s.ingredientInfo(ctx, ids)
	if err != nil {
		return nil, err
	}
	products := map[pgtype.UUID]productUnit{}
	if len(info) > 0 { // every row of one call belongs to one space
		if products, err = s.productUnits(ctx, rows[0].WorkspaceID, info); err != nil {
			return nil, err
		}
	}
	out := make([]PantryItem, len(rows))
	for i, r := range rows {
		it := PantryItem{FoodPantryItem: r}
		if in, ok := info[r.IngredientID]; ok {
			name := in.Name
			it.IngredientName = &name
			it.DefaultUnit = unitOrNil(products[r.IngredientID].Effective())
		}
		it.ExpiringSoon, it.Expired = Expiry(r.ExpiresOn, today)
		out[i] = it
	}
	return out, nil
}

func (s *Service) pantryItem(ctx context.Context, row db.FoodPantryItem, today time.Time) (PantryItem, error) {
	items, err := s.pantryItems(ctx, []db.FoodPantryItem{row}, today)
	if err != nil {
		return PantryItem{}, err
	}
	return items[0], nil
}

// ListPantry returns every pantry row of the space by place and name.
func (s *Service) ListPantry(ctx context.Context, userID, workspaceID string) ([]PantryItem, error) {
	ws, today, err := s.spaceToday(ctx, userID, workspaceID)
	if err != nil {
		return nil, err
	}
	rows, err := s.st.Queries().ListFoodPantryItems(ctx, ws)
	if err != nil {
		return nil, fmt.Errorf("list pantry: %w", err)
	}
	return s.pantryItems(ctx, rows, today)
}

// approvedIngredient resolves a client-chosen ingredient id.
func (s *Service) approvedIngredient(ctx context.Context, raw string) (db.FoodIngredientsByIDsRow, error) {
	id, err := workspace.ParseID(raw)
	if err != nil {
		return db.FoodIngredientsByIDsRow{}, invalid("Неизвестный продукт")
	}
	info, err := s.ingredientInfo(ctx, []pgtype.UUID{id})
	if err != nil {
		return db.FoodIngredientsByIDsRow{}, err
	}
	in, ok := info[id]
	if !ok || in.Status != "approved" {
		return db.FoodIngredientsByIDsRow{}, invalid("Неизвестный продукт")
	}
	return in, nil
}

// AddPantryItem adds a row typed as text. The text is matched to a reference
// ingredient (or the client's ingredient_id is used); the place defaults to
// the aisle of the ingredient (the pantry when not recognised) and the date to
// today plus its default_shelf_days. A quantity of 0 makes the row out.
func (s *Service) AddPantryItem(ctx context.Context, userID, workspaceID string, in PantryInput) (PantryItem, error) {
	_, today, err := s.spaceToday(ctx, userID, workspaceID)
	if err != nil {
		return PantryItem{}, err
	}
	name := strings.TrimSpace(in.Name)
	var ing *db.FoodIngredientsByIDsRow
	if in.IngredientID != "" {
		found, err := s.approvedIngredient(ctx, in.IngredientID)
		if err != nil {
			return PantryItem{}, err
		}
		ing = &found
		if name == "" {
			name = found.Name
		}
	}
	if name == "" {
		return PantryItem{}, invalid("Название не может быть пустым")
	}
	if in.Qty != nil && *in.Qty < 0 {
		return PantryItem{}, invalid("Количество не может быть отрицательным")
	}
	level := in.Level
	if level == "" {
		level = LevelHave
	}
	if !validLevel(level) {
		return PantryItem{}, invalid("Неизвестный уровень «%s»", level)
	}
	if in.Location != "" && !validLocation(in.Location) {
		return PantryItem{}, invalid("Неизвестное место «%s»", in.Location)
	}
	var unit *string
	if in.Unit != "" {
		u, err := normalizeUnit(in.Unit)
		if err != nil {
			return PantryItem{}, err
		}
		if u != "" {
			unit = &u
		}
	}
	if ing == nil {
		id, ok, err := s.recognize(ctx, name)
		if err != nil {
			return PantryItem{}, err
		}
		if ok {
			info, err := s.ingredientInfo(ctx, []pgtype.UUID{id})
			if err != nil {
				return PantryItem{}, err
			}
			if found, ok := info[id]; ok {
				ing = &found
			}
		}
	}
	// A number typed without a unit is in the product's unit, as in «Купить».
	if unit == nil && ing != nil && in.Qty != nil && *in.Qty > 0 && !in.AutoUnit {
		ws, err := workspace.ParseID(workspaceID)
		if err != nil {
			return PantryItem{}, workspace.ErrNotFound
		}
		if unit, err = s.bareUnit(ctx, ws, ing.ID, in.Qty); err != nil {
			return PantryItem{}, err
		}
	}
	if in.Qty != nil && *in.Qty == 0 {
		level = LevelOut
	}
	location := in.Location
	if location == "" {
		location = LocationPantry
		if ing != nil {
			location = LocationForAisle(ing.Aisle)
		}
	}
	expires := in.ExpiresOn
	if !expires.Valid && ing != nil && ing.DefaultShelfDays != nil && level != LevelOut {
		expires = pgtype.Date{Time: today.AddDate(0, 0, int(*ing.DefaultShelfDays)), Valid: true}
	}
	id := in.ID
	if id == "" {
		id = uuid.NewString()
	}
	input := PantryItemInput{
		ID: id, Name: name, Qty: in.Qty, Unit: unit, Level: level, Location: location, ExpiresOn: expires,
		AutoUnit: in.AutoUnit,
	}
	if ing != nil {
		input.IngredientID = ing.ID
	}
	row, err := s.CreatePantryItem(ctx, userID, workspaceID, input)
	if err != nil {
		return PantryItem{}, err
	}
	return s.pantryItem(ctx, row, today)
}

// UpdatePantryItem changes the fields that are set, atomically; the last write
// wins. A new name is matched again unless the ingredient is pinned. A row that
// is gone is ErrRowDeleted and nothing is created. A retry with the same OpID
// changes nothing.
func (s *Service) UpdatePantryItem(ctx context.Context, userID, workspaceID, itemID string, up PantryUpdate) (PantryItem, error) {
	_, today, err := s.spaceToday(ctx, userID, workspaceID)
	if err != nil {
		return PantryItem{}, err
	}
	p := db.UpdateFoodPantryItemParams{UpdatedBy: parseUser(userID), Level: up.Level, Location: up.Location}
	if up.Name != nil {
		name := strings.TrimSpace(*up.Name)
		if name == "" {
			return PantryItem{}, invalid("Название не может быть пустым")
		}
		p.Name = &name
		p.SetIngredient = true
		id, ok, err := s.recognize(ctx, name)
		if err != nil {
			return PantryItem{}, err
		}
		if ok {
			p.IngredientID = id
		}
	}
	if up.IngredientID != "" {
		in, err := s.approvedIngredient(ctx, up.IngredientID)
		if err != nil {
			return PantryItem{}, err
		}
		p.SetIngredient, p.IngredientID = true, in.ID
	}
	switch {
	case up.Qty != nil:
		if *up.Qty < 0 {
			return PantryItem{}, invalid("Количество не может быть отрицательным")
		}
		p.SetQty, p.Qty = true, up.Qty
	case up.ClearQty:
		p.SetQty = true
	}
	switch {
	case up.Unit != nil:
		u, err := normalizeUnit(*up.Unit)
		if err != nil {
			return PantryItem{}, err
		}
		p.SetUnit, p.UnitTyped = true, !up.AutoUnit
		if u != "" {
			p.Unit = &u
		}
	case up.ClearUnit:
		p.SetUnit = true
	}
	switch {
	case up.ExpiresOn.Valid:
		p.SetExpires, p.ExpiresOn = true, up.ExpiresOn
	case up.ClearExpires:
		p.SetExpires = true
	}
	if up.Level != nil && !validLevel(*up.Level) {
		return PantryItem{}, invalid("Неизвестный уровень «%s»", *up.Level)
	}
	if up.Location != nil && !validLocation(*up.Location) {
		return PantryItem{}, invalid("Неизвестное место «%s»", *up.Location)
	}
	opID := up.OpID
	if opID == "" {
		opID = uuid.NewString()
	}
	row, err := mutate(ctx, s, userID, workspaceID, itemID, opID, opPantryPatch, "pantry",
		func(q *db.Queries, ws, row pgtype.UUID) (db.FoodPantryItem, error) {
			p.WorkspaceID, p.ID = ws, row
			return q.UpdateFoodPantryItem(ctx, p)
		}, pantryReader(ctx))
	if err != nil {
		return PantryItem{}, err
	}
	return s.pantryItem(ctx, row, today)
}

// AdjustPantry changes the quantity of a row by delta (never below zero) and
// returns the row with its flags; see AdjustPantryQty.
func (s *Service) AdjustPantry(ctx context.Context, userID, workspaceID, itemID, opID string, delta float64) (PantryItem, error) {
	_, today, err := s.spaceToday(ctx, userID, workspaceID)
	if err != nil {
		return PantryItem{}, err
	}
	row, err := s.AdjustPantryQty(ctx, userID, workspaceID, itemID, opID, delta)
	if err != nil {
		return PantryItem{}, err
	}
	return s.pantryItem(ctx, row, today)
}

// DeletePantryItem removes a row; a row that is already gone is not an error.
func (s *Service) DeletePantryItem(ctx context.Context, userID, workspaceID, itemID string) error {
	if _, err := s.Space(ctx, userID, workspaceID); err != nil {
		return err
	}
	ws, row, err := parseSpaceRow(workspaceID, itemID)
	if errors.Is(err, ErrRowDeleted) {
		return nil
	}
	if err != nil {
		return err
	}
	n, err := s.st.Queries().DeleteFoodPantryItem(ctx, db.DeleteFoodPantryItemParams{WorkspaceID: ws, ID: row})
	if err != nil {
		return fmt.Errorf("delete pantry item: %w", err)
	}
	if n > 0 {
		s.notify(ctx, workspaceID, "pantry")
	}
	return nil
}
