package food_test

import (
	"context"
	"sync"
	"testing"

	"github.com/maksimkurb/cublyverse/internal/features/food"
	"github.com/maksimkurb/cublyverse/internal/outbox"
	"github.com/maksimkurb/cublyverse/internal/outbox/outboxtest"
	unibot "github.com/maksimkurb/cublyverse/unibot"
)

// fakeLiveDelivery records live-message sends and edits per principal. Every
// send answers one Telegram and one Matrix reference, like a member bound to
// both messengers with fanout delivery.
type fakeLiveDelivery struct {
	mu    sync.Mutex
	sent  map[string][]unibot.Message
	refs  map[string][]unibot.SentMessage
	fail  map[string]bool
	edits []unibot.SentMessage
	texts []unibot.Message
}

func newFakeLiveDelivery() *fakeLiveDelivery {
	return &fakeLiveDelivery{
		sent: map[string][]unibot.Message{}, refs: map[string][]unibot.SentMessage{},
		fail: map[string]bool{},
	}
}

func (f *fakeLiveDelivery) Send(_ context.Context, principalID string, message unibot.Message) ([]unibot.SentMessage, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.fail[principalID] {
		return nil, outbox.ErrNoRoute
	}
	f.sent[principalID] = append(f.sent[principalID], message)
	refs := []unibot.SentMessage{
		{Platform: unibot.PlatformTelegram, RemoteUserID: principalID, ConversationID: "tg-" + principalID, RemoteMessageID: "1"},
		{Platform: unibot.PlatformMatrix, RemoteUserID: principalID, ConversationID: "mx-" + principalID, RemoteMessageID: "$1"},
	}
	f.refs[principalID] = append(f.refs[principalID], refs...)
	return refs, nil
}

func (f *fakeLiveDelivery) Edit(_ context.Context, sent []unibot.SentMessage, message unibot.Message) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, ref := range sent {
		f.edits = append(f.edits, ref)
		f.texts = append(f.texts, message)
	}
	return nil
}

func (f *fakeLiveDelivery) Delete(context.Context, []unibot.SentMessage) error { return nil }

func (f *fakeLiveDelivery) last(principal string) unibot.Message {
	f.mu.Lock()
	defer f.mu.Unlock()
	list := f.sent[principal]
	if len(list) == 0 {
		return unibot.Message{}
	}
	return list[len(list)-1]
}

func (f *fakeLiveDelivery) editCount() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.edits)
}

type liveFixture struct {
	*prefsFixture
	delivery *fakeLiveDelivery
	svc      *food.Service
}

func newLiveFixture(t *testing.T) *liveFixture {
	t.Helper()
	f := newPrefsFixture(t)
	d := newFakeLiveDelivery()
	svc := food.New(f.st, f.workspaces, food.WithNotifier(f.notifier), food.WithQueue(outboxtest.New(d)),
		food.WithWebAppURL("https://host.test/app/"))
	t.Cleanup(svc.WaitWidgetSync)
	return &liveFixture{prefsFixture: f, delivery: d, svc: svc}
}

func (f *liveFixture) addManual(t *testing.T, name string, qty float64) {
	t.Helper()
	if _, err := f.svc.CreateShoppingManualLines(context.Background(), f.owner, f.space,
		[]food.ShoppingManualInput{{Week: "2026-12-14", Name: name, Qty: &qty, Unit: "pcs"}}); err != nil {
		t.Fatalf("add manual line: %v", err)
	}
}

func TestShoppingLiveShareTracksEveryPlatformAndSyncs(t *testing.T) {
	f := newLiveFixture(t)
	f.addManual(t, "морковь", 2)
	f.svc.WaitWidgetSync()
	f.delivery.mu.Lock()
	f.delivery.edits = nil
	f.delivery.texts = nil
	f.delivery.mu.Unlock()
	ctx := context.Background()

	result, err := f.svc.ShareShoppingLive(ctx, f.owner, f.space, "2026-12-14", "self")
	if err != nil {
		t.Fatalf("share live: %v", err)
	}
	if result.Empty || result.Reached != 1 || len(result.Unreached) != 0 {
		t.Fatalf("result = %+v, want one reached member", result)
	}
	message := f.delivery.last(f.owner)
	if len(message.Actions) != 1 || message.Actions[0][0].URL != "https://host.test/app/food?tab=shopping" {
		t.Errorf("message = %+v, want the deep link action", message)
	}
	var tracked int
	if err := f.st.Pool().QueryRow(ctx, `SELECT count(*) FROM food_shopping_live_messages WHERE workspace_id::text = $1`, f.space).Scan(&tracked); err != nil {
		t.Fatalf("count tracked: %v", err)
	}
	if tracked != 2 {
		t.Errorf("tracked = %d, want 2 (Telegram and Matrix)", tracked)
	}

	// A later list change edits both tracked copies in place through the same
	// notify hook as the widget sync.
	f.addManual(t, "соль", 1)
	f.svc.WaitWidgetSync()
	if got := f.delivery.editCount(); got != 2 {
		t.Errorf("edits = %d, want 2", got)
	}
}

func TestShoppingLiveExpiredRowsAreDropped(t *testing.T) {
	f := newLiveFixture(t)
	f.addManual(t, "морковь", 2)
	ctx := context.Background()
	if _, err := f.svc.ShareShoppingLive(ctx, f.owner, f.space, "2026-12-14", "self"); err != nil {
		t.Fatalf("share live: %v", err)
	}
	f.exec(t, `UPDATE food_shopping_live_messages SET created_at = now() - interval '25 hours' WHERE workspace_id::text = $1`, f.space)
	f.svc.SyncShoppingLiveMessages(ctx, f.space)
	var tracked int
	if err := f.st.Pool().QueryRow(ctx, `SELECT count(*) FROM food_shopping_live_messages WHERE workspace_id::text = $1`, f.space).Scan(&tracked); err != nil {
		t.Fatalf("count tracked: %v", err)
	}
	if tracked != 0 {
		t.Errorf("tracked = %d after the edit window, want 0", tracked)
	}
	if got := f.delivery.editCount(); got != 0 {
		t.Errorf("edits = %d, want none for expired rows", got)
	}
}

func TestShoppingLiveFamilyNamesUnreached(t *testing.T) {
	f := newLiveFixture(t)
	f.addManual(t, "морковь", 2)
	f.delivery.fail[f.friend] = true
	result, err := f.svc.ShareShoppingLive(context.Background(), f.owner, f.space, "2026-12-14", "family")
	if err != nil {
		t.Fatalf("share live: %v", err)
	}
	if result.Reached != 1 || len(result.Unreached) != 1 {
		t.Fatalf("result = %+v, want one reached and one unreached", result)
	}
}
