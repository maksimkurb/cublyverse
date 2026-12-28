package app

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"sync"

	"github.com/maksimkurb/cublyverse/internal/auth"
	"github.com/maksimkurb/cublyverse/internal/features/health"
	unibot "github.com/maksimkurb/cublyverse/unibot"
)

// errNoMessenger reports that no messenger transport is configured, so a
// reminder has nowhere to go.
var errNoMessenger = errors.New("no messenger transport is configured")

// messengerDelivery is the reminders.Delivery adapter over the messenger
// runtime.
//
// The runtime is built in startBot, after the feature registry, so it is
// attached here instead of being a constructor argument. Without transports
// every send fails with errNoMessenger and the scheduler records it in
// last_error, which is exactly the behaviour of a service that runs with a
// database but no bot.
type messengerDelivery struct {
	logger *slog.Logger
	// profile loads the delivery mode and the bindings of a recipient. Nil
	// means the default mode for everybody.
	profile func(ctx context.Context, principalID string) (auth.Profile, error)

	mu      sync.RWMutex
	runtime *unibot.Runtime
}

// newMessengerDelivery returns a delivery that is not attached yet.
func newMessengerDelivery(logger *slog.Logger) *messengerDelivery {
	if logger == nil {
		logger = slog.Default()
	}
	return &messengerDelivery{logger: logger}
}

// attach binds the runtime once the transports are running.
func (d *messengerDelivery) attach(runtime *unibot.Runtime) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.runtime = runtime
}

// Send delivers a reminder the way the recipient chose (auth.User.DeliveryMode).
// Confirming in any messenger edits and later deletes all copies, because
// every reference is kept.
func (d *messengerDelivery) Send(ctx context.Context, principalID string, message unibot.Message) ([]unibot.SentMessage, error) {
	runtime := d.attached()
	if runtime == nil {
		return nil, errNoMessenger
	}
	sent, err := runtime.SendToPrincipal(ctx, unibot.PrincipalID(principalID), message, d.options(ctx, principalID))
	if len(sent) > 0 {
		// Partially successful: the message reached at least one messenger, so
		// the reminder did fire. The failed platform is worth a warning only.
		if err != nil {
			d.logger.Warn("reminder delivery failed on some messengers", slog.String("error", err.Error()))
		}
		return sent, nil
	}
	if err == nil {
		err = errNoMessenger
	}
	return nil, err
}

// Edit rewrites the delivered messages in place.
func (d *messengerDelivery) Edit(ctx context.Context, sent []unibot.SentMessage, message unibot.Message) error {
	runtime := d.attached()
	if runtime == nil {
		return errNoMessenger
	}
	var out error
	for _, reference := range sent {
		if err := runtime.Edit(ctx, reference, message); err != nil {
			out = errors.Join(out, fmt.Errorf("%s: %w", reference.Platform, err))
		}
	}
	return out
}

// Delete removes the delivered messages.
func (d *messengerDelivery) Delete(ctx context.Context, sent []unibot.SentMessage) error {
	runtime := d.attached()
	if runtime == nil {
		return errNoMessenger
	}
	var out error
	for _, reference := range sent {
		if err := runtime.Delete(ctx, reference); err != nil {
			out = errors.Join(out, fmt.Errorf("%s: %w", reference.Platform, err))
		}
	}
	return out
}

// SendWidget delivers an HTML widget to the user's Telegram private chat.
// Widgets are Telegram-only in production, so every other binding is ignored;
// a member without a Telegram binding gets a clear error and is reported as
// unreached by the caller.
func (d *messengerDelivery) SendWidget(ctx context.Context, principalID string, widget unibot.Widget) ([]unibot.SentMessage, error) {
	runtime := d.attached()
	if runtime == nil {
		return nil, errNoMessenger
	}
	sent, err := runtime.SendWidgetToPrincipal(ctx, unibot.PrincipalID(principalID), widget, unibot.DeliveryOptions{
		Platforms: []unibot.Platform{unibot.PlatformTelegram},
	})
	if err != nil {
		d.logger.WarnContext(ctx, "widget delivery failed",
			slog.String("principal_id", principalID), slog.String("error", err.Error()))
	}
	return sent, err
}

// EditWidgetData rewrites the state of a sent widget.
func (d *messengerDelivery) EditWidgetData(ctx context.Context, sent unibot.SentMessage, chatData string) error {
	runtime := d.attached()
	if runtime == nil {
		return errNoMessenger
	}
	return runtime.EditWidgetData(ctx, sent, chatData)
}

// SendDocument delivers a file to the private chats of the user, to the same
// messengers as a reminder. Like Send it succeeds when at least one got it.
func (d *messengerDelivery) SendDocument(ctx context.Context, principalID string, document unibot.Document) error {
	runtime := d.attached()
	if runtime == nil {
		return health.ErrNoMessenger
	}
	sent, err := runtime.SendDocumentToPrincipal(ctx, unibot.PrincipalID(principalID), document, d.options(ctx, principalID))
	if len(sent) > 0 {
		if err != nil {
			d.logger.WarnContext(ctx, "file delivery failed on some messengers", slog.String("error", err.Error()))
		}
		return nil
	}
	if errors.Is(err, unibot.ErrNoBindings) {
		return health.ErrNoMessenger
	}
	return err
}

// attached returns the runtime, or nil when no transport is configured.
func (d *messengerDelivery) attached() *unibot.Runtime {
	d.mu.RLock()
	defer d.mu.RUnlock()
	return d.runtime
}

// options turns the recipient's delivery mode into runtime options. A mode
// naming one messenger the user has not bound falls back to every bound
// messenger: a reminder is never dropped because of a stale setting.
func (d *messengerDelivery) options(ctx context.Context, principalID string) unibot.DeliveryOptions {
	opts := unibot.DeliveryOptions{
		Preferred: []unibot.Platform{unibot.PlatformTelegram, unibot.PlatformMatrix},
	}
	if d.profile == nil {
		return opts
	}
	profile, err := d.profile(ctx, principalID)
	if err != nil {
		d.logger.WarnContext(ctx, "delivery mode lookup failed; using the default",
			slog.String("principal_id", principalID), slog.String("error", err.Error()))
		return opts
	}
	return deliveryOptions(profile, opts)
}

func deliveryOptions(profile auth.Profile, opts unibot.DeliveryOptions) unibot.DeliveryOptions {
	only := func(platform unibot.Platform) unibot.DeliveryOptions {
		for _, binding := range profile.Bindings {
			if binding.Platform == string(platform) {
				opts.Platforms = []unibot.Platform{platform}
				return opts
			}
		}
		opts.Fanout = true
		return opts
	}
	switch profile.User.DeliveryMode {
	case auth.DeliveryTelegram:
		return only(unibot.PlatformTelegram)
	case auth.DeliveryMatrix:
		return only(unibot.PlatformMatrix)
	case auth.DeliveryAll:
		opts.Fanout = true
	}
	return opts
}
