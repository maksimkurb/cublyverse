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

	"github.com/maksimkurb/cublyverse/internal/features/food/shopping"
	"github.com/maksimkurb/cublyverse/internal/features/food/units"
	"github.com/maksimkurb/cublyverse/internal/outbox"
	"github.com/maksimkurb/cublyverse/internal/store/db"
	"github.com/maksimkurb/cublyverse/internal/workspace"
	unibot "github.com/maksimkurb/cublyverse/unibot"
)

// Bot actions of a food proposal (DESIGN §8). apply and reject are submit
// buttons (reactions in Matrix); open is a WebApp link button.
const (
	// ActionFoodApply confirms the proposal from the bot.
	ActionFoodApply = "food.apply"
	// ActionFoodReject declines the proposal from the bot.
	ActionFoodReject = "food.reject"
	// ActionFoodOpen opens the proposal in the WebApp.
	ActionFoodOpen = "food.open"
)

// ProposalBotTTL is how long the proposal buttons stay valid: the same 48
// hours the proposal itself waits for a person. The unibot interaction store
// expires the buttons, and ApplyProposal refuses an overdue proposal, so a
// stale press never changes anything.
const ProposalBotTTL = 48 * time.Hour

// maxProposalBotLines caps the «было → стало» lines of one bot message; the
// rest collapses into the «и ещё N» line with the «Открыть» button.
const maxProposalBotLines = 10

var (
	// ErrProposalNotAuthor reports a press from anybody but the author. Only
	// the author's press may apply or reject a proposal from the bot.
	ErrProposalNotAuthor = errors.New("proposal press is not from the author")
	// ErrProposalStale reports a press on a proposal that is no longer pending
	// (applied, rejected, expired) or on an unknown id.
	ErrProposalStale = errors.New("proposal is no longer pending")
)

// BotApplyProposal applies the proposal pressed in the bot. Only the author's
// press works: anybody else gets ErrProposalNotAuthor and nothing changes.
func (s *Service) BotApplyProposal(ctx context.Context, presserID, proposalID string) (Proposal, error) {
	spaceID, err := s.proposalSpaceForPress(ctx, presserID, proposalID)
	if err != nil {
		return Proposal{}, err
	}
	return s.ApplyProposal(ctx, presserID, spaceID, proposalID, nil)
}

// BotRejectProposal rejects the proposal pressed in the bot. Only the author's
// press works: anybody else gets ErrProposalNotAuthor and nothing changes.
func (s *Service) BotRejectProposal(ctx context.Context, presserID, proposalID string) (Proposal, error) {
	spaceID, err := s.proposalSpaceForPress(ctx, presserID, proposalID)
	if err != nil {
		return Proposal{}, err
	}
	return s.RejectProposal(ctx, presserID, spaceID, proposalID)
}

// proposalSpaceForPress resolves the space of a pressed proposal and checks
// that the presser is its author and the proposal still waits. The payload
// carries only the proposal id (DESIGN §8); the space comes from the row.
func (s *Service) proposalSpaceForPress(ctx context.Context, presserID, proposalID string) (string, error) {
	pid, err := workspace.ParseID(strings.TrimSpace(proposalID))
	if err != nil {
		return "", ErrProposalStale
	}
	row, err := s.st.Queries().GetFoodProposalByID(ctx, pid)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return "", ErrProposalStale
		}
		return "", fmt.Errorf("read proposal: %w", err)
	}
	if workspace.FormatID(row.UserID) != presserID {
		return "", ErrProposalNotAuthor
	}
	if row.Status != "pending" || s.now().After(row.ApplyUntil) {
		return "", ErrProposalStale
	}
	return workspace.FormatID(row.WorkspaceID), nil
}

// sendProposalBotMessage delivers a fresh mcp proposal to its author's
// messengers. It runs after the proposal commit; a failure is logged and never
// fails the creation.
func (s *Service) sendProposalBotMessage(ctx context.Context, userID, workspaceID string, p Proposal) {
	if s.queue == nil {
		return
	}
	if err := s.queue.Enqueue(ctx, nil, outbox.Message{
		UserID: userID, Message: s.proposalBotMessage(ctx, userID, workspaceID, p), Key: "food.proposal:" + p.ID,
	}); err != nil {
		slog.WarnContext(ctx, "food proposal bot message failed",
			slog.String("proposal_id", p.ID),
			slog.String("error", err.Error()))
	}
}

// proposalBotMessage renders the proposal for the bot: the agent reply, up to
// ten «было → стало» lines, the «и ещё N» overflow line and the notes count.
// The apply/reject buttons carry the author's PrincipalID and ProposalBotTTL,
// so a foreign press is ignored and a stale press expires in the interaction
// store before it reaches the handler.
func (s *Service) proposalBotMessage(ctx context.Context, userID, workspaceID string, p Proposal) unibot.Message {
	wid, _ := workspace.ParseID(workspaceID)
	lines := make([]string, 0, len(p.Ops))
	for _, op := range p.Ops {
		lines = append(lines, s.describeProposalOp(ctx, userID, workspaceID, wid, op))
	}
	var text strings.Builder
	if reply := strings.TrimSpace(p.Explanation); reply != "" {
		text.WriteString(reply)
		text.WriteString("\n\n")
	}
	shown := lines
	if len(shown) > maxProposalBotLines {
		shown = lines[:maxProposalBotLines]
	}
	text.WriteString(strings.Join(shown, "\n"))
	if rest := len(lines) - len(shown); rest > 0 {
		if len(shown) > 0 {
			text.WriteString("\n")
		}
		fmt.Fprintf(&text, "…и ещё %d %s", rest, plural(rest, "изменение", "изменения", "изменений"))
	}
	if n := len(p.Memories); n > 0 {
		if text.Len() > 0 {
			text.WriteString("\n")
		}
		fmt.Fprintf(&text, "+%d %s", n, plural(n, "заметка", "заметки", "заметок"))
	}
	body := strings.TrimSpace(text.String())
	message := unibot.Message{Text: body, HTML: unibot.EscapeHTML(body)}
	principal := unibot.PrincipalID(userID)
	message.Actions = [][]unibot.Action{{
		{
			ID: ActionFoodApply, Label: "Применить", Icon: "✅",
			Kind: unibot.ActionSubmit, Style: unibot.ActionStyleSuccess,
			Payload: p.ID, PrincipalID: principal, TTL: ProposalBotTTL,
		},
		{
			ID: ActionFoodReject, Label: "Отклонить", Icon: "❌",
			Kind: unibot.ActionSubmit, Style: unibot.ActionStyleDanger,
			Payload: p.ID, PrincipalID: principal, TTL: ProposalBotTTL,
		},
	}}
	// Messengers reject a WebApp button with a non-https URL (as the core
	// bot's AppAction does), so a dev setup on http sends no button rather
	// than failing the whole message. The button opens the food screen,
	// where pending proposals are listed on top of «Неделя».
	if url := strings.TrimSpace(s.webAppURL); strings.HasPrefix(url, "https://") {
		message.Actions = append(message.Actions, []unibot.Action{{
			ID: ActionFoodOpen, Label: "Открыть", Icon: "🧩",
			Kind: unibot.ActionOpenApp, Style: unibot.ActionStylePrimary,
			URL: strings.TrimSuffix(url, "/") + "/food", Payload: p.ID, PrincipalID: principal,
		}})
	}
	return message
}

// ruSlotNames maps plan slots to their Russian names (as in the WebApp).
var ruSlotNames = map[string]string{
	MealBreakfast: "завтрак",
	MealLunch:     "обед",
	MealDinner:    "ужин",
	MealSnack:     "перекус",
}

// ruWeekdayShort names the weekdays for the «было → стало» day labels.
var ruWeekdayShort = []string{"вс", "пн", "вт", "ср", "чт", "пт", "сб"}

// ruLevelNames maps pantry levels to their Russian names (as in the WebApp).
var ruLevelNames = map[string]string{
	"have": "есть",
	"low":  "мало",
	"out":  "нет",
}

// planOpHead labels a plan operation with a short day and the meal:
// «пн 15.12, ужин». An unparsable day falls back to the raw value.
func planOpHead(day, slot string) string {
	name := slot
	if ru, ok := ruSlotNames[slot]; ok {
		name = ru
	}
	if t, err := time.Parse("2006-01-02", strings.TrimSpace(day)); err == nil {
		return fmt.Sprintf("%s %02d.%02d, %s", ruWeekdayShort[t.Weekday()], t.Day(), int(t.Month()), name)
	}
	if strings.TrimSpace(day) == "" {
		return name
	}
	return strings.TrimSpace(day) + ", " + name
}

// opString dereferences an optional operation field.
func opString(v *string) string {
	if v == nil {
		return ""
	}
	return strings.TrimSpace(*v)
}

// formatOpQty renders a quantity with a canonical unit («300 г»,
// «2 зубч.»). An unknown unit falls back to the raw text.
func formatOpQty(qty *float64, unit *string) string {
	if qty == nil {
		return ""
	}
	raw := ""
	if unit != nil {
		raw = strings.TrimSpace(*unit)
	}
	code := raw
	if code != "" {
		if norm, err := normalizeUnit(code); err == nil {
			code = norm
		}
	}
	if !units.Known(code) {
		if raw == "" {
			return strings.TrimSpace(strings.TrimRight(strings.TrimRight(fmt.Sprintf("%v", *qty), "0"), "."))
		}
		return fmt.Sprintf("%v %s", *qty, raw)
	}
	return units.Format(units.Amount{Kind: units.KindQty, Qty: *qty, Unit: code}, true)
}

// shoppingLineQty renders the quantity of a computed shopping line.
func shoppingLineQty(qty *float64, unit string, noQty bool) string {
	if noQty || qty == nil {
		return "—"
	}
	if s := formatOpQty(qty, &unit); s != "" {
		return s
	}
	return "—"
}

// feedbackState renders one side of a feedback change: stars, the «не
// предлагать» mark and the reason.
func feedbackState(stars *int16, never bool, reason *string) string {
	var parts []string
	if stars == nil {
		parts = append(parts, "—")
	} else {
		parts = append(parts, fmt.Sprintf("★%d", *stars))
	}
	if never {
		parts = append(parts, "не предлагать")
	}
	if r := strings.TrimSpace(opString(reason)); r != "" {
		parts = append(parts, r)
	}
	return strings.Join(parts, ", ")
}

// describeProposalOp renders one operation as a «было → стало» line. It never
// fails: an unreadable current state falls back to a generic line, so the bot
// message cannot break proposal creation.
func (s *Service) describeProposalOp(ctx context.Context, userID, workspaceID string, wid pgtype.UUID, op ProposalOp) string {
	q := s.st.Queries()
	switch op.Op {
	case OpPlanSet:
		return s.describePlanSet(ctx, q, wid, op)
	case OpPlanClear:
		return s.describePlanClear(ctx, q, wid, op)
	case OpShopAdd:
		name := opString(op.Name)
		if name == "" {
			name = "покупка"
		}
		if qty := formatOpQty(op.Qty, op.Unit); qty != "" {
			name += " " + qty
		}
		return fmt.Sprintf("Купить: — → %s", name)
	case OpShopSetQty:
		return s.describeShopSetQty(ctx, userID, workspaceID, op)
	case OpShopHide:
		return s.describeShopHide(ctx, userID, workspaceID, op)
	case OpPantryUpsert:
		return s.describePantryUpsert(ctx, q, wid, op)
	case OpPantryLevel:
		return s.describePantryLevel(ctx, q, wid, op)
	case OpFeedbackSet:
		return s.describeFeedbackSet(ctx, q, wid, userID, op)
	default:
		return "Изменение"
	}
}

// describePlanSet renders «пн 15.12, ужин: Суп → Гречка».
func (s *Service) describePlanSet(ctx context.Context, q *db.Queries, wid pgtype.UUID, op ProposalOp) string {
	head := planOpHead(opString(op.Day), opString(op.Slot))
	after := "—"
	if rid, err := workspace.ParseID(opString(op.RecipeID)); err == nil {
		if dish, err := loadPlanDish(ctx, q, wid, rid); err == nil && dish.title != "" {
			after = dish.title
		}
	}
	before := "—"
	if day, err := parsePlanDay(opString(op.Day)); err == nil && opString(op.Slot) != "" {
		if row, err := q.GetFoodPlanEntry(ctx, db.GetFoodPlanEntryParams{
			WorkspaceID: wid,
			Day:         pgtype.Date{Time: day, Valid: true},
			Slot:        opString(op.Slot),
		}); err == nil {
			if row.TitleSnapshot != "" {
				before = row.TitleSnapshot
			}
		} else if !errors.Is(err, pgx.ErrNoRows) {
			return fmt.Sprintf("%s: изменить блюдо", head)
		}
	}
	return fmt.Sprintf("%s: %s → %s", head, before, after)
}

// describePlanClear renders «пн 15.12, ужин: Суп → —».
func (s *Service) describePlanClear(ctx context.Context, q *db.Queries, wid pgtype.UUID, op ProposalOp) string {
	head := planOpHead(opString(op.Day), opString(op.Slot))
	if day, err := parsePlanDay(opString(op.Day)); err == nil && opString(op.Slot) != "" {
		if row, err := q.GetFoodPlanEntry(ctx, db.GetFoodPlanEntryParams{
			WorkspaceID: wid,
			Day:         pgtype.Date{Time: day, Valid: true},
			Slot:        opString(op.Slot),
		}); err == nil {
			before := row.TitleSnapshot
			if before == "" {
				before = "блюдо"
			}
			return fmt.Sprintf("%s: %s → —", head, before)
		} else if !errors.Is(err, pgx.ErrNoRows) {
			return fmt.Sprintf("%s: убрать блюдо", head)
		}
	}
	return fmt.Sprintf("%s: уже пусто", head)
}

// describeShopSetQty renders «Купить, Морковь: 300 г → 450 г».
func (s *Service) describeShopSetQty(ctx context.Context, userID, workspaceID string, op ProposalOp) string {
	key := opString(op.ProductKey)
	after := formatOpQty(op.Qty, op.Unit)
	if after == "" {
		after = "—"
	}
	name, before := opString(op.Name), "—"
	if list, err := s.ShoppingList(ctx, userID, workspaceID, opString(op.Week)); err == nil {
		for _, l := range list.Lines {
			if l.ProductKey == key {
				name = l.Name
				before = shoppingLineQty(l.Qty, l.Unit, l.NoQty)
				break
			}
		}
	} else {
		return "Купить: изменить количество"
	}
	if name == "" {
		name = key
	}
	return fmt.Sprintf("Купить, %s: %s → %s", name, before, after)
}

// describeShopHide renders «Купить, Морковь: в списке → скрыто».
func (s *Service) describeShopHide(ctx context.Context, userID, workspaceID string, op ProposalOp) string {
	key := opString(op.ProductKey)
	name := opString(op.Name)
	if list, err := s.ShoppingList(ctx, userID, workspaceID, opString(op.Week)); err == nil {
		for _, l := range list.Lines {
			if l.ProductKey == key {
				name = l.Name
				break
			}
		}
	} else {
		return "Купить: скрыть строку"
	}
	if name == "" {
		name = "строка"
	}
	return fmt.Sprintf("Купить, %s: в списке → скрыто", name)
}

// pantryStateName renders a pantry level in Russian.
func pantryStateName(level string) string {
	if ru, ok := ruLevelNames[level]; ok {
		return ru
	}
	if level == "" {
		return "—"
	}
	return level
}

// describePantryUpsert renders «Дома, Морковь: мало → есть 450 г».
func (s *Service) describePantryUpsert(ctx context.Context, q *db.Queries, wid pgtype.UUID, op ProposalOp) string {
	name := opString(op.Name)
	if name == "" {
		name = "продукт"
	}
	after := pantryStateName(opString(op.Level))
	if after == "—" {
		after = pantryStateName("have")
	}
	if qty := formatOpQty(op.Qty, op.Unit); qty != "" {
		after += " " + qty
	}
	before := "—"
	if rows, err := q.ListFoodPantryItems(ctx, wid); err == nil {
		if row := matchPantryRow(rows, op, name); row != nil {
			before = pantryStateName(row.Level)
		}
	}
	return fmt.Sprintf("Дома, %s: %s → %s", name, before, after)
}

// matchPantryRow finds the row a pantry.upsert would update: by
// (ingredient_id, location), or by (normalised name, location) without one,
// preferring the latest change (as applyOpTx does).
func matchPantryRow(rows []db.FoodPantryItem, op ProposalOp, name string) *db.FoodPantryItem {
	location := opString(op.Location)
	var ing pgtype.UUID
	if id := opString(op.IngredientID); id != "" {
		if parsed, err := workspace.ParseID(id); err == nil {
			ing = parsed
		}
	}
	norm := ""
	if !ing.Valid {
		norm = pantryNameKey(name)
	}
	var best *db.FoodPantryItem
	for i := range rows {
		r := &rows[i]
		if location != "" && r.Location != location {
			continue
		}
		if ing.Valid {
			if r.IngredientID != ing {
				continue
			}
		} else if pantryNameKey(r.Name) != norm {
			continue
		}
		if best == nil || r.UpdatedAt.After(best.UpdatedAt) {
			best = r
		}
	}
	return best
}

// pantryNameKey normalises a pantry row name the same way the apply path does
// (shopping.NormalizeName): «Мука» finds the «мука» row.
func pantryNameKey(name string) string {
	return shopping.NormalizeName(name)
}

// describePantryLevel renders «Дома, Морковь: есть → мало».
func (s *Service) describePantryLevel(ctx context.Context, q *db.Queries, wid pgtype.UUID, op ProposalOp) string {
	after := pantryStateName(opString(op.Level))
	name, before := opString(op.Name), "—"
	if pid, err := workspace.ParseID(opString(op.PantryID)); err == nil {
		if row, err := q.GetFoodPantryItem(ctx, db.GetFoodPantryItemParams{WorkspaceID: wid, ID: pid}); err == nil {
			name = row.Name
			before = pantryStateName(row.Level)
		}
	}
	if name == "" {
		name = "строка"
	}
	return fmt.Sprintf("Дома, %s: %s → %s", name, before, after)
}

// describeFeedbackSet renders «Оценка «Гречка»: — → ★5».
func (s *Service) describeFeedbackSet(ctx context.Context, q *db.Queries, wid pgtype.UUID, authorID string, op ProposalOp) string {
	title := "рецепт"
	var rid pgtype.UUID
	if parsed, err := workspace.ParseID(opString(op.RecipeID)); err == nil {
		rid = parsed
		if dish, err := loadPlanDish(ctx, q, wid, rid); err == nil && dish.title != "" {
			title = "«" + dish.title + "»"
		}
	}
	var stars *int16
	if op.Stars != nil {
		if checked, err := checkFeedbackStars(op.Stars); err == nil {
			stars = checked
		}
	}
	never := op.NeverSuggest != nil && *op.NeverSuggest
	after := feedbackState(stars, never, op.Reason)
	before := "—"
	if rid.Valid {
		if author, err := workspace.ParseID(authorID); err == nil {
			if row, err := q.GetFoodFeedback(ctx, db.GetFoodFeedbackParams{
				WorkspaceID: wid, RecipeID: rid, UserID: author,
			}); err == nil {
				before = feedbackState(row.Stars, row.NeverSuggest, row.Reason)
			} else if !errors.Is(err, pgx.ErrNoRows) {
				return fmt.Sprintf("Оценка %s: изменить оценку", title)
			}
		}
	}
	return fmt.Sprintf("Оценка %s: %s → %s", title, before, after)
}
