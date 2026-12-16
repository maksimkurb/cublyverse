package food

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"time"

	"github.com/jackc/pgx/v5/pgtype"
	"github.com/maksimkurb/cublyverse/internal/store/db"
	"github.com/maksimkurb/cublyverse/internal/workspace"
	unibot "github.com/maksimkurb/cublyverse/unibot"
)

// Live shopping messages (docs/food/DESIGN.md §5): the «Купить» list as an
// ordinary message with a deep link to the WebApp, tracked per messenger
// message and edited in place when the list changes. Unlike the Telegram HTML
// widget this works in every messenger the delivery supports (Telegram and
// Matrix), and each member gets it through their own delivery mode.

// Audiences of the live share, the same values as the widget.
const (
	ShoppingLiveAudienceSelf   = "self"
	ShoppingLiveAudienceFamily = "family"
)

// ShoppingLiveResult tells who received the live message.
type ShoppingLiveResult struct {
	// Empty means the list had no non-hidden rows; nothing was sent.
	Empty bool
	// Reached counts the members who received at least one tracked message.
	Reached int
	// Unreached names the members without a linked messenger or with a
	// failed send.
	Unreached []string
}

const (
	// shoppingLiveEditWindow is how long a tracked message is updated after
	// it was sent.
	shoppingLiveEditWindow = 24 * time.Hour
	// shoppingLiveMaxRunes bounds the list body well below the 4096-character
	// Telegram limit; the clipping note and the link stay inside it.
	shoppingLiveMaxRunes = 3200
	// shoppingLiveLinkLabel is the deep-link text and Telegram button label.
	shoppingLiveLinkLabel = "Открыть список"
)

// ShoppingLiveLink is the WebApp deep link to the shopping tab of a week, or
// "" when no WebApp root is configured. The root is the same one the proposal
// bot uses ("https://host/app/").
func (s *Service) ShoppingLiveLink(week string) string {
	root := strings.TrimSpace(s.webAppURL)
	if root == "" {
		return ""
	}
	return strings.TrimRight(root, "/") + "/food?tab=shopping&week=" + week
}

// ShoppingLiveMessage builds the live message of a list: clean aisle sections,
// bought rows visible with ✓, hidden rows omitted, long lists clipped with a
// pointer to the app. Telegram gets the deep link as an inline button and
// Matrix renders it as a link in the body.
func ShoppingLiveMessage(list ShoppingList, link string) unibot.Message {
	visible := make([]ShoppingLine, 0, len(list.Lines))
	for i := range list.Lines {
		if !list.Lines[i].Hidden {
			visible = append(visible, list.Lines[i])
		}
	}
	monday, err := time.Parse("2006-01-02", list.Week)
	header := "Купить"
	if err == nil {
		header = fmt.Sprintf("Купить, неделя с %s", monday.Format("02.01"))
	}

	plain := []string{header}
	rich := []string{unibot.EscapeHTML(header)}
	length := len([]rune(header))
	shown := 0
	lastAisle := ""
	for i := range visible {
		line := &visible[i]
		aisle := line.AisleName
		if aisle == "" {
			aisle = line.Aisle
		}
		row := line.Name
		if qty := exportQty(line.Qty, line.Unit, line.NoQty); qty != "" {
			row += " " + qty
		}
		if line.Bought {
			row = "✓ " + row
		}
		var nextPlain, nextRich []string
		size := 1 + len([]rune(row))
		if aisle != lastAisle {
			nextPlain = append(nextPlain, "", aisle)
			nextRich = append(nextRich, "", "<b>"+unibot.EscapeHTML(aisle)+"</b>")
			size += 1 + len([]rune(aisle))
		}
		nextPlain = append(nextPlain, row)
		nextRich = append(nextRich, unibot.EscapeHTML(row))
		if shown > 0 && length+size > shoppingLiveMaxRunes {
			break
		}
		plain = append(plain, nextPlain...)
		rich = append(rich, nextRich...)
		length += size
		shown++
		lastAisle = aisle
	}
	if rest := len(visible) - shown; rest > 0 {
		note := fmt.Sprintf("…и ещё %d %s — откройте список в приложении.", rest, plural(rest, "позиция", "позиции", "позиций"))
		plain = append(plain, note)
		rich = append(rich, unibot.EscapeHTML(note))
	}
	if len(visible) == 0 {
		plain = append(plain, "Список пуст.")
		rich = append(rich, "Список пуст.")
	}
	message := unibot.Message{Text: strings.Join(plain, "\n"), HTML: strings.Join(rich, "\n")}
	if link := strings.TrimSpace(link); strings.HasPrefix(link, "https://") {
		message.Actions = [][]unibot.Action{{
			{ID: "shopping_open", Label: shoppingLiveLinkLabel, Kind: unibot.ActionOpenApp, URL: link, Style: unibot.ActionStylePrimary},
		}}
	}
	return message
}

// ShareShoppingLive sends the live message of one week's list to the caller or
// to every member of the space (the caller included). Each member receives it
// in their own delivery mode; every sent copy is tracked so later changes can
// edit it. An empty list sends nothing.
func (s *Service) ShareShoppingLive(ctx context.Context, userID, workspaceID, week, audience string) (ShoppingLiveResult, error) {
	if audience != ShoppingLiveAudienceSelf && audience != ShoppingLiveAudienceFamily {
		return ShoppingLiveResult{}, invalid("Неизвестная аудитория «%s».", audience)
	}
	if _, err := s.Space(ctx, userID, workspaceID); err != nil {
		return ShoppingLiveResult{}, err
	}
	if s.delivery == nil {
		return ShoppingLiveResult{}, errors.New("food: shopping live message needs a delivery")
	}
	members, err := s.workspaces.Members(ctx, userID, workspaceID)
	if err != nil {
		return ShoppingLiveResult{}, err
	}
	list, err := s.ShoppingList(ctx, userID, workspaceID, week)
	if err != nil {
		return ShoppingLiveResult{}, err
	}
	visible := 0
	for i := range list.Lines {
		if !list.Lines[i].Hidden {
			visible++
		}
	}
	if visible == 0 {
		return ShoppingLiveResult{Empty: true, Unreached: []string{}}, nil
	}
	ws, err := workspace.ParseID(workspaceID)
	if err != nil {
		return ShoppingLiveResult{}, workspace.ErrNotFound
	}
	monday, err := time.Parse("2006-01-02", list.Week)
	if err != nil {
		return ShoppingLiveResult{}, fmt.Errorf("parse shopping week: %w", err)
	}
	message := ShoppingLiveMessage(list, s.ShoppingLiveLink(list.Week))
	out := ShoppingLiveResult{Unreached: []string{}}
	for _, member := range members {
		if audience == ShoppingLiveAudienceSelf && member.UserID != userID {
			continue
		}
		sent, err := s.delivery.Send(ctx, member.UserID, message)
		if err != nil || len(sent) == 0 {
			out.Unreached = append(out.Unreached, displayOrMember(member.DisplayName))
			continue
		}
		tracked := false
		for _, ref := range sent {
			if _, err := s.st.Queries().UpsertFoodShoppingLiveMessage(ctx, db.UpsertFoodShoppingLiveMessageParams{
				WorkspaceID: ws, UserID: parseUser(member.UserID),
				Week:           pgtypeDate(monday),
				Platform:       string(ref.Platform),
				ConversationID: ref.ConversationID, RemoteMessageID: ref.RemoteMessageID,
			}); err != nil {
				slog.WarnContext(ctx, "track shopping live message failed", slog.String("error", err.Error()))
				continue
			}
			tracked = true
		}
		if !tracked {
			out.Unreached = append(out.Unreached, displayOrMember(member.DisplayName))
			continue
		}
		out.Reached++
	}
	return out, nil
}

// SyncShoppingLiveMessages edits every tracked live message of the space in
// place. Rows older than the edit window and rows of members who left are
// dropped; a deleted or blocked message never fails the others. It is best
// effort and runs in the background after a shopping change.
func (s *Service) SyncShoppingLiveMessages(ctx context.Context, workspaceID string) {
	if s.delivery == nil {
		return
	}
	ws, err := workspace.ParseID(workspaceID)
	if err != nil {
		return
	}
	cutoff := s.now().Add(-shoppingLiveEditWindow)
	if _, err := s.st.Queries().DeleteExpiredFoodShoppingLiveMessages(ctx, db.DeleteExpiredFoodShoppingLiveMessagesParams{
		WorkspaceID: ws, CreatedAt: cutoff,
	}); err != nil {
		slog.WarnContext(ctx, "delete expired shopping live messages failed", slog.String("error", err.Error()))
	}
	rows, err := s.st.Queries().ListFoodShoppingLiveMessages(ctx, ws)
	if err != nil {
		slog.WarnContext(ctx, "list shopping live messages failed", slog.String("error", err.Error()))
		return
	}
	// One list and message per (week, recipient), however many copies they got.
	messages := map[string]unibot.Message{}
	failed := map[string]bool{}
	for _, row := range rows {
		if ctx.Err() != nil {
			return
		}
		if row.CreatedAt.Before(cutoff) {
			if _, err := s.st.Queries().DeleteFoodShoppingLiveMessage(ctx, row.ID); err != nil {
				slog.WarnContext(ctx, "delete expired shopping live message failed", slog.String("error", err.Error()))
			}
			continue
		}
		userID := workspace.FormatID(row.UserID)
		week := formatPlanDay(row.Week.Time)
		cacheKey := week + "\x00" + userID
		message, cached := messages[cacheKey]
		if !cached && !failed[cacheKey] {
			if _, err := s.Space(ctx, userID, workspaceID); err != nil {
				if errors.Is(err, workspace.ErrNotFound) {
					if _, err := s.st.Queries().DeleteFoodShoppingLiveMessage(ctx, row.ID); err != nil {
						slog.WarnContext(ctx, "delete stale shopping live message failed", slog.String("error", err.Error()))
					}
					continue
				}
				failed[cacheKey] = true
				slog.WarnContext(ctx, "shopping live space check failed", slog.String("error", err.Error()))
				continue
			}
			list, err := s.ShoppingList(ctx, userID, workspaceID, week)
			if err != nil {
				failed[cacheKey] = true
				slog.WarnContext(ctx, "shopping live list failed", slog.String("error", err.Error()))
				continue
			}
			message = ShoppingLiveMessage(list, s.ShoppingLiveLink(week))
			messages[cacheKey] = message
		}
		if failed[cacheKey] {
			continue
		}
		sent := unibot.SentMessage{
			Platform:       unibot.Platform(row.Platform),
			ConversationID: row.ConversationID, RemoteMessageID: row.RemoteMessageID,
		}
		if err := s.delivery.Edit(ctx, []unibot.SentMessage{sent}, message); err != nil && !isMessageNotModified(err) {
			slog.WarnContext(ctx, "update shopping live message failed",
				slog.String("workspace_id", workspaceID), slog.String("error", err.Error()))
		}
	}
}

// scheduleLiveSync pushes the text after a shopping change. Like the widget
// sync it runs in the background with its own bounded context, so a slow
// messenger never blocks or fails the mutation that caused it.
func (s *Service) scheduleLiveSync(workspaceID string) {
	if s.delivery == nil {
		return
	}
	s.widgetSync.Add(1)
	go func() {
		defer s.widgetSync.Done()
		ctx, cancel := context.WithTimeout(context.Background(), shoppingWidgetSyncTimeout)
		defer cancel()
		s.SyncShoppingLiveMessages(ctx, workspaceID)
	}()
}

// isMessageNotModified reports the messengers' "nothing changed" answer,
// which is a success for an edit.
func isMessageNotModified(err error) bool {
	if err == nil {
		return false
	}
	text := strings.ToLower(err.Error())
	return strings.Contains(text, "message is not modified") || strings.Contains(text, "m_not_modified")
}

// pgtypeDate keeps the week argument of the tracker in the shape sqlc uses.
func pgtypeDate(t time.Time) pgtype.Date { return pgtype.Date{Time: t, Valid: true} }
