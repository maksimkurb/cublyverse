// Package outbox is the queue of messages to the messengers.
//
// A feature stores a message in PostgreSQL and goes on; the worker sends it. A
// lane is one person in one messenger: messages of a lane go out one by one in
// the order they were queued, and lanes never wait for each other, so a
// messenger that is down delays nothing in another one.
//
// A failed attempt is repeated with a growing pause until the message expires.
// A message with a dedupe key is queued once. Matrix gets the row id as the
// transaction id, so a repeat after a lost answer makes no second message
// there. Telegram has no such id: only when its answer is lost after the
// request went out can a repeat show up twice.
package outbox

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"sync"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/maksimkurb/cublyverse/internal/store"
	"github.com/maksimkurb/cublyverse/internal/store/db"
	"github.com/maksimkurb/cublyverse/internal/workspace"
	unibot "github.com/maksimkurb/cublyverse/unibot"
)

// DefaultTTL is how long delivery is attempted when Message.TTL is zero.
const DefaultTTL = 24 * time.Hour

// ErrNoRoute means the person has no messenger to write to.
var ErrNoRoute = errors.New("outbox: the person has no linked messenger")

// Message is one message to one person. The delivery mode of the person decides
// which messengers get it.
type Message struct {
	UserID  string
	Message unibot.Message
	// Key makes queueing idempotent: a second message with the key is ignored
	// while the first one is remembered (KeepFinished). Empty means no check.
	Key string
	// Group names what the message is about. A newer message of the group
	// replaces the older ones that are still waiting.
	Group string
	// Topic names the Handler, Ref is its own reference.
	Topic, Ref string
	// TTL is how long the message makes sense. Zero means DefaultTTL.
	TTL time.Duration
}

// Delivery is one copy of a message on its way to one messenger.
type Delivery struct {
	UserID   string
	Platform unibot.Platform
	Topic    string
	Ref      string
	Message  unibot.Message
}

// Handler connects a feature to its messages. Every function may be nil, and
// every function can run more than once for one delivery.
type Handler struct {
	// Before runs right before every attempt. It may refresh the message;
	// false drops it because it makes no sense any more.
	Before func(ctx context.Context, d *Delivery) (bool, error)
	// Sent records the message that arrived. An error repeats only Sent.
	Sent func(ctx context.Context, d Delivery, sent unibot.SentMessage) error
	// Failed hears about every failed attempt.
	Failed func(ctx context.Context, d Delivery, cause error)
}

// Route is a messenger account of a person.
type Route struct {
	Platform     unibot.Platform
	RemoteUserID string
}

func (r Route) String() string { return string(r.Platform) + ":" + r.RemoteUserID }

func parseRoute(raw string) Route {
	platform, remote, _ := strings.Cut(raw, ":")
	return Route{Platform: unibot.Platform(platform), RemoteUserID: remote}
}

// Sender is the messenger side of the queue.
type Sender interface {
	// Platforms are the messengers that are configured.
	Platforms() []unibot.Platform
	// Routes returns one element per copy the person wants: the account to
	// write to, followed by the ones to fall back to.
	Routes(ctx context.Context, userID string) ([][]Route, error)
	Send(ctx context.Context, userID string, route Route, message unibot.Message) (unibot.SentMessage, error)
	Edit(ctx context.Context, sent unibot.SentMessage, message unibot.Message) error
	Delete(ctx context.Context, sent unibot.SentMessage) error
}

const (
	kindSend   = "send"
	kindEdit   = "edit"
	kindDelete = "delete"
)

// Outbox is the queue and its worker.
type Outbox struct {
	st       *store.Store
	sender   Sender
	logger   *slog.Logger
	now      func() time.Time
	handlers map[string]Handler

	mu    sync.Mutex
	wakes []chan struct{}
}

// New returns the queue. now is the clock; nil means the real one.
func New(st *store.Store, sender Sender, logger *slog.Logger, now func() time.Time) *Outbox {
	if logger == nil {
		logger = slog.Default()
	}
	if now == nil {
		now = time.Now
	}
	return &Outbox{st: st, sender: sender, logger: logger, now: now, handlers: map[string]Handler{}}
}

// Handle registers the handler of a topic. Call it before Run.
func (o *Outbox) Handle(topic string, handler Handler) { o.handlers[topic] = handler }

// Enqueue stores a message. With q it joins the caller's transaction, and the
// caller calls Wake after the commit; nil makes a transaction of its own.
// ErrNoRoute means there is nowhere to send it.
func (o *Outbox) Enqueue(ctx context.Context, q *db.Queries, m Message) error {
	if err := m.Message.Validate(); err != nil {
		return fmt.Errorf("outbox: %w", err)
	}
	userID, err := workspace.ParseID(m.UserID)
	if err != nil {
		return fmt.Errorf("outbox: recipient: %w", err)
	}
	copies, err := o.sender.Routes(ctx, m.UserID)
	if err != nil {
		return err
	}
	if len(copies) == 0 {
		return ErrNoRoute
	}
	payload, err := json.Marshal(m.Message)
	if err != nil {
		return fmt.Errorf("outbox: encode message: %w", err)
	}
	var key *string
	if m.Key != "" {
		key = &m.Key
	}
	return o.inTx(ctx, q, func(q *db.Queries) error {
		if key != nil {
			// The slots alone are not enough: the delivery mode, and with it
			// the number of copies, may have changed since the first time.
			exists, err := q.ExistsOutgoingMessage(ctx, db.ExistsOutgoingMessageParams{UserID: userID, DedupeKey: m.Key})
			if err != nil {
				return fmt.Errorf("outbox: check key: %w", err)
			}
			if exists {
				return nil
			}
		}
		now := o.now()
		if err := supersede(ctx, q, userID, m.Group, now); err != nil {
			return err
		}
		for slot, routes := range copies {
			raw := make([]string, len(routes))
			for i, route := range routes {
				raw[i] = route.String()
			}
			if _, err := q.InsertOutgoingMessage(ctx, db.InsertOutgoingMessageParams{
				UserID: userID, Routes: raw, Kind: kindSend, Payload: payload,
				DedupeKey: key, DedupeSlot: int32(slot), GroupKey: m.Group, Topic: m.Topic, Ref: m.Ref,
				Now: now, ExpiresAt: now.Add(ttlOr(m.TTL)),
			}); err != nil {
				return fmt.Errorf("outbox: store message: %w", err)
			}
		}
		return nil
	})
}

// Edit queues new contents of sent messages, in the lanes the messages came
// from. A waiting older edit of the same message is replaced. q is as in
// Enqueue. Messages of unlinked accounts are skipped.
func (o *Outbox) Edit(ctx context.Context, q *db.Queries, sent []unibot.SentMessage, message unibot.Message) error {
	if err := message.Validate(); err != nil {
		return fmt.Errorf("outbox: %w", err)
	}
	payload, err := json.Marshal(message)
	if err != nil {
		return fmt.Errorf("outbox: encode message: %w", err)
	}
	return o.change(ctx, q, kindEdit, sent, payload)
}

// Delete queues the removal of sent messages; see Edit.
func (o *Outbox) Delete(ctx context.Context, q *db.Queries, sent []unibot.SentMessage) error {
	return o.change(ctx, q, kindDelete, sent, []byte("{}"))
}

func (o *Outbox) change(ctx context.Context, q *db.Queries, kind string, sent []unibot.SentMessage, payload []byte) error {
	if len(sent) == 0 {
		return nil
	}
	return o.inTx(ctx, q, func(q *db.Queries) error {
		now := o.now()
		for _, message := range sent {
			binding, err := bindingOf(ctx, q, message)
			if errors.Is(err, pgx.ErrNoRows) {
				o.logger.WarnContext(ctx, "message of an unlinked account is left as it is",
					slog.String("platform", string(message.Platform)))
				continue
			}
			if err != nil {
				return fmt.Errorf("outbox: find the chat: %w", err)
			}
			message.RemoteUserID = binding.RemoteUserID
			target, err := json.Marshal(message)
			if err != nil {
				return fmt.Errorf("outbox: encode reference: %w", err)
			}
			group := "message:" + string(message.Platform) + ":" + message.ConversationID + ":" + message.RemoteMessageID
			if err := supersede(ctx, q, binding.UserID, group, now); err != nil {
				return err
			}
			route := Route{Platform: message.Platform, RemoteUserID: binding.RemoteUserID}
			if _, err := q.InsertOutgoingMessage(ctx, db.InsertOutgoingMessageParams{
				UserID: binding.UserID, Routes: []string{route.String()}, Kind: kind, Payload: payload, Sent: target,
				GroupKey: group, Now: now, ExpiresAt: now.Add(DefaultTTL),
			}); err != nil {
				return fmt.Errorf("outbox: store %s: %w", kind, err)
			}
		}
		return nil
	})
}

func bindingOf(ctx context.Context, q *db.Queries, message unibot.SentMessage) (db.MessengerBinding, error) {
	if message.RemoteUserID != "" {
		return q.GetBinding(ctx, db.GetBindingParams{Platform: string(message.Platform), RemoteUserID: message.RemoteUserID})
	}
	return q.GetBindingByConversation(ctx, db.GetBindingByConversationParams{
		Platform: string(message.Platform), ConversationID: message.ConversationID,
	})
}

func supersede(ctx context.Context, q *db.Queries, userID pgtype.UUID, group string, now time.Time) error {
	if group == "" {
		return nil
	}
	if _, err := q.SupersedeOutgoingMessages(ctx, db.SupersedeOutgoingMessagesParams{
		UserID: userID, GroupKey: group, Now: now,
	}); err != nil {
		return fmt.Errorf("outbox: replace older messages: %w", err)
	}
	return nil
}

func (o *Outbox) inTx(ctx context.Context, q *db.Queries, fn func(*db.Queries) error) error {
	if q != nil {
		return fn(q)
	}
	if err := o.st.InTx(ctx, fn); err != nil {
		return err
	}
	o.Wake()
	return nil
}

func ttlOr(ttl time.Duration) time.Duration {
	if ttl <= 0 {
		return DefaultTTL
	}
	return ttl
}

// Wake tells a running worker that there is something new. It never blocks.
func (o *Outbox) Wake() {
	o.mu.Lock()
	defer o.mu.Unlock()
	for _, wake := range o.wakes {
		select {
		case wake <- struct{}{}:
		default:
		}
	}
}

// Queue is what the features use. Outbox implements it; outboxtest has one for
// tests that are not about delivery.
type Queue interface {
	Handle(topic string, handler Handler)
	Enqueue(ctx context.Context, q *db.Queries, m Message) error
	Edit(ctx context.Context, q *db.Queries, sent []unibot.SentMessage, message unibot.Message) error
	Delete(ctx context.Context, q *db.Queries, sent []unibot.SentMessage) error
	Wake()
}

var _ Queue = (*Outbox)(nil)
