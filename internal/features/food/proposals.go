package food

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/maksimkurb/cublyverse/internal/features/food/shopping"
	"github.com/maksimkurb/cublyverse/internal/features/food/units"
	"github.com/maksimkurb/cublyverse/internal/store"
	"github.com/maksimkurb/cublyverse/internal/store/db"
	"github.com/maksimkurb/cublyverse/internal/workspace"
)

// Proposal notifier kind (DESIGN §6): pending suggestions ride in the snapshot
// and their changes arrive as change events with entity "proposal".
const NotifyProposal = "proposal"

// Proposal limits and lifetimes (DESIGN §7, story F9-2).
const (
	// MaxProposalOps is the most operations one proposal may carry. 48
	// leaves room for a whole-week rebuild (7 days × 3 meals = 21 plan.set,
	// plus snack/shop steps) in one card.
	MaxProposalOps = 48
	// MaxPendingProposals is the most pending proposals one author may have.
	MaxPendingProposals = 20
	// ProposalTTL is how long a proposal waits for a person (then expired).
	ProposalTTL = 48 * time.Hour
	// ProposalTranscriptTTL is how long the transcript is kept (then purged).
	ProposalTranscriptTTL = 30 * 24 * time.Hour
)

// CodeShopChanged is the 409 code when a shopping row a proposal step needs
// is gone from the computed "Купить" list.
const CodeShopChanged = "shop_changed"

// lockKeyProposals is the advisory lock key of the hourly expiry job within
// LockClassFood.
const lockKeyProposals int32 = 3

// Proposal operation codes (DESIGN §7).
const (
	OpPlanSet      = "plan.set"
	OpPlanClear    = "plan.clear"
	OpShopAdd      = "shop.add"
	OpShopSetQty   = "shop.set_qty"
	OpShopHide     = "shop.hide"
	OpPantryUpsert = "pantry.upsert"
	OpPantryLevel  = "pantry.level"
	OpFeedbackSet  = "feedback.set"
)

// ProposalOp is one step of a proposal. Only the fields of its op are set;
// the rest stay nil. JSON field names match the DESIGN §7 operation shapes.
type ProposalOp struct {
	Op string `json:"op"`
	// plan.set / plan.clear
	Day            *string `json:"day,omitempty"`
	Slot           *string `json:"slot,omitempty"`
	RecipeID       *string `json:"recipe_id,omitempty"`
	Servings       *int    `json:"servings,omitempty"`
	ExpectRecipeID *string `json:"expect_recipe_id,omitempty"`
	// shop.add / shop.set_qty / shop.hide
	Week         *string  `json:"week,omitempty"`
	Name         *string  `json:"name,omitempty"`
	IngredientID *string  `json:"ingredient_id,omitempty"`
	Qty          *float64 `json:"qty,omitempty"`
	Unit         *string  `json:"unit,omitempty"`
	ProductKey   *string  `json:"product_key,omitempty"`
	Hidden       *bool    `json:"hidden,omitempty"`
	// pantry.upsert / pantry.level
	PantryID  *string `json:"pantry_id,omitempty"`
	Level     *string `json:"level,omitempty"`
	Location  *string `json:"location,omitempty"`
	ExpiresOn *string `json:"expires_on,omitempty"`
	// feedback.set
	Stars        *int    `json:"stars,omitempty"`
	NeverSuggest *bool   `json:"never_suggest,omitempty"`
	Reason       *string `json:"reason,omitempty"`
}

// ProposalMemory is one "remember this" note of the author.
type ProposalMemory struct {
	Text string   `json:"text"`
	Tags []string `json:"tags"`
}

// ProposalError is the stored failure of the last apply attempt: the whole
// batch was rolled back and the proposal stays pending.
type ProposalError struct {
	Code    string `json:"code"`
	OpIndex *int   `json:"op_index,omitempty"`
	Reason  string `json:"reason,omitempty"`
}

// Proposal is a suggestion of the agent that a person confirms.
type Proposal struct {
	ID             string
	WorkspaceID    string
	AuthorID       string
	AuthorName     string
	Source         string
	Screen         *string
	Transcript     *string
	Explanation    string
	Ops            []ProposalOp
	Memories       []ProposalMemory
	Status         string
	PersonalStatus string
	Error          *ProposalError
	CreatedAt      time.Time
	ApplyUntil     time.Time
	PurgeAt        time.Time
	UpdatedAt      time.Time

	// CanUndo tells the caller that UndoProposal would put something back.
	CanUndo bool
	// UndoRestored counts the changes undone so far; UndoSkipped names the
	// rows left alone because they were changed after the apply.
	UndoRestored int
	UndoSkipped  []string

	sharedUndo, personalUndo int
	skippedPersonal          []string
}

// ProposalInput creates a proposal (voice/MCP adapters and tests).
type ProposalInput struct {
	Source      string
	Screen      *string
	Transcript  *string
	Explanation string
	Ops         []ProposalOp
	Memories    []ProposalMemory
}

func isPersonalOp(op ProposalOp) bool { return op.Op == OpFeedbackSet }

func hasPersonalPart(ops []ProposalOp, memories []ProposalMemory) bool {
	if len(memories) > 0 {
		return true
	}
	for _, op := range ops {
		if isPersonalOp(op) {
			return true
		}
	}
	return false
}

// proposalRowToAPI converts a stored row to a Proposal.
func proposalRowToAPI(row db.FoodProposal, authorName string) (Proposal, error) {
	var ops []ProposalOp
	if err := json.Unmarshal(row.Ops, &ops); err != nil {
		return Proposal{}, fmt.Errorf("decode proposal ops: %w", err)
	}
	if ops == nil {
		ops = []ProposalOp{}
	}
	ops = normalizeProposalOpsQty(ops)
	var memories []ProposalMemory
	if err := json.Unmarshal(row.Memories, &memories); err != nil {
		return Proposal{}, fmt.Errorf("decode proposal memories: %w", err)
	}
	if memories == nil {
		memories = []ProposalMemory{}
	}
	out := Proposal{
		ID: workspace.FormatID(row.ID), WorkspaceID: workspace.FormatID(row.WorkspaceID),
		AuthorID: workspace.FormatID(row.UserID), AuthorName: authorName,
		Source: row.Source, Explanation: row.Explanation,
		Ops: ops, Memories: memories,
		Status: row.Status, PersonalStatus: row.PersonalStatus,
		CreatedAt: row.CreatedAt, ApplyUntil: row.ApplyUntil, PurgeAt: row.PurgeAt,
		UpdatedAt: row.UpdatedAt,
	}
	if row.Screen != nil {
		v := *row.Screen
		out.Screen = &v
	}
	if row.Transcript != nil {
		v := *row.Transcript
		out.Transcript = &v
	}
	if row.Error != nil {
		var perr ProposalError
		if err := json.Unmarshal(row.Error, &perr); err == nil {
			out.Error = &perr
		}
	}
	if err := out.setUndo(row); err != nil {
		return Proposal{}, err
	}
	return out, nil
}

// setUndo reads what of the apply is still to be put back and what was.
func (p *Proposal) setUndo(row db.FoodProposal) error {
	p.UndoSkipped = []string{}
	if row.Undo != nil {
		var rec proposalUndo
		if err := json.Unmarshal(row.Undo, &rec); err != nil {
			return fmt.Errorf("decode proposal undo: %w", err)
		}
		if row.Status == "applied" {
			p.sharedUndo = len(rec.Shared)
		}
		if row.PersonalStatus == "applied" {
			p.personalUndo = len(rec.Personal)
		}
	}
	if row.UndoResult != nil {
		var result undoResult
		if err := json.Unmarshal(row.UndoResult, &result); err != nil {
			return fmt.Errorf("decode undo result: %w", err)
		}
		p.UndoRestored = result.Restored
		p.UndoSkipped = append(p.UndoSkipped, result.Skipped...)
		p.skippedPersonal = result.SkippedPersonal
	}
	return nil
}

// authorNameOf reads the display name of a proposal author.
func (s *Service) proposalAuthorName(ctx context.Context, wid, uid pgtype.UUID) string {
	diets, err := s.st.Queries().ListFoodMemberDiets(ctx, wid)
	if err != nil {
		return ""
	}
	for _, m := range diets {
		if m.UserID == uid && m.DisplayName != nil {
			return *m.DisplayName
		}
	}
	return ""
}

// RedactedForCaller hides the author's private part from other members
// (DESIGN §8): no transcript, no memories, no feedback ops.
func (p Proposal) RedactedForCaller(callerID string) Proposal {
	out := p
	if p.AuthorID == callerID {
		out.CanUndo = p.sharedUndo+p.personalUndo > 0
		out.UndoSkipped = append(append([]string{}, p.UndoSkipped...), p.skippedPersonal...)
		out.skippedPersonal = nil
		return out
	}
	out.CanUndo = p.sharedUndo > 0
	out.personalUndo, out.skippedPersonal = 0, nil
	out.Transcript = nil
	out.Memories = []ProposalMemory{}
	kept := make([]ProposalOp, 0, len(p.Ops))
	for _, op := range p.Ops {
		if isPersonalOp(op) {
			continue
		}
		kept = append(kept, op)
	}
	out.Ops = kept
	return out
}

// validateProposalOps checks every operation without changing anything: known
// op, required fields, id formats, referenced rows belong to the space (or the
// catalogue for recipes), recipes are safe for every diet. A missing pantry
// row, recipe or ingredient rejects the whole proposal.
func (s *Service) validateProposalOps(ctx context.Context, wid pgtype.UUID, ops []ProposalOp, memories []ProposalMemory) error {
	if len(ops) > MaxProposalOps {
		return invalid("В предложении не больше %d операций.", MaxProposalOps)
	}
	if len(ops) == 0 && len(memories) == 0 {
		return invalid("Предложение пустое.")
	}
	for i, op := range ops {
		if err := s.validateProposalOp(ctx, wid, i, op); err != nil {
			return err
		}
	}
	for i, m := range memories {
		text := strings.TrimSpace(m.Text)
		if text == "" {
			return invalid("Заметка %d пустая.", i)
		}
		if len([]rune(text)) > maxFeedbackNoteLen {
			return invalid("Заметка %d — не длиннее %d символов.", i, maxFeedbackNoteLen)
		}
	}
	return nil
}

func (s *Service) validateProposalOp(ctx context.Context, wid pgtype.UUID, idx int, op ProposalOp) error {
	q := s.st.Queries()
	switch op.Op {
	case OpPlanSet:
		if op.Day == nil || op.Slot == nil || op.RecipeID == nil {
			return invalid("Операция %d: нужны day, slot и recipe_id.", idx)
		}
		day, err := parsePlanDay(*op.Day)
		if err != nil {
			return err
		}
		_ = day
		if !validSlot(*op.Slot) {
			return invalid("Неизвестный приём пищи «%s».", *op.Slot)
		}
		rid, err := workspace.ParseID(*op.RecipeID)
		if err != nil {
			return invalid("Операция %d: неизвестный рецепт.", idx)
		}
		if op.ExpectRecipeID != nil {
			if _, err := workspace.ParseID(*op.ExpectRecipeID); err != nil {
				return invalid("Операция %d: неизвестный ожидаемый рецепт.", idx)
			}
		}
		if op.Servings != nil && (*op.Servings < minCardServings || *op.Servings > maxCardServings) {
			return invalid("Порций должно быть от %d до %d.", minCardServings, maxCardServings)
		}
		dish, err := loadPlanDish(ctx, q, wid, rid)
		if errors.Is(err, workspace.ErrNotFound) {
			return invalid("Операция %d: рецепт не найден.", idx)
		}
		if err != nil {
			return err
		}
		diets, err := q.ListFoodMemberDiets(ctx, wid)
		if err != nil {
			return fmt.Errorf("list member diets: %w", err)
		}
		never, err := s.neverNames(ctx, diets)
		if err != nil {
			return err
		}
		if unsafeFor := unsafeForMembers(diets, dish.safety, never); len(unsafeFor) > 0 {
			return &UnsafeRecipeError{Members: unsafeFor}
		}
		return nil
	case OpPlanClear:
		if op.Day == nil || op.Slot == nil {
			return invalid("Операция %d: нужны day и slot.", idx)
		}
		if _, err := parsePlanDay(*op.Day); err != nil {
			return err
		}
		if !validSlot(*op.Slot) {
			return invalid("Неизвестный приём пищи «%s».", *op.Slot)
		}
		if op.ExpectRecipeID != nil {
			if _, err := workspace.ParseID(*op.ExpectRecipeID); err != nil {
				return invalid("Операция %d: неизвестный ожидаемый рецепт.", idx)
			}
		}
		return nil
	case OpShopAdd:
		if op.Week == nil || op.Name == nil {
			return invalid("Операция %d: нужны week и name.", idx)
		}
		if _, err := parseShoppingWeek(*op.Week); err != nil {
			return err
		}
		name := strings.TrimSpace(*op.Name)
		if name == "" {
			return invalid("Название не может быть пустым.")
		}
		if op.Qty != nil && *op.Qty < 0 {
			return invalid("Количество не может быть отрицательным.")
		}
		if op.Unit != nil && *op.Unit != "" {
			if _, err := normalizeUnit(*op.Unit); err != nil {
				return err
			}
		}
		if op.IngredientID != nil && *op.IngredientID != "" {
			if _, err := s.approvedIngredient(ctx, *op.IngredientID); err != nil {
				return err
			}
		}
		return nil
	case OpShopSetQty, OpShopHide:
		if op.Week == nil || op.ProductKey == nil {
			return invalid("Операция %d: нужны week и product_key.", idx)
		}
		key, err := checkProductKey(*op.ProductKey)
		if err != nil {
			return err
		}
		_ = key
		if _, err := parseShoppingWeek(*op.Week); err != nil {
			return err
		}
		if op.Op == OpShopSetQty {
			if op.Qty == nil {
				return invalid("Операция %d: нужно qty.", idx)
			}
			if *op.Qty < 0 {
				return invalid("Количество не может быть отрицательным.")
			}
			if op.Unit != nil && *op.Unit != "" {
				if _, err := normalizeUnit(*op.Unit); err != nil {
					return err
				}
			}
		}
		return nil
	case OpPantryUpsert:
		if op.Name == nil {
			return invalid("Операция %d: нужно name.", idx)
		}
		name := strings.TrimSpace(*op.Name)
		if name == "" {
			return invalid("Название не может быть пустым.")
		}
		if op.Qty != nil && *op.Qty < 0 {
			return invalid("Количество не может быть отрицательным.")
		}
		if op.Unit != nil && *op.Unit != "" {
			if _, err := normalizeUnit(*op.Unit); err != nil {
				return err
			}
		}
		level := "have"
		if op.Level != nil {
			level = *op.Level
		}
		if !validLevel(level) {
			return invalid("Неизвестный уровень «%s»", level)
		}
		loc := ""
		if op.Location != nil {
			loc = *op.Location
		}
		if loc != "" && !validLocation(loc) {
			return invalid("Неизвестное место «%s»", loc)
		}
		if op.IngredientID != nil && *op.IngredientID != "" {
			if _, err := s.approvedIngredient(ctx, *op.IngredientID); err != nil {
				return err
			}
		}
		if op.ExpiresOn != nil && *op.ExpiresOn != "" {
			if _, err := parsePlanDay(*op.ExpiresOn); err != nil {
				return err
			}
		}
		return nil
	case OpPantryLevel:
		if op.PantryID == nil || op.Level == nil {
			return invalid("Операция %d: нужны pantry_id и level.", idx)
		}
		if !validLevel(*op.Level) {
			return invalid("Неизвестный уровень «%s»", *op.Level)
		}
		pid, err := workspace.ParseID(*op.PantryID)
		if err != nil {
			return invalid("Операция %d: строка не найдена.", idx)
		}
		if _, err := q.GetFoodPantryItem(ctx, db.GetFoodPantryItemParams{WorkspaceID: wid, ID: pid}); err != nil {
			if errors.Is(err, pgx.ErrNoRows) {
				return invalid("Операция %d: строка не найдена.", idx)
			}
			return fmt.Errorf("read pantry item: %w", err)
		}
		return nil
	case OpFeedbackSet:
		if op.RecipeID == nil {
			return invalid("Операция %d: нужен recipe_id.", idx)
		}
		rid, err := workspace.ParseID(*op.RecipeID)
		if err != nil {
			return invalid("Операция %d: рецепт не найден.", idx)
		}
		if _, err := q.FoodRecipeCardByID(ctx, db.FoodRecipeCardByIDParams{ID: rid, WorkspaceID: wid}); err != nil {
			if errors.Is(err, pgx.ErrNoRows) {
				return invalid("Операция %d: рецепт не найден.", idx)
			}
			return fmt.Errorf("read recipe: %w", err)
		}
		if _, err := checkFeedbackStars(op.Stars); err != nil {
			return err
		}
		reason := ""
		if op.Reason != nil {
			reason = strings.TrimSpace(*op.Reason)
		}
		ingredientName := ""
		if id, ok := dislikeIngredientID(reason); ok {
			names, err := q.FoodIngredientNamesByIDs(ctx, []pgtype.UUID{id})
			if err != nil {
				return fmt.Errorf("read ingredient name: %w", err)
			}
			if len(names) == 0 {
				return invalid("Продукт для причины «не люблю» должен быть из этого рецепта.")
			}
			ingredientName = names[0].Name
		}
		parsed, err := parseFeedbackReason(reason, ingredientName)
		if err != nil {
			return err
		}
		if _, ok := dislikeIngredientID(parsed.reason); ok {
			has, err := q.RecipeHasIngredient(ctx, db.RecipeHasIngredientParams{RecipeID: rid, IngredientID: parsed.ingredient})
			if err != nil {
				return fmt.Errorf("check recipe ingredient: %w", err)
			}
			if !has {
				return invalid("Продукт для причины «не люблю» должен быть из этого рецепта.")
			}
		}
		return nil
	default:
		return invalid("Операция %d: неизвестная операция «%s».", idx, op.Op)
	}
}

// CreateProposal stores a new pending proposal of the caller. It validates
// every operation (a foreign space or row rejects the whole proposal) and the
// allergen safety without any bypass. No data changes.
func (s *Service) CreateProposal(ctx context.Context, userID, workspaceID string, in ProposalInput) (Proposal, error) {
	if _, err := s.Space(ctx, userID, workspaceID); err != nil {
		return Proposal{}, err
	}
	wid, err := workspace.ParseID(workspaceID)
	if err != nil {
		return Proposal{}, workspace.ErrNotFound
	}
	uid, err := workspace.ParseID(userID)
	if err != nil {
		return Proposal{}, workspace.ErrNotFound
	}
	switch in.Source {
	case "voice", "mcp":
	default:
		return Proposal{}, invalid("Неизвестный источник «%s».", in.Source)
	}
	if err := s.validateProposalOps(ctx, wid, in.Ops, in.Memories); err != nil {
		return Proposal{}, err
	}
	in.Ops = normalizeProposalOpsQty(in.Ops)
	n, err := s.st.Queries().CountFoodPendingByAuthor(ctx, db.CountFoodPendingByAuthorParams{WorkspaceID: wid, UserID: uid})
	if err != nil {
		return Proposal{}, fmt.Errorf("count pending proposals: %w", err)
	}
	if n >= MaxPendingProposals {
		return Proposal{}, invalid("Не больше %d ожидающих предложений.", MaxPendingProposals)
	}
	ops := s.enrichProposalOps(ctx, userID, workspaceID, wid, in.Ops)
	opsRaw, err := json.Marshal(ops)
	if err != nil {
		return Proposal{}, fmt.Errorf("encode ops: %w", err)
	}
	memRaw, err := json.Marshal(in.Memories)
	if err != nil {
		return Proposal{}, fmt.Errorf("encode memories: %w", err)
	}
	if memRaw == nil {
		memRaw = []byte("[]")
	}
	personal := "pending"
	if !hasPersonalPart(in.Ops, in.Memories) {
		personal = "none"
	}
	now := s.now()
	row, err := s.st.Queries().CreateFoodProposal(ctx, db.CreateFoodProposalParams{
		WorkspaceID: wid, UserID: uid, Source: in.Source, Screen: in.Screen,
		Transcript: in.Transcript, Explanation: in.Explanation,
		Ops: opsRaw, Memories: memRaw, Status: "pending", PersonalStatus: personal,
		ApplyUntil: now.Add(ProposalTTL),
		PurgeAt:    now.Add(ProposalTranscriptTTL),
	})
	if err != nil {
		return Proposal{}, fmt.Errorf("create proposal: %w", err)
	}
	s.notify(ctx, workspaceID, NotifyProposal)
	proposal, err := proposalRowToAPI(row, s.proposalAuthorName(ctx, wid, uid))
	if err != nil {
		return Proposal{}, err
	}
	if in.Source == "mcp" {
		// The author confirms an MCP proposal with the bot buttons (DESIGN
		// §8). Voice proposals from the WebApp are never duplicated to the
		// bot: the person is already on the confirmation screen. The send runs
		// after the commit and never fails the creation.
		s.sendProposalBotMessage(ctx, userID, workspaceID, proposal)
	}
	return proposal, nil
}

// ListProposals returns the pending proposals of the space, redacted for the
// caller (others see no transcript, memories or feedback ops).
func (s *Service) ListProposals(ctx context.Context, userID, workspaceID, status string) ([]Proposal, error) {
	if _, err := s.Space(ctx, userID, workspaceID); err != nil {
		return nil, err
	}
	wid, err := workspace.ParseID(workspaceID)
	if err != nil {
		return nil, workspace.ErrNotFound
	}
	if status == "" {
		status = "pending"
	}
	if status != "pending" {
		return nil, invalid("Статус «%s» не поддерживается.", status)
	}
	rows, err := s.st.Queries().ListFoodPendingProposals(ctx, wid)
	if err != nil {
		return nil, fmt.Errorf("list proposals: %w", err)
	}
	out := make([]Proposal, 0, len(rows))
	for _, row := range rows {
		p, err := proposalRowToAPI(row, s.proposalAuthorName(ctx, wid, row.UserID))
		if err != nil {
			return nil, err
		}
		p.Ops = s.enrichProposalOps(ctx, userID, workspaceID, wid, p.Ops)
		out = append(out, p.RedactedForCaller(userID))
	}
	return out, nil
}

// GetProposal returns one proposal, redacted for the caller.
func (s *Service) GetProposal(ctx context.Context, userID, workspaceID, proposalID string) (Proposal, error) {
	if _, err := s.Space(ctx, userID, workspaceID); err != nil {
		return Proposal{}, err
	}
	wid, pid, err := parseSpaceRow(workspaceID, proposalID)
	if err != nil {
		return Proposal{}, workspace.ErrNotFound
	}
	row, err := s.st.Queries().GetFoodProposal(ctx, db.GetFoodProposalParams{ID: pid, WorkspaceID: wid})
	if errors.Is(err, pgx.ErrNoRows) {
		return Proposal{}, workspace.ErrNotFound
	}
	if err != nil {
		return Proposal{}, fmt.Errorf("read proposal: %w", err)
	}
	p, err := proposalRowToAPI(row, s.proposalAuthorName(ctx, wid, row.UserID))
	if err != nil {
		return Proposal{}, err
	}
	p.Ops = s.enrichProposalOps(ctx, userID, workspaceID, wid, p.Ops)
	// The hourly job writes «expired»; until it runs, say it here.
	if p.Status == "pending" && s.now().After(p.ApplyUntil) {
		p.Status = "expired"
	}
	return p.RedactedForCaller(userID), nil
}

// enrichProposalOps fills the display name of operations whose JSON only
// carries an id: shop.set_qty/shop.hide name the product by its product_key
// and pantry.level names the "Дома" row by its pantry_id. The stored ops keep
// the name so the WebApp card and the bot message show «Яйца» instead of
// «ing:<uuid>»; apply never reads Name for these operations.
func (s *Service) enrichProposalOps(ctx context.Context, userID, workspaceID string, wid pgtype.UUID, ops []ProposalOp) []ProposalOp {
	out := make([]ProposalOp, len(ops))
	copy(out, ops)
	var shoppingLines []ShoppingLine
	shoppingLoaded := false
	for i := range out {
		op := &out[i]
		s.fillBareUnit(ctx, wid, op)
		if op.Name != nil && strings.TrimSpace(*op.Name) != "" {
			continue
		}
		switch op.Op {
		case OpShopSetQty, OpShopHide:
			key := opString(op.ProductKey)
			if key == "" {
				continue
			}
			if !shoppingLoaded {
				if list, err := s.ShoppingList(ctx, userID, workspaceID, ""); err == nil {
					shoppingLines = list.Lines
				}
				shoppingLoaded = true
			}
			name := s.shoppingProductName(ctx, userID, workspaceID, wid, key, shoppingLines)
			if name != "" {
				v := name
				out[i].Name = &v
			}
		case OpPantryLevel:
			pid, err := workspace.ParseID(opString(op.PantryID))
			if err != nil {
				continue
			}
			row, err := s.st.Queries().GetFoodPantryItem(ctx, db.GetFoodPantryItemParams{WorkspaceID: wid, ID: pid})
			if err == nil && row.Name != "" {
				v := row.Name
				out[i].Name = &v
			}
		}
	}
	return out
}

// fillBareUnit gives a quantity without a unit («молоко 2») the product's
// default unit, so the card the person confirms already says «2 л». A "Дома"
// row counted in packs, cans and the like keeps its unit. Best effort: on a
// failed read the operation stays as the agent wrote it.
func (s *Service) fillBareUnit(ctx context.Context, wid pgtype.UUID, op *ProposalOp) {
	if (op.Op != OpShopAdd && op.Op != OpShopSetQty && op.Op != OpPantryUpsert) || op.Qty == nil || opString(op.Unit) != "" {
		return
	}
	var ing pgtype.UUID
	if key, ok := strings.CutPrefix(opString(op.ProductKey), "ing:"); ok && op.Op == OpShopSetQty {
		ing, _ = workspace.ParseID(key)
	} else if id := opString(op.IngredientID); id != "" {
		ing, _ = workspace.ParseID(id)
	} else if id, ok, err := s.recognize(ctx, strings.TrimSpace(opString(op.Name))); err == nil && ok {
		ing = id
	}
	if !ing.Valid {
		return
	}
	if op.Op == OpPantryUpsert {
		rows, err := s.st.Queries().ListFoodPantryItems(ctx, wid)
		if err != nil {
			return
		}
		for _, r := range rows {
			if r.IngredientID == ing && r.Unit != nil && *r.Unit != "" && !units.IsBasic(*r.Unit) {
				return
			}
		}
	}
	unit, err := s.bareUnit(ctx, wid, ing, op.Qty)
	if err != nil {
		slog.WarnContext(ctx, "food default unit failed", slog.String("error", err.Error()))
		return
	}
	op.Unit = unit
}

// shoppingProductName resolves a product_key to its display name: the
// current shopping line first, then the reference ingredient, then the free
// text of a name: key.
func (s *Service) shoppingProductName(ctx context.Context, userID, workspaceID string, wid pgtype.UUID, key string, lines []ShoppingLine) string {
	_ = userID
	_ = workspaceID
	_ = wid
	for _, l := range lines {
		if l.ProductKey == key && l.Name != "" {
			return l.Name
		}
	}
	if strings.HasPrefix(key, "ing:") {
		if id, err := workspace.ParseID(strings.TrimPrefix(key, "ing:")); err == nil {
			if info, err := s.ingredientInfo(ctx, []pgtype.UUID{id}); err == nil {
				if in, ok := info[id]; ok && in.Name != "" {
					return in.Name
				}
			}
		}
		return ""
	}
	if strings.HasPrefix(key, "name:") {
		return strings.TrimPrefix(key, "name:")
	}
	return ""
}

// proposalFailure converts an apply conflict to a ConflictError with the step.
func proposalFailure(code string, opIndex int, reason string) *ConflictError {
	return &ConflictError{Code: code, OpIndex: opIndex}
}

// shoppingKeysOf returns the product keys of the computed shopping list.
func (s *Service) shoppingKeysOf(ctx context.Context, userID, workspaceID, week string) (map[string]bool, error) {
	_ = week
	list, err := s.ShoppingList(ctx, userID, workspaceID, "")
	if err != nil {
		return nil, err
	}
	out := map[string]bool{}
	for _, l := range list.Lines {
		out[l.ProductKey] = true
	}
	return out, nil
}

// applyOpsTx executes the shared (or all, for the author) operations inside tx.
// skipPersonal drops feedback ops; skipMemories drops listed memories. What
// was changed is appended to rec, for the undo.
// It returns the kinds to notify and the first failure, if any.
func (s *Service) applyOpsTx(ctx context.Context, q *db.Queries, wid, authorID, applierID pgtype.UUID, proposal Proposal, skipMemories map[int]bool, personalOnly bool, sharedOnly bool, rec *proposalUndo) (map[string]bool, *ConflictError, error) {
	kinds := map[string]bool{}
	applyShared := !personalOnly
	applyPersonal := !sharedOnly
	for i, op := range proposal.Ops {
		personal := isPersonalOp(op)
		if personal && !applyPersonal {
			continue
		}
		if !personal && !applyShared {
			continue
		}
		changed, err := s.watchOp(ctx, q, wid, authorID, op)
		if err != nil {
			return nil, nil, err
		}
		kind, cerr, err := s.applyOpTx(ctx, q, wid, authorID, applierID, i, op, proposal.Source)
		if cerr != nil || err != nil {
			return nil, cerr, err
		}
		changes, err := changed()
		if err != nil {
			return nil, nil, err
		}
		if personal {
			rec.Personal = append(rec.Personal, changes...)
		} else {
			rec.Shared = append(rec.Shared, changes...)
		}
		for k := range kind {
			kinds[k] = true
		}
	}
	if applyPersonal {
		var memories []ProposalMemory
		for i, m := range proposal.Memories {
			if skipMemories[i] {
				continue
			}
			memories = append(memories, m)
		}
		if len(memories) > 0 {
			added, err := watchMemories(ctx, q, wid, authorID)
			if err != nil {
				return nil, nil, err
			}
			if err := s.appendMemoriesTx(ctx, q, wid, authorID, proposal.Source, memories); err != nil {
				return nil, nil, err
			}
			changes, err := added()
			if err != nil {
				return nil, nil, err
			}
			rec.Personal = append(rec.Personal, changes...)
			kinds[NotifyPrefs] = true
		}
	}
	return kinds, nil, nil
}

func errReason(err error) string {
	if err == nil {
		return ""
	}
	var v *ValidationError
	if errors.As(err, &v) {
		return v.Message
	}
	var u *UnsafeRecipeError
	if errors.As(err, &u) {
		return "unsafe_recipe"
	}
	return err.Error()
}

// expectMatches reports whether the stored recipe equals the expected one
// (nil means an empty slot).
func expectMatches(stored pgtype.UUID, expect *string) bool {
	if expect == nil {
		return !stored.Valid
	}
	id, err := workspace.ParseID(*expect)
	if err != nil {
		return false
	}
	return stored.Valid && stored == id
}

// neverNamesInTx loads the never-eat ingredient names with the transaction
// queries.
func neverNamesInTx(ctx context.Context, q *db.Queries, diets []db.ListFoodMemberDietsRow) (map[pgtype.UUID]string, error) {
	var ids []pgtype.UUID
	seen := map[pgtype.UUID]bool{}
	for _, m := range diets {
		for _, id := range m.NeverIngredients {
			if !seen[id] {
				seen[id], ids = true, append(ids, id)
			}
		}
	}
	out := map[pgtype.UUID]string{}
	if len(ids) == 0 {
		return out, nil
	}
	named, err := q.FoodIngredientNamesByIDs(ctx, ids)
	if err != nil {
		return nil, fmt.Errorf("read never names: %w", err)
	}
	for _, n := range named {
		out[n.ID] = n.Name
	}
	return out, nil
}

func newUUID() pgtype.UUID {
	var id pgtype.UUID
	_ = id.Scan(uuid.NewString())
	return id
}

func unitPtrOrNil(raw *string) *string {
	if raw == nil || *raw == "" {
		return nil
	}
	u, err := normalizeUnit(*raw)
	if err != nil || u == "" {
		return nil
	}
	return &u
}

// manualOriginForProposal maps a proposal source to a manual line origin.
func manualOriginForProposal(source string) string {
	if source == "voice" {
		return "voice"
	}
	return "agent"
}

// syncFeedbackNotesTx replaces the notes this proposal manages for the recipe:
// the tagged note of a listed reason. A free text never travels in ops.
func (s *Service) syncFeedbackNotesTx(ctx context.Context, q *db.Queries, wid, uid pgtype.UUID, recipeID string, parsed parsedReason, note *string) error {
	if err := q.EnsureFoodMemberPrefs(ctx, db.EnsureFoodMemberPrefsParams{WorkspaceID: wid, UserID: uid}); err != nil {
		return fmt.Errorf("ensure member prefs: %w", err)
	}
	row, err := q.LockFoodMemberPrefs(ctx, db.LockFoodMemberPrefsParams{WorkspaceID: wid, UserID: uid})
	if err != nil {
		return fmt.Errorf("lock member prefs: %w", err)
	}
	var notes []Note
	if err := json.Unmarshal(row.Notes, &notes); err != nil {
		return fmt.Errorf("decode notes: %w", err)
	}
	kept := make([]Note, 0, len(notes))
	for _, n := range notes {
		if n.Source == FeedbackNoteSource && n.RecipeID == recipeID {
			continue
		}
		kept = append(kept, n)
	}
	if parsed.listed {
		kept = append(kept, Note{
			ID: uuid.NewString(), Text: parsed.text, RecipeID: recipeID,
			Tags: []string{parsed.tag}, Source: FeedbackNoteSource, At: s.now().UTC().Format(time.RFC3339),
		})
	}
	encoded, err := json.Marshal(kept)
	if err != nil {
		return fmt.Errorf("encode notes: %w", err)
	}
	return q.UpdateFoodMemberPrefs(ctx, db.UpdateFoodMemberPrefsParams{
		WorkspaceID: wid, UserID: uid,
		Allergens: row.Allergens, NeverIngredients: row.NeverIngredients,
		DislikeIngredients: row.DislikeIngredients, Notes: encoded,
		Notify: row.Notify, OnboardedAt: row.OnboardedAt,
	})
}

// applyOpTx executes one operation with the queries of the proposal
// transaction. The author of shared rows is the applier; feedback and memories
// belong to the proposal author.
func (s *Service) applyOpTx(ctx context.Context, q *db.Queries, wid, authorID, applierID pgtype.UUID, idx int, op ProposalOp, source string) (map[string]bool, *ConflictError, error) {
	switch op.Op {
	case OpPlanSet:
		day, _ := parsePlanDay(*op.Day)
		slot := *op.Slot
		rid, _ := workspace.ParseID(*op.RecipeID)
		dish, err := loadPlanDish(ctx, q, wid, rid)
		if err != nil {
			if errors.Is(err, workspace.ErrNotFound) {
				return nil, nil, invalid("Операция %d: рецепт не найден.", idx)
			}
			return nil, nil, err
		}
		diets, err := q.ListFoodMemberDiets(ctx, wid)
		if err != nil {
			return nil, nil, fmt.Errorf("list member diets: %w", err)
		}
		never, err := neverNamesInTx(ctx, q, diets)
		if err != nil {
			return nil, nil, err
		}
		if unsafeFor := unsafeForMembers(diets, dish.safety, never); len(unsafeFor) > 0 {
			return nil, &ConflictError{Code: CodeUnsafeRecipe, OpIndex: idx}, &UnsafeRecipeError{Members: unsafeFor}
		}
		prefsRow, err := q.GetFoodPrefs(ctx, wid)
		daily := 0
		if err == nil && prefsRow.Servings != nil {
			daily = int(*prefsRow.Servings)
		}
		if daily == 0 {
			members, merr := q.ListFoodMemberDiets(ctx, wid)
			if merr == nil {
				daily = len(members)
			}
			if daily == 0 {
				daily = 2
			}
		}
		if op.Servings != nil {
			daily = *op.Servings
		}
		dayDate := pgtype.Date{Time: day, Valid: true}
		row, err := q.GetFoodPlanEntry(ctx, db.GetFoodPlanEntryParams{WorkspaceID: wid, Day: dayDate, Slot: slot})
		if errors.Is(err, pgx.ErrNoRows) {
			if op.ExpectRecipeID != nil {
				return map[string]bool{}, &ConflictError{Code: CodePlanChanged, OpIndex: idx}, errStaleSlot
			}
			if _, err := q.CreateFoodPlanEntry(ctx, db.CreateFoodPlanEntryParams{
				WorkspaceID: wid, Day: dayDate, Slot: slot, RecipeID: rid,
				TitleSnapshot: dish.title, Servings: int32(daily), UpdatedBy: applierID,
			}); err != nil {
				if isUniqueViolation(err) {
					return map[string]bool{}, &ConflictError{Code: CodePlanChanged, OpIndex: idx}, errConcurrentSlot
				}
				return nil, nil, fmt.Errorf("create plan entry: %w", err)
			}
			return map[string]bool{NotifyPlan: true}, nil, nil
		}
		if err != nil {
			return nil, nil, fmt.Errorf("read plan entry: %w", err)
		}
		if !expectMatches(row.RecipeID, op.ExpectRecipeID) {
			return map[string]bool{}, &ConflictError{Code: CodePlanChanged, OpIndex: idx}, errStaleSlot
		}
		if row.CookMode == CookModeCook {
			if _, err := q.PromoteFoodPlanLeftovers(ctx, db.PromoteFoodPlanLeftoversParams{WorkspaceID: wid, LeftoverOf: row.ID}); err != nil {
				return nil, nil, fmt.Errorf("promote leftovers: %w", err)
			}
		}
		if _, err := q.UpdateFoodPlanEntry(ctx, db.UpdateFoodPlanEntryParams{
			ID: row.ID, RecipeID: rid, TitleSnapshot: dish.title,
			Servings: int32(daily), UpdatedBy: applierID,
		}); err != nil {
			return nil, nil, fmt.Errorf("update plan entry: %w", err)
		}
		// The replaced dish becomes the first ready-made swap option, so
		// an applied proposal can be undone by one tap on the slot.
		replaced := ""
		if row.RecipeID.Valid {
			replaced = workspace.FormatID(row.RecipeID)
		}
		newAlts := withReplacedAhead(parseSwapIDs(row.Alternatives), replaced, workspace.FormatID(rid))
		raw, err := encodeSwapIDs(newAlts)
		if err != nil {
			return nil, nil, err
		}
		if _, err := q.SetFoodPlanEntryAlternatives(ctx, db.SetFoodPlanEntryAlternativesParams{ID: row.ID, Alternatives: raw}); err != nil {
			return nil, nil, fmt.Errorf("store swap options: %w", err)
		}
		return map[string]bool{NotifyPlan: true}, nil, nil
	case OpPlanClear:
		day, _ := parsePlanDay(*op.Day)
		slot := *op.Slot
		dayDate := pgtype.Date{Time: day, Valid: true}
		row, err := q.GetFoodPlanEntry(ctx, db.GetFoodPlanEntryParams{WorkspaceID: wid, Day: dayDate, Slot: slot})
		if errors.Is(err, pgx.ErrNoRows) {
			if op.ExpectRecipeID != nil {
				return map[string]bool{}, &ConflictError{Code: CodePlanChanged, OpIndex: idx}, errStaleSlot
			}
			return map[string]bool{}, nil, nil
		}
		if err != nil {
			return nil, nil, fmt.Errorf("read plan entry: %w", err)
		}
		if !expectMatches(row.RecipeID, op.ExpectRecipeID) {
			return map[string]bool{}, &ConflictError{Code: CodePlanChanged, OpIndex: idx}, errStaleSlot
		}
		if row.CookMode == CookModeCook {
			if _, err := q.PromoteFoodPlanLeftovers(ctx, db.PromoteFoodPlanLeftoversParams{WorkspaceID: wid, LeftoverOf: row.ID}); err != nil {
				return nil, nil, fmt.Errorf("promote leftovers: %w", err)
			}
		}
		if _, err := q.DeleteFoodPlanEntry(ctx, db.DeleteFoodPlanEntryParams{WorkspaceID: wid, Day: dayDate, Slot: slot}); err != nil {
			return nil, nil, fmt.Errorf("delete plan entry: %w", err)
		}
		return map[string]bool{NotifyPlan: true}, nil, nil
	case OpShopAdd:
		name := strings.TrimSpace(*op.Name)
		ing := s.opIngredient(ctx, op.IngredientID, name)
		var unit *string
		if op.Unit != nil && *op.Unit != "" {
			u, _ := normalizeUnit(*op.Unit)
			if u != "" {
				unit = &u
			}
		}
		lineID := newUUID()
		if _, err := q.CreateFoodShoppingManual(ctx, db.CreateFoodShoppingManualParams{
			ID: lineID, WorkspaceID: wid,
			IngredientID: ing, Name: name, Qty: op.Qty, Unit: unit,
			AddedBy: applierID, Origin: manualOriginForProposal(source),
		}); err != nil {
			return nil, nil, fmt.Errorf("create shopping line: %w", err)
		}
		if err := reopenShoppingProduct(ctx, q, wid, shoppingKeyOfManual(ing, name), lineID); err != nil {
			return nil, nil, err
		}
		return map[string]bool{NotifyShopping: true}, nil, nil
	case OpShopSetQty:
		key, _ := checkProductKey(*op.ProductKey)
		var u *string
		if op.Unit != nil && *op.Unit != "" {
			nu, _ := normalizeUnit(*op.Unit)
			if nu != "" {
				u = &nu
			}
		}
		if _, err := q.UpsertFoodShoppingOverride(ctx, db.UpsertFoodShoppingOverrideParams{
			WorkspaceID: wid,
			ProductKey:  key, Qty: op.Qty, Unit: u, Hidden: false,
		}); err != nil {
			return nil, nil, fmt.Errorf("upsert override: %w", err)
		}
		return map[string]bool{NotifyShopping: true}, nil, nil
	case OpShopHide:
		key, _ := checkProductKey(*op.ProductKey)
		if err := removeShoppingProduct(ctx, q, wid, key); err != nil {
			return nil, nil, err
		}
		return map[string]bool{NotifyShopping: true}, nil, nil
	case OpPantryUpsert:
		name := strings.TrimSpace(*op.Name)
		var ing pgtype.UUID
		if op.IngredientID != nil && *op.IngredientID != "" {
			id, _ := workspace.ParseID(*op.IngredientID)
			ing = id
		} else {
			if id, ok, _ := s.recognize(ctx, name); ok {
				ing = id
			}
		}
		level := "have"
		if op.Level != nil {
			level = *op.Level
		}
		location := ""
		if op.Location != nil {
			location = *op.Location
		}
		if location == "" {
			location = LocationPantry
			if ing.Valid {
				if info, err := q.FoodIngredientsByIDs(ctx, []pgtype.UUID{ing}); err == nil && len(info) > 0 {
					location = LocationForAisle(info[0].Aisle)
				}
			}
		}
		var expires pgtype.Date
		if op.ExpiresOn != nil && *op.ExpiresOn != "" {
			if t, err := parsePlanDay(*op.ExpiresOn); err == nil {
				expires = pgtype.Date{Time: t, Valid: true}
			}
		}
		rows, err := q.ListFoodPantryItems(ctx, wid)
		if err != nil {
			return nil, nil, fmt.Errorf("list pantry: %w", err)
		}
		var best *db.FoodPantryItem
		norm := shopping.NormalizeName(name)
		for i := range rows {
			r := &rows[i]
			if ing.Valid {
				if r.IngredientID == ing && r.Location == location {
					if best == nil || r.UpdatedAt.After(best.UpdatedAt) {
						best = r
					}
				}
				continue
			}
			if shopping.NormalizeName(r.Name) == norm && r.Location == location && !r.IngredientID.Valid {
				if best == nil || r.UpdatedAt.After(best.UpdatedAt) {
					best = r
				}
			}
		}
		if best != nil {
			if _, err := q.UpdateFoodPantryItem(ctx, db.UpdateFoodPantryItemParams{
				WorkspaceID: wid, ID: best.ID,
				SetIngredient: true, IngredientID: ing,
				SetQty: op.Qty != nil, Qty: op.Qty,
				SetUnit: op.Unit != nil, Unit: unitPtrOrNil(op.Unit), UnitTyped: true,
				SetExpires: expires.Valid, ExpiresOn: expires,
				Level: &level, Location: &location, UpdatedBy: applierID,
			}); err != nil {
				return nil, nil, fmt.Errorf("update pantry item: %w", err)
			}
			return map[string]bool{"pantry": true}, nil, nil
		}
		if _, err := q.CreateFoodPantryItem(ctx, db.CreateFoodPantryItemParams{
			ID: newUUID(), WorkspaceID: wid, IngredientID: ing, Name: name,
			Qty: op.Qty, Unit: unitPtrOrNil(op.Unit), Level: level, Location: location,
			ExpiresOn: expires, UpdatedBy: applierID, UnitTyped: true,
		}); err != nil {
			return nil, nil, fmt.Errorf("create pantry item: %w", err)
		}
		return map[string]bool{"pantry": true}, nil, nil
	case OpPantryLevel:
		pid, _ := workspace.ParseID(*op.PantryID)
		if _, err := q.SetFoodPantryLevel(ctx, db.SetFoodPantryLevelParams{
			WorkspaceID: wid, ID: pid, Level: *op.Level, UpdatedBy: applierID,
		}); err != nil {
			if errors.Is(err, pgx.ErrNoRows) {
				return map[string]bool{}, &ConflictError{Code: CodePantryChanged, OpIndex: idx}, err
			}
			return nil, nil, fmt.Errorf("set pantry level: %w", err)
		}
		return map[string]bool{"pantry": true}, nil, nil
	case OpFeedbackSet:
		rid, _ := workspace.ParseID(*op.RecipeID)
		stars, _ := checkFeedbackStars(op.Stars)
		reason := ""
		if op.Reason != nil {
			reason = strings.TrimSpace(*op.Reason)
		}
		ingredientName := ""
		if id, ok := dislikeIngredientID(reason); ok {
			names, _ := q.FoodIngredientNamesByIDs(ctx, []pgtype.UUID{id})
			if len(names) > 0 {
				ingredientName = names[0].Name
			}
		}
		parsed, _ := parseFeedbackReason(reason, ingredientName)
		never := false
		if op.NeverSuggest != nil {
			never = *op.NeverSuggest
		}
		empty := stars == nil && !never && !parsed.listed
		if empty {
			if _, err := q.DeleteFoodFeedback(ctx, db.DeleteFoodFeedbackParams{WorkspaceID: wid, RecipeID: rid, UserID: authorID}); err != nil {
				return nil, nil, fmt.Errorf("delete feedback: %w", err)
			}
		} else {
			var reasonPtr *string
			if parsed.listed {
				reasonPtr = &parsed.reason
			}
			if _, err := q.UpsertFoodFeedback(ctx, db.UpsertFoodFeedbackParams{
				WorkspaceID: wid, RecipeID: rid, UserID: authorID,
				Stars: stars, NeverSuggest: never, Reason: reasonPtr,
			}); err != nil {
				return nil, nil, fmt.Errorf("upsert feedback: %w", err)
			}
		}
		if err := s.syncFeedbackNotesTx(ctx, q, wid, authorID, workspace.FormatID(rid), parsed, nil); err != nil {
			return nil, nil, err
		}
		return map[string]bool{NotifyFeedback: true}, nil, nil
	default:
		return nil, nil, fmt.Errorf("unknown op %q", op.Op)
	}
}

// opIngredient is the ingredient of an added product: the given one, else the
// one recognised by its name.
func (s *Service) opIngredient(ctx context.Context, given *string, name string) pgtype.UUID {
	if given != nil && *given != "" {
		id, _ := workspace.ParseID(*given)
		return id
	}
	if id, ok, _ := s.recognize(ctx, name); ok {
		return id
	}
	return pgtype.UUID{}
}

// appendMemoriesTx adds the proposal memories to the author notes.
func (s *Service) appendMemoriesTx(ctx context.Context, q *db.Queries, wid, authorID pgtype.UUID, source string, memories []ProposalMemory) error {
	if err := q.EnsureFoodMemberPrefs(ctx, db.EnsureFoodMemberPrefsParams{WorkspaceID: wid, UserID: authorID}); err != nil {
		return fmt.Errorf("ensure member prefs: %w", err)
	}
	row, err := q.LockFoodMemberPrefs(ctx, db.LockFoodMemberPrefsParams{WorkspaceID: wid, UserID: authorID})
	if err != nil {
		return fmt.Errorf("lock member prefs: %w", err)
	}
	var notes []Note
	if err := json.Unmarshal(row.Notes, &notes); err != nil {
		return fmt.Errorf("decode notes: %w", err)
	}
	now := s.now().UTC().Format(time.RFC3339)
	for _, m := range memories {
		notes = append(notes, Note{
			ID: uuid.NewString(), Text: strings.TrimSpace(m.Text),
			Tags: append([]string{}, m.Tags...), Source: source, At: now,
		})
	}
	encoded, err := json.Marshal(notes)
	if err != nil {
		return fmt.Errorf("encode notes: %w", err)
	}
	return q.UpdateFoodMemberPrefs(ctx, db.UpdateFoodMemberPrefsParams{
		WorkspaceID: wid, UserID: authorID,
		Allergens: row.Allergens, NeverIngredients: row.NeverIngredients,
		DislikeIngredients: row.DislikeIngredients, Notes: encoded,
		Notify: row.Notify, OnboardedAt: row.OnboardedAt,
	})
}

var _ = shopping.Build

// ApplyProposal applies a pending proposal atomically. A double apply applies
// once: an already applied proposal returns as is. Applying by another member
// leaves the personal part (memories + feedback) to the author.
func (s *Service) ApplyProposal(ctx context.Context, userID, workspaceID, proposalID string, skipMemories []int) (Proposal, error) {
	return s.applyProposal(ctx, userID, workspaceID, proposalID, skipMemories, nil)
}

// proposalEdit replaces the content of a proposal in the apply that accepts it
// (the edited voice card).
type proposalEdit struct {
	ops      []ProposalOp
	memories []ProposalMemory
}

func (s *Service) applyProposal(ctx context.Context, userID, workspaceID, proposalID string, skipMemories []int, edit *proposalEdit) (Proposal, error) {
	if _, err := s.Space(ctx, userID, workspaceID); err != nil {
		return Proposal{}, err
	}
	wid, pid, err := parseSpaceRow(workspaceID, proposalID)
	if err != nil {
		return Proposal{}, workspace.ErrNotFound
	}
	applier, err := workspace.ParseID(userID)
	if err != nil {
		return Proposal{}, workspace.ErrNotFound
	}
	// Fresh reads for the pre-checks (existence of shopping rows, validation).
	pre, err := s.st.Queries().GetFoodProposal(ctx, db.GetFoodProposalParams{ID: pid, WorkspaceID: wid})
	if errors.Is(err, pgx.ErrNoRows) {
		return Proposal{}, workspace.ErrNotFound
	}
	if err != nil {
		return Proposal{}, fmt.Errorf("read proposal: %w", err)
	}
	if pre.Status == "applied" {
		p, err := proposalRowToAPI(pre, s.proposalAuthorName(ctx, wid, pre.UserID))
		if err != nil {
			return Proposal{}, err
		}
		return p.RedactedForCaller(userID), nil
	}
	if pre.Status != "pending" {
		return Proposal{}, invalid("Предложение уже обработано.")
	}
	if s.now().After(pre.ApplyUntil) {
		return Proposal{}, invalid("Предложение просрочено.")
	}
	proposal, err := proposalRowToAPI(pre, s.proposalAuthorName(ctx, wid, pre.UserID))
	if err != nil {
		return Proposal{}, err
	}
	// A failure of an edited list is not stored: its step numbers do not match
	// the stored ops.
	record := func(failure error) {
		if edit == nil {
			_ = s.recordProposalError(ctx, wid, pid, failure)
		}
	}
	if edit != nil {
		proposal.Ops, proposal.Memories = edit.ops, edit.memories
	}
	if err := s.validateProposalOps(ctx, wid, proposal.Ops, proposal.Memories); err != nil {
		return Proposal{}, err
	}
	if err := s.checkShoppingExists(ctx, userID, workspaceID, proposal.Ops); err != nil {
		// Record the failure like any other apply error.
		record(err)
		return Proposal{}, err
	}
	var editedOps, editedMemories []byte
	if edit != nil {
		proposal.Ops = s.enrichProposalOps(ctx, userID, workspaceID, wid, normalizeProposalOpsQty(proposal.Ops))
		if editedOps, err = json.Marshal(proposal.Ops); err != nil {
			return Proposal{}, fmt.Errorf("encode ops: %w", err)
		}
		if proposal.Memories == nil {
			proposal.Memories = []ProposalMemory{}
		}
		if editedMemories, err = json.Marshal(proposal.Memories); err != nil {
			return Proposal{}, fmt.Errorf("encode memories: %w", err)
		}
	}
	skip := map[int]bool{}
	for _, n := range skipMemories {
		skip[n] = true
	}
	byAuthor := workspace.FormatID(pre.UserID) == userID
	var kinds map[string]bool
	var out db.FoodProposal
	applyErr := s.st.InTx(ctx, func(q *db.Queries) error {
		locked, err := q.LockFoodProposal(ctx, db.LockFoodProposalParams{ID: pid, WorkspaceID: wid})
		if err != nil {
			return fmt.Errorf("lock proposal: %w", err)
		}
		if locked.Status == "applied" {
			out = locked
			kinds = map[string]bool{}
			return nil
		}
		if locked.Status != "pending" {
			return invalid("Предложение уже обработано.")
		}
		if s.now().After(locked.ApplyUntil) {
			return invalid("Предложение просрочено.")
		}
		sharedOnly := !byAuthor
		if edit != nil {
			if err := q.SetFoodProposalContent(ctx, db.SetFoodProposalContentParams{
				ID: pid, WorkspaceID: wid, Ops: editedOps, Memories: editedMemories,
			}); err != nil {
				return fmt.Errorf("store edited proposal: %w", err)
			}
		}
		var rec proposalUndo
		got, cerr, err := s.applyOpsTx(ctx, q, wid, locked.UserID, applier, proposal, skip, false, sharedOnly, &rec)
		if cerr != nil || err != nil {
			if cerr != nil {
				return cerr
			}
			return err
		}
		kinds = got
		personal := locked.PersonalStatus
		if hasPersonalPart(proposal.Ops, proposal.Memories) {
			if byAuthor {
				personal = "applied"
			} else if personal == "pending" {
				personal = "pending"
			}
		} else {
			personal = "none"
		}
		if _, err := q.UpdateFoodProposalAfterApply(ctx, db.UpdateFoodProposalAfterApplyParams{
			ID: pid, WorkspaceID: wid, Status: "applied", PersonalStatus: personal,
		}); err != nil {
			return fmt.Errorf("mark proposal applied: %w", err)
		}
		if out, err = storeUndo(ctx, q, wid, pid, rec); err != nil {
			return err
		}
		return nil
	})
	if applyErr != nil {
		var cerr *ConflictError
		var uerr *UnsafeRecipeError
		var verr *ValidationError
		switch {
		case errors.As(applyErr, &cerr):
			record(applyErr)
			return Proposal{}, applyErr
		case errors.As(applyErr, &uerr):
			cerr2 := &ConflictError{Code: CodeUnsafeRecipe, OpIndex: -1}
			record(cerr2)
			return Proposal{}, cerr2
		case errors.As(applyErr, &verr):
			record(applyErr)
			return Proposal{}, applyErr
		default:
			return Proposal{}, applyErr
		}
	}
	if len(kinds) == 0 && out.Status == "applied" && workspace.FormatID(out.UserID) != userID {
		// Double apply raced inside the transaction: nothing to notify.
		p, err := proposalRowToAPI(out, s.proposalAuthorName(ctx, wid, out.UserID))
		if err != nil {
			return Proposal{}, err
		}
		return p.RedactedForCaller(userID), nil
	}
	s.notify(ctx, workspaceID, NotifyProposal)
	for k := range kinds {
		s.notify(ctx, workspaceID, k)
	}
	if kinds[NotifyPlan] {
		// Dishes placed by the proposal get their step markup in the
		// background, as a hand-placed one does (DESIGN §3).
		var ids []string
		for _, op := range proposal.Ops {
			if op.Op == OpPlanSet && op.RecipeID != nil {
				ids = append(ids, *op.RecipeID)
			}
		}
		s.triggerMarkupIDs(ids)
	}
	p, err := proposalRowToAPI(out, s.proposalAuthorName(ctx, wid, out.UserID))
	if err != nil {
		return Proposal{}, err
	}
	return p.RedactedForCaller(userID), nil
}

// checkShoppingExists rejects the whole proposal when a shop.set_qty or
// shop.hide step names a product missing from the current shopping list.
func (s *Service) checkShoppingExists(ctx context.Context, userID, workspaceID string, ops []ProposalOp) error {
	weeks := map[string][]int{}
	for i, op := range ops {
		if op.Op != OpShopSetQty && op.Op != OpShopHide {
			continue
		}
		if op.Week == nil || op.ProductKey == nil {
			continue
		}
		weeks[*op.Week] = append(weeks[*op.Week], i)
	}
	for week, idxs := range weeks {
		keys, err := s.shoppingKeysOf(ctx, userID, workspaceID, week)
		if err != nil {
			return err
		}
		for _, i := range idxs {
			key, _ := checkProductKey(*ops[i].ProductKey)
			if !keys[key] {
				return &ConflictError{Code: CodeShopChanged, OpIndex: i}
			}
		}
	}
	return nil
}

func (s *Service) recordProposalError(ctx context.Context, wid, pid pgtype.UUID, applyErr error) error {
	var cerr *ConflictError
	var code string
	opIndex := -1
	reason := errReason(applyErr)
	if errors.As(applyErr, &cerr) {
		code = cerr.Code
		opIndex = cerr.OpIndex
	} else {
		var uerr *UnsafeRecipeError
		if errors.As(applyErr, &uerr) {
			code = CodeUnsafeRecipe
		} else {
			code = "invalid"
		}
	}
	raw, _ := json.Marshal(ProposalError{Code: code, OpIndex: &opIndex, Reason: reason})
	_ = s.st.Queries().SetFoodProposalError(ctx, db.SetFoodProposalErrorParams{ID: pid, WorkspaceID: wid, Error: raw})
	return nil
}

// RejectProposal marks a pending proposal rejected without changing data.
func (s *Service) RejectProposal(ctx context.Context, userID, workspaceID, proposalID string) (Proposal, error) {
	if _, err := s.Space(ctx, userID, workspaceID); err != nil {
		return Proposal{}, err
	}
	wid, pid, err := parseSpaceRow(workspaceID, proposalID)
	if err != nil {
		return Proposal{}, workspace.ErrNotFound
	}
	var out db.FoodProposal
	err = s.st.InTx(ctx, func(q *db.Queries) error {
		locked, err := q.LockFoodProposal(ctx, db.LockFoodProposalParams{ID: pid, WorkspaceID: wid})
		if errors.Is(err, pgx.ErrNoRows) {
			return workspace.ErrNotFound
		}
		if err != nil {
			return fmt.Errorf("lock proposal: %w", err)
		}
		if locked.Status != "pending" {
			out = locked
			return nil
		}
		personal := locked.PersonalStatus
		if personal == "pending" {
			personal = "dropped"
		}
		updated, err := q.UpdateFoodProposalAfterApply(ctx, db.UpdateFoodProposalAfterApplyParams{
			ID: pid, WorkspaceID: wid, Status: "rejected", PersonalStatus: personal,
		})
		if err != nil {
			return fmt.Errorf("mark proposal rejected: %w", err)
		}
		out = updated
		return nil
	})
	if err != nil {
		return Proposal{}, err
	}
	s.notify(ctx, workspaceID, NotifyProposal)
	p, err := proposalRowToAPI(out, s.proposalAuthorName(ctx, wid, out.UserID))
	if err != nil {
		return Proposal{}, err
	}
	return p.RedactedForCaller(userID), nil
}

// ApplyPersonalProposal applies only the personal part (memories + feedback).
// Only the author may call it. When the proposal is still pending it applies
// everything like ApplyProposal; when it is already applied it applies the
// personal remainder.
func (s *Service) ApplyPersonalProposal(ctx context.Context, userID, workspaceID, proposalID string, skipMemories []int) (Proposal, error) {
	if _, err := s.Space(ctx, userID, workspaceID); err != nil {
		return Proposal{}, err
	}
	wid, pid, err := parseSpaceRow(workspaceID, proposalID)
	if err != nil {
		return Proposal{}, workspace.ErrNotFound
	}
	uid, err := workspace.ParseID(userID)
	if err != nil {
		return Proposal{}, workspace.ErrNotFound
	}
	pre, err := s.st.Queries().GetFoodProposal(ctx, db.GetFoodProposalParams{ID: pid, WorkspaceID: wid})
	if errors.Is(err, pgx.ErrNoRows) {
		return Proposal{}, workspace.ErrNotFound
	}
	if err != nil {
		return Proposal{}, fmt.Errorf("read proposal: %w", err)
	}
	if workspace.FormatID(pre.UserID) != userID {
		return Proposal{}, invalid("Личную часть подтверждает только автор.")
	}
	if pre.PersonalStatus != "pending" {
		p, err := proposalRowToAPI(pre, s.proposalAuthorName(ctx, wid, pre.UserID))
		if err != nil {
			return Proposal{}, err
		}
		return p.RedactedForCaller(userID), nil
	}
	if pre.Status == "pending" {
		return s.ApplyProposal(ctx, userID, workspaceID, proposalID, skipMemories)
	}
	proposal, err := proposalRowToAPI(pre, s.proposalAuthorName(ctx, wid, pre.UserID))
	if err != nil {
		return Proposal{}, err
	}
	skip := map[int]bool{}
	for _, n := range skipMemories {
		skip[n] = true
	}
	var out db.FoodProposal
	var kinds map[string]bool
	applyErr := s.st.InTx(ctx, func(q *db.Queries) error {
		locked, err := q.LockFoodProposal(ctx, db.LockFoodProposalParams{ID: pid, WorkspaceID: wid})
		if err != nil {
			return fmt.Errorf("lock proposal: %w", err)
		}
		if locked.PersonalStatus != "pending" {
			out = locked
			kinds = map[string]bool{}
			return nil
		}
		// A proposal applied before changes were recorded stays without undo.
		var rec proposalUndo
		if locked.Undo != nil {
			if err := json.Unmarshal(locked.Undo, &rec); err != nil {
				return fmt.Errorf("decode proposal undo: %w", err)
			}
		}
		got, cerr, err := s.applyOpsTx(ctx, q, wid, uid, uid, proposal, skip, true, false, &rec)
		if cerr != nil || err != nil {
			if cerr != nil {
				return cerr
			}
			return err
		}
		kinds = got
		updated, err := q.UpdateFoodProposalAfterApply(ctx, db.UpdateFoodProposalAfterApplyParams{
			ID: pid, WorkspaceID: wid, Status: locked.Status, PersonalStatus: "applied",
		})
		if err != nil {
			return fmt.Errorf("mark personal applied: %w", err)
		}
		out = updated
		if locked.Undo != nil {
			if out, err = storeUndo(ctx, q, wid, pid, rec); err != nil {
				return err
			}
		}
		return nil
	})
	if applyErr != nil {
		_ = s.recordProposalError(ctx, wid, pid, applyErr)
		return Proposal{}, applyErr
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

// DropPersonalProposal drops the personal part without changing data. Only
// the author may call it.
func (s *Service) DropPersonalProposal(ctx context.Context, userID, workspaceID, proposalID string) (Proposal, error) {
	if _, err := s.Space(ctx, userID, workspaceID); err != nil {
		return Proposal{}, err
	}
	wid, pid, err := parseSpaceRow(workspaceID, proposalID)
	if err != nil {
		return Proposal{}, workspace.ErrNotFound
	}
	row, err := s.st.Queries().GetFoodProposal(ctx, db.GetFoodProposalParams{ID: pid, WorkspaceID: wid})
	if errors.Is(err, pgx.ErrNoRows) {
		return Proposal{}, workspace.ErrNotFound
	}
	if err != nil {
		return Proposal{}, fmt.Errorf("read proposal: %w", err)
	}
	if workspace.FormatID(row.UserID) != userID {
		return Proposal{}, invalid("Личную часть отклоняет только автор.")
	}
	var out db.FoodProposal
	err = s.st.InTx(ctx, func(q *db.Queries) error {
		locked, err := q.LockFoodProposal(ctx, db.LockFoodProposalParams{ID: pid, WorkspaceID: wid})
		if err != nil {
			return fmt.Errorf("lock proposal: %w", err)
		}
		if locked.PersonalStatus != "pending" {
			out = locked
			return nil
		}
		updated, err := q.UpdateFoodProposalAfterApply(ctx, db.UpdateFoodProposalAfterApplyParams{
			ID: pid, WorkspaceID: wid, Status: locked.Status, PersonalStatus: "dropped",
		})
		if err != nil {
			return fmt.Errorf("drop personal: %w", err)
		}
		out = updated
		return nil
	})
	if err != nil {
		return Proposal{}, err
	}
	s.notify(ctx, workspaceID, NotifyProposal)
	p, err := proposalRowToAPI(out, s.proposalAuthorName(ctx, wid, out.UserID))
	if err != nil {
		return Proposal{}, err
	}
	return p.RedactedForCaller(userID), nil
}

// ExpireProposals moves overdue pending proposals to expired, drops their
// overdue personal parts and purges old transcripts. It reports the counts.
func ExpireProposals(ctx context.Context, st *store.Store, now time.Time) (expired, dropped, purged, orphaned int64, err error) {
	if n, err := st.Queries().ExpireFoodProposals(ctx, now); err != nil {
		return 0, 0, 0, 0, fmt.Errorf("expire proposals: %w", err)
	} else {
		expired = n
	}
	if n, err := st.Queries().DropExpiredFoodPersonal(ctx, now); err != nil {
		return expired, 0, 0, 0, fmt.Errorf("drop expired personal: %w", err)
	} else {
		dropped = n
	}
	if n, err := st.Queries().PurgeFoodTranscripts(ctx, now); err != nil {
		return expired, dropped, 0, 0, fmt.Errorf("purge transcripts: %w", err)
	} else {
		purged = n
	}
	if n, err := st.Queries().DropOrphanFoodPersonal(ctx); err != nil {
		return expired, dropped, purged, 0, fmt.Errorf("drop orphan personal: %w", err)
	} else {
		orphaned = n
	}
	return expired, dropped, purged, orphaned, nil
}

type proposalsJob struct {
	st     *store.Store
	logger *slog.Logger
}

func (j *proposalsJob) Name() string { return "food.proposals" }

// Run expires overdue proposals once an hour. Only one replica passes at a
// time (advisory lock).
func (j *proposalsJob) Run(ctx context.Context) error {
	ticker := time.NewTicker(time.Hour)
	defer ticker.Stop()
	for {
		if err := j.pass(ctx); err != nil && ctx.Err() == nil {
			j.logger.ErrorContext(ctx, "food proposals expiry failed", slog.String("error", err.Error()))
		}
		select {
		case <-ctx.Done():
			return nil
		case <-ticker.C:
		}
	}
}

func (j *proposalsJob) pass(ctx context.Context) error {
	release, ok, err := j.st.TryAdvisoryLock(ctx, LockClassFood, lockKeyProposals)
	if err != nil || !ok {
		return err
	}
	defer release()
	expired, dropped, purged, orphaned, err := ExpireProposals(ctx, j.st, time.Now())
	if err != nil {
		return err
	}
	if expired+dropped+purged+orphaned > 0 {
		j.logger.InfoContext(ctx, "food proposals expired",
			slog.Int64("expired", expired), slog.Int64("dropped", dropped),
			slog.Int64("purged", purged), slog.Int64("orphaned", orphaned))
	}
	return nil
}
