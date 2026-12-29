package food_test

import (
	"context"
	"errors"
	"strings"
	"sync"
	"testing"

	"github.com/maksimkurb/cublyverse/internal/features/food"
	"github.com/maksimkurb/cublyverse/internal/outbox"
	"github.com/maksimkurb/cublyverse/internal/outbox/outboxtest"
	unibot "github.com/maksimkurb/cublyverse/unibot"
)

// fakeDelivery records Send calls per principal; principals in fail answer
// with an error, like a member without a linked messenger.
type fakeDelivery struct {
	mu   sync.Mutex
	sent map[string][]unibot.Message
	fail map[string]bool
}

func newFakeDelivery() *fakeDelivery {
	return &fakeDelivery{sent: map[string][]unibot.Message{}, fail: map[string]bool{}}
}

func (f *fakeDelivery) Send(ctx context.Context, principalID string, message unibot.Message) ([]unibot.SentMessage, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.fail[principalID] {
		return nil, outbox.ErrNoRoute
	}
	f.sent[principalID] = append(f.sent[principalID], message)
	return []unibot.SentMessage{{Platform: "telegram", RemoteUserID: principalID}}, nil
}

func (f *fakeDelivery) Edit(ctx context.Context, sent []unibot.SentMessage, message unibot.Message) error {
	return nil
}

func (f *fakeDelivery) Delete(ctx context.Context, sent []unibot.SentMessage) error { return nil }

func (f *fakeDelivery) principals() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	out := make([]string, 0, len(f.sent))
	for p := range f.sent {
		out = append(out, p)
	}
	return out
}

func (f *fakeDelivery) texts(principal string) []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	var out []string
	for _, m := range f.sent[principal] {
		out = append(out, m.Text)
	}
	return out
}

// shareFixture is a space with two members and a delivery recording service.
type shareFixture struct {
	*prefsFixture
	delivery *fakeDelivery
	svc      *food.Service
}

func newShareFixture(t *testing.T) *shareFixture {
	t.Helper()
	f := newPrefsFixture(t)
	d := newFakeDelivery()
	svc := food.New(f.st, f.workspaces, food.WithNotifier(f.notifier), food.WithQueue(outboxtest.New(d)))
	return &shareFixture{prefsFixture: f, delivery: d, svc: svc}
}

func (f *shareFixture) addManual(t *testing.T, name string, qty float64, unit string) {
	t.Helper()
	if _, err := f.svc.CreateShoppingManualLines(context.Background(), f.owner, f.space,
		[]food.ShoppingManualInput{{Week: "2026-12-14", Name: name, Qty: &qty, Unit: unit}}); err != nil {
		t.Fatalf("add manual line: %v", err)
	}
}

func TestShareShoppingListSendsToMembers(t *testing.T) {
	f := newShareFixture(t)
	ctx := context.Background()
	f.addManual(t, "Молоко", 1, "l")

	out, err := f.svc.ShareShoppingList(ctx, f.owner, f.space, "2026-12-14")
	if err != nil {
		t.Fatalf("ShareShoppingList: %v", err)
	}
	if out.Empty {
		t.Fatal("Empty = true, want rows to send")
	}
	if out.Reached != 1 {
		t.Errorf("Reached = %d, want 1 (the friend; the sharer is skipped)", out.Reached)
	}
	if len(out.Unreached) != 0 {
		t.Errorf("Unreached = %v, want empty", out.Unreached)
	}
	if out.Chunks < 1 {
		t.Errorf("Chunks = %d, want at least 1", out.Chunks)
	}
	got := f.delivery.principals()
	if len(got) != 1 || got[0] == f.owner {
		t.Errorf("sent to %v, want exactly the friend", got)
	}
	var text string
	for _, principal := range got {
		text += strings.Join(f.delivery.texts(principal), "\n")
	}
	if !strings.Contains(text, "Молоко") {
		t.Errorf("shared text %q misses the product", text)
	}
	if !strings.Contains(text, "делится списком") {
		t.Errorf("shared text %q does not name who shared it", text)
	}
}

func TestShareShoppingListRateLimitsDoubleTap(t *testing.T) {
	f := newShareFixture(t)
	ctx := context.Background()
	f.addManual(t, "Молоко", 1, "l")

	if _, err := f.svc.ShareShoppingList(ctx, f.owner, f.space, "2026-12-14"); err != nil {
		t.Fatalf("first ShareShoppingList: %v", err)
	}
	_, err := f.svc.ShareShoppingList(ctx, f.owner, f.space, "2026-12-14")
	var limited *food.ShareRateLimitedError
	if !errors.As(err, &limited) {
		t.Fatalf("second ShareShoppingList err = %v, want ShareRateLimitedError", err)
	}
	if n := len(f.delivery.principals()); n != 1 {
		t.Errorf("sent to %d principals, want 1 (no resend)", n)
	}
}

func TestShareShoppingListEmptySendsNothing(t *testing.T) {
	f := newShareFixture(t)
	ctx := context.Background()

	out, err := f.svc.ShareShoppingList(ctx, f.owner, f.space, "2026-12-14")
	if err != nil {
		t.Fatalf("ShareShoppingList: %v", err)
	}
	if !out.Empty {
		t.Errorf("Empty = false, want true for a list without rows")
	}
	if len(f.delivery.principals()) != 0 {
		t.Errorf("sent messages for an empty list")
	}
	// An empty list does not consume the rate limit: adding a row and
	// sharing right away works.
	f.addManual(t, "Молоко", 1, "l")
	if _, err := f.svc.ShareShoppingList(ctx, f.owner, f.space, "2026-12-14"); err != nil {
		t.Errorf("share after empty: %v", err)
	}
}

func TestShareShoppingListNamesUnreached(t *testing.T) {
	f := newShareFixture(t)
	ctx := context.Background()
	f.addManual(t, "Молоко", 1, "l")
	f.delivery.fail[f.friend] = true

	out, err := f.svc.ShareShoppingList(ctx, f.owner, f.space, "2026-12-14")
	if err != nil {
		t.Fatalf("ShareShoppingList: %v", err)
	}
	if out.Reached != 0 {
		t.Errorf("Reached = %d, want 0", out.Reached)
	}
	if len(out.Unreached) != 1 || out.Unreached[0] == "" || out.Unreached[0] == "Участник" {
		t.Errorf("Unreached = %v, want the friend named", out.Unreached)
	}
}
