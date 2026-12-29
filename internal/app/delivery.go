package app

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"sync"

	"github.com/maksimkurb/cublyverse/internal/auth"
	"github.com/maksimkurb/cublyverse/internal/features/health"
	"github.com/maksimkurb/cublyverse/internal/outbox"
	unibot "github.com/maksimkurb/cublyverse/unibot"
)

// errNoMessenger reports that no messenger transport is configured, so a
// message has nowhere to go.
var errNoMessenger = errors.New("no messenger transport is configured")

// messengerDelivery is the messenger side of the message queue, plus the few
// things that go out directly: files and Telegram widgets.
//
// The runtime is built in startBot, after the feature registry, so it is
// attached here instead of being a constructor argument. Without transports
// nothing can be queued: every message fails with errNoMessenger.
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

// Platforms implements outbox.Sender.
func (d *messengerDelivery) Platforms() []unibot.Platform {
	runtime := d.attached()
	if runtime == nil {
		return nil
	}
	return runtime.Platforms()
}

// Routes implements outbox.Sender with the delivery mode of the recipient
// (auth.User.DeliveryMode): every messenger is a copy of its own when they want
// all of them, else there is one copy that may fall back to the next messenger.
func (d *messengerDelivery) Routes(ctx context.Context, principalID string) ([][]outbox.Route, error) {
	runtime := d.attached()
	if runtime == nil {
		return nil, errNoMessenger
	}
	opts := d.options(ctx, principalID)
	bindings, err := runtime.SelectBindings(ctx, unibot.PrincipalID(principalID), opts)
	if errors.Is(err, unibot.ErrNoBindings) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	platforms := runtime.Platforms()
	var copies [][]outbox.Route
	for _, binding := range bindings {
		if !slices.Contains(platforms, binding.Platform) {
			continue
		}
		route := outbox.Route{Platform: binding.Platform, RemoteUserID: binding.RemoteUserID}
		if opts.Fanout || len(copies) == 0 {
			copies = append(copies, []outbox.Route{route})
		} else {
			copies[0] = append(copies[0], route)
		}
	}
	return copies, nil
}

// Send implements outbox.Sender. The account must still belong to the
// recipient: it may have been unlinked while the message waited.
func (d *messengerDelivery) Send(ctx context.Context, principalID string, route outbox.Route, message unibot.Message) (unibot.SentMessage, error) {
	runtime := d.attached()
	if runtime == nil {
		return unibot.SentMessage{}, errNoMessenger
	}
	bindings, err := runtime.SelectBindings(ctx, unibot.PrincipalID(principalID), unibot.DeliveryOptions{})
	if err != nil && !errors.Is(err, unibot.ErrNoBindings) {
		return unibot.SentMessage{}, err
	}
	for _, binding := range bindings {
		if binding.Platform == route.Platform && binding.RemoteUserID == route.RemoteUserID {
			return runtime.SendToAddress(ctx, unibot.Address{
				Platform: binding.Platform, RemoteUserID: binding.RemoteUserID, ConversationID: binding.ConversationID,
			}, message)
		}
	}
	return unibot.SentMessage{}, unibot.PermanentError(fmt.Errorf("%s account is not linked any more", route.Platform))
}

// Edit implements outbox.Sender.
func (d *messengerDelivery) Edit(ctx context.Context, sent unibot.SentMessage, message unibot.Message) error {
	runtime := d.attached()
	if runtime == nil {
		return errNoMessenger
	}
	return runtime.Edit(ctx, sent, message)
}

// Delete implements outbox.Sender.
func (d *messengerDelivery) Delete(ctx context.Context, sent unibot.SentMessage) error {
	runtime := d.attached()
	if runtime == nil {
		return errNoMessenger
	}
	return runtime.Delete(ctx, sent)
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
// messengers as a reminder. It succeeds when at least one got it.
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
