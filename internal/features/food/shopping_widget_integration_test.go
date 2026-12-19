package food_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/maksimkurb/cublyverse/internal/features/food"
	unibot "github.com/maksimkurb/cublyverse/unibot"
)

// fakeWidgetDelivery records widget sends and edits per principal. Principals
// in fail answer with an error, like a member without a Telegram binding.
type fakeWidgetDelivery struct {
	mu      sync.Mutex
	next    int
	sent    map[string][]unibot.SentMessage
	widgets map[string][]unibot.Widget
	fail    map[string]bool
	failErr map[string]error
	edits   []widgetEdit
	editCh  chan struct{}
}

type widgetEdit struct {
	sent     unibot.SentMessage
	chatData string
}

func newFakeWidgetDelivery() *fakeWidgetDelivery {
	return &fakeWidgetDelivery{
		sent:    map[string][]unibot.SentMessage{},
		widgets: map[string][]unibot.Widget{},
		fail:    map[string]bool{},
		failErr: map[string]error{},
		editCh:  make(chan struct{}, 128),
	}
}

func (f *fakeWidgetDelivery) SendWidget(_ context.Context, principalID string, widget unibot.Widget) ([]unibot.SentMessage, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if err := f.failErr[principalID]; err != nil {
		return nil, err
	}
	if f.fail[principalID] {
		return nil, errors.New("principal has no telegram binding")
	}
	f.next++
	sent := unibot.SentMessage{
		Platform: unibot.PlatformTelegram, RemoteUserID: principalID,
		ConversationID: principalID, RemoteMessageID: fmt.Sprintf("%d", f.next),
	}
	f.sent[principalID] = append(f.sent[principalID], sent)
	f.widgets[principalID] = append(f.widgets[principalID], widget)
	return []unibot.SentMessage{sent}, nil
}

func (f *fakeWidgetDelivery) EditWidgetData(_ context.Context, sent unibot.SentMessage, chatData string) error {
	f.mu.Lock()
	f.edits = append(f.edits, widgetEdit{sent: sent, chatData: chatData})
	f.mu.Unlock()
	select {
	case f.editCh <- struct{}{}:
	default:
	}
	return nil
}

func (f *fakeWidgetDelivery) recipients() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	out := make([]string, 0, len(f.sent))
	for principal := range f.sent {
		out = append(out, principal)
	}
	return out
}

func (f *fakeWidgetDelivery) lastWidget(principal string) unibot.Widget {
	f.mu.Lock()
	defer f.mu.Unlock()
	list := f.widgets[principal]
	if len(list) == 0 {
		return unibot.Widget{}
	}
	return list[len(list)-1]
}

// waitEdits waits until want edits were recorded and returns all of them.
func (f *fakeWidgetDelivery) waitEdits(t *testing.T, want int) []widgetEdit {
	t.Helper()
	deadline := time.After(5 * time.Second)
	for {
		f.mu.Lock()
		edits := append([]widgetEdit(nil), f.edits...)
		f.mu.Unlock()
		if len(edits) >= want {
			return edits
		}
		select {
		case <-f.editCh:
		case <-deadline:
			t.Fatalf("only %d widget edits, want %d", len(edits), want)
		}
	}
}

// widgetFixture is the prefs fixture with a service wired to a fake widget
// delivery.
type widgetFixture struct {
	*prefsFixture
	widgets *fakeWidgetDelivery
	svc     *food.Service
}

func newWidgetFixture(t *testing.T) *widgetFixture {
	t.Helper()
	f := newPrefsFixture(t)
	widgets := newFakeWidgetDelivery()
	svc := food.New(f.st, f.workspaces, food.WithNotifier(f.notifier), food.WithWidgetDelivery(widgets))
	// The database is closed by the fixture's cleanup; wait for the
	// background widget pushes first (cleanups run last-in first-out).
	t.Cleanup(svc.WaitWidgetSync)
	return &widgetFixture{prefsFixture: f, widgets: widgets, svc: svc}
}

func (f *widgetFixture) addManual(t *testing.T, name string, qty float64, unit string) {
	t.Helper()
	if _, err := f.svc.CreateShoppingManualLines(context.Background(), f.owner, f.space,
		[]food.ShoppingManualInput{{Week: "2026-12-14", Name: name, Qty: &qty, Unit: unit}}); err != nil {
		t.Fatalf("add manual line: %v", err)
	}
}

func (f *widgetFixture) line(t *testing.T, name string) food.ShoppingLine {
	t.Helper()
	list, err := f.svc.ShoppingList(context.Background(), f.owner, f.space, "2026-12-14")
	if err != nil {
		t.Fatalf("ShoppingList: %v", err)
	}
	for _, line := range list.Lines {
		if line.Name == name {
			return line
		}
	}
	t.Fatalf("line %q not in the list", name)
	return food.ShoppingLine{}
}

// trackedWidget reads one tracked widget row of a user from the database.
func (f *widgetFixture) trackedWidget(t *testing.T, userID string) (conversation, message string) {
	t.Helper()
	err := f.st.Pool().QueryRow(context.Background(),
		`SELECT conversation_id, remote_message_id FROM food_shopping_widgets
		 WHERE workspace_id = $1 AND user_id = $2 ORDER BY id LIMIT 1`, mustUUID(t, f.space), mustUUID(t, userID)).
		Scan(&conversation, &message)
	if err != nil {
		t.Fatalf("read tracked widget: %v", err)
	}
	return conversation, message
}

func (f *widgetFixture) widgetCount(t *testing.T) int {
	t.Helper()
	var count int
	if err := f.st.Pool().QueryRow(context.Background(),
		`SELECT count(*) FROM food_shopping_widgets WHERE workspace_id = $1`, mustUUID(t, f.space)).Scan(&count); err != nil {
		t.Fatalf("count widgets: %v", err)
	}
	return count
}

func (f *widgetFixture) query(t *testing.T, userID, conversation, message, data string) string {
	t.Helper()
	return f.svc.HandleWidgetQuery(context.Background(), food.WidgetQueryInput{
		Platform: "telegram", ConversationID: conversation, RemoteMessageID: message,
		UserID: userID, Linked: true, Data: data,
	})
}

func TestShareShoppingWidgetSelf(t *testing.T) {
	f := newWidgetFixture(t)
	f.addManual(t, "Молоко", 1, "l")

	out, err := f.svc.ShareShoppingWidget(context.Background(), f.owner, f.space, "2026-12-14", food.ShoppingWidgetAudienceSelf)
	if err != nil {
		t.Fatalf("ShareShoppingWidget: %v", err)
	}
	if out.Empty || out.Reached != 1 || len(out.Unreached) != 0 {
		t.Fatalf("result = %+v, want one reached, none unreached", out)
	}
	if got := f.widgets.recipients(); len(got) != 1 || got[0] != f.owner {
		t.Fatalf("sent to %v, want only the caller", got)
	}
	widget := f.widgets.lastWidget(f.owner)
	if !widget.AllowQueries {
		t.Error("widget does not allow queries")
	}
	if !strings.Contains(widget.Caption, "Купить") || widget.ChatData == "" || widget.HTML == "" {
		t.Errorf("widget = %+v", widget)
	}
	var state struct {
		Rows [][]interface{} `json:"r"`
	}
	if err := json.Unmarshal([]byte(widget.ChatData), &state); err != nil || len(state.Rows) != 1 {
		t.Fatalf("chat data = %q (err %v), want one row", widget.ChatData, err)
	}
	if got := f.widgetCount(t); got != 1 {
		t.Errorf("tracked widgets = %d, want 1", got)
	}
}

func TestShareShoppingWidgetFamily(t *testing.T) {
	f := newWidgetFixture(t)
	f.addManual(t, "Молоко", 1, "l")

	out, err := f.svc.ShareShoppingWidget(context.Background(), f.owner, f.space, "2026-12-14", food.ShoppingWidgetAudienceFamily)
	if err != nil {
		t.Fatalf("ShareShoppingWidget: %v", err)
	}
	if out.Reached != 2 || len(out.Unreached) != 0 {
		t.Fatalf("result = %+v, want both members reached", out)
	}
	if got := f.widgetCount(t); got != 2 {
		t.Errorf("tracked widgets = %d, want 2", got)
	}

	// A member without a Telegram binding is named, the others still get it.
	f.widgets.fail[f.friend] = true
	out, err = f.svc.ShareShoppingWidget(context.Background(), f.owner, f.space, "2026-12-14", food.ShoppingWidgetAudienceFamily)
	if err != nil {
		t.Fatalf("ShareShoppingWidget with a failing member: %v", err)
	}
	if out.Reached != 1 || len(out.Unreached) != 1 || out.Unreached[0] != "friend" {
		t.Fatalf("result = %+v, want the friend unreached by name", out)
	}
	if out.Unavailable {
		t.Fatalf("result = %+v, generic send failure must not mark widgets unavailable", out)
	}
}

func TestShareShoppingWidgetReportsTelegramRefusal(t *testing.T) {
	f := newWidgetFixture(t)
	f.addManual(t, "Молоко", 1, "l")
	f.widgets.failErr[f.owner] = errors.New("telegram: telegram sendWidget: Bad Request: INPUT_MEDIA_WIDGET_NOT_ALLOWED")
	out, err := f.svc.ShareShoppingWidget(context.Background(), f.owner, f.space, "2026-12-14", food.ShoppingWidgetAudienceSelf)
	if err != nil {
		t.Fatalf("ShareShoppingWidget: %v", err)
	}
	if out.Reached != 0 || len(out.Unreached) != 1 || out.Unreached[0] != "owner" {
		t.Fatalf("result = %+v, want owner unreached", out)
	}
	if !out.Unavailable {
		t.Fatalf("result = %+v, want Unavailable for Telegram widget refusal", out)
	}
}

func TestShareShoppingWidgetEmpty(t *testing.T) {
	f := newWidgetFixture(t)

	out, err := f.svc.ShareShoppingWidget(context.Background(), f.owner, f.space, "2026-12-14", food.ShoppingWidgetAudienceFamily)
	if err != nil {
		t.Fatalf("ShareShoppingWidget: %v", err)
	}
	if !out.Empty || out.Reached != 0 {
		t.Fatalf("result = %+v, want empty", out)
	}
	if got := f.widgets.recipients(); len(got) != 0 {
		t.Errorf("empty list sent to %v", got)
	}
	if got := f.widgetCount(t); got != 0 {
		t.Errorf("tracked widgets = %d, want 0", got)
	}
}

func TestShareShoppingWidgetRejectsUnknownAudience(t *testing.T) {
	f := newWidgetFixture(t)
	if _, err := f.svc.ShareShoppingWidget(context.Background(), f.owner, f.space, "2026-12-14", "everyone"); !isValidation(err) {
		t.Fatalf("err = %v, want a validation error", err)
	}
}

func TestWidgetQueryTogglesBoughtAndSyncs(t *testing.T) {
	f := newWidgetFixture(t)
	f.addManual(t, "Молоко", 1, "l")
	f.svc.WaitWidgetSync()
	f.widgets.mu.Lock()
	f.widgets.edits = nil
	f.widgets.mu.Unlock()
	if _, err := f.svc.ShareShoppingWidget(context.Background(), f.owner, f.space, "2026-12-14", food.ShoppingWidgetAudienceFamily); err != nil {
		t.Fatal(err)
	}
	conversation, message := f.trackedWidget(t, f.friend)
	line := f.line(t, "Молоко")

	answer := f.query(t, f.friend, conversation, message, "t:"+food.ShoppingWidgetShortID(line.ProductKey))
	if !strings.Contains(answer, `"ok":true`) {
		t.Fatalf("answer = %q, want ok", answer)
	}
	if !f.line(t, "Молоко").Bought {
		t.Fatal("the line is not bought after the widget tap")
	}
	// Both tracked widgets (the caller and the friend) got the new state.
	edits := f.widgets.waitEdits(t, 2)
	for _, edit := range edits {
		if !strings.Contains(edit.chatData, `"r":[[`) {
			t.Fatalf("edit state = %q", edit.chatData)
		}
		if !strings.Contains(edit.chatData, `,1]`) && !strings.Contains(edit.chatData, `,1]]`) {
			t.Fatalf("edit state = %q, want the row marked bought", edit.chatData)
		}
	}

	// A second tap takes the mark back.
	answer = f.query(t, f.friend, conversation, message, "t:"+food.ShoppingWidgetShortID(line.ProductKey))
	if !strings.Contains(answer, `"ok":true`) {
		t.Fatalf("second answer = %q, want ok", answer)
	}
	if f.line(t, "Молоко").Bought {
		t.Fatal("the line is still bought after the second tap")
	}
}

func TestWidgetQueryRejections(t *testing.T) {
	f := newWidgetFixture(t)
	f.addManual(t, "Молоко", 1, "l")
	if _, err := f.svc.ShareShoppingWidget(context.Background(), f.owner, f.space, "2026-12-14", food.ShoppingWidgetAudienceFamily); err != nil {
		t.Fatal(err)
	}
	conversation, message := f.trackedWidget(t, f.friend)
	short := food.ShoppingWidgetShortID(f.line(t, "Молоко").ProductKey)

	tests := []struct {
		name         string
		user         string
		conversation string
		message      string
		data         string
		want         string
	}{
		{name: "unknown message", user: f.friend, conversation: conversation, message: "999", data: "t:" + short, want: "устарел"},
		{name: "foreign recipient", user: f.owner, conversation: conversation, message: message, data: "t:" + short, want: "другого участника"},
		{name: "unknown row", user: f.friend, conversation: conversation, message: message, data: "t:0000000000", want: "не в списке"},
		{name: "bad data", user: f.friend, conversation: conversation, message: message, data: "x", want: "Некорректный"},
		{name: "unlinked", user: "", conversation: conversation, message: message, data: "t:" + short, want: "привяжите"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			in := food.WidgetQueryInput{
				Platform: "telegram", ConversationID: tt.conversation, RemoteMessageID: tt.message,
				UserID: tt.user, Linked: tt.user != "", Data: tt.data,
			}
			answer := f.svc.HandleWidgetQuery(context.Background(), in)
			if !strings.Contains(answer, `"ok":false`) || !strings.Contains(answer, tt.want) {
				t.Fatalf("answer = %q, want an error mentioning %q", answer, tt.want)
			}
		})
	}
	if f.line(t, "Молоко").Bought {
		t.Fatal("a rejected query changed the list")
	}
}

func TestWidgetQueryAfterMemberLeft(t *testing.T) {
	f := newWidgetFixture(t)
	f.addManual(t, "Молоко", 1, "l")
	if _, err := f.svc.ShareShoppingWidget(context.Background(), f.owner, f.space, "2026-12-14", food.ShoppingWidgetAudienceFamily); err != nil {
		t.Fatal(err)
	}
	conversation, message := f.trackedWidget(t, f.friend)
	if err := f.workspaces.RemoveMember(context.Background(), f.owner, f.space, f.friend); err != nil {
		t.Fatal(err)
	}
	answer := f.query(t, f.friend, conversation, message, "t:"+food.ShoppingWidgetShortID(f.line(t, "Молоко").ProductKey))
	// The membership hook removed the tracked message: the widget is stale.
	if !strings.Contains(answer, `"ok":false`) || !strings.Contains(answer, "устарел") {
		t.Fatalf("answer = %q, want a stale widget", answer)
	}
	// A row that survived (old data, or a removal racing the query) is still
	// checked against membership and answers no access.
	if _, err := f.st.Pool().Exec(context.Background(),
		`INSERT INTO food_shopping_widgets (workspace_id, user_id, platform, conversation_id, remote_message_id)
		 VALUES ($1, $2, 'telegram', $3, $4)`,
		mustUUID(t, f.space), mustUUID(t, f.friend), conversation, message); err != nil {
		t.Fatal(err)
	}
	answer = f.query(t, f.friend, conversation, message, "t:"+food.ShoppingWidgetShortID(f.line(t, "Молоко").ProductKey))
	if !strings.Contains(answer, `"ok":false`) || !strings.Contains(answer, "Нет доступа") {
		t.Fatalf("answer = %q, want no access", answer)
	}
}

func TestWidgetSyncAfterWebAppMutation(t *testing.T) {
	f := newWidgetFixture(t)
	f.addManual(t, "Молоко", 1, "l")
	if _, err := f.svc.ShareShoppingWidget(context.Background(), f.owner, f.space, "2026-12-14", food.ShoppingWidgetAudienceFamily); err != nil {
		t.Fatal(err)
	}

	// Adding a line in the WebApp notifies the space and pushes the new state.
	f.addManual(t, "Хлеб", 2, "")
	edits := f.widgets.waitEdits(t, 2)
	for _, edit := range edits {
		var state struct {
			Rows [][]interface{} `json:"r"`
		}
		if err := json.Unmarshal([]byte(edit.chatData), &state); err != nil {
			t.Fatalf("edit state is not JSON: %v", err)
		}
		if len(state.Rows) != 2 {
			t.Fatalf("edit rows = %d, want 2: %s", len(state.Rows), edit.chatData)
		}
	}

	// Marking bought in the WebApp pushes the bought flag too.
	line := f.line(t, "Молоко")
	if _, err := f.svc.SetShoppingBought(context.Background(), f.owner, f.space, line.ProductKey, "2026-12-14", true, newTestOpID()); err != nil {
		t.Fatal(err)
	}
	edits = f.widgets.waitEdits(t, 4)
	last := edits[len(edits)-1].chatData
	if !strings.Contains(last, `,1]`) && !strings.Contains(last, `,1]]`) {
		t.Fatalf("last edit = %q, want a bought row", last)
	}
}

func TestWidgetSyncCleansUpDepartedMembers(t *testing.T) {
	f := newWidgetFixture(t)
	f.addManual(t, "Молоко", 1, "l")
	if _, err := f.svc.ShareShoppingWidget(context.Background(), f.owner, f.space, "2026-12-14", food.ShoppingWidgetAudienceFamily); err != nil {
		t.Fatal(err)
	}
	if got := f.widgetCount(t); got != 2 {
		t.Fatalf("tracked widgets = %d, want 2", got)
	}
	if err := f.workspaces.RemoveMember(context.Background(), f.owner, f.space, f.friend); err != nil {
		t.Fatal(err)
	}
	// The membership hook drops the departed member's widget rows at once.
	if got := f.widgetCount(t); got != 1 {
		t.Fatalf("tracked widgets after the member left = %d, want 1", got)
	}
	// A sync keeps tolerating rows that survived (for example an old row of a
	// member removed before the hook existed) and removes them.
	if _, err := f.st.Pool().Exec(context.Background(),
		`INSERT INTO food_shopping_widgets (workspace_id, user_id, platform, conversation_id, remote_message_id)
		 VALUES ($1, $2, 'telegram', 'gone', 'gone-1')`,
		mustUUID(t, f.space), mustUUID(t, f.friend)); err != nil {
		t.Fatal(err)
	}
	f.svc.SyncShoppingWidgets(context.Background(), f.space)
	if got := f.widgetCount(t); got != 1 {
		t.Fatalf("tracked widgets after sync = %d, want the stale row removed", got)
	}
}

// newTestOpID gives an operation id for direct service calls.
func newTestOpID() string { return fmt.Sprintf("%d", time.Now().UnixNano()) }
