package food_test

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/maksimkurb/cublyverse/internal/bot"
	"github.com/maksimkurb/cublyverse/internal/features/food"
	"github.com/maksimkurb/cublyverse/internal/outbox/outboxtest"
	"github.com/maksimkurb/cublyverse/internal/workspace"
	unibot "github.com/maksimkurb/cublyverse/unibot"
	identitymemory "github.com/maksimkurb/cublyverse/unibot/identity/memory"
)

// errBotDown fails the bot delivery of the send-failure test.
var errBotDown = errors.New("messenger is down")

// proposalBotDelivery is a messenger that records what the food proposal
// notifier sends. A set failure makes every send fail.
type proposalBotDelivery struct {
	mu    sync.Mutex
	sent  []proposalBotSent
	fail  error
	webUI string
}

type proposalBotSent struct {
	principal string
	message   unibot.Message
}

func (d *proposalBotDelivery) Send(_ context.Context, principalID string, message unibot.Message) ([]unibot.SentMessage, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.fail != nil {
		return nil, d.fail
	}
	d.sent = append(d.sent, proposalBotSent{principal: principalID, message: message})
	return []unibot.SentMessage{{Platform: unibot.PlatformTelegram, RemoteMessageID: "1"}}, nil
}

func (d *proposalBotDelivery) Edit(context.Context, []unibot.SentMessage, unibot.Message) error {
	return nil
}
func (d *proposalBotDelivery) Delete(context.Context, []unibot.SentMessage) error { return nil }

func (d *proposalBotDelivery) count() int {
	d.mu.Lock()
	defer d.mu.Unlock()
	return len(d.sent)
}

func (d *proposalBotDelivery) last() unibot.Message {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.sent[len(d.sent)-1].message
}

func (d *proposalBotDelivery) lastPrincipal() string {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.sent[len(d.sent)-1].principal
}

// botServiceWithDelivery rebuilds the fixture service with a bot delivery and
// a WebApp URL, sharing the database.
func botServiceWithDelivery(f *proposalFixture, d *proposalBotDelivery) *food.Service {
	return food.New(f.st, f.workspaces, food.WithQueue(outboxtest.New(d)), food.WithWebAppURL("https://cublyverse.example.com/app/"))
}

func mustPropose(t *testing.T, svc *food.Service, user, space string, in food.ProposalInput) food.Proposal {
	t.Helper()
	p, err := svc.CreateProposal(context.Background(), user, space, in)
	if err != nil {
		t.Fatalf("create proposal: %v", err)
	}
	return p
}

// TestProposalBotMessageOnMCPCreate covers the F9-5 message: the reply, one
// «было → стало» line, the notes count and the apply/reject/open actions with
// the author's PrincipalID and a 48 h TTL.
func TestProposalBotMessageOnMCPCreate(t *testing.T) {
	f := newProposalFixture(t)
	d := &proposalBotDelivery{}
	svc := botServiceWithDelivery(f, d)

	p := mustPropose(t, svc, f.owner, f.space, food.ProposalInput{
		Source: "mcp", Explanation: "Поставь гречку на ужин",
		Ops:      []food.ProposalOp{planSetOp(f.monday, "dinner", f.recipe, nil)},
		Memories: []food.ProposalMemory{{Text: "любит гречку"}},
	})
	if p.Status != "pending" {
		t.Fatalf("status = %s, want pending", p.Status)
	}
	if got := d.count(); got != 1 {
		t.Fatalf("sent = %d, want 1", got)
	}
	if got := d.lastPrincipal(); got != f.owner {
		t.Fatalf("principal = %q, want the author %q", got, f.owner)
	}
	msg := d.last()
	for _, want := range []string{"Поставь гречку на ужин", "пн 14.12, ужин: — → Гречка", "+1 заметка"} {
		if !strings.Contains(msg.Text, want) {
			t.Errorf("text %q does not contain %q", msg.Text, want)
		}
	}
	if msg.HTML == "" {
		t.Error("message has no HTML variant")
	}
	if len(msg.Actions) != 2 {
		t.Fatalf("action rows = %d, want 2 (apply/reject + open)", len(msg.Actions))
	}
	apply, reject := msg.Actions[0][0], msg.Actions[0][1]
	if apply.ID != food.ActionFoodApply || reject.ID != food.ActionFoodReject {
		t.Fatalf("actions = %q/%q, want food.apply/food.reject", apply.ID, reject.ID)
	}
	for _, a := range []unibot.Action{apply, reject} {
		if a.Payload != p.ID {
			t.Errorf("action %q payload = %q, want the proposal id", a.ID, p.ID)
		}
		if string(a.PrincipalID) != f.owner {
			t.Errorf("action %q principal = %q, want the author", a.ID, a.PrincipalID)
		}
		if a.TTL != food.ProposalBotTTL {
			t.Errorf("action %q ttl = %v, want %v", a.ID, a.TTL, food.ProposalBotTTL)
		}
		if a.Kind != unibot.ActionSubmit {
			t.Errorf("action %q kind = %q, want submit", a.ID, a.Kind)
		}
	}
	open := msg.Actions[1][0]
	if open.ID != food.ActionFoodOpen || open.Kind != unibot.ActionOpenApp {
		t.Fatalf("open action = %+v, want the food.open app link", open)
	}
	if open.URL != "https://cublyverse.example.com/app/food" {
		t.Errorf("open url = %q, want the food screen", open.URL)
	}
	if string(open.PrincipalID) != f.owner {
		t.Errorf("open principal = %q, want the author", open.PrincipalID)
	}
}

// TestProposalBotMessageLines covers every operation shape and the «и ещё N»
// overflow: 11 operations give 10 «было → стало» lines and the counter.
func TestProposalBotMessageLines(t *testing.T) {
	f := newProposalFixture(t)
	ctx := context.Background()
	d := &proposalBotDelivery{}
	svc := botServiceWithDelivery(f, d)

	// A standing dish gives the clear, set_qty and hide lines a "before".
	if _, err := svc.SetPlanSlot(ctx, f.owner, f.space, f.monday, "dinner", f.recipe, nil, nil, true, nil); err != nil {
		t.Fatalf("plan: %v", err)
	}
	if _, err := svc.AddShoppingRecipes(ctx, f.owner, f.space, f.monday); err != nil {
		t.Fatalf("add recipes: %v", err)
	}
	list, err := svc.ShoppingList(ctx, f.owner, f.space, f.monday)
	if err != nil || len(list.Lines) == 0 {
		t.Fatalf("shopping = %+v (%v), want lines", list, err)
	}
	key := list.Lines[0].ProductKey
	pantry, err := svc.AddPantryItem(ctx, f.owner, f.space, food.PantryInput{Name: "мука"})
	if err != nil {
		t.Fatalf("pantry: %v", err)
	}
	pantryID := workspace.FormatID(pantry.FoodPantryItem.ID)

	p := mustPropose(t, svc, f.owner, f.space, food.ProposalInput{
		Source: "mcp", Explanation: "набор",
		Ops: []food.ProposalOp{
			planSetOp("2026-12-15", "dinner", f.recipe, nil),
			{Op: food.OpPlanClear, Day: pStr(f.monday), Slot: pStr("dinner")},
			{Op: food.OpShopAdd, Week: pStr(f.monday), Name: pStr("Молоко"), Qty: pFloat(500), Unit: pStr("ml")},
			{Op: food.OpShopSetQty, Week: pStr(f.monday), ProductKey: pStr(key), Qty: pFloat(450), Unit: pStr("g")},
			{Op: food.OpShopHide, Week: pStr(f.monday), ProductKey: pStr(key)},
			{Op: food.OpPantryUpsert, Name: pStr("Сахар"), Level: pStr("have")},
			{Op: food.OpPantryLevel, PantryID: pStr(pantryID), Level: pStr("low")},
			{Op: food.OpFeedbackSet, RecipeID: pStr(f.recipe), Stars: pInt(5)},
		},
		Memories: []food.ProposalMemory{{Text: "одно"}, {Text: "два"}},
	})
	_ = p
	msg := d.last().Text
	for _, want := range []string{
		"вт 15.12, ужин: — → Гречка",
		"пн 14.12, ужин: Гречка → —",
		"Купить: — → Молоко 500 мл",
		"Купить, ",
		": 300 г → 450 г",
		"в списке → скрыто",
		"Дома, Сахар: — → есть",
		"Дома, мука: есть → мало",
		"Оценка «Гречка»: — → ★5",
		"+2 заметки",
	} {
		if !strings.Contains(msg, want) {
			t.Errorf("text %q does not contain %q", msg, want)
		}
	}
	if n := strings.Count(msg, "→"); n != 8 {
		t.Errorf("arrows = %d, want 8 (one per operation)", n)
	}
}

// TestProposalBotMessageOverflow checks the 10-line cap and the «и ещё N»
// line with the «Открыть» link.
func TestProposalBotMessageOverflow(t *testing.T) {
	f := newProposalFixture(t)
	d := &proposalBotDelivery{}
	svc := botServiceWithDelivery(f, d)

	var ops []food.ProposalOp
	for i := 14; i <= 24; i++ {
		day := time.Date(2026, 12, i, 0, 0, 0, 0, time.UTC).Format("2006-01-02")
		ops = append(ops, planSetOp(day, "dinner", f.recipe, nil))
	}
	mustPropose(t, svc, f.owner, f.space, food.ProposalInput{Source: "mcp", Ops: ops})

	msg := d.last()
	if n := strings.Count(msg.Text, "→"); n != 10 {
		t.Errorf("arrows = %d, want 10", n)
	}
	if !strings.Contains(msg.Text, "…и ещё 1 изменение") {
		t.Errorf("text %q has no overflow line", msg.Text)
	}
	found := false
	for _, row := range msg.Actions {
		for _, a := range row {
			if a.ID == food.ActionFoodOpen && a.URL != "" {
				found = true
			}
		}
	}
	if !found {
		t.Error("overflow message has no «Открыть» link")
	}
}

// TestProposalBotVoiceSilent covers the FR-NOTIFY-4 rule: voice proposals from
// the WebApp are never duplicated to the bot.
func TestProposalBotVoiceSilent(t *testing.T) {
	f := newProposalFixture(t)
	d := &proposalBotDelivery{}
	svc := botServiceWithDelivery(f, d)

	mustPropose(t, svc, f.owner, f.space, food.ProposalInput{
		Source: "voice", Transcript: pStr("поставь гречку"),
		Ops: []food.ProposalOp{planSetOp(f.monday, "dinner", f.recipe, nil)},
	})
	if got := d.count(); got != 0 {
		t.Fatalf("sent = %d for a voice proposal, want 0", got)
	}
}

// TestProposalBotSendFailureKeepsProposal covers the after-commit send: a dead
// messenger is logged, the proposal stays pending.
func TestProposalBotSendFailureKeepsProposal(t *testing.T) {
	f := newProposalFixture(t)
	d := &proposalBotDelivery{fail: errBotDown}
	svc := botServiceWithDelivery(f, d)

	p := mustPropose(t, svc, f.owner, f.space, food.ProposalInput{
		Source: "mcp", Ops: []food.ProposalOp{planSetOp(f.monday, "dinner", f.recipe, nil)},
	})
	if p.Status != "pending" {
		t.Fatalf("status = %s, want pending", p.Status)
	}
	if got := d.count(); got != 0 {
		t.Fatalf("sent = %d after a failed send, want 0 recorded", got)
	}
	got, err := svc.GetProposal(context.Background(), f.owner, f.space, p.ID)
	if err != nil {
		t.Fatalf("get: %v", err)
	}
	if got.Status != "pending" {
		t.Fatalf("stored status = %s, want pending", got.Status)
	}
}

func pFloat(v float64) *float64 { return &v }

// --- bot presses -----------------------------------------------------------

// proposalBotTransport is a messenger that records the answers and the acks.
type proposalBotTransport struct {
	events  chan unibot.Event
	acks    chan proposalAck
	sent    chan unibot.Message
	typings chan bool
}

type proposalAck struct {
	text  string
	alert bool
}

func newProposalBotTransport() *proposalBotTransport {
	return &proposalBotTransport{
		events:  make(chan unibot.Event, 8),
		acks:    make(chan proposalAck, 8),
		sent:    make(chan unibot.Message, 8),
		typings: make(chan bool, 32),
	}
}

func (t *proposalBotTransport) Platform() unibot.Platform { return unibot.PlatformTelegram }

func (t *proposalBotTransport) Capabilities() unibot.Capabilities {
	return unibot.Capabilities{Text: true, NativeActions: true}
}

func (t *proposalBotTransport) Start(context.Context) error { return nil }
func (t *proposalBotTransport) Close() error                { return nil }
func (t *proposalBotTransport) Events() <-chan unibot.Event { return t.events }

func (t *proposalBotTransport) Ack(_ context.Context, _ string, text string, alert bool) error {
	t.acks <- proposalAck{text: text, alert: alert}
	return nil
}

func (t *proposalBotTransport) Typing(_ context.Context, _ unibot.Address, typing bool) error {
	t.typings <- typing
	return nil
}

func (t *proposalBotTransport) Send(_ context.Context, address unibot.Address, message unibot.Message) (unibot.SentMessage, error) {
	t.sent <- message
	return unibot.SentMessage{
		Platform:        unibot.PlatformTelegram,
		RemoteUserID:    address.RemoteUserID,
		ConversationID:  address.ConversationID,
		RemoteMessageID: "bot-message",
	}, nil
}

func (t *proposalBotTransport) Edit(context.Context, unibot.SentMessage, unibot.Message) error {
	return nil
}
func (t *proposalBotTransport) Delete(context.Context, unibot.SentMessage) error { return nil }

// proposalBotHarness runs the food router behind a real runtime.
type proposalBotHarness struct {
	transport *proposalBotTransport
	runtime   *unibot.Runtime
}

func newProposalBotHarness(t *testing.T, svc *food.Service, owners map[string]string) *proposalBotHarness {
	t.Helper()
	router := bot.NewRouter(bot.WithWebAppURL("https://cublyverse.example.com/app/"))
	food.NewFeature(svc).RegisterBot(router)

	identity := identitymemory.New()
	for principal, remote := range owners {
		if err := identity.Bind(context.Background(), unibot.Binding{
			PrincipalID:    unibot.PrincipalID(principal),
			Platform:       unibot.PlatformTelegram,
			RemoteUserID:   remote,
			ConversationID: remote,
		}); err != nil {
			t.Fatalf("bind identity: %v", err)
		}
	}
	transport := newProposalBotTransport()
	runtime, err := unibot.NewRuntimeWithConfig(unibot.RuntimeConfig{
		Logger: slog.New(slog.NewTextHandler(io.Discard, nil)),
	}, identity, router.Handle, transport)
	if err != nil {
		t.Fatalf("NewRuntime: %v", err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	if err := runtime.Start(ctx); err != nil {
		t.Fatalf("Start: %v", err)
	}
	t.Cleanup(func() { _ = runtime.Close() })
	return &proposalBotHarness{transport: transport, runtime: runtime}
}

// press sends a pressed button as remote and returns the acknowledgement.
func (h *proposalBotHarness) press(t *testing.T, remote, actionID, payload string) proposalAck {
	t.Helper()
	h.transport.events <- unibot.Event{
		Kind:           unibot.EventAction,
		Platform:       unibot.PlatformTelegram,
		RemoteUserID:   remote,
		ConversationID: remote,
		ReceivedAt:     time.Now(),
		AckToken:       "callback-1",
		Action:         &unibot.ActionEvent{ActionID: actionID, Payload: payload},
	}
	select {
	case record := <-h.transport.acks:
		return record
	case <-time.After(5 * time.Second):
		t.Fatal("the bot did not acknowledge the button")
		return proposalAck{}
	}
}

// TestProposalBotPressFlow covers the F9-5 press rules: the author's press
// applies or rejects, a foreign press is ignored, and a stale press does
// nothing.
func TestProposalBotPressFlow(t *testing.T) {
	f := newProposalFixture(t)
	ctx := context.Background()
	h := newProposalBotHarness(t, f.food, map[string]string{f.owner: "42", f.member: "43"})

	t.Run("author applies", func(t *testing.T) {
		p := mustPropose(t, f.food, f.owner, f.space, food.ProposalInput{
			Source: "mcp", Ops: []food.ProposalOp{planSetOp(f.monday, "dinner", f.recipe, nil)},
		})
		record := h.press(t, "42", food.ActionFoodApply, p.ID)
		if record.text != "Применено ✅" || record.alert {
			t.Fatalf("ack = %+v, want «Применено ✅»", record)
		}
		got, err := f.food.GetProposal(ctx, f.owner, f.space, p.ID)
		if err != nil {
			t.Fatalf("get: %v", err)
		}
		if got.Status != "applied" {
			t.Fatalf("status = %s, want applied", got.Status)
		}
		plan, err := f.food.WeekPlan(ctx, f.owner, f.space, f.monday)
		if err != nil {
			t.Fatal(err)
		}
		found := false
		for _, e := range plan.Entries {
			if e.Day == f.monday && e.Slot == "dinner" && e.RecipeID != nil {
				found = true
			}
		}
		if !found {
			t.Error("the plan has no applied dish")
		}
	})

	t.Run("foreign press ignored", func(t *testing.T) {
		p := mustPropose(t, f.food, f.owner, f.space, food.ProposalInput{
			Source: "mcp", Ops: []food.ProposalOp{planSetOp("2026-12-16", "dinner", f.recipe, nil)},
		})
		record := h.press(t, "43", food.ActionFoodApply, p.ID)
		if record.text != "Это предложение не для вас" || !record.alert {
			t.Fatalf("ack = %+v, want the foreign alert", record)
		}
		got, err := f.food.GetProposal(ctx, f.owner, f.space, p.ID)
		if err != nil {
			t.Fatalf("get: %v", err)
		}
		if got.Status != "pending" {
			t.Fatalf("status = %s, want pending", got.Status)
		}
		plan, _ := f.food.WeekPlan(ctx, f.owner, f.space, "2026-12-14")
		for _, e := range plan.Entries {
			if e.Day == "2026-12-16" && e.Slot == "dinner" && e.RecipeID != nil {
				t.Fatalf("a foreign press changed the plan: %+v", e)
			}
		}
	})

	t.Run("author rejects", func(t *testing.T) {
		p := mustPropose(t, f.food, f.owner, f.space, food.ProposalInput{
			Source: "mcp", Ops: []food.ProposalOp{planSetOp("2026-12-17", "dinner", f.recipe, nil)},
		})
		record := h.press(t, "42", food.ActionFoodReject, p.ID)
		if record.text != "Отклонено" || record.alert {
			t.Fatalf("ack = %+v, want «Отклонено»", record)
		}
		got, _ := f.food.GetProposal(ctx, f.owner, f.space, p.ID)
		if got.Status != "rejected" {
			t.Fatalf("status = %s, want rejected", got.Status)
		}
	})

	t.Run("stale press does nothing", func(t *testing.T) {
		p := mustPropose(t, f.food, f.owner, f.space, food.ProposalInput{
			Source: "mcp", Ops: []food.ProposalOp{planSetOp("2026-12-18", "dinner", f.recipe, nil)},
		})
		past := time.Now().Add(-time.Hour)
		f.exec(t, `UPDATE food_proposals SET apply_until = $2 WHERE id = $1`, p.ID, past)
		record := h.press(t, "42", food.ActionFoodApply, p.ID)
		if record.text != "Предложение уже недоступно" || record.alert {
			t.Fatalf("ack = %+v, want the stale hint", record)
		}
		plan, _ := f.food.WeekPlan(ctx, f.owner, f.space, "2026-12-14")
		for _, e := range plan.Entries {
			if e.Day == "2026-12-18" && e.Slot == "dinner" && e.RecipeID != nil {
				t.Fatalf("a stale press changed the plan: %+v", e)
			}
		}
	})

	t.Run("unknown payload", func(t *testing.T) {
		record := h.press(t, "42", food.ActionFoodApply, "garbage")
		if record.text != "Предложение уже недоступно" || record.alert {
			t.Fatalf("ack = %+v, want the stale hint", record)
		}
	})

	t.Run("unknown food action", func(t *testing.T) {
		record := h.press(t, "42", "food.something", "garbage")
		if record.text != "Предложение уже недоступно" || record.alert {
			t.Fatalf("ack = %+v, want the stale hint", record)
		}
	})
}

// TestProposalBotNoOpenButtonOnHTTP: messengers reject a WebApp button with a
// non-https URL, so a dev setup on http sends the message without «Открыть».
func TestProposalBotNoOpenButtonOnHTTP(t *testing.T) {
	f := newProposalFixture(t)
	d := &proposalBotDelivery{}
	svc := food.New(f.st, f.workspaces, food.WithQueue(outboxtest.New(d)), food.WithWebAppURL("http://localhost:8080/app/"))
	mustPropose(t, svc, f.owner, f.space, food.ProposalInput{
		Source: "mcp", Explanation: "Поставь гречку на ужин",
		Ops: []food.ProposalOp{planSetOp(f.monday, "dinner", f.recipe, nil)},
	})
	msg := d.last()
	if len(msg.Actions) != 1 {
		t.Fatalf("action rows = %d, want 1 (apply/reject only)", len(msg.Actions))
	}
	for _, a := range msg.Actions[0] {
		if a.ID == food.ActionFoodOpen {
			t.Fatal("open button sent with an http URL")
		}
	}
}
