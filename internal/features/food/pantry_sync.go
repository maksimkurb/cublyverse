package food

// Bulk update of «Дома» for the assistant (food_pantry_update): the person
// says what is at home, the rows follow, and the whole call can be undone.
//
// Matching of one item to the rows of the space:
//
//   - pantry_id picks that row; a location given with it moves the row.
//   - Otherwise rows with the same normalised name; if there are none, rows of
//     the same recognised ingredient.
//   - With a location (of the item, else the scope of the call) rows in that
//     place win. Without one there, a fridge row and a cupboard row are the
//     same thing (the place is often only the app's guess by aisle), so the
//     row is moved; a freezer row never stands in for a fridge or cupboard
//     one, nor the other way round: a new row is made.
//   - Without a location the row is looked for everywhere.
//
// Several matching rows:
//
//   - a mention without an amount keeps all of them and changes at most one;
//   - "out" (or qty 0) and "low" apply to all of them;
//   - add and subtract go to one row: not out, convertible unit, latest change;
//   - set with an amount is absolute, so rows of the same name in the same
//     place are folded into one. Rows in different places are ambiguous
//     without a location: an error in merge mode; in replace mode one row gets
//     the amount and the others are not named, so they are removed.
//
// Two items hitting one row are applied in order (set 2, then add 1 is 3). Two
// amounts set on one row under one name are an error; under different names
// the second one gets a row of its own.

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/maksimkurb/cublyverse/internal/features/food/shopping"
	"github.com/maksimkurb/cublyverse/internal/features/food/units"
	"github.com/maksimkurb/cublyverse/internal/store/db"
	"github.com/maksimkurb/cublyverse/internal/workspace"
)

// Modes of a pantry update.
const (
	// PantrySyncMerge changes what is named and leaves the rest.
	PantrySyncMerge = "merge"
	// PantrySyncReplace also removes every row of the scope that is not named.
	PantrySyncReplace = "replace"
)

// What an item does with its quantity.
const (
	PantryChangeSet      = "set"
	PantryChangeAdd      = "add"
	PantryChangeSubtract = "subtract"
)

const (
	// MaxPantrySyncItems caps the items (and the removals) of one update.
	MaxPantrySyncItems = 200
	// pantrySyncUntouchedCap caps the leftover names reported to the model.
	pantrySyncUntouchedCap = 30
	// pantryBatchRetention is how long an update can be undone.
	pantryBatchRetention = 30 * 24 * time.Hour

	pantrySyncNameMax  = 120
	pantrySyncQtyMax   = 1e6
	pantrySyncErrorMax = 12
)

// PantrySyncItem is one named product of an update.
type PantrySyncItem struct {
	Name      string   `json:"name"`
	Qty       *float64 `json:"qty"`
	Unit      string   `json:"unit"`
	Level     string   `json:"level"`
	Location  string   `json:"location"`
	ExpiresOn string   `json:"expires_on"`
	PantryID  string   `json:"pantry_id"`
	// Change is set (default, the quantity is the total), add or subtract.
	Change string `json:"change"`
}

// PantrySyncInput is one update of «Дома».
type PantrySyncInput struct {
	Mode string `json:"mode"`
	// Location is the place the call is about; empty is the whole home.
	Location string           `json:"location"`
	Items    []PantrySyncItem `json:"items"`
	// Remove lists row ids or names to delete (merge mode only).
	Remove []string `json:"remove"`
}

// PantrySyncRow is a row as the result shows it.
type PantrySyncRow struct {
	ID        string   `json:"id"`
	Name      string   `json:"name"`
	Qty       *float64 `json:"qty,omitempty"`
	Unit      string   `json:"unit,omitempty"`
	Level     string   `json:"level"`
	Location  string   `json:"location"`
	ExpiresOn string   `json:"expires_on,omitempty"`
}

// PantrySyncChange is a row before and after the update.
type PantrySyncChange struct {
	Before PantrySyncRow `json:"before"`
	After  PantrySyncRow `json:"after"`
}

// PantrySyncResult is what an update did. The short fields come first: the
// dialog history keeps only the head of a long result.
type PantrySyncResult struct {
	// BatchID undoes the update; empty when nothing changed.
	BatchID      string   `json:"batch_id"`
	Mode         string   `json:"mode"`
	Location     string   `json:"location,omitempty"`
	AddedCount   int      `json:"added_count"`
	ChangedCount int      `json:"changed_count"`
	RemovedCount int      `json:"removed_count"`
	Unchanged    int      `json:"unchanged"`
	Notes        []string `json:"notes,omitempty"`
	// Untouched are the names of the rows of the scope a merge did not name
	// (capped), so the assistant can ask whether they are still there.
	Untouched      []string           `json:"untouched,omitempty"`
	UntouchedTotal int                `json:"untouched_total,omitempty"`
	Added          []PantrySyncRow    `json:"added"`
	Changed        []PantrySyncChange `json:"changed"`
	Removed        []PantrySyncRow    `json:"removed"`
}

// PantryUndoResult is what undoing an update did.
type PantryUndoResult struct {
	// AlreadyUndone tells that an earlier call had undone the update.
	AlreadyUndone bool
	// Undone counts the rows put back.
	Undone int
	// Skipped names the rows changed since the update; they were left alone.
	Skipped []string
}

// ErrPantryBatchNotFound is an unknown (or expired, or foreign) update.
var ErrPantryBatchNotFound = errors.New("food: pantry batch not found")

// pantryState is a row as a batch stores it.
type pantryState struct {
	Name         string   `json:"name"`
	IngredientID string   `json:"ingredient_id,omitempty"`
	Qty          *float64 `json:"qty,omitempty"`
	Unit         *string  `json:"unit,omitempty"`
	Level        string   `json:"level"`
	Location     string   `json:"location"`
	ExpiresOn    string   `json:"expires_on,omitempty"`
	PurchaseID   string   `json:"purchase_id,omitempty"`
}

type pantryBatchChange struct {
	ID     string       `json:"id"`
	Before *pantryState `json:"before,omitempty"`
	After  *pantryState `json:"after,omitempty"`
}

// syncItem is a validated item.
type syncItem struct {
	PantrySyncItem
	key     string
	ing     pgtype.UUID
	pid     pgtype.UUID
	expires pgtype.Date
}

// syncRemoval is one entry of remove: a row id, or a name.
type syncRemoval struct {
	name    string
	id, ing pgtype.UUID
}

func (s *Service) prepareRemovals(ctx context.Context, names []string) ([]syncRemoval, error) {
	var out []syncRemoval
	for _, raw := range names {
		r := syncRemoval{name: strings.TrimSpace(raw)}
		if r.name == "" {
			continue
		}
		if id, err := workspace.ParseID(r.name); err == nil {
			r.id = id
		} else {
			ing, ok, err := s.recognize(ctx, r.name)
			if err != nil {
				return nil, err
			}
			if ok {
				r.ing = ing
			}
		}
		out = append(out, r)
	}
	return out, nil
}

// syncRow is a row while an update is worked out.
type syncRow struct {
	orig    *db.FoodPantryItem // nil for a new row
	cur     db.FoodPantryItem
	deleted bool
	claimed bool
	// setKey and setLocation mark the row an amount was set on: the name of
	// the item and the place it asked for.
	setKey      string
	setLocation string
}

type pantrySync struct {
	mode, scope string
	today       time.Time
	user        pgtype.UUID
	rows        []*syncRow
	info        map[pgtype.UUID]db.FoodIngredientsByIDsRow
	units       map[pgtype.UUID]productUnit
	problems    []string
	notes       []string
}

func (p *pantrySync) problem(format string, args ...any) {
	p.problems = append(p.problems, fmt.Sprintf(format, args...))
}

func (p *pantrySync) note(format string, args ...any) {
	p.notes = append(p.notes, fmt.Sprintf(format, args...))
}

func (p *pantrySync) failure() error {
	if len(p.problems) == 0 {
		return nil
	}
	list := p.problems
	if len(list) > pantrySyncErrorMax {
		list = append(list[:pantrySyncErrorMax:pantrySyncErrorMax], fmt.Sprintf("и ещё ошибок: %d", len(p.problems)-pantrySyncErrorMax))
	}
	return invalid("Ничего не записано. %s", strings.Join(list, "; "))
}

// SyncPantry applies one update of «Дома» in a single transaction and stores
// it for UndoPantryBatch. Nothing is written when any item is invalid.
func (s *Service) SyncPantry(ctx context.Context, userID, workspaceID string, in PantrySyncInput) (PantrySyncResult, error) {
	ws, today, err := s.spaceToday(ctx, userID, workspaceID)
	if err != nil {
		return PantrySyncResult{}, err
	}
	p := &pantrySync{mode: in.Mode, scope: in.Location, today: today, user: parseUser(userID)}
	if p.mode == "" {
		p.mode = PantrySyncMerge
	}
	items, err := s.prepareSyncItems(ctx, p, in)
	if err != nil {
		return PantrySyncResult{}, err
	}
	removals, err := s.prepareRemovals(ctx, in.Remove)
	if err != nil {
		return PantrySyncResult{}, err
	}
	out := PantrySyncResult{
		Mode: p.mode, Location: p.scope,
		Added: []PantrySyncRow{}, Changed: []PantrySyncChange{}, Removed: []PantrySyncRow{},
	}
	wrote := false
	err = s.st.InTx(ctx, func(q *db.Queries) error {
		if err := p.load(ctx, q, ws, items); err != nil {
			return err
		}
		for _, it := range items {
			p.apply(it)
		}
		p.removeNamed(removals)
		if err := p.failure(); err != nil {
			return err
		}
		p.sweep(&out)
		changes, err := p.write(ctx, q, ws, &out)
		if err != nil {
			return err
		}
		if len(changes) == 0 {
			return nil
		}
		raw, err := json.Marshal(changes)
		if err != nil {
			return fmt.Errorf("encode pantry batch: %w", err)
		}
		if err := q.DeleteFoodPantryBatchesBefore(ctx, db.DeleteFoodPantryBatchesBeforeParams{
			WorkspaceID: ws, CreatedAt: s.now().Add(-pantryBatchRetention),
		}); err != nil {
			return fmt.Errorf("delete old pantry batches: %w", err)
		}
		id, err := q.CreateFoodPantryBatch(ctx, db.CreateFoodPantryBatchParams{WorkspaceID: ws, UserID: p.user, Changes: raw})
		if err != nil {
			return fmt.Errorf("store pantry batch: %w", err)
		}
		out.BatchID = workspace.FormatID(id)
		wrote = true
		return nil
	})
	if err != nil {
		return PantrySyncResult{}, err
	}
	if wrote {
		s.notify(ctx, workspaceID, "pantry")
	}
	out.Notes = p.notes
	out.AddedCount, out.ChangedCount, out.RemovedCount = len(out.Added), len(out.Changed), len(out.Removed)
	return out, nil
}

// prepareSyncItems validates the whole input and recognises the names, before
// the transaction (the recogniser reads through its own connection).
func (s *Service) prepareSyncItems(ctx context.Context, p *pantrySync, in PantrySyncInput) ([]syncItem, error) {
	switch p.mode {
	case PantrySyncMerge:
		if len(in.Items) == 0 && len(in.Remove) == 0 {
			p.problem("Пустой список: нечего менять")
		}
	case PantrySyncReplace:
		if len(in.Items) == 0 {
			p.problem("replace с пустым списком удалил бы всё: назови, что осталось, в items")
		}
		if len(in.Remove) > 0 {
			p.problem("remove работает только в mode=merge: в replace всё неназванное удаляется само")
		}
	default:
		p.problem("Неизвестный mode «%s» (merge или replace)", p.mode)
	}
	if p.scope != "" && !validLocation(p.scope) {
		p.problem("Неизвестное место «%s» (fridge, freezer, pantry)", p.scope)
	}
	if len(in.Items) > MaxPantrySyncItems || len(in.Remove) > MaxPantrySyncItems {
		p.problem("За раз не больше %d позиций", MaxPantrySyncItems)
		return nil, p.failure()
	}
	items := make([]syncItem, 0, len(in.Items))
	for i, raw := range in.Items {
		it := syncItem{PantrySyncItem: raw}
		it.Name = strings.TrimSpace(it.Name)
		if it.Name != "" {
			var unit *string
			if it.Unit != "" {
				unit = &it.Unit
			}
			it.Name, it.Qty, unit = splitTrailingQuantity(it.Name, it.Qty, unit)
			if unit != nil {
				it.Unit = *unit
			}
		}
		label := it.Name
		if label == "" {
			label = fmt.Sprintf("позиция %d", i+1)
		}
		if it.PantryID != "" {
			id, err := workspace.ParseID(it.PantryID)
			if err != nil {
				p.problem("«%s»: неизвестный pantry_id", label)
				continue
			}
			it.pid = id
		} else if it.Name == "" {
			p.problem("%s: нет name", label)
			continue
		}
		if len([]rune(it.Name)) > pantrySyncNameMax {
			p.problem("%s: слишком длинное название", label)
			continue
		}
		switch it.Change {
		case "":
			it.Change = PantryChangeSet
		case PantryChangeSet, PantryChangeAdd, PantryChangeSubtract:
		default:
			p.problem("«%s»: change — set, add или subtract", label)
			continue
		}
		if it.Qty != nil && (*it.Qty < 0 || *it.Qty > pantrySyncQtyMax || math.IsNaN(*it.Qty)) {
			p.problem("«%s»: недопустимое количество", label)
			continue
		}
		if it.Unit != "" {
			u, err := normalizeUnit(it.Unit)
			if err != nil {
				p.problem("«%s»: неизвестная единица «%s»", label, it.Unit)
				continue
			}
			it.Unit = u
		}
		if it.Level != "" && !validLevel(it.Level) {
			p.problem("«%s»: level — have, low или out", label)
			continue
		}
		if it.Location != "" && !validLocation(it.Location) {
			p.problem("«%s»: location — fridge, freezer или pantry", label)
			continue
		}
		if it.ExpiresOn != "" {
			t, err := parsePlanDay(it.ExpiresOn)
			if err != nil {
				p.problem("«%s»: expires_on — дата YYYY-MM-DD", label)
				continue
			}
			it.expires = pgtype.Date{Time: t, Valid: true}
		}
		if it.Change == PantryChangeSubtract && it.Qty == nil && it.Level == "" {
			p.problem("«%s»: для subtract укажи qty, а если кончилось — level=out", label)
			continue
		}
		if it.Name != "" {
			it.key = shopping.NormalizeName(it.Name)
			id, ok, err := s.recognize(ctx, it.Name)
			if err != nil {
				return nil, err
			}
			if ok {
				it.ing = id
			}
		}
		items = append(items, it)
	}
	return items, p.failure()
}

func (p *pantrySync) load(ctx context.Context, q *db.Queries, ws pgtype.UUID, items []syncItem) error {
	rows, err := q.LockFoodPantryItems(ctx, ws)
	if err != nil {
		return fmt.Errorf("lock pantry: %w", err)
	}
	var ids []pgtype.UUID
	for i := range rows {
		row := rows[i]
		p.rows = append(p.rows, &syncRow{orig: &row, cur: row})
		if row.IngredientID.Valid {
			ids = append(ids, row.IngredientID)
		}
	}
	for _, it := range items {
		if it.ing.Valid {
			ids = append(ids, it.ing)
		}
	}
	p.info = map[pgtype.UUID]db.FoodIngredientsByIDsRow{}
	if len(ids) == 0 {
		return nil
	}
	info, err := q.FoodIngredientsByIDs(ctx, ids)
	if err != nil {
		return fmt.Errorf("read ingredients: %w", err)
	}
	for _, in := range info {
		p.info[in.ID] = in
	}
	household, err := householdUnitsIn(ctx, q, ws, ids)
	if err != nil {
		return err
	}
	p.units = map[pgtype.UUID]productUnit{}
	for id, row := range p.info {
		p.units[id] = productUnit{Catalogue: catalogueUnit(suggestInputOf(row)), Household: household[id]}
	}
	return nil
}

// bare is the unit of an item that gave a number without one: the product's, as
// in «Купить». It is "" when the row's own unit should stand: no number, an
// unrecognised product, or a row counted in packs, bunches and the like.
func (p *pantrySync) bare(r *syncRow, it syncItem) string {
	if it.Unit != "" || it.Qty == nil || *it.Qty <= 0 {
		return ""
	}
	id := it.ing
	if r != nil {
		if r.cur.IngredientID.Valid {
			id = r.cur.IngredientID
		}
		if u := pantryUnit(r.cur.Unit); u != "" && !units.IsBasic(u) {
			return ""
		}
	}
	u, ok := p.units[id]
	if !ok {
		return ""
	}
	return units.BareUnit(*it.Qty, u.Catalogue, u.Household)
}

// matching returns the live rows of a name: same normalised name, else same
// ingredient.
func (p *pantrySync) matching(key string, ing pgtype.UUID) []*syncRow {
	var byName, byIng []*syncRow
	for _, r := range p.rows {
		switch {
		case r.deleted:
		case shopping.NormalizeName(r.cur.Name) == key:
			byName = append(byName, r)
		case ing.Valid && r.cur.IngredientID == ing:
			byIng = append(byIng, r)
		}
	}
	if len(byName) > 0 {
		return byName
	}
	return byIng
}

// candidates are the rows an item may act on, per the rules at the top of the
// file.
func (p *pantrySync) candidates(it syncItem, want string) []*syncRow {
	setsAmount := it.Change == PantryChangeSet && it.Qty != nil
	var rows []*syncRow
	for _, r := range p.matching(it.key, it.ing) {
		if r.setKey != "" && setsAmount && r.setKey != it.key {
			continue
		}
		if r.setKey == it.key && it.Location != "" && r.setLocation != "" && r.setLocation != it.Location {
			continue
		}
		rows = append(rows, r)
	}
	if want == "" {
		return rows
	}
	var here, near []*syncRow
	for _, r := range rows {
		switch {
		case r.cur.Location == want:
			here = append(here, r)
		case want != LocationFreezer && r.cur.Location != LocationFreezer:
			near = append(near, r)
		}
	}
	if len(here) > 0 {
		return here
	}
	return near
}

func pantryUnit(u *string) string {
	if u == nil {
		return ""
	}
	return *u
}

func pantryUnitPtr(u string) *string {
	if u == "" {
		return nil
	}
	return &u
}

// pantryMassUnits and pantryVolumeUnits are the units that convert without
// knowing the product.
var (
	pantryMassUnits   = map[string]float64{"g": 1, "kg": 1000}
	pantryVolumeUnits = map[string]float64{"ml": 1, "l": 1000, "tbsp": 15, "tsp": 5, "glass": 250}
)

// convertPantryQty puts qty of from into to. Beyond mass and volume only the
// ingredient's own weights count: a guessed «пачка» must not change a stock.
func convertPantryQty(qty float64, from, to string, w weights) (float64, bool) {
	if sameUnit(from, to) {
		return qty, true
	}
	for _, family := range []map[string]float64{pantryMassUnits, pantryVolumeUnits} {
		if family[from] > 0 && family[to] > 0 {
			return qty * family[from] / family[to], true
		}
	}
	grams := func(q float64, unit string) (float64, bool) {
		if f := pantryMassUnits[unit]; f > 0 {
			return q * f, true
		}
		if f := pantryVolumeUnits[unit]; f > 0 {
			return q * f * w.ml, w.ml > 0
		}
		if unit == "" {
			unit = "pcs"
		}
		per := w.unit[unit]
		switch {
		case unit == "pcs":
			per = w.shop
		case per <= 0 && unit == "clove":
			per = w.piece
		}
		return q * per, per > 0
	}
	a, okA := grams(qty, from)
	b, okB := grams(1, to)
	if !okA || !okB {
		return 0, false
	}
	return a / b, true
}

func (p *pantrySync) weightsFor(r *syncRow, it syncItem) weights {
	id := r.cur.IngredientID
	if !id.Valid {
		id = it.ing
	}
	in, ok := p.info[id]
	if !ok {
		return weights{}
	}
	return newWeights(in.PieceGrams, in.MlGrams, in.UnitGrams, in.SuggestUnit)
}

// primary picks the row an amount goes to: one that is not out, with a unit
// the item converts to, changed last.
func (p *pantrySync) primary(rows []*syncRow, it syncItem) *syncRow {
	rank := func(r *syncRow) int {
		n := 0
		if r.cur.Level == LevelOut {
			n += 2
		}
		if it.Unit != "" {
			if _, ok := convertPantryQty(1, it.Unit, pantryUnit(r.cur.Unit), p.weightsFor(r, it)); !ok {
				n++
			}
		}
		return n
	}
	best := rows[0]
	for _, r := range rows[1:] {
		a, b := rank(r), rank(best)
		if a < b || (a == b && r.cur.UpdatedAt.After(best.cur.UpdatedAt)) {
			best = r
		}
	}
	return best
}

func stockedPlaces(rows []*syncRow) []string {
	var places []string
	for _, r := range rows {
		if r.cur.Level != LevelOut && !slices.Contains(places, r.cur.Location) {
			places = append(places, r.cur.Location)
		}
	}
	return places
}

var pantryPlaceNames = map[string]string{
	LocationFridge: "холодильник", LocationFreezer: "морозилка", LocationPantry: "шкаф",
}

func describeRows(rows []*syncRow) string {
	parts := make([]string, 0, len(rows))
	for _, r := range rows {
		part := r.cur.Name + " (" + pantryPlaceNames[r.cur.Location]
		if r.cur.Qty != nil {
			part += fmt.Sprintf(", %g %s", *r.cur.Qty, pantryUnit(r.cur.Unit))
		}
		parts = append(parts, strings.TrimSpace(part)+")")
	}
	return strings.Join(parts, ", ")
}

// apply works one item into the rows.
func (p *pantrySync) apply(it syncItem) {
	want := it.Location
	if want == "" {
		want = p.scope
	}
	var rows []*syncRow
	if it.pid.Valid {
		i := slices.IndexFunc(p.rows, func(r *syncRow) bool { return !r.deleted && r.cur.ID == it.pid })
		if i < 0 {
			p.problem("«%s»: нет строки с таким pantry_id", it.Name)
			return
		}
		rows = []*syncRow{p.rows[i]}
		// The id says which row; only its own location moves it.
		want = it.Location
		if it.Name == "" {
			it.Name = rows[0].cur.Name
			it.key = shopping.NormalizeName(it.Name)
		}
	} else {
		rows = p.candidates(it, want)
	}
	if len(rows) == 0 {
		it.Unit = cmp.Or(p.bare(nil, it), it.Unit)
		p.create(it, want)
		return
	}
	move := func(r *syncRow) {
		if want != "" && it.Change != PantryChangeSubtract {
			r.cur.Location = want
		}
	}
	claim := func() {
		for _, r := range rows {
			r.claimed = true
		}
	}
	target := p.primary(rows, it)
	if unit := p.bare(target, it); unit != "" {
		it.Unit = unit
		target = p.primary(rows, it)
	}
	wasOut := target.cur.Level == LevelOut

	switch {
	case it.Level == LevelOut || (it.Change == PantryChangeSet && it.Qty != nil && *it.Qty == 0):
		claim()
		for _, r := range rows {
			r.cur.Level = LevelOut
			if r.cur.Qty != nil {
				zero := 0.0
				r.cur.Qty = &zero
			}
		}
	case it.Qty == nil:
		claim()
		level := it.Level
		if level == "" {
			level = LevelHave
		}
		changed := []*syncRow{target}
		if level == LevelLow {
			changed = rows
		}
		for _, r := range changed {
			// The zero of a row that ran out says nothing about what is there now.
			if r.cur.Qty != nil && *r.cur.Qty == 0 {
				r.cur.Qty = nil
			}
			r.cur.Level = level
		}
		move(target)
	case it.Change == PantryChangeSet:
		if want == "" && len(stockedPlaces(rows)) > 1 && p.mode != PantrySyncReplace {
			p.problem("«%s» есть в нескольких местах: %s — укажи location или pantry_id", it.Name, describeRows(rows))
			return
		}
		if target.setKey == it.key {
			p.problem("«%s» названо дважды — передай одну позицию с общим количеством", it.Name)
			return
		}
		p.fold(rows, target, it)
		qty := *it.Qty
		unit := it.Unit
		switch {
		case unit == "":
			unit = pantryUnit(target.cur.Unit)
		case sameUnit(unit, pantryUnit(target.cur.Unit)):
			unit = pantryUnit(target.cur.Unit)
		}
		target.cur.Qty, target.cur.Unit = &qty, pantryUnitPtr(unit)
		target.cur.Level = LevelHave
		if it.Level != "" {
			target.cur.Level = it.Level
		}
		target.claimed, target.setKey, target.setLocation = true, it.key, want
		move(target)
	default:
		claim()
		if !p.adjust(target, it) {
			return
		}
		move(target)
	}

	if it.expires.Valid {
		target.cur.ExpiresOn = it.expires
	} else if (wasOut || it.Change == PantryChangeAdd) && target.cur.Level != LevelOut {
		p.restock(target)
	}
}

// fold merges the rows of the same name in the target's place into it: an
// absolute amount leaves no second row to add to it.
func (p *pantrySync) fold(rows []*syncRow, target *syncRow, it syncItem) {
	if it.pid.Valid {
		return
	}
	name := shopping.NormalizeName(target.cur.Name)
	for _, r := range rows {
		if r != target && r.setKey == "" && r.cur.Location == target.cur.Location && shopping.NormalizeName(r.cur.Name) == name {
			r.deleted = true
		}
	}
}

// adjust adds to or takes from a row; false records a problem.
func (p *pantrySync) adjust(r *syncRow, it syncItem) bool {
	add := it.Change == PantryChangeAdd
	out := r.cur.Level == LevelOut
	if r.cur.Qty == nil && !out {
		p.note("«%s»: сколько было, неизвестно — количество не меняла", r.cur.Name)
		if add {
			r.cur.Level = LevelHave
		}
		return true
	}
	have := 0.0
	if r.cur.Qty != nil && !out {
		have = *r.cur.Qty
	}
	unit := pantryUnit(r.cur.Unit)
	delta := *it.Qty
	switch {
	case it.Unit == "" || sameUnit(it.Unit, unit):
	case add && have == 0:
		unit = it.Unit
	default:
		v, ok := convertPantryQty(delta, it.Unit, unit, p.weightsFor(r, it))
		if !ok {
			p.problem("«%s»: %s %g %s нельзя из единицы строки (%s) — переспроси или передай set с общим количеством",
				r.cur.Name, map[bool]string{true: "прибавить", false: "вычесть"}[add], delta, it.Unit, describeRows([]*syncRow{r}))
			return false
		}
		delta = v
	}
	if !add {
		delta = -delta
	}
	total := math.Max(0, roundQty(have+delta))
	r.cur.Qty, r.cur.Unit = &total, pantryUnitPtr(unit)
	switch {
	case total == 0:
		r.cur.Level = LevelOut
	case add || out:
		r.cur.Level = LevelHave
	}
	if it.Level != "" && total > 0 {
		r.cur.Level = it.Level
	}
	return true
}

// restock gives a bought-again row a fresh date when it has none or a past one.
func (p *pantrySync) restock(r *syncRow) {
	if _, expired := Expiry(r.cur.ExpiresOn, p.today); r.cur.ExpiresOn.Valid && !expired {
		return
	}
	if in, ok := p.info[r.cur.IngredientID]; ok && in.DefaultShelfDays != nil {
		r.cur.ExpiresOn = pgtype.Date{Time: p.today.AddDate(0, 0, int(*in.DefaultShelfDays)), Valid: true}
	}
}

// create adds a row for an item that matched none.
func (p *pantrySync) create(it syncItem, want string) {
	if it.Change == PantryChangeSubtract {
		p.note("«%s»: дома не нашлось, вычитать нечего", it.Name)
		return
	}
	in, known := p.info[it.ing]
	location := want
	if location == "" {
		location = LocationPantry
		if known {
			location = LocationForAisle(in.Aisle)
		}
	}
	level := it.Level
	if level == "" {
		level = LevelHave
	}
	if it.Qty != nil && *it.Qty == 0 {
		level = LevelOut
	}
	expires := it.expires
	if !expires.Valid && known && in.DefaultShelfDays != nil && level != LevelOut {
		expires = pgtype.Date{Time: p.today.AddDate(0, 0, int(*in.DefaultShelfDays)), Valid: true}
	}
	r := &syncRow{
		claimed: true,
		cur: db.FoodPantryItem{
			ID: newUUID(), IngredientID: it.ing, Name: it.Name, Qty: it.Qty, Unit: pantryUnitPtr(it.Unit),
			Level: level, Location: location, ExpiresOn: expires,
		},
	}
	if it.Change == PantryChangeSet && it.Qty != nil {
		r.setKey, r.setLocation = it.key, want
	}
	p.rows = append(p.rows, r)
}

// removeNamed deletes the rows a merge lists in remove.
func (p *pantrySync) removeNamed(removals []syncRemoval) {
	for _, rm := range removals {
		var rows []*syncRow
		if rm.id.Valid {
			for _, r := range p.rows {
				if !r.deleted && r.cur.ID == rm.id {
					rows = []*syncRow{r}
				}
			}
		} else {
			for _, r := range p.matching(shopping.NormalizeName(rm.name), rm.ing) {
				if p.scope == "" || r.cur.Location == p.scope {
					rows = append(rows, r)
				}
			}
		}
		if len(rows) == 0 {
			p.note("«%s»: дома не нашлось, убирать нечего", rm.name)
			continue
		}
		for _, r := range rows {
			if r.claimed {
				p.problem("«%s» и в items, и в remove", r.cur.Name)
				break
			}
			r.deleted = true
		}
	}
}

// sweep removes what a replace did not name, or lists what a merge left.
func (p *pantrySync) sweep(out *PantrySyncResult) {
	for _, r := range p.rows {
		if r.orig == nil || r.claimed || r.deleted || (p.scope != "" && r.cur.Location != p.scope) {
			continue
		}
		if p.mode == PantrySyncReplace {
			r.deleted = true
			continue
		}
		if r.cur.Level == LevelOut {
			continue
		}
		out.UntouchedTotal++
		if len(out.Untouched) < pantrySyncUntouchedCap {
			out.Untouched = append(out.Untouched, r.cur.Name)
		}
	}
}

func stateOf(r db.FoodPantryItem) pantryState {
	st := pantryState{Name: r.Name, Qty: r.Qty, Unit: r.Unit, Level: r.Level, Location: r.Location, ExpiresOn: dateText(r.ExpiresOn)}
	if r.IngredientID.Valid {
		st.IngredientID = workspace.FormatID(r.IngredientID)
	}
	if r.PurchaseID.Valid {
		st.PurchaseID = workspace.FormatID(r.PurchaseID)
	}
	return st
}

func dateText(d pgtype.Date) string {
	if !d.Valid {
		return ""
	}
	return d.Time.Format(time.DateOnly)
}

func dateOf(s string) pgtype.Date {
	t, err := time.Parse(time.DateOnly, s)
	if err != nil {
		return pgtype.Date{}
	}
	return pgtype.Date{Time: t, Valid: true}
}

// sameState compares what a person sees of two rows.
func sameState(a, b pantryState) bool {
	sameQty := (a.Qty == nil && b.Qty == nil) || (a.Qty != nil && b.Qty != nil && math.Abs(*a.Qty-*b.Qty) < 1e-9)
	return a.Name == b.Name && sameQty && pantryUnit(a.Unit) == pantryUnit(b.Unit) &&
		a.Level == b.Level && a.Location == b.Location && a.ExpiresOn == b.ExpiresOn
}

func syncRowView(r db.FoodPantryItem) PantrySyncRow {
	return PantrySyncRow{
		ID: workspace.FormatID(r.ID), Name: r.Name, Qty: r.Qty, Unit: pantryUnit(r.Unit),
		Level: r.Level, Location: r.Location, ExpiresOn: dateText(r.ExpiresOn),
	}
}

// write stores the difference and describes it.
func (p *pantrySync) write(ctx context.Context, q *db.Queries, ws pgtype.UUID, out *PantrySyncResult) ([]pantryBatchChange, error) {
	var changes []pantryBatchChange
	sort.SliceStable(p.rows, func(i, j int) bool { return p.rows[i].cur.Location < p.rows[j].cur.Location })
	for _, r := range p.rows {
		id := workspace.FormatID(r.cur.ID)
		switch {
		case r.orig == nil:
			if r.deleted {
				continue
			}
			if _, err := q.CreateFoodPantryItem(ctx, db.CreateFoodPantryItemParams{
				ID: r.cur.ID, WorkspaceID: ws, IngredientID: r.cur.IngredientID, Name: r.cur.Name,
				Qty: r.cur.Qty, Unit: r.cur.Unit, Level: r.cur.Level, Location: r.cur.Location,
				ExpiresOn: r.cur.ExpiresOn, UpdatedBy: p.user, UnitTyped: true,
			}); err != nil {
				return nil, fmt.Errorf("create pantry item: %w", err)
			}
			after := stateOf(r.cur)
			changes = append(changes, pantryBatchChange{ID: id, After: &after})
			out.Added = append(out.Added, syncRowView(r.cur))
		case r.deleted:
			if _, err := q.DeleteFoodPantryItem(ctx, db.DeleteFoodPantryItemParams{WorkspaceID: ws, ID: r.cur.ID}); err != nil {
				return nil, fmt.Errorf("delete pantry item: %w", err)
			}
			before := stateOf(*r.orig)
			changes = append(changes, pantryBatchChange{ID: id, Before: &before})
			out.Removed = append(out.Removed, syncRowView(*r.orig))
		default:
			before, after := stateOf(*r.orig), stateOf(r.cur)
			if sameState(before, after) {
				if r.claimed {
					out.Unchanged++
				}
				continue
			}
			if err := writePantryState(ctx, q, ws, r.cur.ID, p.user, after, true); err != nil {
				return nil, err
			}
			changes = append(changes, pantryBatchChange{ID: id, Before: &before, After: &after})
			out.Changed = append(out.Changed, PantrySyncChange{Before: syncRowView(*r.orig), After: syncRowView(r.cur)})
		}
	}
	return changes, nil
}

// writePantryState sets every visible field of a row. typed says that a person
// chose the unit; an undo restores without that claim.
func writePantryState(ctx context.Context, q *db.Queries, ws, id, user pgtype.UUID, st pantryState, typed bool) error {
	row, err := q.UpdateFoodPantryItem(ctx, db.UpdateFoodPantryItemParams{
		WorkspaceID: ws, ID: id, Name: &st.Name,
		SetQty: true, Qty: st.Qty, SetUnit: true, Unit: st.Unit, UnitTyped: typed,
		SetExpires: true, ExpiresOn: dateOf(st.ExpiresOn),
		Level: &st.Level, Location: &st.Location, UpdatedBy: user,
	})
	if err != nil {
		return fmt.Errorf("update pantry item: %w", err)
	}
	// The query marks a zero quantity «out»; an undo must restore the level as it was.
	if row.Level != st.Level {
		if _, err := q.SetFoodPantryLevel(ctx, db.SetFoodPantryLevelParams{WorkspaceID: ws, ID: id, Level: st.Level, UpdatedBy: user}); err != nil {
			return fmt.Errorf("set pantry level: %w", err)
		}
	}
	return nil
}

// UndoPantryBatch puts back what an update changed: removed rows return with
// their ids, added ones go, changed ones get their old values. A row that
// changed since is left alone and reported. A second call does nothing.
func (s *Service) UndoPantryBatch(ctx context.Context, userID, workspaceID, batchID string) (PantryUndoResult, error) {
	out := PantryUndoResult{Skipped: []string{}}
	if _, err := s.Space(ctx, userID, workspaceID); err != nil {
		return out, err
	}
	ws, err := workspace.ParseID(workspaceID)
	if err != nil {
		return out, workspace.ErrNotFound
	}
	bid, err := workspace.ParseID(batchID)
	if err != nil {
		return out, ErrPantryBatchNotFound
	}
	user := parseUser(userID)
	err = s.st.InTx(ctx, func(q *db.Queries) error {
		batch, err := q.GetFoodPantryBatchForUpdate(ctx, db.GetFoodPantryBatchForUpdateParams{WorkspaceID: ws, ID: bid})
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrPantryBatchNotFound
		}
		if err != nil {
			return fmt.Errorf("read pantry batch: %w", err)
		}
		if batch.UndoneAt.Valid {
			out.AlreadyUndone = true
			return nil
		}
		var changes []pantryBatchChange
		if err := json.Unmarshal(batch.Changes, &changes); err != nil {
			return fmt.Errorf("decode pantry batch: %w", err)
		}
		rows, err := q.LockFoodPantryItems(ctx, ws)
		if err != nil {
			return fmt.Errorf("lock pantry: %w", err)
		}
		current := make(map[string]db.FoodPantryItem, len(rows))
		for _, r := range rows {
			current[workspace.FormatID(r.ID)] = r
		}
		for _, c := range changes {
			if err := undoPantryChange(ctx, q, ws, user, c, current, &out); err != nil {
				return err
			}
		}
		if err := q.MarkFoodPantryBatchUndone(ctx, db.MarkFoodPantryBatchUndoneParams{WorkspaceID: ws, ID: bid}); err != nil {
			return fmt.Errorf("mark pantry batch undone: %w", err)
		}
		return nil
	})
	if err != nil {
		return PantryUndoResult{Skipped: []string{}}, err
	}
	if out.Undone > 0 {
		s.notify(ctx, workspaceID, "pantry")
	}
	return out, nil
}

func undoPantryChange(ctx context.Context, q *db.Queries, ws, user pgtype.UUID, c pantryBatchChange, current map[string]db.FoodPantryItem, out *PantryUndoResult) error {
	id, err := workspace.ParseID(c.ID)
	if err != nil {
		return fmt.Errorf("pantry batch row id %q: %w", c.ID, err)
	}
	row, exists := current[c.ID]
	var now pantryState
	if exists {
		now = stateOf(row)
	}
	switch {
	case c.Before == nil: // added by the update
		if !exists {
			return nil
		}
		if !sameState(now, *c.After) {
			out.Skipped = append(out.Skipped, now.Name)
			return nil
		}
		if _, err := q.DeleteFoodPantryItem(ctx, db.DeleteFoodPantryItemParams{WorkspaceID: ws, ID: id}); err != nil {
			return fmt.Errorf("delete pantry item: %w", err)
		}
	case c.After == nil: // removed by the update
		if exists {
			out.Skipped = append(out.Skipped, now.Name)
			return nil
		}
		b := c.Before
		ing, _ := workspace.ParseID(b.IngredientID)
		purchase, _ := workspace.ParseID(b.PurchaseID)
		if _, err := q.RestoreFoodPantryItem(ctx, db.RestoreFoodPantryItemParams{
			ID: id, WorkspaceID: ws, IngredientID: ing, Name: b.Name, Qty: b.Qty, Unit: b.Unit,
			Level: b.Level, Location: b.Location, ExpiresOn: dateOf(b.ExpiresOn), PurchaseID: purchase, UpdatedBy: user,
		}); err != nil {
			return fmt.Errorf("restore pantry item: %w", err)
		}
	default:
		if !exists {
			out.Skipped = append(out.Skipped, c.Before.Name)
			return nil
		}
		if sameState(now, *c.Before) {
			return nil
		}
		if !sameState(now, *c.After) {
			out.Skipped = append(out.Skipped, now.Name)
			return nil
		}
		if err := writePantryState(ctx, q, ws, id, user, *c.Before, false); err != nil {
			return err
		}
	}
	out.Undone++
	return nil
}
