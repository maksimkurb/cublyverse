package food

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"time"

	"github.com/maksimkurb/cublyverse/internal/outbox"
	"github.com/maksimkurb/cublyverse/internal/store/db"
	"github.com/maksimkurb/cublyverse/internal/workspace"
	unibot "github.com/maksimkurb/cublyverse/unibot"
)

// ShareResult tells who received the shared shopping list.
type ShareResult struct {
	// Empty means the list had no rows to send; nothing was sent.
	Empty bool
	// Reached counts the members the list is on its way to.
	Reached int
	// Unreached names the members without a linked messenger.
	Unreached []string
	// Chunks is messages sent per reached member (long lists are split).
	Chunks int
}

// CodeShareRateLimited is the 429 code of a repeated share tap.
const CodeShareRateLimited = "rate_limited"

// ShareRateLimitedError means a list was shared from the space less than a
// minute ago; the handler answers 429 with CodeShareRateLimited.
type ShareRateLimitedError struct{}

func (e *ShareRateLimitedError) Error() string { return "food: shopping share rate limited" }

// Share rate limit: one share per member per minute (reuses food_rate_events,
// kind 'share', so a double tap answers 429 instead of spamming the space).
const shareRateWindow = time.Minute

// shareChunkChars caps one message of a shared list well below the messenger
// limit (unibot.MaxHTMLLength), leaving room for the HTML escaping.
const shareChunkChars = 3500

// ShareShoppingList sends the one «Купить» list of the space (the export
// text, without bought and hidden rows) through the bot to every member of
// the space except the caller, each in their own delivery mode. The message
// names who shared it; long lists are split into several messages. An empty
// list sends nothing and reports Empty. Members without a linked messenger are
// reported by name in Unreached instead of failing the whole share. The legacy
// week argument is validated and ignored.
func (s *Service) ShareShoppingList(ctx context.Context, userID, workspaceID, week string) (ShareResult, error) {
	if _, err := s.Space(ctx, userID, workspaceID); err != nil {
		return ShareResult{}, err
	}
	if s.queue == nil {
		return ShareResult{}, errors.New("food: shopping share needs a delivery")
	}
	members, err := s.workspaces.Members(ctx, userID, workspaceID)
	if err != nil {
		return ShareResult{}, err
	}
	list, err := s.ShoppingList(ctx, userID, workspaceID, week)
	if err != nil {
		return ShareResult{}, err
	}
	visible := 0
	for i := range list.Lines {
		if !list.Lines[i].Bought && !list.Lines[i].Hidden {
			visible++
		}
	}
	if visible == 0 {
		return ShareResult{Empty: true, Unreached: []string{}}, nil
	}
	uid, err := workspace.ParseID(userID)
	if err != nil {
		return ShareResult{}, workspace.ErrNotFound
	}
	since := s.now().Add(-shareRateWindow)
	recent, err := s.st.Queries().CountFoodRateEventsSince(ctx, db.CountFoodRateEventsSinceParams{
		UserID: uid, Kind: "share", At: since,
	})
	if err != nil {
		return ShareResult{}, fmt.Errorf("count share rate events: %w", err)
	}
	if recent >= 1 {
		return ShareResult{}, &ShareRateLimitedError{}
	}
	text, err := s.ExportShoppingList(ctx, userID, workspaceID, week)
	if err != nil {
		return ShareResult{}, err
	}
	sharer := memberDisplayName(members, userID)
	body := fmt.Sprintf("%s делится списком «Купить»:\n%s", sharer, text)
	chunks := splitShareText(body)
	if err := s.st.Queries().RecordFoodRateEvent(ctx, db.RecordFoodRateEventParams{UserID: uid, Kind: "share"}); err != nil {
		return ShareResult{}, fmt.Errorf("record share rate event: %w", err)
	}
	out := ShareResult{Chunks: len(chunks), Unreached: []string{}}
	for _, m := range members {
		if m.UserID == userID {
			continue
		}
		if !s.sendShare(ctx, m.UserID, chunks) {
			out.Unreached = append(out.Unreached, displayOrMember(m.DisplayName))
			continue
		}
		out.Reached++
	}
	return out, nil
}

// sendShare queues every chunk for one member, in order; false means the member
// has no linked messenger.
func (s *Service) sendShare(ctx context.Context, principalID string, chunks []string) bool {
	for _, chunk := range chunks {
		if err := s.queue.Enqueue(ctx, nil, outbox.Message{
			UserID: principalID, Message: unibot.Message{Text: chunk, HTML: unibot.EscapeHTML(chunk)},
		}); err != nil {
			if !errors.Is(err, outbox.ErrNoRoute) {
				slog.WarnContext(ctx, "queue the shared list failed", slog.String("error", err.Error()))
			}
			return false
		}
	}
	return true
}

// splitShareText cuts the list into messages along line boundaries, so no
// message exceeds the messenger limit.
func splitShareText(text string) []string {
	var out []string
	var cur strings.Builder
	flush := func() {
		if cur.Len() > 0 {
			out = append(out, cur.String())
			cur.Reset()
		}
	}
	for _, line := range strings.Split(text, "\n") {
		if cur.Len() > 0 && cur.Len()+1+len(line) > shareChunkChars {
			flush()
		}
		if cur.Len() > 0 {
			cur.WriteString("\n")
		}
		cur.WriteString(line)
	}
	flush()
	if len(out) == 0 {
		return []string{text}
	}
	return out
}

// memberDisplayName finds the caller in the member list for the "who shared
// it" line.
func memberDisplayName(members []workspace.Member, userID string) string {
	for _, m := range members {
		if m.UserID == userID {
			return displayOrMember(m.DisplayName)
		}
	}
	return "Участник"
}

func displayOrMember(name string) string {
	if strings.TrimSpace(name) == "" {
		return "Участник"
	}
	return name
}
