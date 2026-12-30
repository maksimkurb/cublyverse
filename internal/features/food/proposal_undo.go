package food

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/maksimkurb/cublyverse/internal/store/db"
	"github.com/maksimkurb/cublyverse/internal/workspace"
)

// Undo of an applied proposal (DESIGN §7). The apply records every row it
// changed, before and after; an undo walks the record backwards and puts a row
// back only while it still looks as the apply left it. A row changed since is
// left alone and named in the result, as the undo of a pantry batch does.

// CodeUndoUnavailable is the 409 code of an undo with nothing to put back: the
// proposal was applied before changes were recorded, or changed nothing the
// caller may revert.
const CodeUndoUnavailable = "undo_unavailable"

// Kinds of recorded changes.
const (
	undoPlan     = "plan"
	undoShopAdd  = OpShopAdd
	undoShopQty  = OpShopSetQty
	undoShopHide = OpShopHide
	undoPantry   = "pantry"
	undoFeedback = "feedback"
	undoMemory   = "memory"
)

// proposalUndo is what the apply of a proposal changed, in apply order. The
// personal part (feedback, memories) is reverted only by the author.
type proposalUndo struct {
	Shared   []undoChange `json:"shared,omitempty"`
	Personal []undoChange `json:"personal,omitempty"`
}

// undoChange is one changed thing; exactly one of the pointers (or Notes) is
// set, by Kind. Label names it for a person when it cannot be put back.
type undoChange struct {
	Kind     string             `json:"kind"`
	Label    string             `json:"label"`
	Plan     *planUndo          `json:"plan,omitempty"`
	Shop     *shopUndo          `json:"shop,omitempty"`
	Pantry   *pantryBatchChange `json:"pantry,omitempty"`
	Feedback *feedbackUndo      `json:"feedback,omitempty"`
	Notes    []Note             `json:"notes,omitempty"`
}

// undoResult is what undo calls put back and what they left alone.
type undoResult struct {
	Restored        int      `json:"restored"`
	Skipped         []string `json:"skipped,omitempty"`
	SkippedPersonal []string `json:"skipped_personal,omitempty"`
}

// --- plan --------------------------------------------------------------------

type planState struct {
	ID           string          `json:"id"`
	RecipeID     string          `json:"recipe_id,omitempty"`
	Title        string          `json:"title"`
	Servings     int32           `json:"servings"`
	CookMode     string          `json:"cook_mode"`
	LeftoverOf   string          `json:"leftover_of,omitempty"`
	Status       string          `json:"status"`
	Alternatives json.RawMessage `json:"alternatives,omitempty"`
}

// planRef is a leftover the apply turned into an ordinary dish.
type planRef struct {
	ID       string `json:"id"`
	RecipeID string `json:"recipe_id,omitempty"`
}

type planUndo struct {
	Day      string     `json:"day"`
	Slot     string     `json:"slot"`
	Before   *planState `json:"before,omitempty"` // nil: the slot was empty
	After    *planState `json:"after,omitempty"`  // nil: the apply cleared it
	Promoted []planRef  `json:"promoted,omitempty"`
}

func optionalID(id pgtype.UUID) string {
	if !id.Valid {
		return ""
	}
	return workspace.FormatID(id)
}

// idOrNull parses an id of a record; an empty or broken one is NULL.
func idOrNull(s string) pgtype.UUID {
	id, err := workspace.ParseID(s)
	if err != nil {
		return pgtype.UUID{}
	}
	return id
}

func planStateOf(row db.FoodPlanEntry) *planState {
	return &planState{
		ID: workspace.FormatID(row.ID), RecipeID: optionalID(row.RecipeID), Title: row.TitleSnapshot,
		Servings: row.Servings, CookMode: row.CookMode, LeftoverOf: optionalID(row.LeftoverOf),
		Status: row.Status, Alternatives: json.RawMessage(row.Alternatives),
	}
}

// samePlan compares what a person sees of two states of a slot.
func samePlan(a, b *planState) bool {
	return a.ID == b.ID && a.RecipeID == b.RecipeID && a.Servings == b.Servings &&
		a.CookMode == b.CookMode && a.LeftoverOf == b.LeftoverOf && a.Status == b.Status
}

// leftoverRefs lists the leftovers that replacing or clearing a cooked dish
// turns into ordinary dishes.
func leftoverRefs(ctx context.Context, q *db.Queries, wid pgtype.UUID, row db.FoodPlanEntry) ([]planRef, error) {
	if row.CookMode != CookModeCook {
		return nil, nil
	}
	rows, err := q.ListFoodPlanLeftovers(ctx, db.ListFoodPlanLeftoversParams{WorkspaceID: wid, LeftoverOf: row.ID})
	if err != nil {
		return nil, fmt.Errorf("list leftovers: %w", err)
	}
	refs := make([]planRef, 0, len(rows))
	for _, r := range rows {
		refs = append(refs, planRef{ID: workspace.FormatID(r.ID), RecipeID: optionalID(r.RecipeID)})
	}
	return refs, nil
}

// revertPlan puts a slot back; false means it was changed since.
func revertPlan(ctx context.Context, q *db.Queries, wid, user pgtype.UUID, u *planUndo) (bool, error) {
	day, err := parsePlanDay(u.Day)
	if err != nil {
		return false, fmt.Errorf("undo plan day: %w", err)
	}
	date := pgtype.Date{Time: day, Valid: true}
	row, err := q.GetFoodPlanEntry(ctx, db.GetFoodPlanEntryParams{WorkspaceID: wid, Day: date, Slot: u.Slot})
	exists := err == nil
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return false, fmt.Errorf("read plan entry: %w", err)
	}
	if u.After == nil {
		if exists {
			return false, nil
		}
		b := u.Before
		n, err := q.InsertFoodPlanEntryWithID(ctx, db.InsertFoodPlanEntryWithIDParams{
			ID: idOrNull(b.ID), WorkspaceID: wid, Day: date, Slot: u.Slot, RecipeID: idOrNull(b.RecipeID),
			TitleSnapshot: b.Title, Servings: b.Servings, CookMode: b.CookMode, LeftoverOf: idOrNull(b.LeftoverOf),
			Status: b.Status, Alternatives: []byte(b.Alternatives), UpdatedBy: user,
		})
		if err != nil {
			return false, fmt.Errorf("restore plan entry: %w", err)
		}
		if n == 0 {
			return false, nil
		}
		return true, relinkLeftovers(ctx, q, wid, idOrNull(b.ID), u.Promoted)
	}
	if !exists || !samePlan(planStateOf(row), u.After) {
		return false, nil
	}
	// Leftovers hanging on the dish appeared after the apply: somebody built
	// on it.
	built, err := q.ListFoodPlanLeftovers(ctx, db.ListFoodPlanLeftoversParams{WorkspaceID: wid, LeftoverOf: row.ID})
	if err != nil {
		return false, fmt.Errorf("list leftovers: %w", err)
	}
	if len(built) > 0 {
		return false, nil
	}
	if u.Before == nil {
		if _, err := q.DeleteFoodPlanEntry(ctx, db.DeleteFoodPlanEntryParams{WorkspaceID: wid, Day: date, Slot: u.Slot}); err != nil {
			return false, fmt.Errorf("delete plan entry: %w", err)
		}
		return true, nil
	}
	b := u.Before
	if err := q.RestoreFoodPlanEntry(ctx, db.RestoreFoodPlanEntryParams{
		WorkspaceID: wid, ID: row.ID, RecipeID: idOrNull(b.RecipeID), TitleSnapshot: b.Title, Servings: b.Servings,
		CookMode: b.CookMode, LeftoverOf: idOrNull(b.LeftoverOf), Status: b.Status,
		Alternatives: []byte(b.Alternatives), UpdatedBy: user,
	}); err != nil {
		return false, fmt.Errorf("restore plan entry: %w", err)
	}
	return true, relinkLeftovers(ctx, q, wid, row.ID, u.Promoted)
}

func relinkLeftovers(ctx context.Context, q *db.Queries, wid, cook pgtype.UUID, refs []planRef) error {
	for _, ref := range refs {
		if err := q.RelinkFoodPlanLeftover(ctx, db.RelinkFoodPlanLeftoverParams{
			WorkspaceID: wid, ID: idOrNull(ref.ID), LeftoverOf: cook, RecipeID: idOrNull(ref.RecipeID),
		}); err != nil {
			return fmt.Errorf("relink leftover: %w", err)
		}
	}
	return nil
}

// --- shopping ----------------------------------------------------------------

type shopLine struct {
	ID           string    `json:"id"`
	IngredientID string    `json:"ingredient_id,omitempty"`
	Name         string    `json:"name"`
	Qty          *float64  `json:"qty,omitempty"`
	Unit         *string   `json:"unit,omitempty"`
	AddedBy      string    `json:"added_by,omitempty"`
	Origin       string    `json:"origin"`
	CreatedAt    time.Time `json:"created_at"`
	UpdatedAt    time.Time `json:"updated_at"`
}

type shopOverride struct {
	Qty    *float64 `json:"qty,omitempty"`
	Unit   *string  `json:"unit,omitempty"`
	Hidden bool     `json:"hidden,omitempty"`
}

type shopPurchase struct {
	ID        string    `json:"id"`
	Qty       *float64  `json:"qty,omitempty"`
	Unit      *string   `json:"unit,omitempty"`
	BoughtBy  string    `json:"bought_by,omitempty"`
	BoughtAt  time.Time `json:"bought_at"`
	PantryIDs []string  `json:"pantry_ids,omitempty"`
}

// shopState is everything stored about one product of the «Купить» list.
type shopState struct {
	Lines    []shopLine    `json:"lines,omitempty"`
	Override *shopOverride `json:"override,omitempty"`
	Purchase *shopPurchase `json:"purchase,omitempty"`
}

// shopUndo is one shopping step: the product, the line it added or the
// quantity edit it wrote, and what it removed.
type shopUndo struct {
	Key     string        `json:"key"`
	Added   *shopLine     `json:"added,omitempty"`
	Set     *shopOverride `json:"set,omitempty"`
	Removed shopState     `json:"removed"`
}

func shopLineOf(m db.FoodShoppingManual) shopLine {
	return shopLine{
		ID: workspace.FormatID(m.ID), IngredientID: optionalID(m.IngredientID), Name: m.Name, Qty: m.Qty, Unit: m.Unit,
		AddedBy: optionalID(m.AddedBy), Origin: m.Origin, CreatedAt: m.CreatedAt, UpdatedAt: m.UpdatedAt,
	}
}

// readShopState locks and reads what is stored about one product.
func readShopState(ctx context.Context, q *db.Queries, wid pgtype.UUID, key string) (shopState, error) {
	var out shopState
	rows, err := q.LockFoodShoppingManual(ctx, wid)
	if err != nil {
		return out, fmt.Errorf("list manual lines: %w", err)
	}
	for _, m := range rows {
		if shoppingKeyOfManual(m.IngredientID, m.Name) == key {
			out.Lines = append(out.Lines, shopLineOf(m))
		}
	}
	o, err := q.LockFoodShoppingOverride(ctx, db.LockFoodShoppingOverrideParams{WorkspaceID: wid, ProductKey: key})
	switch {
	case err == nil:
		out.Override = &shopOverride{Qty: o.Qty, Unit: o.Unit, Hidden: o.Hidden}
	case !errors.Is(err, pgx.ErrNoRows):
		return out, fmt.Errorf("read override: %w", err)
	}
	p, err := q.GetFoodPurchase(ctx, db.GetFoodPurchaseParams{WorkspaceID: wid, ProductKey: key})
	if errors.Is(err, pgx.ErrNoRows) {
		return out, nil
	}
	if err != nil {
		return out, fmt.Errorf("read bought mark: %w", err)
	}
	out.Purchase = &shopPurchase{
		ID: workspace.FormatID(p.ID), Qty: p.Qty, Unit: p.Unit, BoughtBy: optionalID(p.BoughtBy), BoughtAt: p.BoughtAt,
	}
	home, err := q.ListFoodPantryByPurchase(ctx, db.ListFoodPantryByPurchaseParams{WorkspaceID: wid, PurchaseID: p.ID})
	if err != nil {
		return out, fmt.Errorf("list bought rows: %w", err)
	}
	for _, r := range home {
		out.Purchase.PantryIDs = append(out.Purchase.PantryIDs, workspace.FormatID(r.ID))
	}
	return out, nil
}

// restoreShopState writes removed lines, the edit and the bought mark back.
func restoreShopState(ctx context.Context, q *db.Queries, wid pgtype.UUID, key string, s shopState) error {
	for _, l := range s.Lines {
		if err := q.RestoreFoodShoppingManual(ctx, db.RestoreFoodShoppingManualParams{
			ID: idOrNull(l.ID), WorkspaceID: wid, IngredientID: idOrNull(l.IngredientID), Name: l.Name,
			Qty: l.Qty, Unit: l.Unit, AddedBy: idOrNull(l.AddedBy), Origin: l.Origin,
			CreatedAt: l.CreatedAt, UpdatedAt: l.UpdatedAt,
		}); err != nil {
			return fmt.Errorf("restore shopping line: %w", err)
		}
	}
	if o := s.Override; o != nil {
		if _, err := q.UpsertFoodShoppingOverride(ctx, db.UpsertFoodShoppingOverrideParams{
			WorkspaceID: wid, ProductKey: key, Qty: o.Qty, Unit: o.Unit, Hidden: o.Hidden,
		}); err != nil {
			return fmt.Errorf("restore override: %w", err)
		}
	}
	p := s.Purchase
	if p == nil {
		return nil
	}
	if err := q.RestoreFoodPurchase(ctx, db.RestoreFoodPurchaseParams{
		ID: idOrNull(p.ID), WorkspaceID: wid, ProductKey: key, Qty: p.Qty, Unit: p.Unit,
		BoughtBy: idOrNull(p.BoughtBy), BoughtAt: p.BoughtAt,
	}); err != nil {
		return fmt.Errorf("restore bought mark: %w", err)
	}
	if len(p.PantryIDs) == 0 {
		return nil
	}
	ids := make([]pgtype.UUID, 0, len(p.PantryIDs))
	for _, id := range p.PantryIDs {
		ids = append(ids, idOrNull(id))
	}
	if err := q.RelinkFoodPantryPurchase(ctx, db.RelinkFoodPantryPurchaseParams{
		PurchaseID: idOrNull(p.ID), WorkspaceID: wid, Ids: ids,
	}); err != nil {
		return fmt.Errorf("relink bought rows: %w", err)
	}
	return nil
}

func equalPtr[T comparable](a, b *T) bool {
	if a == nil || b == nil {
		return a == nil && b == nil
	}
	return *a == *b
}

func sameOverride(a, b *shopOverride) bool {
	if a == nil || b == nil {
		return a == nil && b == nil
	}
	return equalPtr(a.Qty, b.Qty) && equalPtr(a.Unit, b.Unit) && a.Hidden == b.Hidden
}

// revertShop undoes one shopping step. Reverted false with skipped false means
// there was nothing left to do.
func revertShop(ctx context.Context, q *db.Queries, wid pgtype.UUID, kind string, u *shopUndo) (reverted, skipped bool, err error) {
	now, err := readShopState(ctx, q, wid, u.Key)
	if err != nil {
		return false, false, err
	}
	switch kind {
	case undoShopAdd:
		i := slices.IndexFunc(now.Lines, func(l shopLine) bool { return l.ID == u.Added.ID })
		if i < 0 {
			return false, false, nil
		}
		line := now.Lines[i]
		// An edit of the line, or of the total and the mark of its product,
		// means somebody worked with it since.
		if line.Name != u.Added.Name || line.IngredientID != u.Added.IngredientID ||
			!equalPtr(line.Qty, u.Added.Qty) || !equalPtr(line.Unit, u.Added.Unit) ||
			now.Override != nil || now.Purchase != nil {
			return false, true, nil
		}
		// Only the added line goes: a line that was there before keeps its
		// quantity.
		if _, err := q.DeleteFoodShoppingManual(ctx, db.DeleteFoodShoppingManualParams{WorkspaceID: wid, ID: idOrNull(line.ID)}); err != nil {
			return false, false, fmt.Errorf("delete shopping line: %w", err)
		}
		return true, false, restoreShopState(ctx, q, wid, u.Key, u.Removed)
	case undoShopQty:
		if sameOverride(now.Override, u.Removed.Override) {
			return false, false, nil
		}
		if !sameOverride(now.Override, u.Set) {
			return false, true, nil
		}
		if u.Removed.Override == nil {
			if _, err := q.DeleteFoodShoppingOverride(ctx, db.DeleteFoodShoppingOverrideParams{WorkspaceID: wid, ProductKey: u.Key}); err != nil {
				return false, false, fmt.Errorf("clear shopping override: %w", err)
			}
			return true, false, nil
		}
		return true, false, restoreShopState(ctx, q, wid, u.Key, shopState{Override: u.Removed.Override})
	case undoShopHide:
		// Somebody put the product back since: a second copy would double it.
		if len(now.Lines) > 0 || now.Override != nil {
			return false, true, nil
		}
		return true, false, restoreShopState(ctx, q, wid, u.Key, u.Removed)
	}
	return false, false, fmt.Errorf("unknown shopping change %q", kind)
}

// --- feedback and memories ---------------------------------------------------

type feedbackMark struct {
	Stars  *int16  `json:"stars,omitempty"`
	Never  bool    `json:"never,omitempty"`
	Reason *string `json:"reason,omitempty"`
	Note   *string `json:"note,omitempty"`
}

type feedbackUndo struct {
	RecipeID    string        `json:"recipe_id"`
	Before      *feedbackMark `json:"before,omitempty"`
	After       *feedbackMark `json:"after,omitempty"`
	NotesBefore []Note        `json:"notes_before,omitempty"`
	NotesAfter  []Note        `json:"notes_after,omitempty"`
}

// lockNotes reads the notes of a member, locking their settings row.
func lockNotes(ctx context.Context, q *db.Queries, wid, uid pgtype.UUID) (db.FoodMemberPref, []Note, error) {
	if err := q.EnsureFoodMemberPrefs(ctx, db.EnsureFoodMemberPrefsParams{WorkspaceID: wid, UserID: uid}); err != nil {
		return db.FoodMemberPref{}, nil, fmt.Errorf("ensure member prefs: %w", err)
	}
	row, err := q.LockFoodMemberPrefs(ctx, db.LockFoodMemberPrefsParams{WorkspaceID: wid, UserID: uid})
	if err != nil {
		return db.FoodMemberPref{}, nil, fmt.Errorf("lock member prefs: %w", err)
	}
	var notes []Note
	if err := json.Unmarshal(row.Notes, &notes); err != nil {
		return db.FoodMemberPref{}, nil, fmt.Errorf("decode notes: %w", err)
	}
	return row, notes, nil
}

func storeNotes(ctx context.Context, q *db.Queries, row db.FoodMemberPref, notes []Note) error {
	if notes == nil {
		notes = []Note{}
	}
	encoded, err := json.Marshal(notes)
	if err != nil {
		return fmt.Errorf("encode notes: %w", err)
	}
	return q.UpdateFoodMemberPrefs(ctx, db.UpdateFoodMemberPrefsParams{
		WorkspaceID: row.WorkspaceID, UserID: row.UserID,
		Allergens: row.Allergens, NeverIngredients: row.NeverIngredients,
		DislikeIngredients: row.DislikeIngredients, Notes: encoded,
		Notify: row.Notify, OnboardedAt: row.OnboardedAt,
	})
}

// readFeedback reads the member's mark of a recipe and the notes it manages.
func readFeedback(ctx context.Context, q *db.Queries, wid, uid, rid pgtype.UUID) (*feedbackMark, []Note, error) {
	_, notes, err := lockNotes(ctx, q, wid, uid)
	if err != nil {
		return nil, nil, err
	}
	recipe := workspace.FormatID(rid)
	var tagged []Note
	for _, n := range notes {
		if n.Source == FeedbackNoteSource && n.RecipeID == recipe {
			tagged = append(tagged, n)
		}
	}
	row, err := q.GetFoodFeedback(ctx, db.GetFoodFeedbackParams{WorkspaceID: wid, RecipeID: rid, UserID: uid})
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, tagged, nil
	}
	if err != nil {
		return nil, nil, fmt.Errorf("read feedback: %w", err)
	}
	return &feedbackMark{Stars: row.Stars, Never: row.NeverSuggest, Reason: row.Reason, Note: row.Note}, tagged, nil
}

func sameFeedback(a, b *feedbackMark) bool {
	if a == nil || b == nil {
		return a == nil && b == nil
	}
	return equalPtr(a.Stars, b.Stars) && a.Never == b.Never && equalPtr(a.Reason, b.Reason) && equalPtr(a.Note, b.Note)
}

func noteTexts(notes []Note) string {
	texts := make([]string, 0, len(notes))
	for _, n := range notes {
		texts = append(texts, n.Text)
	}
	return strings.Join(texts, "\x00")
}

// revertFeedback puts the author's mark of a recipe back; false means it was
// changed since.
func revertFeedback(ctx context.Context, q *db.Queries, wid, uid pgtype.UUID, u *feedbackUndo) (bool, error) {
	rid := idOrNull(u.RecipeID)
	now, tagged, err := readFeedback(ctx, q, wid, uid, rid)
	if err != nil {
		return false, err
	}
	if !sameFeedback(now, u.After) || noteTexts(tagged) != noteTexts(u.NotesAfter) {
		return false, nil
	}
	if b := u.Before; b == nil {
		if _, err := q.DeleteFoodFeedback(ctx, db.DeleteFoodFeedbackParams{WorkspaceID: wid, RecipeID: rid, UserID: uid}); err != nil {
			return false, fmt.Errorf("delete feedback: %w", err)
		}
	} else if _, err := q.UpsertFoodFeedback(ctx, db.UpsertFoodFeedbackParams{
		WorkspaceID: wid, RecipeID: rid, UserID: uid,
		Stars: b.Stars, NeverSuggest: b.Never, Reason: b.Reason, Note: b.Note,
	}); err != nil {
		return false, fmt.Errorf("restore feedback: %w", err)
	}
	row, notes, err := lockNotes(ctx, q, wid, uid)
	if err != nil {
		return false, err
	}
	recipe := workspace.FormatID(rid)
	notes = slices.DeleteFunc(notes, func(n Note) bool { return n.Source == FeedbackNoteSource && n.RecipeID == recipe })
	return true, storeNotes(ctx, q, row, append(notes, u.NotesBefore...))
}

// revertMemories forgets the notes the apply saved; an edited one is kept.
func revertMemories(ctx context.Context, q *db.Queries, wid, uid pgtype.UUID, saved []Note) (reverted int, skipped []string, err error) {
	row, notes, err := lockNotes(ctx, q, wid, uid)
	if err != nil {
		return 0, nil, err
	}
	for _, m := range saved {
		i := slices.IndexFunc(notes, func(n Note) bool { return n.ID == m.ID })
		switch {
		case i < 0:
		case notes[i].Text != m.Text:
			skipped = append(skipped, notes[i].Text)
		default:
			notes = slices.Delete(notes, i, i+1)
			reverted++
		}
	}
	return reverted, skipped, storeNotes(ctx, q, row, notes)
}

// --- recording ---------------------------------------------------------------

// noChanges finishes the watch of a step that stores nothing to put back.
func noChanges() ([]undoChange, error) { return nil, nil }

// watchOp remembers what one operation is about to touch. The returned function
// is called after the operation and describes what it changed.
func (s *Service) watchOp(ctx context.Context, q *db.Queries, wid, authorID pgtype.UUID, op ProposalOp) (func() ([]undoChange, error), error) {
	switch op.Op {
	case OpPlanSet, OpPlanClear:
		return watchPlan(ctx, q, wid, op)
	case OpShopAdd, OpShopSetQty, OpShopHide:
		return s.watchShop(ctx, q, wid, op)
	case OpPantryUpsert, OpPantryLevel:
		return watchPantry(ctx, q, wid)
	case OpFeedbackSet:
		return watchFeedback(ctx, q, wid, authorID, op)
	}
	return noChanges, nil
}

func readPlanSlot(ctx context.Context, q *db.Queries, wid pgtype.UUID, date pgtype.Date, slot string) (*db.FoodPlanEntry, error) {
	row, err := q.GetFoodPlanEntry(ctx, db.GetFoodPlanEntryParams{WorkspaceID: wid, Day: date, Slot: slot})
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("read plan entry: %w", err)
	}
	return &row, nil
}

func watchPlan(ctx context.Context, q *db.Queries, wid pgtype.UUID, op ProposalOp) (func() ([]undoChange, error), error) {
	day, err := parsePlanDay(opString(op.Day))
	if err != nil {
		return nil, err
	}
	date := pgtype.Date{Time: day, Valid: true}
	slot := opString(op.Slot)
	row, err := readPlanSlot(ctx, q, wid, date, slot)
	if err != nil {
		return nil, err
	}
	u := &planUndo{Day: opString(op.Day), Slot: slot}
	if row != nil {
		u.Before = planStateOf(*row)
		if u.Promoted, err = leftoverRefs(ctx, q, wid, *row); err != nil {
			return nil, err
		}
	}
	return func() ([]undoChange, error) {
		now, err := readPlanSlot(ctx, q, wid, date, slot)
		if err != nil {
			return nil, err
		}
		if now != nil {
			u.After = planStateOf(*now)
		}
		switch {
		case u.Before == nil && u.After == nil:
			return nil, nil
		case u.Before != nil && u.After != nil && samePlan(u.Before, u.After):
			return nil, nil
		}
		label := ""
		if u.After != nil {
			label = u.After.Title
		} else {
			label = u.Before.Title
		}
		return []undoChange{{Kind: undoPlan, Label: label, Plan: u}}, nil
	}, nil
}

func (s *Service) watchShop(ctx context.Context, q *db.Queries, wid pgtype.UUID, op ProposalOp) (func() ([]undoChange, error), error) {
	var key string
	if op.Op == OpShopAdd {
		name := strings.TrimSpace(opString(op.Name))
		key = shoppingKeyOfManual(s.opIngredient(ctx, op.IngredientID, name), name)
	} else {
		var err error
		if key, err = checkProductKey(opString(op.ProductKey)); err != nil {
			return nil, err
		}
	}
	before, err := readShopState(ctx, q, wid, key)
	if err != nil {
		return nil, err
	}
	return func() ([]undoChange, error) {
		after, err := readShopState(ctx, q, wid, key)
		if err != nil {
			return nil, err
		}
		u := &shopUndo{Key: key}
		has := func(lines []shopLine, id string) bool {
			return slices.ContainsFunc(lines, func(l shopLine) bool { return l.ID == id })
		}
		for _, l := range before.Lines {
			if !has(after.Lines, l.ID) {
				u.Removed.Lines = append(u.Removed.Lines, l)
			}
		}
		for _, l := range after.Lines {
			if !has(before.Lines, l.ID) {
				added := l
				u.Added = &added
			}
		}
		if !sameOverride(before.Override, after.Override) {
			u.Removed.Override, u.Set = before.Override, after.Override
		}
		if before.Purchase != nil && after.Purchase == nil {
			u.Removed.Purchase = before.Purchase
		}
		switch op.Op {
		case OpShopAdd:
			if u.Added == nil {
				return nil, nil
			}
		case OpShopSetQty:
			if sameOverride(before.Override, after.Override) {
				return nil, nil
			}
		case OpShopHide:
			if len(u.Removed.Lines) == 0 && u.Removed.Override == nil {
				return nil, nil
			}
		}
		label := opString(op.Name)
		if label == "" && len(before.Lines) > 0 {
			label = before.Lines[0].Name
		}
		if label == "" {
			label = strings.TrimPrefix(key, "name:")
		}
		return []undoChange{{Kind: op.Op, Label: label, Shop: u}}, nil
	}, nil
}

func watchPantry(ctx context.Context, q *db.Queries, wid pgtype.UUID) (func() ([]undoChange, error), error) {
	rows, err := q.LockFoodPantryItems(ctx, wid)
	if err != nil {
		return nil, fmt.Errorf("lock pantry: %w", err)
	}
	before := make(map[string]pantryState, len(rows))
	for _, r := range rows {
		before[workspace.FormatID(r.ID)] = stateOf(r)
	}
	return func() ([]undoChange, error) {
		rows, err := q.LockFoodPantryItems(ctx, wid)
		if err != nil {
			return nil, fmt.Errorf("lock pantry: %w", err)
		}
		var out []undoChange
		for _, r := range rows {
			id, after := workspace.FormatID(r.ID), stateOf(r)
			change := &pantryBatchChange{ID: id, After: &after}
			if old, ok := before[id]; ok {
				if sameState(old, after) {
					continue
				}
				change.Before = &old
			}
			out = append(out, undoChange{Kind: undoPantry, Label: after.Name, Pantry: change})
		}
		return out, nil
	}, nil
}

func watchFeedback(ctx context.Context, q *db.Queries, wid, uid pgtype.UUID, op ProposalOp) (func() ([]undoChange, error), error) {
	rid, err := workspace.ParseID(opString(op.RecipeID))
	if err != nil {
		return nil, fmt.Errorf("feedback recipe id: %w", err)
	}
	u := &feedbackUndo{RecipeID: workspace.FormatID(rid)}
	if u.Before, u.NotesBefore, err = readFeedback(ctx, q, wid, uid, rid); err != nil {
		return nil, err
	}
	return func() ([]undoChange, error) {
		if u.After, u.NotesAfter, err = readFeedback(ctx, q, wid, uid, rid); err != nil {
			return nil, err
		}
		if sameFeedback(u.Before, u.After) && noteTexts(u.NotesBefore) == noteTexts(u.NotesAfter) {
			return nil, nil
		}
		label := opString(op.Name)
		if label == "" {
			label = "оценка рецепта"
		}
		return []undoChange{{Kind: undoFeedback, Label: label, Feedback: u}}, nil
	}, nil
}

// watchMemories finds the notes an append adds.
func watchMemories(ctx context.Context, q *db.Queries, wid, uid pgtype.UUID) (func() ([]undoChange, error), error) {
	_, before, err := lockNotes(ctx, q, wid, uid)
	if err != nil {
		return nil, err
	}
	return func() ([]undoChange, error) {
		_, after, err := lockNotes(ctx, q, wid, uid)
		if err != nil {
			return nil, err
		}
		var added []Note
		for _, n := range after {
			if !slices.ContainsFunc(before, func(b Note) bool { return b.ID == n.ID }) {
				added = append(added, n)
			}
		}
		if len(added) == 0 {
			return nil, nil
		}
		return []undoChange{{Kind: undoMemory, Label: added[0].Text, Notes: added}}, nil
	}, nil
}

// --- the undo ----------------------------------------------------------------

// revertChanges walks the record backwards and counts what came back.
func revertChanges(ctx context.Context, q *db.Queries, wid, author, user pgtype.UUID, changes []undoChange, kinds map[string]bool) (restored int, skipped []string, err error) {
	for i := len(changes) - 1; i >= 0; i-- {
		c := changes[i]
		var done, changed bool
		kind := ""
		switch c.Kind {
		case undoPlan:
			kind = NotifyPlan
			done, err = revertPlan(ctx, q, wid, user, c.Plan)
			changed = !done
		case undoShopAdd, undoShopQty, undoShopHide:
			kind = NotifyShopping
			done, changed, err = revertShop(ctx, q, wid, c.Kind, c.Shop)
		case undoPantry:
			kind = "pantry"
			done, changed, err = revertPantry(ctx, q, wid, user, *c.Pantry)
		case undoFeedback:
			kind = NotifyFeedback
			done, err = revertFeedback(ctx, q, wid, author, c.Feedback)
			changed = !done
		case undoMemory:
			n, kept, err := revertMemories(ctx, q, wid, author, c.Notes)
			if err != nil {
				return 0, nil, err
			}
			restored += n
			skipped = append(skipped, kept...)
			if n > 0 {
				kinds[NotifyPrefs] = true
			}
			continue
		default:
			err = fmt.Errorf("unknown undo change %q", c.Kind)
		}
		if err != nil {
			return 0, nil, err
		}
		if done {
			restored++
			kinds[kind] = true
		}
		if changed {
			skipped = append(skipped, c.Label)
		}
	}
	return restored, skipped, nil
}

// revertPantry undoes one «Дома» row with the rules of the pantry batch undo.
func revertPantry(ctx context.Context, q *db.Queries, wid, user pgtype.UUID, c pantryBatchChange) (reverted, skipped bool, err error) {
	rows, err := q.LockFoodPantryItems(ctx, wid)
	if err != nil {
		return false, false, fmt.Errorf("lock pantry: %w", err)
	}
	current := make(map[string]db.FoodPantryItem, len(rows))
	for _, r := range rows {
		current[workspace.FormatID(r.ID)] = r
	}
	var out PantryUndoResult
	if err := undoPantryChange(ctx, q, wid, user, c, current, &out); err != nil {
		return false, false, err
	}
	return out.Undone > 0, len(out.Skipped) > 0, nil
}

// UndoProposal puts back what applying a proposal changed. Any member may
// revert the shared part; memories and feedback are reverted only by their
// author. Rows changed since are left alone and listed in UndoSkipped. A
// second call does nothing.
func (s *Service) UndoProposal(ctx context.Context, userID, workspaceID, proposalID string) (Proposal, error) {
	if _, err := s.Space(ctx, userID, workspaceID); err != nil {
		return Proposal{}, err
	}
	wid, pid, err := parseSpaceRow(workspaceID, proposalID)
	if err != nil {
		return Proposal{}, workspace.ErrNotFound
	}
	user, err := workspace.ParseID(userID)
	if err != nil {
		return Proposal{}, workspace.ErrNotFound
	}
	var out db.FoodProposal
	var kinds map[string]bool
	err = s.st.InTx(ctx, func(q *db.Queries) error {
		kinds = map[string]bool{}
		locked, err := q.LockFoodProposal(ctx, db.LockFoodProposalParams{ID: pid, WorkspaceID: wid})
		if errors.Is(err, pgx.ErrNoRows) {
			return workspace.ErrNotFound
		}
		if err != nil {
			return fmt.Errorf("lock proposal: %w", err)
		}
		out = locked
		if locked.Status != "applied" && locked.Status != "undone" {
			return invalid("Это предложение не применялось — возвращать нечего.")
		}
		var rec proposalUndo
		if locked.Undo != nil {
			if err := json.Unmarshal(locked.Undo, &rec); err != nil {
				return fmt.Errorf("decode proposal undo: %w", err)
			}
		}
		shared := locked.Status == "applied" && len(rec.Shared) > 0
		personal := locked.UserID == user && locked.PersonalStatus == "applied" && len(rec.Personal) > 0
		if !shared && !personal {
			if locked.Status == "undone" {
				return nil
			}
			return NewConflict(CodeUndoUnavailable)
		}
		var result undoResult
		if locked.UndoResult != nil {
			if err := json.Unmarshal(locked.UndoResult, &result); err != nil {
				return fmt.Errorf("decode undo result: %w", err)
			}
		}
		personalStatus := locked.PersonalStatus
		if personal {
			n, skipped, err := revertChanges(ctx, q, wid, locked.UserID, user, rec.Personal, kinds)
			if err != nil {
				return err
			}
			result.Restored += n
			result.SkippedPersonal = append(result.SkippedPersonal, skipped...)
			rec.Personal, personalStatus = nil, "undone"
		}
		if shared {
			n, skipped, err := revertChanges(ctx, q, wid, locked.UserID, user, rec.Shared, kinds)
			if err != nil {
				return err
			}
			result.Restored += n
			result.Skipped = append(result.Skipped, skipped...)
			rec.Shared = nil
		}
		recRaw, err := json.Marshal(rec)
		if err != nil {
			return fmt.Errorf("encode proposal undo: %w", err)
		}
		resultRaw, err := json.Marshal(result)
		if err != nil {
			return fmt.Errorf("encode undo result: %w", err)
		}
		updated, err := q.MarkFoodProposalUndone(ctx, db.MarkFoodProposalUndoneParams{
			ID: pid, WorkspaceID: wid, Status: "undone", PersonalStatus: personalStatus,
			Undo: recRaw, UndoResult: resultRaw,
		})
		if err != nil {
			return fmt.Errorf("mark proposal undone: %w", err)
		}
		out = updated
		return nil
	})
	if err != nil {
		return Proposal{}, err
	}
	s.notify(ctx, workspaceID, NotifyProposal)
	for k := range kinds {
		s.notify(ctx, workspaceID, k)
	}
	p, err := proposalRowToAPI(out, s.proposalAuthorName(ctx, wid, out.UserID))
	if err != nil {
		return Proposal{}, err
	}
	return p.RedactedForCaller(userID), nil
}

// storeUndo saves the changes of an apply with the proposal.
func storeUndo(ctx context.Context, q *db.Queries, wid, pid pgtype.UUID, rec proposalUndo) (db.FoodProposal, error) {
	raw, err := json.Marshal(rec)
	if err != nil {
		return db.FoodProposal{}, fmt.Errorf("encode proposal undo: %w", err)
	}
	row, err := q.SetFoodProposalUndo(ctx, db.SetFoodProposalUndoParams{ID: pid, WorkspaceID: wid, Undo: raw})
	if err != nil {
		return db.FoodProposal{}, fmt.Errorf("store proposal undo: %w", err)
	}
	return row, nil
}
