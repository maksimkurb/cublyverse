package food

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/maksimkurb/cublyverse/internal/store/db"
	"github.com/maksimkurb/cublyverse/internal/workspace"
	unibot "github.com/maksimkurb/cublyverse/unibot"
)

// Telegram shopping widgets (docs/food/DESIGN.md §5): an interactive HTML
// widget with one tap row per «Купить» line. The code is immutable in Telegram
// and the state lives in chat_data, which the bot rebuilds from the shopping
// list; a tap asks the bot and the bot toggles the bought mark.

// WidgetDelivery sends and updates Telegram widgets. It is optional and
// separate from Delivery so a service (or a test) without widgets keeps
// working: the text share is the fallback.
type WidgetDelivery interface {
	// SendWidget delivers a widget to the user's Telegram private chat.
	SendWidget(ctx context.Context, principalID string, widget unibot.Widget) ([]unibot.SentMessage, error)
	// EditWidgetData rewrites the chat state of a sent widget.
	EditWidgetData(ctx context.Context, sent unibot.SentMessage, chatData string) error
}

// WithWidgetDelivery sets the widget delivery. Without it the widget share
// answers a clear error and the text share still works.
func WithWidgetDelivery(delivery WidgetDelivery) Option {
	return func(s *Service) {
		s.widgetDelivery = delivery
	}
}

// Audiences of the widget share.
const (
	// ShoppingWidgetAudienceSelf sends only to the caller.
	ShoppingWidgetAudienceSelf = "self"
	// ShoppingWidgetAudienceFamily sends to every member of the space,
	// the caller included.
	ShoppingWidgetAudienceFamily = "family"
)

// ShoppingWidgetResult tells who received the widget.
type ShoppingWidgetResult struct {
	// Empty means the list had no non-hidden rows; nothing was sent.
	Empty bool
	// Reached counts the members who received a tracked widget.
	Reached int
	// Unreached names the members without a Telegram binding or with a
	// failed send.
	Unreached []string
	// Unavailable is true when Telegram refused HTML widgets for the bot
	// (for example INPUT_MEDIA_WIDGET_NOT_ALLOWED), so no widget could be
	// sent even to members who have a Telegram binding.
	Unavailable bool
}

const (
	// shoppingWidgetNameRunes bounds a product name in the state so even one
	// long Russian name fits the 1024-byte budget.
	shoppingWidgetNameRunes = 60
	// shoppingWidgetQtyRunes bounds a quantity text.
	shoppingWidgetQtyRunes = 24
	// shoppingWidgetSyncTimeout bounds the best-effort push after a change.
	shoppingWidgetSyncTimeout = 20 * time.Second
)

// ShoppingWidgetShortID is the stable row id carried in a widget request:
// sha256 hex of the product key, first 10 characters. It survives reordering,
// quantity edits and bought marks; only a different product gets a new id.
func ShoppingWidgetShortID(productKey string) string {
	sum := sha256.Sum256([]byte(productKey))
	return hex.EncodeToString(sum[:])[:10]
}

// shoppingWidgetVisible returns the rows the widget shows: everything except
// hidden lines, bought ones included (they are struck through and tappable).
func shoppingWidgetVisible(list ShoppingList) []ShoppingLine {
	out := make([]ShoppingLine, 0, len(list.Lines))
	for i := range list.Lines {
		if !list.Lines[i].Hidden {
			out = append(out, list.Lines[i])
		}
	}
	return out
}

// shoppingWidgetState is the compact chat_data JSON. Rows are arrays
// [shortID, name, qtyText, bought] to keep the 1024-byte budget for as many
// rows as possible; More counts the rows that did not fit.
type shoppingWidgetState struct {
	Week  string  `json:"w"`
	Total int     `json:"n"`
	More  int     `json:"m"`
	Rows  [][]any `json:"r"`
}

// BuildShoppingWidgetState encodes the list into chat_data. It walks the rows
// in list order and keeps as many as fit into MaxWidgetDataBytes; names and
// quantities are clipped so at least one row fits even with pathological
// input. The result is always valid JSON within the limit.
func BuildShoppingWidgetState(list ShoppingList) string {
	lines := shoppingWidgetVisible(list)
	state := shoppingWidgetState{Week: list.Week, Total: len(lines), More: len(lines), Rows: [][]any{}}
	for i := range lines {
		line := &lines[i]
		state.Rows = append(state.Rows, []any{
			ShoppingWidgetShortID(line.ProductKey),
			clipRunes(line.Name, shoppingWidgetNameRunes),
			clipRunes(exportQty(line.Qty, line.Unit, line.NoQty), shoppingWidgetQtyRunes),
			boolInt(line.Bought),
		})
		state.More--
		if encoded, err := json.Marshal(state); err != nil || len(encoded) > unibot.MaxWidgetDataBytes {
			state.Rows = state.Rows[:len(state.Rows)-1]
			state.More++
			break
		}
	}
	encoded, err := json.Marshal(state)
	if err != nil {
		// The state is built from strings and ints only; this cannot happen.
		return `{"w":"","n":0,"m":0,"r":[]}`
	}
	return string(encoded)
}

func boolInt(value bool) int {
	if value {
		return 1
	}
	return 0
}

// clipRunes cuts a string to at most n runes, marking the cut with an ellipsis.
func clipRunes(value string, n int) string {
	runes := []rune(value)
	if len(runes) <= n {
		return value
	}
	return string(runes[:n-1]) + "…"
}

// ShoppingWidgetCaption names the week and explains the synchronization.
func ShoppingWidgetCaption(list ShoppingList) string {
	monday, err := time.Parse("2006-01-02", list.Week)
	if err != nil {
		return "Список «Купить». Отмечайте купленное — галочки синхронизируются у всей семьи."
	}
	sunday := monday.AddDate(0, 0, 6)
	return fmt.Sprintf("Список «Купить» на неделю %s–%s. Отмечайте купленное — галочки синхронизируются у всей семьи.",
		monday.Format("02.01"), sunday.Format("02.01"))
}

// ShoppingWidgetHTML is the widget document: one self-contained HTML page with
// inline CSS and JavaScript, Telegram theme variables, no external resources.
// It draws the rows from TelegramWidget.chatData and asks the bot with
// request("t:<short id>"); the bot answers and pushes a new state.
const ShoppingWidgetHTML = `<!doctype html>
<html lang="ru">
<head>
<meta charset="utf-8">
<meta name="viewport" content="width=device-width, initial-scale=1">
<style>
:root{color-scheme:light dark}
html,body{margin:0;padding:0;background:transparent}
body{font-family:system-ui,-apple-system,"Segoe UI",Roboto,sans-serif;font-size:15px;line-height:1.35;color:var(--tg-theme-text-color,#111);padding:2px 0 4px}
.week{color:var(--tg-theme-hint-color,#707579);font-size:12px;margin:0 0 6px;padding:0 2px}
.list{display:flex;flex-direction:column;gap:2px;margin:0;padding:0;list-style:none}
.row{display:flex;align-items:center;gap:10px;width:100%;min-height:44px;padding:6px 8px;border:0;border-radius:10px;background:transparent;color:inherit;font:inherit;text-align:left;cursor:pointer;-webkit-tap-highlight-color:transparent}
.row:active{background:var(--tg-theme-secondary-bg-color,#f1f1f1)}
.row[data-p="1"]{opacity:.55}
.box{flex:none;width:22px;height:22px;border-radius:6px;border:2px solid var(--tg-theme-hint-color,#8e8e93);display:flex;align-items:center;justify-content:center;font-size:14px;line-height:1;color:var(--tg-theme-button-text-color,#fff)}
.row[data-b="1"] .box{background:var(--tg-theme-button-color,#3390ec);border-color:var(--tg-theme-button-color,#3390ec)}
.name{flex:1;min-width:0;overflow-wrap:anywhere}
.row[data-b="1"] .name{text-decoration:line-through;color:var(--tg-theme-hint-color,#707579)}
.qty{flex:none;color:var(--tg-theme-hint-color,#707579);font-size:13px;white-space:nowrap}
.more{color:var(--tg-theme-hint-color,#707579);font-size:12px;margin:8px 2px 0}
.empty{color:var(--tg-theme-hint-color,#707579);margin:8px 2px}
.err{color:var(--tg-theme-destructive-text-color,#d70015);font-size:12px;margin:6px 2px 0;min-height:1em}
</style>
</head>
<body>
<p class="week" id="week"></p>
<ul class="list" id="list"></ul>
<p class="more" id="more" hidden></p>
<p class="err" id="err" role="status"></p>
<script>
(function () {
  "use strict";
  var W = window.TelegramWidget;
  if (!W) { return; }
  var listEl = document.getElementById("list");
  var weekEl = document.getElementById("week");
  var moreEl = document.getElementById("more");
  var errEl = document.getElementById("err");
  var pending = {};

  function parse(raw) {
    if (!raw) { return null; }
    try { return JSON.parse(raw); } catch (e) { return null; }
  }
  function plural(n, one, few, many) {
    var m10 = n % 10, m100 = n % 100;
    if (m10 === 1 && m100 !== 11) { return one; }
    if (m10 >= 2 && m10 <= 4 && (m100 < 12 || m100 > 14)) { return few; }
    return many;
  }
  function weekText(week) {
    if (!week || week.length < 10) { return ""; }
    return "Неделя с " + week.slice(8, 10) + "." + week.slice(5, 7);
  }
  function qtyText(qty) { return qty ? qty : "по вкусу"; }

  function render() {
    var state = parse(W.chatData);
    listEl.textContent = "";
    errEl.textContent = "";
    if (!state || !state.r || state.r.length === 0) {
      weekEl.textContent = "Список «Купить»";
      var empty = document.createElement("li");
      empty.className = "empty";
      empty.textContent = "Список пуст.";
      listEl.appendChild(empty);
      moreEl.hidden = true;
      return;
    }
    weekEl.textContent = weekText(state.w);
    for (var i = 0; i < state.r.length; i++) {
      var row = state.r[i];
      var li = document.createElement("li");
      var btn = document.createElement("button");
      btn.type = "button";
      btn.className = "row";
      btn.setAttribute("data-id", row[0]);
      btn.setAttribute("data-b", row[3] ? "1" : "0");
      btn.setAttribute("aria-pressed", row[3] ? "true" : "false");
      var box = document.createElement("span");
      box.className = "box";
      box.textContent = row[3] ? "✓" : "";
      var name = document.createElement("span");
      name.className = "name";
      name.textContent = row[1];
      var qty = document.createElement("span");
      qty.className = "qty";
      qty.textContent = qtyText(row[2]);
      btn.appendChild(box);
      btn.appendChild(name);
      btn.appendChild(qty);
      btn.addEventListener("click", onTap);
      li.appendChild(btn);
      listEl.appendChild(li);
    }
    var rest = (state.n || 0) - state.r.length;
    if (rest > 0) {
      moreEl.hidden = false;
      moreEl.textContent = "Ещё " + rest + " " + plural(rest, "строка", "строки", "строк") + " — откройте список в приложении.";
    } else {
      moreEl.hidden = true;
    }
  }

  function onTap(ev) {
    var btn = ev.currentTarget;
    var id = btn.getAttribute("data-id");
    if (!id || pending[id]) { return; }
    pending[id] = true;
    btn.setAttribute("data-p", "1");
    errEl.textContent = "";
    W.request("t:" + id).then(function (answer) {
      pending[id] = false;
      btn.removeAttribute("data-p");
      var result = answer ? parse(answer.result) : null;
      if (result && result.ok) { return; }
      errEl.textContent = result && result.e ? result.e : "Не удалось изменить отметку.";
    }, function (error) {
      pending[id] = false;
      btn.removeAttribute("data-p");
      var code = error ? error.code : "";
      if (code === "RATE_LIMITED") {
        errEl.textContent = "Слишком часто. Подождите секунду.";
      } else if (code === "TIMEOUT") {
        errEl.textContent = "Бот не ответил. Попробуйте ещё раз.";
      } else if (code === "NOT_ALLOWED") {
        errEl.textContent = "Этот виджет не может отправлять запросы.";
      } else {
        errEl.textContent = "Не удалось изменить отметку.";
      }
    });
  }

  W.onEvent("chatDataChanged", render);
  W.ready();
  render();
})();
</script>
</body>
</html>
`

// widgetAnswer is the small JSON the bot sends back to the widget. The widget
// shows Error when OK is false.
type widgetAnswer struct {
	OK    bool   `json:"ok"`
	Error string `json:"e,omitempty"`
}

func widgetOK() string { return `{"ok":true}` }

func widgetError(message string) string {
	encoded, err := json.Marshal(widgetAnswer{Error: message})
	if err != nil {
		return `{"ok":false}`
	}
	return string(encoded)
}

// WidgetQueryInput is one request from a widget, already resolved by the
// runtime: who tapped, in which tracked message, with what data.
type WidgetQueryInput struct {
	Platform        string
	ConversationID  string
	RemoteMessageID string
	// UserID is the resolved SSO principal of the sender.
	UserID string
	// Linked reports whether the sender has a messenger binding.
	Linked bool
	Data   string
}

// HandleWidgetQuery serves one widget request: "t:<short row id>" toggles the
// bought mark of that row. The tracked message decides the space, week and
// recipient; the widget data only names a row of the current list. Every
// rejection is a small JSON answer the widget can show, never a mutation.
func (s *Service) HandleWidgetQuery(ctx context.Context, in WidgetQueryInput) string {
	if !in.Linked || in.UserID == "" {
		return widgetError("Войдите в приложение и привяжите Telegram.")
	}
	if len(in.Data) == 0 || len(in.Data) > unibot.MaxWidgetQueryBytes {
		return widgetError("Некорректный запрос.")
	}
	row, err := s.st.Queries().GetFoodShoppingWidgetByMessage(ctx, db.GetFoodShoppingWidgetByMessageParams{
		Platform: in.Platform, ConversationID: in.ConversationID, RemoteMessageID: in.RemoteMessageID,
	})
	if errors.Is(err, pgx.ErrNoRows) {
		return widgetError("Виджет устарел. Отправьте список заново.")
	}
	if err != nil {
		return widgetError("Не удалось изменить отметку.")
	}
	if workspace.FormatID(row.UserID) != in.UserID {
		return widgetError("Это виджет другого участника.")
	}
	workspaceID := workspace.FormatID(row.WorkspaceID)
	if _, err := s.Space(ctx, in.UserID, workspaceID); err != nil {
		return widgetError("Нет доступа к списку.")
	}
	shortID, ok := strings.CutPrefix(in.Data, "t:")
	if !ok || shortID == "" {
		return widgetError("Некорректный запрос.")
	}
	week := formatPlanDay(row.Week.Time)
	list, err := s.ShoppingList(ctx, in.UserID, workspaceID, week)
	if err != nil {
		return widgetError("Не удалось изменить отметку.")
	}
	var line *ShoppingLine
	for i := range list.Lines {
		l := &list.Lines[i]
		if l.Hidden {
			continue
		}
		if ShoppingWidgetShortID(l.ProductKey) == shortID {
			line = l
			break
		}
	}
	if line == nil {
		return widgetError("Строка уже не в списке.")
	}
	if _, err := s.SetShoppingBought(ctx, in.UserID, workspaceID, line.ProductKey, week, !line.Bought, uuid.NewString()); err != nil {
		return widgetError("Не удалось изменить отметку.")
	}
	// SetShoppingBought notifies the space, and the notify hook pushes the new
	// state to every active widget of the workspace in the background.
	return widgetOK()
}

// ShareShoppingWidget sends the week widget to the caller or to every member
// of the space with a Telegram binding (the caller included). Each send is
// tracked, so later changes can update it. An empty list sends nothing.
func (s *Service) ShareShoppingWidget(ctx context.Context, userID, workspaceID, week, audience string) (ShoppingWidgetResult, error) {
	if audience != ShoppingWidgetAudienceSelf && audience != ShoppingWidgetAudienceFamily {
		return ShoppingWidgetResult{}, invalid("Неизвестная аудитория «%s».", audience)
	}
	if _, err := s.Space(ctx, userID, workspaceID); err != nil {
		return ShoppingWidgetResult{}, err
	}
	if s.widgetDelivery == nil {
		return ShoppingWidgetResult{}, errors.New("food: shopping widget needs a widget delivery")
	}
	members, err := s.workspaces.Members(ctx, userID, workspaceID)
	if err != nil {
		return ShoppingWidgetResult{}, err
	}
	list, err := s.ShoppingList(ctx, userID, workspaceID, week)
	if err != nil {
		return ShoppingWidgetResult{}, err
	}
	if len(shoppingWidgetVisible(list)) == 0 {
		return ShoppingWidgetResult{Empty: true, Unreached: []string{}}, nil
	}
	ws, err := workspace.ParseID(workspaceID)
	if err != nil {
		return ShoppingWidgetResult{}, workspace.ErrNotFound
	}
	monday, err := time.Parse("2006-01-02", list.Week)
	if err != nil {
		return ShoppingWidgetResult{}, fmt.Errorf("parse shopping week: %w", err)
	}
	widget := unibot.Widget{
		HTML:         ShoppingWidgetHTML,
		Caption:      ShoppingWidgetCaption(list),
		AllowQueries: true,
		ChatData:     BuildShoppingWidgetState(list),
	}
	out := ShoppingWidgetResult{Unreached: []string{}}
	for _, member := range members {
		if audience == ShoppingWidgetAudienceSelf && member.UserID != userID {
			continue
		}
		sent, err := s.widgetDelivery.SendWidget(ctx, member.UserID, widget)
		if err != nil || len(sent) == 0 {
			if widgetRefused(err) {
				out.Unavailable = true
			}
			out.Unreached = append(out.Unreached, displayOrMember(member.DisplayName))
			continue
		}
		tracked := true
		for _, message := range sent {
			if _, err := s.st.Queries().UpsertFoodShoppingWidget(ctx, db.UpsertFoodShoppingWidgetParams{
				WorkspaceID: ws, UserID: parseUser(member.UserID),
				Week:           pgtype.Date{Time: monday, Valid: true},
				Platform:       string(message.Platform),
				ConversationID: message.ConversationID, RemoteMessageID: message.RemoteMessageID,
			}); err != nil {
				slog.WarnContext(ctx, "track shopping widget failed", slog.String("error", err.Error()))
				tracked = false
			}
		}
		if !tracked {
			out.Unreached = append(out.Unreached, displayOrMember(member.DisplayName))
			continue
		}
		out.Reached++
	}
	return out, nil
}

// widgetRefused reports whether Telegram itself refused HTML widgets for the
// bot. Ordinary bots are currently rejected in production with
// INPUT_MEDIA_WIDGET_NOT_ALLOWED; this is different from a member who has no
// Telegram binding or a transient send failure.
func widgetRefused(err error) bool {
	return err != nil && strings.Contains(strings.ToUpper(err.Error()), "INPUT_MEDIA_WIDGET_NOT_ALLOWED")
}

// SyncShoppingWidgets pushes the current shopping state to every tracked
// widget of the space. It is best effort: a deleted message or a member who
// left never fails the others. Rows of departed members are removed.
func (s *Service) SyncShoppingWidgets(ctx context.Context, workspaceID string) {
	if s.widgetDelivery == nil {
		return
	}
	ws, err := workspace.ParseID(workspaceID)
	if err != nil {
		return
	}
	rows, err := s.st.Queries().ListFoodShoppingWidgets(ctx, ws)
	if err != nil {
		slog.WarnContext(ctx, "list shopping widgets failed", slog.String("error", err.Error()))
		return
	}
	// The list of one week is read once per recipient, however many widget
	// messages that recipient has.
	states := map[string]string{}
	failed := map[string]bool{}
	for _, row := range rows {
		if ctx.Err() != nil {
			return
		}
		userID := workspace.FormatID(row.UserID)
		week := formatPlanDay(row.Week.Time)
		cacheKey := week + "\x00" + userID
		state, cached := states[cacheKey]
		if !cached && !failed[cacheKey] {
			if _, err := s.Space(ctx, userID, workspaceID); err != nil {
				if errors.Is(err, workspace.ErrNotFound) {
					if _, err := s.st.Queries().DeleteFoodShoppingWidget(ctx, row.ID); err != nil {
						slog.WarnContext(ctx, "delete stale shopping widget failed", slog.String("error", err.Error()))
					}
					continue
				}
				failed[cacheKey] = true
				slog.WarnContext(ctx, "shopping widget space check failed", slog.String("error", err.Error()))
				continue
			}
			list, err := s.ShoppingList(ctx, userID, workspaceID, week)
			if err != nil {
				failed[cacheKey] = true
				slog.WarnContext(ctx, "shopping widget list failed", slog.String("error", err.Error()))
				continue
			}
			state = BuildShoppingWidgetState(list)
			states[cacheKey] = state
		}
		if failed[cacheKey] {
			continue
		}
		sent := unibot.SentMessage{
			Platform:       unibot.Platform(row.Platform),
			ConversationID: row.ConversationID, RemoteMessageID: row.RemoteMessageID,
		}
		if err := s.widgetDelivery.EditWidgetData(ctx, sent, state); err != nil {
			slog.WarnContext(ctx, "update shopping widget failed",
				slog.String("workspace_id", workspaceID), slog.String("error", err.Error()))
		}
	}
}

// scheduleWidgetSync pushes the state after a shopping change. It runs in the
// background with its own bounded context: a slow messenger never blocks or
// fails the mutation that caused it.
func (s *Service) scheduleWidgetSync(workspaceID string) {
	if s.widgetDelivery == nil {
		return
	}
	s.widgetSync.Add(1)
	go func() {
		defer s.widgetSync.Done()
		ctx, cancel := context.WithTimeout(context.Background(), shoppingWidgetSyncTimeout)
		defer cancel()
		s.SyncShoppingWidgets(ctx, workspaceID)
	}()
}

// WaitWidgetSync waits for the background widget pushes started so far. Tests
// call it before closing the database; a running process does not need it
// because every push has its own bounded timeout.
func (s *Service) WaitWidgetSync() {
	s.widgetSync.Wait()
}
