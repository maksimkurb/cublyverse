package reminders

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/maksimkurb/cublyverse/internal/outbox"
	"github.com/maksimkurb/cublyverse/internal/store/db"
	unibot "github.com/maksimkurb/cublyverse/unibot"
)

// deliveryRecord is one row of reminder_occurrences.deliveries: enough to find
// the message again when it has to be edited or deleted.
type deliveryRecord struct {
	Platform       string `json:"platform"`
	RemoteUserID   string `json:"remote_user_id,omitempty"`
	ConversationID string `json:"conversation_id"`
	MessageID      string `json:"message_id"`
	// UserID is the recipient and Firing the firing or repeat the message
	// belongs to (see deliveryRef). Records from before the message queue have
	// neither.
	UserID string `json:"user_id,omitempty"`
	Firing int64  `json:"firing,omitempty"`
}

func (r deliveryRecord) message() unibot.SentMessage {
	return unibot.SentMessage{
		Platform: unibot.Platform(r.Platform), RemoteUserID: r.RemoteUserID,
		ConversationID: r.ConversationID, RemoteMessageID: r.MessageID,
	}
}

// decodeDeliveries reads the jsonb value of an occurrence. A malformed value is
// an error: silently dropping it would hide a real bug behind a missing message.
func decodeDeliveries(raw []byte) ([]deliveryRecord, error) {
	if len(raw) == 0 {
		return nil, nil
	}
	var records []deliveryRecord
	if err := json.Unmarshal(raw, &records); err != nil {
		return nil, fmt.Errorf("decode deliveries: %w", err)
	}
	return records, nil
}

// topicReminder is the topic of the reminder messages in the queue.
const topicReminder = "reminder"

// deliveryRef names an occurrence and one of its firings. Firings are ordered by
// their time.
func deliveryRef(occurrenceID pgtype.UUID, firing time.Time) string {
	return formatUUID(occurrenceID) + "/" + strconv.FormatInt(firing.UnixMicro(), 10)
}

func parseDeliveryRef(ref string) (pgtype.UUID, int64, error) {
	raw, firing, _ := strings.Cut(ref, "/")
	id, err := parseOccurrenceID(raw)
	if err != nil {
		return pgtype.UUID{}, 0, err
	}
	number, err := strconv.ParseInt(firing, 10, 64)
	return id, number, err
}

// queueHandler connects the queue with the occurrences.
func (s *Service) queueHandler() outbox.Handler {
	return outbox.Handler{Before: s.stillWaiting, Sent: s.recordDelivery, Failed: s.recordDeliveryError}
}

// stillWaiting drops the message of an occurrence that was confirmed or
// cancelled while the message waited.
func (s *Service) stillWaiting(ctx context.Context, d *outbox.Delivery) (bool, error) {
	id, _, err := parseDeliveryRef(d.Ref)
	if err != nil {
		return false, nil
	}
	status, err := s.st.Queries().GetOccurrenceStatus(ctx, id)
	if errors.Is(err, pgx.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("get occurrence: %w", err)
	}
	return OccurrenceStatus(status) == OccurrenceActive, nil
}

// recordDelivery stores a message that arrived and removes the previous copies
// of the same recipient. They stay until now, so there is always a message to
// press. A message that arrived too late is removed itself.
func (s *Service) recordDelivery(ctx context.Context, d outbox.Delivery, sent unibot.SentMessage) error {
	id, firing, err := parseDeliveryRef(d.Ref)
	if err != nil {
		return nil
	}
	err = s.st.InTx(ctx, func(q *db.Queries) error {
		occurrence, err := q.LockOccurrence(ctx, id)
		if errors.Is(err, pgx.ErrNoRows) {
			return s.queue.Delete(ctx, q, []unibot.SentMessage{sent})
		}
		if err != nil {
			return fmt.Errorf("lock occurrence: %w", err)
		}
		if OccurrenceStatus(occurrence.Status) != OccurrenceActive {
			return s.queue.Delete(ctx, q, []unibot.SentMessage{sent})
		}
		records, err := decodeDeliveries(occurrence.Deliveries)
		if err != nil {
			s.logger.WarnContext(ctx, "previous reminder message is unknown",
				slog.String("occurrence_id", formatUUID(id)), slog.String("error", err.Error()))
			records = nil
		}
		added := deliveryRecord{
			Platform: string(sent.Platform), RemoteUserID: sent.RemoteUserID, ConversationID: sent.ConversationID,
			MessageID: sent.RemoteMessageID, UserID: d.UserID, Firing: firing,
		}
		kept := []deliveryRecord{}
		var old []unibot.SentMessage
		for _, record := range records {
			sameChat := record.Platform == added.Platform && record.ConversationID == added.ConversationID
			if sameChat && record.MessageID == added.MessageID {
				return nil // Recorded already.
			}
			if record.UserID != d.UserID && (record.UserID != "" || !sameChat) {
				kept = append(kept, record)
				continue
			}
			switch {
			case record.Firing > firing:
				return s.queue.Delete(ctx, q, []unibot.SentMessage{sent})
			case record.Firing == firing:
				kept = append(kept, record)
			default:
				old = append(old, record.message())
			}
		}
		encoded, err := json.Marshal(append(kept, added))
		if err != nil {
			return fmt.Errorf("encode deliveries: %w", err)
		}
		if err := q.SetOccurrenceDeliveries(ctx, db.SetOccurrenceDeliveriesParams{ID: id, Deliveries: encoded}); err != nil {
			return fmt.Errorf("store delivery: %w", err)
		}
		if err := q.SetReminderLastError(ctx, db.SetReminderLastErrorParams{OccurrenceID: id}); err != nil {
			return fmt.Errorf("clear delivery error: %w", err)
		}
		return s.queue.Delete(ctx, q, old)
	})
	if err != nil {
		return err
	}
	s.queue.Wake()
	return nil
}

// recordDeliveryError shows why a reminder has not arrived yet.
func (s *Service) recordDeliveryError(ctx context.Context, d outbox.Delivery, cause error) {
	id, _, err := parseDeliveryRef(d.Ref)
	if err != nil {
		return
	}
	text := errorText(cause)
	if err := s.st.Queries().SetReminderLastError(ctx, db.SetReminderLastErrorParams{OccurrenceID: id, LastError: &text}); err != nil {
		s.logger.WarnContext(ctx, "store reminder delivery error failed", slog.String("error", err.Error()))
	}
}
