// Package outboxtest has a queue for tests of the features: it delivers on the
// spot instead of storing anything.
package outboxtest

import (
	"context"
	"errors"
	"sync"

	"github.com/maksimkurb/cublyverse/internal/outbox"
	"github.com/maksimkurb/cublyverse/internal/store/db"
	unibot "github.com/maksimkurb/cublyverse/unibot"
)

// Messenger receives the messages. An outbox.ErrNoRoute from Send is the answer
// of Enqueue; any other error is a failed attempt, which is not repeated.
type Messenger interface {
	Send(ctx context.Context, userID string, message unibot.Message) ([]unibot.SentMessage, error)
}

// Queue implements outbox.Queue over a Messenger. Edits and removals reach it
// when it has the methods.
type Queue struct {
	to Messenger

	mu       sync.Mutex
	handlers map[string]outbox.Handler
	keys     map[string]bool
}

var _ outbox.Queue = (*Queue)(nil)

// New returns a queue that delivers to the messenger.
func New(to Messenger) *Queue {
	return &Queue{to: to, handlers: map[string]outbox.Handler{}, keys: map[string]bool{}}
}

func (q *Queue) Handle(topic string, handler outbox.Handler) {
	q.mu.Lock()
	defer q.mu.Unlock()
	q.handlers[topic] = handler
}

func (q *Queue) Enqueue(ctx context.Context, _ *db.Queries, m outbox.Message) error {
	if err := m.Message.Validate(); err != nil {
		return err
	}
	q.mu.Lock()
	handler, seen := q.handlers[m.Topic], m.Key != "" && q.keys[m.UserID+" "+m.Key]
	q.mu.Unlock()
	if seen {
		return nil
	}
	d := outbox.Delivery{UserID: m.UserID, Topic: m.Topic, Ref: m.Ref, Message: m.Message}
	if handler.Before != nil {
		if keep, err := handler.Before(ctx, &d); err != nil || !keep {
			return err
		}
	}
	sent, err := q.to.Send(ctx, m.UserID, d.Message)
	if errors.Is(err, outbox.ErrNoRoute) {
		return err
	}
	q.mu.Lock()
	q.keys[m.UserID+" "+m.Key] = true
	q.mu.Unlock()
	if err != nil {
		if handler.Failed != nil {
			handler.Failed(ctx, d, err)
		}
		return nil
	}
	for _, one := range sent {
		if handler.Sent != nil {
			d.Platform = one.Platform
			if err := handler.Sent(ctx, d, one); err != nil {
				return err
			}
		}
	}
	return nil
}

func (q *Queue) Edit(ctx context.Context, _ *db.Queries, sent []unibot.SentMessage, message unibot.Message) error {
	if editor, ok := q.to.(interface {
		Edit(context.Context, []unibot.SentMessage, unibot.Message) error
	}); ok {
		return editor.Edit(ctx, sent, message)
	}
	return nil
}

func (q *Queue) Delete(ctx context.Context, _ *db.Queries, sent []unibot.SentMessage) error {
	if remover, ok := q.to.(interface {
		Delete(context.Context, []unibot.SentMessage) error
	}); ok {
		return remover.Delete(ctx, sent)
	}
	return nil
}

func (q *Queue) Wake() {}
