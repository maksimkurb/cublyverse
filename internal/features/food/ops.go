package food

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/maksimkurb/cublyverse/internal/store"
	"github.com/maksimkurb/cublyverse/internal/store/db"
	"github.com/maksimkurb/cublyverse/internal/workspace"
)

// Codes of the 409 answer (the Conflict response in api/openapi.yaml).
const (
	CodeConflict      = "conflict"       // a stale version
	CodeOpConflict    = "op_conflict"    // the op_id was used by another operation
	CodePantryChanged = "pantry_changed" // a pantry row of the request is not in the space
	CodePlanChanged   = "plan_changed"   // a plan slot changed under a batch
	CodeIDTaken       = "id_taken"       // a client-supplied row id belongs to another space
)

// CodeRowDeleted is the code of the 404 answer for a row that no longer
// exists.
const CodeRowDeleted = "row_deleted"

// ErrRowDeleted is returned by adjust, set and patch on a row that does not
// exist (any more). Nothing is created in that case.
var ErrRowDeleted = errors.New("food: row deleted")

// ConflictError is a 409: the request conflicts with the current state and
// changed nothing.
type ConflictError struct {
	// Code is one of the Code* constants.
	Code string
	// OpIndex is the zero-based step of a batch that failed; -1 when not
	// applicable.
	OpIndex int
}

func (e *ConflictError) Error() string {
	if e.OpIndex >= 0 {
		return fmt.Sprintf("food: conflict %s at op %d", e.Code, e.OpIndex)
	}
	return "food: conflict " + e.Code
}

// NewConflict returns a conflict with the code and no batch step.
func NewConflict(code string) *ConflictError { return &ConflictError{Code: code, OpIndex: -1} }

// CheckVersion compares the version a client read with the stored one. A
// mismatch is a ConflictError with the given code.
func CheckVersion(current, got int32, code string) error {
	if current != got {
		return NewConflict(code)
	}
	return nil
}

// Operation kinds recorded in food_applied_ops.
const (
	opPantryAdjust   = "pantry.adjust"
	opPantrySet      = "pantry.set"
	opPantryQty      = "pantry.qty"
	opPantryCreate   = "pantry.create"
	opManualAdjust   = "shopping_manual.adjust"
	opManualSet      = "shopping_manual.set"
	opManualCreate   = "shopping_manual.create"
	opShoppingBought = "shopping.bought"
)

// OpsRetention is how long applied operations are kept (the client drops its
// queued operations after 7 days, DESIGN §6).
const OpsRetention = 8 * 24 * time.Hour

// OpsCleanupInterval is how often the cleanup job runs.
const OpsCleanupInterval = time.Hour

// LockClassFood is the advisory lock class of the food module.
const LockClassFood int32 = 0x464f4f44 // "FOOD"

// Advisory lock keys within LockClassFood.
const lockKeyOpsCleanup int32 = 1

// beginOp records op_id with its kind inside tx. replay is true when the same
// operation was already applied: the caller changes nothing and answers with
// the current state. The same op_id with another kind is a conflict.
func beginOp(ctx context.Context, q *db.Queries, ws pgtype.UUID, opID, kind string) (replay bool, err error) {
	if opID == "" {
		return false, errors.New("food: op_id is required")
	}
	n, err := q.RecordFoodOp(ctx, db.RecordFoodOpParams{WorkspaceID: ws, OpID: opID, Kind: kind})
	if err != nil {
		return false, fmt.Errorf("record op: %w", err)
	}
	if n == 1 {
		return false, nil
	}
	have, err := q.GetFoodOpKind(ctx, db.GetFoodOpKindParams{WorkspaceID: ws, OpID: opID})
	if err != nil {
		return false, fmt.Errorf("read op kind: %w", err)
	}
	if have != kind {
		return false, NewConflict(CodeOpConflict)
	}
	return true, nil
}

func parseSpaceRow(workspaceID, rowID string) (ws, row pgtype.UUID, err error) {
	if ws, err = workspace.ParseID(workspaceID); err != nil {
		return ws, row, workspace.ErrNotFound
	}
	if row, err = workspace.ParseID(rowID); err != nil {
		return ws, row, ErrRowDeleted
	}
	return ws, row, nil
}

func rowOrDeleted[T any](v T, err error) (T, error) {
	if errors.Is(err, pgx.ErrNoRows) {
		var zero T
		return zero, ErrRowDeleted
	}
	return v, err
}

// mutate runs apply in a transaction that first records the operation. A
// replay answers with read() and changes nothing; an error rolls back the
// record too, so a failed operation can be retried.
func mutate[T any](
	ctx context.Context, s *Service, userID, workspaceID, rowID, opID, kind, notify string,
	apply func(q *db.Queries, ws, row pgtype.UUID) (T, error),
	read func(q *db.Queries, ws, row pgtype.UUID) (T, error),
) (T, error) {
	var zero T
	if _, err := s.Space(ctx, userID, workspaceID); err != nil {
		return zero, err
	}
	ws, row, err := parseSpaceRow(workspaceID, rowID)
	if err != nil {
		return zero, err
	}
	var out T
	var replay bool
	err = s.st.InTx(ctx, func(q *db.Queries) error {
		var err error
		if replay, err = beginOp(ctx, q, ws, opID, kind); err != nil {
			return err
		}
		if replay {
			out, err = rowOrDeleted(read(q, ws, row))
		} else {
			out, err = rowOrDeleted(apply(q, ws, row))
		}
		return err
	})
	if err != nil {
		return zero, err
	}
	if !replay {
		s.notify(ctx, workspaceID, notify)
	}
	return out, nil
}

func (s *Service) notify(ctx context.Context, workspaceID, kind string) {
	if err := s.notifier.Notify(ctx, workspaceID, kind); err != nil {
		slog.WarnContext(ctx, "food notify failed", slog.String("kind", kind), slog.String("error", err.Error()))
	}
	if kind == NotifyShopping {
		// Best effort, asynchronous and bounded: the mutation is already
		// committed and a widget failure must not change that.
		s.scheduleWidgetSync(workspaceID)
		s.scheduleLiveSync(workspaceID)
	}
}

func parseUser(userID string) pgtype.UUID {
	id, err := workspace.ParseID(userID)
	if err != nil {
		return pgtype.UUID{}
	}
	return id
}

// PantryItemInput describes a new pantry row. ID is chosen by the client when
// the operation is queued, so a retry finds the row it created.
type PantryItemInput struct {
	ID           string
	IngredientID pgtype.UUID
	Name         string
	Qty          *float64
	Unit         *string
	Level        string // default "have"
	Location     string // default "pantry"
	ExpiresOn    pgtype.Date
	// AutoUnit marks a unit the server chose (a receipt): it is not the
	// household's habit.
	AutoUnit bool
}

// CreatePantryItem adds a pantry row with the client's id. A retry with the
// same id returns the existing row; an id used in another space is a
// CodeIDTaken conflict.
func (s *Service) CreatePantryItem(ctx context.Context, userID, workspaceID string, in PantryItemInput) (db.FoodPantryItem, error) {
	if _, err := s.Space(ctx, userID, workspaceID); err != nil {
		return db.FoodPantryItem{}, err
	}
	ws, id, err := parseSpaceRow(workspaceID, in.ID)
	if err != nil {
		return db.FoodPantryItem{}, fmt.Errorf("invalid row id %q", in.ID)
	}
	if in.Level == "" {
		in.Level = "have"
	}
	if in.Location == "" {
		in.Location = "pantry"
	}
	n, err := s.st.Queries().CreateFoodPantryItem(ctx, db.CreateFoodPantryItemParams{
		ID: id, WorkspaceID: ws, IngredientID: in.IngredientID, Name: in.Name, Qty: in.Qty,
		Unit: in.Unit, Level: in.Level, Location: in.Location, ExpiresOn: in.ExpiresOn, UpdatedBy: parseUser(userID),
		UnitTyped: !in.AutoUnit,
	})
	if err != nil {
		return db.FoodPantryItem{}, fmt.Errorf("create pantry item: %w", err)
	}
	item, err := s.st.Queries().GetFoodPantryItem(ctx, db.GetFoodPantryItemParams{WorkspaceID: ws, ID: id})
	if errors.Is(err, pgx.ErrNoRows) {
		return db.FoodPantryItem{}, NewConflict(CodeIDTaken)
	}
	if err != nil {
		return db.FoodPantryItem{}, fmt.Errorf("read pantry item: %w", err)
	}
	if n == 1 {
		s.notify(ctx, workspaceID, "pantry")
	}
	return item, nil
}

// AdjustPantryQty changes the quantity of a pantry row by delta, never below
// zero; at zero the row is marked out. Two concurrent calls add up. A repeated
// opID changes nothing and returns the current row.
func (s *Service) AdjustPantryQty(ctx context.Context, userID, workspaceID, itemID, opID string, delta float64) (db.FoodPantryItem, error) {
	by := parseUser(userID)
	return mutate(ctx, s, userID, workspaceID, itemID, opID, opPantryAdjust, "pantry",
		func(q *db.Queries, ws, row pgtype.UUID) (db.FoodPantryItem, error) {
			return q.AdjustFoodPantryQty(ctx, db.AdjustFoodPantryQtyParams{WorkspaceID: ws, ID: row, Delta: delta, UpdatedBy: by})
		}, pantryReader(ctx))
}

// SetPantryQty sets the quantity of a pantry row (the last write wins).
func (s *Service) SetPantryQty(ctx context.Context, userID, workspaceID, itemID, opID string, qty *float64) (db.FoodPantryItem, error) {
	if qty != nil && *qty < 0 {
		return db.FoodPantryItem{}, errors.New("food: qty must not be negative")
	}
	by := parseUser(userID)
	return mutate(ctx, s, userID, workspaceID, itemID, opID, opPantryQty, "pantry",
		func(q *db.Queries, ws, row pgtype.UUID) (db.FoodPantryItem, error) {
			return q.SetFoodPantryQty(ctx, db.SetFoodPantryQtyParams{WorkspaceID: ws, ID: row, Qty: qty, UpdatedBy: by})
		}, pantryReader(ctx))
}

// SetPantryLevel sets the level (have, low, out) of a pantry row; the last
// write wins.
func (s *Service) SetPantryLevel(ctx context.Context, userID, workspaceID, itemID, opID, level string) (db.FoodPantryItem, error) {
	switch level {
	case "have", "low", "out":
	default:
		return db.FoodPantryItem{}, fmt.Errorf("invalid level %q", level)
	}
	by := parseUser(userID)
	return mutate(ctx, s, userID, workspaceID, itemID, opID, opPantrySet, "pantry",
		func(q *db.Queries, ws, row pgtype.UUID) (db.FoodPantryItem, error) {
			return q.SetFoodPantryLevel(ctx, db.SetFoodPantryLevelParams{WorkspaceID: ws, ID: row, Level: level, UpdatedBy: by})
		}, pantryReader(ctx))
}

// PantryPatch lists the fields PatchPantryItem may change; nil is untouched.
type PantryPatch struct {
	Name     *string
	Location *string
}

// PatchPantryItem changes the descriptive fields of a pantry row. A missing
// row is ErrRowDeleted and nothing is created.
func (s *Service) PatchPantryItem(ctx context.Context, userID, workspaceID, itemID string, patch PantryPatch) (db.FoodPantryItem, error) {
	if _, err := s.Space(ctx, userID, workspaceID); err != nil {
		return db.FoodPantryItem{}, err
	}
	ws, row, err := parseSpaceRow(workspaceID, itemID)
	if err != nil {
		return db.FoodPantryItem{}, err
	}
	item, err := rowOrDeleted(s.st.Queries().PatchFoodPantryItem(ctx, db.PatchFoodPantryItemParams{
		WorkspaceID: ws, ID: row, UpdatedBy: parseUser(userID), Name: patch.Name, Location: patch.Location,
	}))
	if err != nil {
		return db.FoodPantryItem{}, err
	}
	s.notify(ctx, workspaceID, "pantry")
	return item, nil
}

func pantryReader(ctx context.Context) func(*db.Queries, pgtype.UUID, pgtype.UUID) (db.FoodPantryItem, error) {
	return func(q *db.Queries, ws, row pgtype.UUID) (db.FoodPantryItem, error) {
		return q.GetFoodPantryItem(ctx, db.GetFoodPantryItemParams{WorkspaceID: ws, ID: row})
	}
}

// ManualLineInput describes a new hand-added shopping line.
type ManualLineInput struct {
	ID           string
	IngredientID pgtype.UUID
	Name         string
	Qty          *float64
	Unit         *string
	Origin       string // default "manual"
}

// CreateManualLine adds a shopping line with the client's id; a retry returns
// the existing line.
func (s *Service) CreateManualLine(ctx context.Context, userID, workspaceID string, in ManualLineInput) (db.FoodShoppingManual, error) {
	if _, err := s.Space(ctx, userID, workspaceID); err != nil {
		return db.FoodShoppingManual{}, err
	}
	ws, id, err := parseSpaceRow(workspaceID, in.ID)
	if err != nil {
		return db.FoodShoppingManual{}, fmt.Errorf("invalid row id %q", in.ID)
	}
	if in.Origin == "" {
		in.Origin = "manual"
	}
	n, err := s.st.Queries().CreateFoodShoppingManual(ctx, db.CreateFoodShoppingManualParams{
		ID: id, WorkspaceID: ws, IngredientID: in.IngredientID, Name: in.Name,
		Qty: in.Qty, Unit: in.Unit, AddedBy: parseUser(userID), Origin: in.Origin,
	})
	if err != nil {
		return db.FoodShoppingManual{}, fmt.Errorf("create shopping line: %w", err)
	}
	line, err := s.st.Queries().GetFoodShoppingManual(ctx, db.GetFoodShoppingManualParams{WorkspaceID: ws, ID: id})
	if errors.Is(err, pgx.ErrNoRows) {
		return db.FoodShoppingManual{}, NewConflict(CodeIDTaken)
	}
	if err != nil {
		return db.FoodShoppingManual{}, fmt.Errorf("read shopping line: %w", err)
	}
	if n == 1 {
		key := shoppingKeyOfManual(in.IngredientID, in.Name)
		if err := s.st.InTx(ctx, func(q *db.Queries) error {
			return reopenShoppingProduct(ctx, q, ws, key, id)
		}); err != nil {
			return db.FoodShoppingManual{}, err
		}
		s.notify(ctx, workspaceID, "shopping")
	}
	return line, nil
}

// reopenShoppingProduct makes an explicit addition visible as something to
// buy. A hidden row or a replaced total of the product is cleared. A bought
// product starts over: its old lines (all but keep) and the bought mark go, so
// the new line is neither ticked from the start nor summed with what was
// already bought. The "Дома" row of the purchase stays.
func reopenShoppingProduct(ctx context.Context, q *db.Queries, ws pgtype.UUID, key string, keep pgtype.UUID) error {
	if _, err := q.DeleteFoodShoppingOverride(ctx, db.DeleteFoodShoppingOverrideParams{
		WorkspaceID: ws, ProductKey: key,
	}); err != nil {
		return fmt.Errorf("clear shopping override: %w", err)
	}
	_, err := q.DeleteFoodPurchase(ctx, db.DeleteFoodPurchaseParams{WorkspaceID: ws, ProductKey: key})
	if errors.Is(err, pgx.ErrNoRows) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("clear bought mark: %w", err)
	}
	rows, err := q.ListFoodShoppingManual(ctx, ws)
	if err != nil {
		return fmt.Errorf("list manual lines: %w", err)
	}
	for _, m := range rows {
		if m.ID == keep || shoppingKeyOfManual(m.IngredientID, m.Name) != key {
			continue
		}
		if _, err := q.DeleteFoodShoppingManual(ctx, db.DeleteFoodShoppingManualParams{WorkspaceID: ws, ID: m.ID}); err != nil {
			return fmt.Errorf("delete bought line: %w", err)
		}
	}
	return nil
}

// removeShoppingProduct takes a product off the list: its explicit lines and
// its quantity edit go. Nothing invisible stays behind.
func removeShoppingProduct(ctx context.Context, q *db.Queries, ws pgtype.UUID, key string) error {
	rows, err := q.ListFoodShoppingManual(ctx, ws)
	if err != nil {
		return fmt.Errorf("list manual lines: %w", err)
	}
	for _, m := range rows {
		if shoppingKeyOfManual(m.IngredientID, m.Name) != key {
			continue
		}
		if _, err := q.DeleteFoodShoppingManual(ctx, db.DeleteFoodShoppingManualParams{WorkspaceID: ws, ID: m.ID}); err != nil {
			return fmt.Errorf("delete shopping line: %w", err)
		}
	}
	if _, err := q.DeleteFoodShoppingOverride(ctx, db.DeleteFoodShoppingOverrideParams{WorkspaceID: ws, ProductKey: key}); err != nil {
		return fmt.Errorf("clear shopping override: %w", err)
	}
	return nil
}

// RenameShoppingLine changes the product of a row: every explicit line behind
// it gets the new name, matched like a typed one. The quantity edit and the
// bought mark move along; a row of the new product absorbs the renamed one. It
// returns the product key of the row after the change.
func (s *Service) RenameShoppingLine(ctx context.Context, userID, workspaceID, productKey, name string) (string, error) {
	if _, err := s.Space(ctx, userID, workspaceID); err != nil {
		return "", err
	}
	key, err := checkProductKey(productKey)
	if err != nil {
		return "", err
	}
	name = strings.TrimSpace(name)
	if name == "" {
		return "", invalid("Название не может быть пустым.")
	}
	ws, err := workspace.ParseID(workspaceID)
	if err != nil {
		return "", workspace.ErrNotFound
	}
	ing, ok, err := s.recognizeTyped(ctx, name)
	if err != nil {
		return "", err
	}
	if !ok {
		ing = pgtype.UUID{}
	}
	newKey := shoppingKeyOfManual(ing, name)
	err = s.st.InTx(ctx, func(q *db.Queries) error {
		rows, err := q.ListFoodShoppingManual(ctx, ws)
		if err != nil {
			return fmt.Errorf("list manual lines: %w", err)
		}
		var mine []pgtype.UUID
		merge := false
		for _, m := range rows {
			switch shoppingKeyOfManual(m.IngredientID, m.Name) {
			case key:
				mine = append(mine, m.ID)
			case newKey:
				merge = true
			}
		}
		if len(mine) == 0 {
			return ErrRowDeleted
		}
		// The target row is reopened first, while it has only its own lines.
		if merge && newKey != key {
			if err := reopenShoppingProduct(ctx, q, ws, newKey, pgtype.UUID{}); err != nil {
				return err
			}
		}
		for _, id := range mine {
			if _, err := q.RenameFoodShoppingManual(ctx, db.RenameFoodShoppingManualParams{
				WorkspaceID: ws, ID: id, Name: name, IngredientID: ing,
			}); err != nil {
				return fmt.Errorf("rename shopping line: %w", err)
			}
		}
		if newKey == key {
			return nil
		}
		if merge {
			if _, err := q.DeleteFoodShoppingOverride(ctx, db.DeleteFoodShoppingOverrideParams{WorkspaceID: ws, ProductKey: key}); err != nil {
				return fmt.Errorf("clear shopping override: %w", err)
			}
			if _, err := q.DeleteFoodPurchase(ctx, db.DeleteFoodPurchaseParams{WorkspaceID: ws, ProductKey: key}); err != nil && !errors.Is(err, pgx.ErrNoRows) {
				return fmt.Errorf("clear bought mark: %w", err)
			}
			return nil
		}
		// A stale mark of the new product must not take over the renamed row.
		if _, err := q.DeleteFoodPurchase(ctx, db.DeleteFoodPurchaseParams{WorkspaceID: ws, ProductKey: newKey}); err != nil && !errors.Is(err, pgx.ErrNoRows) {
			return fmt.Errorf("clear bought mark: %w", err)
		}
		if _, err := q.DeleteFoodShoppingOverride(ctx, db.DeleteFoodShoppingOverrideParams{WorkspaceID: ws, ProductKey: newKey}); err != nil {
			return fmt.Errorf("clear shopping override: %w", err)
		}
		return moveShoppingState(ctx, q, ws, key, newKey)
	})
	if err != nil {
		return "", err
	}
	s.notify(ctx, workspaceID, NotifyShopping)
	return newKey, nil
}

// moveShoppingState carries the edit and the bought mark of a row to its new
// product key.
func moveShoppingState(ctx context.Context, q *db.Queries, ws pgtype.UUID, from, to string) error {
	overrides, err := q.ListFoodShoppingOverrides(ctx, ws)
	if err != nil {
		return fmt.Errorf("list overrides: %w", err)
	}
	for _, o := range overrides {
		if o.ProductKey != from {
			continue
		}
		if _, err := q.UpsertFoodShoppingOverride(ctx, db.UpsertFoodShoppingOverrideParams{
			WorkspaceID: ws, ProductKey: to, Qty: o.Qty, Unit: o.Unit, Hidden: o.Hidden,
		}); err != nil {
			return fmt.Errorf("move override: %w", err)
		}
		if _, err := q.DeleteFoodShoppingOverride(ctx, db.DeleteFoodShoppingOverrideParams{WorkspaceID: ws, ProductKey: from}); err != nil {
			return fmt.Errorf("clear shopping override: %w", err)
		}
	}
	if _, err := q.RenameFoodPurchase(ctx, db.RenameFoodPurchaseParams{WorkspaceID: ws, OldKey: from, NewKey: to}); err != nil {
		return fmt.Errorf("move bought mark: %w", err)
	}
	return nil
}

// AdjustManualLineQty changes a hand-added line's quantity by delta, never
// below zero, with op_id deduplication.
func (s *Service) AdjustManualLineQty(ctx context.Context, userID, workspaceID, lineID, opID string, delta float64) (db.FoodShoppingManual, error) {
	return mutate(ctx, s, userID, workspaceID, lineID, opID, opManualAdjust, "shopping",
		func(q *db.Queries, ws, row pgtype.UUID) (db.FoodShoppingManual, error) {
			return q.AdjustFoodShoppingManualQty(ctx, db.AdjustFoodShoppingManualQtyParams{WorkspaceID: ws, ID: row, Delta: delta})
		}, manualReader(ctx))
}

// SetManualLineQty sets a hand-added line's quantity (the last write wins).
func (s *Service) SetManualLineQty(ctx context.Context, userID, workspaceID, lineID, opID string, qty *float64) (db.FoodShoppingManual, error) {
	if qty != nil && *qty < 0 {
		return db.FoodShoppingManual{}, errors.New("food: qty must not be negative")
	}
	return mutate(ctx, s, userID, workspaceID, lineID, opID, opManualSet, "shopping",
		func(q *db.Queries, ws, row pgtype.UUID) (db.FoodShoppingManual, error) {
			return q.SetFoodShoppingManualQty(ctx, db.SetFoodShoppingManualQtyParams{WorkspaceID: ws, ID: row, Qty: qty})
		}, manualReader(ctx))
}

func manualReader(ctx context.Context) func(*db.Queries, pgtype.UUID, pgtype.UUID) (db.FoodShoppingManual, error) {
	return func(q *db.Queries, ws, row pgtype.UUID) (db.FoodShoppingManual, error) {
		return q.GetFoodShoppingManual(ctx, db.GetFoodShoppingManualParams{WorkspaceID: ws, ID: row})
	}
}

// CleanupAppliedOps deletes applied operations older than OpsRetention and
// reports how many went.
func CleanupAppliedOps(ctx context.Context, st *store.Store, now time.Time) (int64, error) {
	n, err := st.Queries().DeleteFoodOpsBefore(ctx, now.Add(-OpsRetention))
	if err != nil {
		return 0, fmt.Errorf("delete applied ops: %w", err)
	}
	return n, nil
}

// opsCleanupJob deletes old food_applied_ops once an hour. Only one replica
// runs a pass at a time (advisory lock).
type opsCleanupJob struct {
	st     *store.Store
	logger *slog.Logger
}

// Name identifies the job in logs.
func (j *opsCleanupJob) Name() string { return "food.ops_cleanup" }

// Run cleans up immediately and then every OpsCleanupInterval until ctx ends.
func (j *opsCleanupJob) Run(ctx context.Context) error {
	ticker := time.NewTicker(OpsCleanupInterval)
	defer ticker.Stop()
	for {
		if err := j.pass(ctx); err != nil && ctx.Err() == nil {
			j.logger.ErrorContext(ctx, "food ops cleanup failed", slog.String("error", err.Error()))
		}
		select {
		case <-ctx.Done():
			return nil
		case <-ticker.C:
		}
	}
}

func (j *opsCleanupJob) pass(ctx context.Context) error {
	release, ok, err := j.st.TryAdvisoryLock(ctx, LockClassFood, lockKeyOpsCleanup)
	if err != nil || !ok {
		return err
	}
	defer release()
	n, err := CleanupAppliedOps(ctx, j.st, time.Now())
	if err != nil {
		return err
	}
	if n > 0 {
		j.logger.InfoContext(ctx, "food applied ops removed", slog.Int64("count", n))
	}
	return nil
}
