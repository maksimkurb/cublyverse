package food

import (
	"context"
	"encoding/json"
	"fmt"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/maksimkurb/cublyverse/internal/store"
	"github.com/maksimkurb/cublyverse/internal/store/db"
	"github.com/maksimkurb/cublyverse/internal/workspace"
)

// Stream notification entities carried over pg_notify (DESIGN §6). The hub
// fans them out to the open streams of the space; the payload holds only keys
// (NOTIFY is limited to 8 KB), the hub rereads the rows.
const (
	// StreamMemberRemoved closes the streams of a member who left the space.
	StreamMemberRemoved = "member_removed"
	// StreamPresence refreshes the presence list on every replica.
	StreamPresence = "presence"
)

// streamPayload is the JSON body of the pg_notify('food', …) call.
type streamPayload struct {
	Workspace string `json:"ws"`
	Event     string `json:"e"`
	Key       string `json:"key,omitempty"`
	Week      string `json:"week,omitempty"`
	Op        string `json:"op,omitempty"`
}

// PgNotifier is the Notifier that fans changes out over pg_notify. Every
// replica LISTENs on the channel, so a change committed on one replica
// reaches the subscribers of the other within the database round trip.
//
// The notifier interface reports only (workspace, kind) because that is what
// the service methods know; the kind maps to the stream entity one to one,
// except shopping-affecting kinds which additionally trigger a throttled full
// list recompute in the hub. A call after a successful commit still emits
// nothing for a rolled-back transaction: failed paths return early and never
// call it. The membership hook notifies inside its transaction (see
// removeMemberData), so a departure that rolls back closes nothing.
type PgNotifier struct {
	st *store.Store
}

// NewPgNotifier returns the pg_notify-backed Notifier over the store.
func NewPgNotifier(st *store.Store) *PgNotifier { return &PgNotifier{st: st} }

// Notify implements Notifier.
func (n *PgNotifier) Notify(ctx context.Context, workspaceID, kind string) error {
	if n == nil || n.st == nil {
		return nil
	}
	payload, err := json.Marshal(streamPayload{Workspace: workspaceID, Event: kind})
	if err != nil {
		return fmt.Errorf("encode food stream payload: %w", err)
	}
	if _, err := n.st.Queries().NotifyFood(ctx, string(payload)); err != nil {
		return fmt.Errorf("pg_notify food: %w", err)
	}
	return nil
}

// notifyTx emits the change inside the transaction that made it: PostgreSQL
// delivers the notification only after the commit, so a rolled-back
// transaction emits nothing. It is the primitive the membership hook uses;
// the service methods notify after the commit instead (same observable
// behaviour: failed paths never reach the call) to keep the change small.
func notifyTx(ctx context.Context, q *db.Queries, workspaceID, event, key, week, op string) error {
	payload, err := json.Marshal(streamPayload{Workspace: workspaceID, Event: event, Key: key, Week: week, Op: op})
	if err != nil {
		return fmt.Errorf("encode food stream payload: %w", err)
	}
	if _, err := q.NotifyFood(ctx, string(payload)); err != nil {
		return fmt.Errorf("pg_notify food: %w", err)
	}
	return nil
}

// notifyPresenceTx announces a presence heartbeat inside the heartbeat write.
func notifyPresenceTx(ctx context.Context, q *db.Queries, workspaceID string) error {
	return notifyTx(ctx, q, workspaceID, StreamPresence, "", "", "")
}

// memberRemovedPayload announces a departure inside the removal transaction.
func memberRemovedPayload(spaceID, userID pgtype.UUID) (string, error) {
	raw, err := json.Marshal(streamPayload{
		Workspace: workspace.FormatID(spaceID),
		Event:     StreamMemberRemoved,
		Key:       workspace.FormatID(userID),
	})
	if err != nil {
		return "", fmt.Errorf("encode food stream payload: %w", err)
	}
	return string(raw), nil
}
