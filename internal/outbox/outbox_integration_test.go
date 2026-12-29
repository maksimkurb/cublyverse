package outbox_test

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/maksimkurb/cublyverse/internal/outbox"
	"github.com/maksimkurb/cublyverse/internal/store"
	"github.com/maksimkurb/cublyverse/internal/store/db"
	"github.com/maksimkurb/cublyverse/internal/store/testdb"
	"github.com/maksimkurb/cublyverse/internal/workspace"
	unibot "github.com/maksimkurb/cublyverse/unibot"
)

const (
	tg = unibot.PlatformTelegram
	mx = unibot.PlatformMatrix
)

// messenger is a fake with a switch per platform.
type messenger struct {
	mu     sync.Mutex
	fanout bool
	down   map[unibot.Platform]error
	// block holds every call to a platform until it is closed.
	block map[unibot.Platform]chan struct{}
	log   []string
	ids   []string
}

func (m *messenger) Platforms() []unibot.Platform { return []unibot.Platform{mx, tg} }

func (m *messenger) Routes(_ context.Context, userID string) ([][]outbox.Route, error) {
	first, second := outbox.Route{Platform: tg, RemoteUserID: userID}, outbox.Route{Platform: mx, RemoteUserID: "@" + userID + ":host"}
	if m.fanout {
		return [][]outbox.Route{{first}, {second}}, nil
	}
	return [][]outbox.Route{{first, second}}, nil
}

func (m *messenger) call(platform unibot.Platform, entry string) error {
	m.mu.Lock()
	block, down := m.block[platform], m.down[platform]
	m.mu.Unlock()
	if block != nil {
		<-block
	}
	if down != nil {
		return down
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	m.log = append(m.log, string(platform)+" "+entry)
	return nil
}

func (m *messenger) Send(_ context.Context, _ string, route outbox.Route, message unibot.Message) (unibot.SentMessage, error) {
	m.mu.Lock()
	m.ids = append(m.ids, message.TransactionID)
	m.mu.Unlock()
	return unibot.SentMessage{
		Platform: route.Platform, RemoteUserID: route.RemoteUserID, ConversationID: "chat", RemoteMessageID: message.Text,
	}, m.call(route.Platform, message.Text)
}

func (m *messenger) Edit(_ context.Context, sent unibot.SentMessage, message unibot.Message) error {
	return m.call(sent.Platform, "edit "+message.Text)
}

func (m *messenger) Delete(_ context.Context, sent unibot.SentMessage) error {
	return m.call(sent.Platform, "delete "+sent.RemoteMessageID)
}

func (m *messenger) set(platform unibot.Platform, err error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.down[platform] = err
}

func (m *messenger) sent(platform unibot.Platform) []string {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := []string{}
	for _, entry := range m.log {
		if len(entry) > len(platform) && entry[:len(platform)] == string(platform) {
			out = append(out, entry[len(platform)+1:])
		}
	}
	return out
}

type env struct {
	*outbox.Outbox
	t    *testing.T
	st   *store.Store
	to   *messenger
	now  time.Time
	user string
}

func newEnv(t *testing.T) *env {
	t.Helper()
	ctx := context.Background()
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	st, err := store.Open(ctx, testdb.StartMigrated(t))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(st.Close)
	e := &env{t: t, st: st, now: time.Date(2026, 12, 30, 12, 0, 0, 0, time.UTC), to: &messenger{
		fanout: true, down: map[unibot.Platform]error{}, block: map[unibot.Platform]chan struct{}{},
	}}
	e.Outbox = outbox.New(st, e.to, logger, func() time.Time { return e.now })
	e.user = e.addUser("alice")
	return e
}

func (e *env) addUser(name string) string {
	e.t.Helper()
	row, err := e.st.Queries().CreateUser(context.Background(), db.CreateUserParams{OidcIssuer: "https://idp.example.com", OidcSubject: name})
	if err != nil {
		e.t.Fatal(err)
	}
	return workspace.FormatID(row.ID)
}

func (e *env) send(m outbox.Message) {
	e.t.Helper()
	if m.UserID == "" {
		m.UserID = e.user
	}
	if err := e.Enqueue(context.Background(), nil, m); err != nil {
		e.t.Fatal(err)
	}
}

func (e *env) text(texts ...string) {
	e.t.Helper()
	for _, text := range texts {
		e.send(outbox.Message{Message: unibot.Message{Text: text}})
	}
}

func (e *env) drain() {
	e.t.Helper()
	if err := e.Drain(context.Background()); err != nil {
		e.t.Fatal(err)
	}
}

func (e *env) want(platform unibot.Platform, want ...string) {
	e.t.Helper()
	if got := e.to.sent(platform); !slices.Equal(got, want) && len(got)+len(want) > 0 {
		e.t.Errorf("%s got %q, want %q", platform, got, want)
	}
}

func (e *env) count(status string) (n int) {
	e.t.Helper()
	if err := e.st.Pool().QueryRow(context.Background(), `SELECT count(*) FROM outgoing_messages WHERE status = $1`, status).Scan(&n); err != nil {
		e.t.Fatal(err)
	}
	return n
}

var errDown = errors.New("connection timed out")

// A messenger that is down neither delays nor loses anything in the other one,
// and its own messages arrive later in their order.
func TestMessengersAreIndependent(t *testing.T) {
	e := newEnv(t)
	e.to.set(tg, errDown)
	e.text("1", "2", "3")
	e.drain()
	e.want(mx, "1", "2", "3")
	e.want(tg)

	e.now = e.now.Add(time.Hour)
	e.drain()
	e.to.set(tg, nil)
	e.text("4")
	e.drain()
	e.want(tg) // The head of the lane waits for its next attempt.
	e.now = e.now.Add(time.Minute)
	e.drain()
	e.want(tg, "1", "2", "3", "4")
	e.want(mx, "1", "2", "3", "4")
}

// A call that hangs holds one lane only: not the other messenger, and not other
// people in the same one.
func TestHangingCallHoldsOneLane(t *testing.T) {
	e := newEnv(t)
	block := make(chan struct{})
	e.to.block[tg] = block
	ctx, stop := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- e.Run(ctx) }()
	other := e.addUser("bob")
	e.text("1", "2")
	e.send(outbox.Message{UserID: other, Message: unibot.Message{Text: "bob"}})

	wait := func(what string, ok func() bool) {
		t.Helper()
		for deadline := time.Now().Add(10 * time.Second); !ok(); time.Sleep(5 * time.Millisecond) {
			if time.Now().After(deadline) {
				t.Fatalf("timed out: %s", what)
			}
		}
	}
	wait("matrix is served", func() bool { return len(e.to.sent(mx)) == 3 })
	attempts := func() int {
		e.to.mu.Lock()
		defer e.to.mu.Unlock()
		return len(e.to.ids)
	}
	wait("two telegram lanes are busy", func() bool { return attempts() == 5 })
	e.want(tg)

	// A shutdown waits for the calls that have started.
	stop()
	select {
	case <-done:
		t.Fatal("Run returned with calls in flight")
	case <-time.After(50 * time.Millisecond):
	}
	close(block)
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	got := e.to.sent(tg)
	slices.Sort(got)
	if !slices.Equal(got, []string{"1", "bob"}) || e.count("pending") != 1 {
		t.Errorf("telegram got %q, pending %d", got, e.count("pending"))
	}
}

func TestFallback(t *testing.T) {
	e := newEnv(t)
	e.to.fanout = false
	e.text("a")
	e.drain()
	e.want(tg, "a")

	e.to.set(tg, errDown)
	e.text("b", "c", "d")
	e.drain()
	e.want(mx, "b", "c", "d")
	if got := e.count("done"); got != 4 {
		t.Errorf("done = %d, want 4: one copy of every message", got)
	}

	// Blocked by the user for good, then nothing works at all for a while.
	e.to.set(tg, unibot.PermanentError(errors.New("bot was blocked by the user")))
	e.to.set(mx, errDown)
	e.text("e")
	e.drain()
	e.to.set(mx, nil)
	e.now = e.now.Add(time.Minute)
	e.drain()
	e.want(mx, "b", "c", "d", "e")
}

func TestPermanentFailureAndExpiryFreeTheLane(t *testing.T) {
	e := newEnv(t)
	e.to.set(tg, unibot.PermanentError(errors.New("chat not found")))
	e.text("1")
	e.drain()
	if got := e.count("failed"); got != 1 {
		t.Errorf("failed = %d, want 1", got)
	}
	e.to.set(tg, errDown)
	e.send(outbox.Message{Message: unibot.Message{Text: "old"}, TTL: time.Minute})
	e.drain()
	e.to.set(tg, nil)
	e.text("new")
	e.now = e.now.Add(2 * time.Minute)
	e.drain()
	e.want(tg, "new")
}

func TestKeysAndGroups(t *testing.T) {
	e := newEnv(t)
	for range 2 {
		e.send(outbox.Message{Message: unibot.Message{Text: "once"}, Key: "k"})
	}
	e.drain()
	e.send(outbox.Message{Message: unibot.Message{Text: "once"}, Key: "k"})
	e.send(outbox.Message{UserID: e.addUser("bob"), Message: unibot.Message{Text: "for bob"}, Key: "k"})
	e.drain()
	e.want(tg, "once", "for bob")

	e.to.set(tg, errDown)
	for i := range 3 {
		e.now = e.now.Add(time.Second)
		e.send(outbox.Message{Message: unibot.Message{Text: fmt.Sprint("list ", i)}, Group: "list"})
		e.drain()
	}
	e.to.set(tg, nil)
	e.now = e.now.Add(time.Minute)
	e.drain()
	e.want(tg, "once", "for bob", "list 2")
	e.want(mx, "once", "for bob", "list 0", "list 1", "list 2")
}

// A repeated attempt carries the same transaction id, and a failed record of the
// feature does not send the message again.
func TestRepeatsAreIdempotent(t *testing.T) {
	e := newEnv(t)
	e.to.fanout = false
	e.to.set(tg, errDown)
	e.to.set(mx, errDown)
	broken, recorded, failures := true, []string{}, 0
	e.Handle("topic", outbox.Handler{
		Sent: func(_ context.Context, d outbox.Delivery, sent unibot.SentMessage) error {
			if broken {
				return errors.New("database is busy")
			}
			recorded = append(recorded, d.Ref+" "+sent.RemoteMessageID)
			return nil
		},
		Failed: func(context.Context, outbox.Delivery, error) { failures++ },
	})
	e.send(outbox.Message{Message: unibot.Message{Text: "x"}, Topic: "topic", Ref: "ref"})
	e.drain()
	e.to.set(tg, nil)
	e.now = e.now.Add(time.Minute)
	e.drain()
	if ids := slices.Compact(slices.Clone(e.to.ids)); len(ids) != 1 || ids[0] == "" || len(e.to.ids) != 3 || failures != 2 {
		t.Errorf("transaction ids %q, failures %d", e.to.ids, failures)
	}
	e.text("next") // Not held back by the record.
	e.drain()
	broken = false
	e.now = e.now.Add(time.Minute)
	e.drain()
	e.want(tg, "x", "next")
	if !slices.Equal(recorded, []string{"ref x"}) {
		t.Errorf("recorded %q", recorded)
	}
}

func TestBeforeDropsAndRefreshes(t *testing.T) {
	e := newEnv(t)
	e.Handle("drop", outbox.Handler{Before: func(context.Context, *outbox.Delivery) (bool, error) { return false, nil }})
	e.Handle("fresh", outbox.Handler{Before: func(_ context.Context, d *outbox.Delivery) (bool, error) {
		d.Message.Text = "fresh"
		return true, nil
	}})
	for _, topic := range []string{"drop", "fresh"} {
		e.send(outbox.Message{Message: unibot.Message{Text: "stale"}, Topic: topic})
	}
	e.drain()
	e.want(tg, "fresh")
}

// Edits go through the lane of their message, and only the newest waiting one.
func TestEditAndDelete(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	id, err := workspace.ParseID(e.user)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := e.st.Queries().UpsertBinding(ctx, db.UpsertBindingParams{
		UserID: id, Platform: string(tg), RemoteUserID: "42", ConversationID: "42", VerifiedAt: e.now, Metadata: []byte("{}"),
	}); err != nil {
		t.Fatal(err)
	}
	message := []unibot.SentMessage{{Platform: tg, ConversationID: "42", RemoteMessageID: "7"}}
	for _, text := range []string{"a", "b"} {
		if err := e.Edit(ctx, nil, message, unibot.Message{Text: text}); err != nil {
			t.Fatal(err)
		}
	}
	if err := e.Edit(ctx, nil, []unibot.SentMessage{{Platform: mx, ConversationID: "!gone", RemoteMessageID: "$1"}}, unibot.Message{Text: "c"}); err != nil {
		t.Errorf("edit in an unlinked chat: %v", err)
	}
	e.drain()
	if err := e.Delete(ctx, nil, message); err != nil {
		t.Fatal(err)
	}
	e.drain()
	e.want(tg, "edit b", "delete 7")
}

// A message queued in a transaction that fails never goes out.
func TestEnqueueJoinsTheTransaction(t *testing.T) {
	e := newEnv(t)
	cause := errors.New("rolled back")
	err := e.st.InTx(context.Background(), func(q *db.Queries) error {
		if err := e.Enqueue(context.Background(), q, outbox.Message{UserID: e.user, Message: unibot.Message{Text: "x"}}); err != nil {
			t.Fatal(err)
		}
		return cause
	})
	if !errors.Is(err, cause) {
		t.Fatal(err)
	}
	e.drain()
	e.want(tg)
}

// The text of a finished message is not kept.
func TestFinishedMessagesKeepNoText(t *testing.T) {
	e := newEnv(t)
	e.text("secret")
	e.drain()
	var left int
	if err := e.st.Pool().QueryRow(context.Background(), `SELECT count(*) FROM outgoing_messages WHERE payload <> '{}'`).Scan(&left); err != nil || left != 0 {
		t.Errorf("rows with a text: %d, %v", left, err)
	}
}
