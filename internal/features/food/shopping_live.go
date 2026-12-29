package food

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"reflect"
	"strings"
	"time"

	"github.com/maksimkurb/cublyverse/internal/outbox"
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
	// Reached counts the members the message is on its way to.
	Reached int
	// Unreached names the members without a linked messenger.
	Unreached []string
}

const (
	// shoppingLiveEditWindow is how long a tracked message is updated after
	// it was sent.
	shoppingLiveEditWindow = 24 * time.Hour
	// shoppingLiveMaxBytes bounds the list body well below the 4096-byte
	// limits in unibot.ValidateHTML (Telegram's 4096-character text limit);
	// the clipping note and HTML markup stay inside it.
	shoppingLiveMaxBytes = 3500
	// shoppingLiveLinkLabel is the deep-link text and Telegram button label.
	shoppingLiveLinkLabel = "Открыть список"
)

// ShoppingLiveLink is the WebApp deep link to the shopping tab, or "" when no
// WebApp root is configured. The root is the same one the proposal bot uses
// ("https://host/app/"). The optional legacy week argument is ignored: the
// list is one per space.
func (s *Service) ShoppingLiveLink(_ ...string) string {
	root := strings.TrimSpace(s.webAppURL)
	if root == "" {
		return ""
	}
	return strings.TrimRight(root, "/") + "/food?tab=shopping"
}

// ShoppingLiveMessage builds the live message of the workspace list: clean
// aisle sections, explicit status on every row (🟧 not bought yet, ✅ bought),
// hidden rows omitted, long lists clipped with a pointer to the app. Limits
// are byte limits and count UTF-8 emoji as their 4 bytes. Telegram gets the
// deep link as an inline button and Matrix renders it as a link in the body.
func ShoppingLiveMessage(list ShoppingList, link string) unibot.Message {
	visible := make([]ShoppingLine, 0, len(list.Lines))
	for i := range list.Lines {
		if !list.Lines[i].Hidden {
			visible = append(visible, list.Lines[i])
		}
	}

	header := "Купить"
	plain := header
	rich := unibot.EscapeHTML(header)
	shown := 0
	lastAisle := ""
	for i := range visible {
		line := &visible[i]
		aisle := line.AisleName
		if aisle == "" {
			aisle = line.Aisle
		}
		status := "🟧 "
		if line.Bought {
			status = "✅ "
		}
		row := status + line.Name
		if qty := exportQty(line.Qty, line.Unit, line.NoQty); qty != "" {
			row += " " + qty
		}
		plainBlock := "\n" + row
		richBlock := "\n" + unibot.EscapeHTML(row)
		if aisle != lastAisle {
			plainBlock = "\n\n" + aisle + plainBlock
			richBlock = "\n\n<b>" + unibot.EscapeHTML(aisle) + "</b>" + richBlock
		}
		// len(string) counts UTF-8 bytes, so the 4-byte status emoji are
		// included in both the plain and the escaped HTML budgets.
		if len(plain)+len(plainBlock) > shoppingLiveMaxBytes ||
			len(rich)+len(richBlock) > shoppingLiveMaxBytes {
			break
		}
		plain += plainBlock
		rich += richBlock
		shown++
		lastAisle = aisle
	}
	if rest := len(visible) - shown; rest > 0 {
		note := fmt.Sprintf("…и ещё %d %s — откройте список в приложении.", rest, plural(rest, "позиция", "позиции", "позиций"))
		plain += "\n" + note
		rich += "\n" + unibot.EscapeHTML(note)
	}
	if len(visible) == 0 {
		plain += "\nСписок пуст."
		rich += "\nСписок пуст."
	}
	message := unibot.Message{Text: plain, HTML: rich}
	if link := strings.TrimSpace(link); strings.HasPrefix(link, "https://") {
		message.Actions = [][]unibot.Action{{
			{ID: "shopping_open", Label: shoppingLiveLinkLabel, Kind: unibot.ActionOpenApp, URL: link, Style: unibot.ActionStylePrimary},
		}}
	}
	return message
}

// topicShoppingLive is the topic of the live messages in the queue; the ref is
// the workspace id.
const topicShoppingLive = "food.shopping_live"

// shoppingLiveRepeatWindow swallows a double tap on «Отправить».
const shoppingLiveRepeatWindow = 5 * time.Second

// ShareShoppingLive sends the live message of the workspace list to the caller
// or to every member of the space (the caller included). Each member receives
// it in their own delivery mode through the message queue; every copy that
// arrives is tracked so later changes can edit it. An empty list sends nothing. The legacy week argument is
// validated and ignored.
func (s *Service) ShareShoppingLive(ctx context.Context, userID, workspaceID, week, audience string) (ShoppingLiveResult, error) {
	if audience != ShoppingLiveAudienceSelf && audience != ShoppingLiveAudienceFamily {
		return ShoppingLiveResult{}, invalid("Неизвестная аудитория «%s».", audience)
	}
	if _, err := s.Space(ctx, userID, workspaceID); err != nil {
		return ShoppingLiveResult{}, err
	}
	if s.queue == nil {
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
	message := ShoppingLiveMessage(list, s.ShoppingLiveLink())
	out := ShoppingLiveResult{Unreached: []string{}}
	// A closed page must not leave half of the family without the list.
	ctx = context.WithoutCancel(ctx)
	key := fmt.Sprintf("%s:%s:%s:%d", topicShoppingLive, workspaceID, userID, s.now().Unix()/int64(shoppingLiveRepeatWindow/time.Second))
	for _, member := range members {
		if audience == ShoppingLiveAudienceSelf && member.UserID != userID {
			continue
		}
		err := s.queue.Enqueue(ctx, nil, outbox.Message{
			UserID: member.UserID, Message: message, Topic: topicShoppingLive, Ref: workspaceID, Key: key,
			// A list that still waits is outdated by this one.
			Group: topicShoppingLive + ":" + workspaceID,
		})
		if err != nil {
			if !errors.Is(err, outbox.ErrNoRoute) {
				slog.WarnContext(ctx, "queue shopping live message failed", slog.String("error", err.Error()))
			}
			out.Unreached = append(out.Unreached, displayOrMember(member.DisplayName))
			continue
		}
		out.Reached++
	}
	return out, nil
}

// refreshShoppingLive puts the current list into a message that waited in the
// queue and drops it for a member who left the space.
func (s *Service) refreshShoppingLive(ctx context.Context, d *outbox.Delivery) (bool, error) {
	list, err := s.ShoppingList(ctx, d.UserID, d.Ref, "")
	if errors.Is(err, workspace.ErrNotFound) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	d.Message = ShoppingLiveMessage(list, s.ShoppingLiveLink())
	return true, nil
}

// trackShoppingLive remembers a copy that arrived. A list that changed while the
// message was on its way is corrected right away: that change found no copy to
// edit.
func (s *Service) trackShoppingLive(ctx context.Context, d outbox.Delivery, sent unibot.SentMessage) error {
	ws, err := workspace.ParseID(d.Ref)
	if err != nil {
		return nil
	}
	if _, err := s.st.Queries().UpsertFoodShoppingLiveMessage(ctx, db.UpsertFoodShoppingLiveMessageParams{
		WorkspaceID: ws, UserID: parseUser(d.UserID), Platform: string(sent.Platform),
		ConversationID: sent.ConversationID, RemoteMessageID: sent.RemoteMessageID,
	}); err != nil {
		return fmt.Errorf("track shopping live message: %w", err)
	}
	shown := d.Message
	if keep, err := s.refreshShoppingLive(ctx, &d); err != nil || !keep || reflect.DeepEqual(shown, d.Message) {
		return err
	}
	return s.queue.Edit(ctx, nil, []unibot.SentMessage{sent}, d.Message)
}

// SyncShoppingLiveMessages edits every tracked live message of the space in
// place, through the message queue. Rows older than the edit window and rows of members who left are
// dropped; a deleted or blocked message never fails the others. It is best
// effort and runs in the background after a shopping change.
func (s *Service) SyncShoppingLiveMessages(ctx context.Context, workspaceID string) {
	if s.queue == nil {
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
	// One list and message per recipient, however many copies they got.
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
		cacheKey := userID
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
			list, err := s.ShoppingList(ctx, userID, workspaceID, "")
			if err != nil {
				failed[cacheKey] = true
				slog.WarnContext(ctx, "shopping live list failed", slog.String("error", err.Error()))
				continue
			}
			message = ShoppingLiveMessage(list, s.ShoppingLiveLink())
			messages[cacheKey] = message
		}
		if failed[cacheKey] {
			continue
		}
		sent := unibot.SentMessage{
			Platform:       unibot.Platform(row.Platform),
			ConversationID: row.ConversationID, RemoteMessageID: row.RemoteMessageID,
		}
		if err := s.queue.Edit(ctx, nil, []unibot.SentMessage{sent}, message); err != nil {
			slog.WarnContext(ctx, "update shopping live message failed",
				slog.String("workspace_id", workspaceID), slog.String("error", err.Error()))
		}
	}
}

// scheduleLiveSync pushes the text after a shopping change. Like the widget
// sync it runs in the background with its own bounded context, so a slow
// messenger never blocks or fails the mutation that caused it.
func (s *Service) scheduleLiveSync(workspaceID string) {
	if s.queue == nil {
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
