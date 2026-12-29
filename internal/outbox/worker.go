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

	"github.com/maksimkurb/cublyverse/internal/store/db"
	"github.com/maksimkurb/cublyverse/internal/workspace"
	unibot "github.com/maksimkurb/cublyverse/unibot"
)

const (
	// pollInterval finds what this process was not woken for: retries that are
	// due and messages queued by the other process during an upgrade.
	pollInterval = 2 * time.Second
	// lanesAtOnce bounds the lanes one messenger serves at the same time.
	lanesAtOnce = 8
	// attemptTimeout bounds one call to a messenger, workTimeout one claimed
	// row altogether. The lease outlives both, so only a crash frees a row
	// that somebody still works on.
	attemptTimeout = 30 * time.Second
	workTimeout    = 60 * time.Second
	leaseDuration  = 90 * time.Second
	// KeepFinished is how long finished rows, and their dedupe keys, are kept.
	// The text of a message is removed as soon as the row is finished.
	KeepFinished    = 7 * 24 * time.Hour
	cleanupInterval = time.Minute
	maxErrorBytes   = 1000
)

// retryDelays are the pauses after the first, second, ... failed round; the
// last one repeats until the message expires.
var retryDelays = []time.Duration{2 * time.Second, 5 * time.Second, 15 * time.Second, 30 * time.Second, time.Minute}

// Name identifies the job in logs.
func (o *Outbox) Name() string { return "outbox" }

// Run sends messages until ctx ends; attempts that have started finish first.
// Every messenger has a loop of its own.
func (o *Outbox) Run(ctx context.Context) error {
	var loops sync.WaitGroup
	for _, platform := range o.sender.Platforms() {
		wake := o.addWake()
		defer o.removeWake(wake)
		loops.Add(1)
		go func() {
			defer loops.Done()
			o.serve(ctx, string(platform), wake)
		}()
	}
	defer loops.Wait()

	ticker := time.NewTicker(cleanupInterval)
	defer ticker.Stop()
	for {
		o.cleanup(ctx)
		select {
		case <-ctx.Done():
			return nil
		case <-ticker.C:
		}
	}
}

func (o *Outbox) addWake() chan struct{} {
	wake := make(chan struct{}, 1)
	o.mu.Lock()
	defer o.mu.Unlock()
	o.wakes = append(o.wakes, wake)
	return wake
}

func (o *Outbox) removeWake(wake chan struct{}) {
	o.mu.Lock()
	defer o.mu.Unlock()
	for i := range o.wakes {
		if o.wakes[i] == wake {
			o.wakes = append(o.wakes[:i], o.wakes[i+1:]...)
			return
		}
	}
}

// serve keeps up to lanesAtOnce lanes of one messenger busy. A finished row
// starts the next claim, so a fast lane does not wait for a slow one.
func (o *Outbox) serve(ctx context.Context, platform string, wake <-chan struct{}) {
	ticker := time.NewTicker(pollInterval)
	defer ticker.Stop()
	finished := make(chan struct{}, lanesAtOnce)
	busy := 0
	for {
		if busy < lanesAtOnce && ctx.Err() == nil {
			rows, err := o.claim(ctx, platform, lanesAtOnce-busy)
			if err != nil && ctx.Err() == nil {
				o.logger.ErrorContext(ctx, "claim outgoing messages failed", slog.String("error", err.Error()))
			}
			for _, row := range rows {
				busy++
				go func() {
					defer func() { finished <- struct{}{} }()
					o.process(ctx, row)
				}()
			}
		}
		select {
		case <-ctx.Done():
			for ; busy > 0; busy-- {
				<-finished
			}
			return
		case <-finished:
			busy--
		case <-wake:
		case <-ticker.C:
		}
	}
}

// Drain sends everything that is due now and returns. Tests use it instead of
// Run.
func (o *Outbox) Drain(ctx context.Context) error {
	for {
		total := 0
		for _, platform := range o.sender.Platforms() {
			rows, err := o.claim(ctx, string(platform), lanesAtOnce)
			if err != nil {
				return err
			}
			for _, row := range rows {
				o.process(ctx, row)
			}
			total += len(rows)
		}
		if total == 0 {
			return nil
		}
	}
}

func (o *Outbox) claim(ctx context.Context, platform string, limit int) ([]db.OutgoingMessage, error) {
	now := o.now()
	return o.st.Queries().ClaimOutgoingMessages(ctx, db.ClaimOutgoingMessagesParams{
		Platform: platform, Now: now, BatchSize: int32(limit),
		// PostgreSQL keeps microseconds, and the lease is compared later.
		Lease: now.Add(leaseDuration).Truncate(time.Microsecond),
	})
}

// process works on one claimed row. A shutdown does not interrupt it: a call
// that is cut off leaves it unknown whether the message arrived.
func (o *Outbox) process(ctx context.Context, row db.OutgoingMessage) {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), workTimeout)
	defer cancel()
	logger := o.logger.With(slog.String("message_id", workspace.FormatID(row.ID)),
		slog.String("platform", row.Platform), slog.String("kind", row.Kind), slog.String("topic", row.Topic))
	defer func() {
		if recovered := recover(); recovered != nil {
			logger.ErrorContext(ctx, "outgoing message panicked", slog.Any("panic", recovered))
			o.finish(ctx, logger, row, "failed", fmt.Errorf("panic: %v", recovered))
		}
	}()

	delivery := Delivery{
		UserID: workspace.FormatID(row.UserID), Platform: unibot.Platform(row.Platform), Topic: row.Topic, Ref: row.Ref,
	}
	if err := json.Unmarshal(row.Payload, &delivery.Message); err != nil {
		o.finish(ctx, logger, row, "failed", fmt.Errorf("decode message: %w", err))
		return
	}
	handler := o.handlers[row.Topic]
	expired := !o.now().Before(row.ExpiresAt)

	if row.Status == "delivered" {
		var sent unibot.SentMessage
		if err := json.Unmarshal(row.Sent, &sent); err != nil {
			o.finish(ctx, logger, row, "done", fmt.Errorf("decode reference: %w", err))
			return
		}
		o.record(ctx, logger, row, handler, delivery, sent, expired)
		return
	}
	if expired {
		o.finish(ctx, logger, row, "failed", errors.New("expired: "+value(row.LastError)))
		return
	}

	if handler.Before != nil {
		keep, err := handler.Before(ctx, &delivery)
		if err != nil {
			o.retry(ctx, logger, row, row.Routes, fmt.Errorf("prepare: %w", err), backoff(int(row.Attempts)))
			return
		}
		if !keep {
			o.finish(ctx, logger, row, "superseded", nil)
			return
		}
	}

	sent, err := o.attempt(ctx, row, delivery)
	if err != nil {
		if handler.Failed != nil {
			handler.Failed(ctx, delivery, err)
		}
		o.failed(ctx, logger, row, err)
		return
	}
	if row.Kind != kindSend || handler.Sent == nil {
		o.finish(ctx, logger, row, "done", nil)
		return
	}
	raw, err := json.Marshal(sent)
	if err == nil {
		err = persist(ctx, func() error {
			_, err := o.st.Queries().MarkOutgoingDelivered(ctx, db.MarkOutgoingDeliveredParams{
				ID: row.ID, Lease: row.LockedUntil.Time, Sent: raw,
			})
			return err
		})
	}
	if err != nil {
		logger.ErrorContext(ctx, "outgoing message was sent but not marked", slog.String("error", err.Error()))
	}
	row.Attempts = 0
	o.record(ctx, logger, row, handler, delivery, sent, false)
}

// attempt makes the one call to the messenger.
func (o *Outbox) attempt(ctx context.Context, row db.OutgoingMessage, delivery Delivery) (unibot.SentMessage, error) {
	ctx, cancel := context.WithTimeout(ctx, attemptTimeout)
	defer cancel()
	delivery.Message.TransactionID = workspace.FormatID(row.ID)
	if row.Kind == kindSend {
		return o.sender.Send(ctx, delivery.UserID, parseRoute(row.Routes[0]), delivery.Message)
	}
	var target unibot.SentMessage
	if err := json.Unmarshal(row.Sent, &target); err != nil {
		return unibot.SentMessage{}, unibot.PermanentError(fmt.Errorf("decode reference: %w", err))
	}
	if row.Kind == kindDelete {
		return target, o.sender.Delete(ctx, target)
	}
	return target, o.sender.Edit(ctx, target, delivery.Message)
}

// record tells the feature about a sent message.
func (o *Outbox) record(ctx context.Context, logger *slog.Logger, row db.OutgoingMessage, handler Handler, delivery Delivery, sent unibot.SentMessage, last bool) {
	var err error
	if handler.Sent != nil {
		err = handler.Sent(ctx, delivery, sent)
	}
	if err != nil && !last {
		o.retry(ctx, logger, row, row.Routes, fmt.Errorf("record: %w", err), backoff(int(row.Attempts)))
		return
	}
	o.finish(ctx, logger, row, "done", err)
}

// failed decides what follows a failed attempt: another account of the same
// copy, the same one later, or nothing.
func (o *Outbox) failed(ctx context.Context, logger *slog.Logger, row db.OutgoingMessage, cause error) {
	if unibot.IsPermanent(cause) {
		if len(row.Routes) == 1 {
			o.finish(ctx, logger, row, "failed", cause)
			return
		}
		o.retry(ctx, logger, row, row.Routes[1:], cause, 0)
		return
	}
	routes := append(append([]string{}, row.Routes[1:]...), row.Routes[0])
	round, position := int(row.Attempts)/len(routes), int(row.Attempts)%len(routes)
	delay := time.Duration(0)
	if position == len(routes)-1 {
		// Every account was tried once more.
		delay = max(backoff(round), unibot.RetryAfter(cause))
	}
	o.retry(ctx, logger, row, routes, cause, delay)
	if _, err := o.st.Queries().MoveOutgoingToFallback(ctx, db.MoveOutgoingToFallbackParams{
		ID: row.ID, UserID: row.UserID, Platform: row.Platform, Now: o.now(),
	}); err != nil {
		logger.ErrorContext(ctx, "move waiting messages to the fallback failed", slog.String("error", err.Error()))
	}
	o.Wake()
}

func backoff(round int) time.Duration {
	return retryDelays[min(max(round, 0), len(retryDelays)-1)]
}

func (o *Outbox) retry(ctx context.Context, logger *slog.Logger, row db.OutgoingMessage, routes []string, cause error, delay time.Duration) {
	text := clip(cause.Error())
	logger.WarnContext(ctx, "outgoing message failed, will try again",
		slog.Int("attempt", int(row.Attempts)+1), slog.Duration("delay", delay), slog.String("error", text))
	err := persist(ctx, func() error {
		now := o.now()
		_, err := o.st.Queries().RetryOutgoingMessage(ctx, db.RetryOutgoingMessageParams{
			ID: row.ID, Lease: row.LockedUntil.Time, Routes: routes, Now: now, NextAttemptAt: now.Add(delay), LastError: &text,
		})
		if errors.Is(err, pgx.ErrNoRows) {
			return nil // The lease ran out: another worker owns the row.
		}
		return err
	})
	if err != nil {
		logger.ErrorContext(ctx, "store failed attempt failed", slog.String("error", err.Error()))
	}
}

func (o *Outbox) finish(ctx context.Context, logger *slog.Logger, row db.OutgoingMessage, status string, cause error) {
	var text *string
	if cause != nil {
		clipped := clip(cause.Error())
		text = &clipped
		logger.WarnContext(ctx, "outgoing message gave up", slog.String("status", status), slog.String("error", clipped))
	}
	err := persist(ctx, func() error {
		_, err := o.st.Queries().FinishOutgoingMessage(ctx, db.FinishOutgoingMessageParams{
			ID: row.ID, Lease: row.LockedUntil.Time, Status: status, LastError: text, Now: o.now(),
		})
		return err
	})
	if err != nil {
		logger.ErrorContext(ctx, "finish outgoing message failed", slog.String("error", err.Error()))
	}
}

// persist repeats a short write: losing the result of an attempt means sending
// the message again.
func persist(ctx context.Context, write func() error) error {
	var err error
	for try := range 3 {
		if err = write(); err == nil {
			return nil
		}
		select {
		case <-ctx.Done():
			return err
		case <-time.After(time.Duration(try+1) * 200 * time.Millisecond):
		}
	}
	return err
}

func (o *Outbox) cleanup(ctx context.Context) {
	now := o.now()
	expired, err := o.st.Queries().ExpireOutgoingMessages(ctx, now)
	if err != nil {
		if ctx.Err() == nil {
			o.logger.ErrorContext(ctx, "expire outgoing messages failed", slog.String("error", err.Error()))
		}
		return
	}
	for _, row := range expired {
		o.logger.WarnContext(ctx, "outgoing message expired", slog.String("message_id", workspace.FormatID(row.ID)),
			slog.String("platform", row.Platform), slog.String("topic", row.Topic), slog.String("error", value(row.LastError)))
	}
	if _, err := o.st.Queries().DeleteFinishedOutgoingMessages(ctx, now.Add(-KeepFinished)); err != nil && ctx.Err() == nil {
		o.logger.ErrorContext(ctx, "delete finished outgoing messages failed", slog.String("error", err.Error()))
	}
}

func clip(text string) string {
	if len(text) > maxErrorBytes {
		text = text[:maxErrorBytes]
	}
	// A cut or a foreign answer may leave bytes PostgreSQL does not accept.
	return strings.ReplaceAll(strings.ToValidUTF8(text, ""), "\x00", "")
}

func value(text *string) string {
	if text == nil {
		return "no attempt was made"
	}
	return *text
}
