package matrix

import (
	"context"
	"errors"
	"fmt"
	"html"
	"io"
	"log/slog"
	"net/http"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	unibot "github.com/maksimkurb/cublyverse/unibot"
	"maunium.net/go/mautrix"
	"maunium.net/go/mautrix/crypto/cryptohelper"
	"maunium.net/go/mautrix/event"
	"maunium.net/go/mautrix/id"
)

type Config struct {
	Homeserver   string
	Username     string
	Password     string
	CryptoDBPath string
	PickleKey    []byte
	// Logger records setup failures that do not stop the transport. Nil means
	// slog.Default().
	Logger *slog.Logger
}

type Adapter struct {
	cfg          Config
	interactions unibot.InteractionStore
	client       *mautrix.Client
	crypto       *cryptohelper.CryptoHelper
	events       chan unibot.Event
	cancel       context.CancelFunc
	closeOnce    sync.Once
	syncWG       sync.WaitGroup
	// ready is set while the client is signed in and can encrypt.
	ready atomic.Bool
}

func New(cfg Config, interactions unibot.InteractionStore) (*Adapter, error) {
	if cfg.Homeserver == "" || cfg.Username == "" || cfg.Password == "" {
		return nil, errors.New("matrix homeserver, username and password are required")
	}
	if cfg.CryptoDBPath == "" {
		cfg.CryptoDBPath = "matrix-crypto.db"
	}
	if len(cfg.PickleKey) < 16 {
		return nil, errors.New("matrix pickle key must be at least 16 bytes")
	}
	if interactions == nil {
		return nil, errors.New("interaction store is required")
	}
	if cfg.Logger == nil {
		cfg.Logger = slog.Default()
	}
	client, err := mautrix.NewClient(cfg.Homeserver, "", "")
	if err != nil {
		return nil, err
	}
	return &Adapter{
		cfg:          cfg,
		interactions: interactions,
		client:       client,
		events:       make(chan unibot.Event, 128),
	}, nil
}

func (a *Adapter) Platform() unibot.Platform { return unibot.PlatformMatrix }

func (a *Adapter) Capabilities() unibot.Capabilities {
	return unibot.Capabilities{
		Text:               true,
		Edit:               true,
		Delete:             true,
		Reactions:          true,
		NativeActions:      false, // rendered as seeded reactions in Element
		NativeChoice:       true,  // Element polls (MSC3381)
		EmbeddedWebApp:     true,  // Element widget, if the bot can write widget room state
		EndToEndEncryption: true,
	}
}

func (a *Adapter) Events() <-chan unibot.Event { return a.events }

func (a *Adapter) Start(parent context.Context) error {
	syncer, ok := a.client.Syncer.(*mautrix.DefaultSyncer)
	if !ok {
		return errors.New("matrix client is not using DefaultSyncer")
	}

	syncer.OnEventType(event.EventMessage, a.onMessage)
	syncer.OnEventType(event.EventReaction, a.onReaction)
	syncer.OnEventType(event.EventUnstablePollResponse, a.onPollResponse)
	syncer.OnEventType(event.StateMember, a.onMember)

	helper, err := cryptohelper.NewCryptoHelper(a.client, a.cfg.PickleKey, a.cfg.CryptoDBPath)
	if err != nil {
		return fmt.Errorf("create crypto helper: %w", err)
	}
	helper.LoginAs = &mautrix.ReqLogin{
		Type: mautrix.AuthTypePassword,
		Identifier: mautrix.UserIdentifier{
			Type: mautrix.IdentifierTypeUser,
			User: a.cfg.Username,
		},
		Password: a.cfg.Password,
	}
	// An event the bot cannot decrypt is silently dropped unless it shows up
	// in the logs.
	helper.DecryptErrorCallback = func(evt *event.Event, err error) {
		a.cfg.Logger.Warn("matrix event could not be decrypted",
			slog.String("room_id", evt.RoomID.String()),
			slog.String("sender", evt.Sender.String()),
			slog.String("event_id", evt.ID.String()),
			slog.String("error", err.Error()))
	}
	if err := helper.Init(parent); err != nil {
		return fmt.Errorf("init matrix crypto: %w", err)
	}
	a.crypto = helper
	a.client.Crypto = helper
	if err := a.ensureCrossSigning(parent); err != nil {
		// Messages still go out encrypted; clients only flag the device as
		// unverified, so this must not stop the transport.
		a.cfg.Logger.WarnContext(parent, "matrix cross-signing setup failed; the bot device stays unverified",
			slog.String("error", err.Error()))
	}

	ctx, cancel := context.WithCancel(parent)
	a.cancel = cancel
	a.ready.Store(true)
	a.syncWG.Add(1)
	go func() {
		defer a.syncWG.Done()
		defer close(a.events)
		_ = a.client.SyncWithContext(ctx)
	}()
	return nil
}

// ensureCrossSigning makes the bot device verified by its own account, so
// clients stop showing "encrypted by a device not verified by its owner".
//
// The first start creates the cross-signing keys and keeps their private
// parts in server-side secret storage (SSSS) under a key derived from the
// pickle key. A later start with a new device (lost crypto database) restores
// them from there and signs the new device; no extra secret is needed.
func (a *Adapter) ensureCrossSigning(ctx context.Context) error {
	mach := a.crypto.Machine()
	hasKeys, verified, err := mach.GetOwnVerificationStatus(ctx)
	if err != nil {
		return fmt.Errorf("read own verification status: %w", err)
	}
	if verified {
		return nil
	}
	passphrase := string(a.cfg.PickleKey)
	if !hasKeys {
		if _, _, err := mach.GenerateAndUploadCrossSigningKeysWithPassword(ctx, a.cfg.Password, passphrase); err != nil {
			return fmt.Errorf("create cross-signing keys: %w", err)
		}
		a.cfg.Logger.InfoContext(ctx, "matrix cross-signing keys created")
	} else {
		keyID, keyData, err := mach.SSSS.GetDefaultKeyData(ctx)
		if err != nil {
			return fmt.Errorf("read secret storage key: %w", err)
		}
		key, err := keyData.VerifyPassphrase(keyID, passphrase)
		if err != nil {
			return fmt.Errorf("unlock secret storage (keys made by another client or another pickle key?): %w", err)
		}
		if err := mach.FetchCrossSigningKeysFromSSSS(ctx, key); err != nil {
			return fmt.Errorf("restore cross-signing keys: %w", err)
		}
	}
	if err := mach.SignOwnDevice(ctx, mach.OwnIdentity()); err != nil {
		return fmt.Errorf("sign own device: %w", err)
	}
	if err := mach.SignOwnMasterKey(ctx); err != nil {
		return fmt.Errorf("sign own master key: %w", err)
	}
	a.cfg.Logger.InfoContext(ctx, "matrix device verified with cross-signing",
		slog.String("device_id", a.client.DeviceID.String()))
	return nil
}

// Ready reports whether messages can be sent: not before Start signed in and not
// after Close.
func (a *Adapter) Ready() bool { return a.ready.Load() }

func (a *Adapter) Close() error {
	var out error
	a.closeOnce.Do(func() {
		a.ready.Store(false)
		if a.cancel != nil {
			a.cancel()
		}
		a.syncWG.Wait()
		if a.crypto != nil {
			out = a.crypto.Close()
		}
	})
	return out
}

func (a *Adapter) onMember(ctx context.Context, evt *event.Event) {
	if evt.GetStateKey() != a.client.UserID.String() {
		return
	}
	member := evt.Content.AsMember()
	if member == nil || member.Membership != event.MembershipInvite {
		return
	}
	_, _ = a.client.JoinRoomByID(ctx, evt.RoomID)
}

func (a *Adapter) onMessage(ctx context.Context, evt *event.Event) {
	if evt.Sender == a.client.UserID {
		return
	}
	content := evt.Content.AsMessage()
	if content == nil {
		return
	}
	message := &unibot.IncomingMessage{}
	if audio := a.incomingAudio(ctx, content); audio != nil {
		message.Audio = audio
	} else {
		message.Text = content.Body
		if command, ok := unibot.ParseCommand(content.Body); ok {
			message.Command = &command
		}
	}
	a.emit(ctx, unibot.Event{
		Kind:           unibot.EventMessage,
		Platform:       unibot.PlatformMatrix,
		RemoteUserID:   evt.Sender.String(),
		ConversationID: evt.RoomID.String(),
		RemoteEventID:  evt.ID.String(),
		ReceivedAt:     time.Now(),
		Message:        message,
	})
}

// mediaDownloadTimeout bounds one voice note or audio download so a slow
// homeserver cannot stall the sync loop for long.
const mediaDownloadTimeout = 30 * time.Second

// matrixAudioMessage reports whether content is a voice note or an audio
// attachment, and its MIME type. A voice message without an explicit MIME is
// OGG/Opus per the Matrix audio message convention.
func matrixAudioMessage(content *event.MessageEventContent) (string, bool) {
	if content == nil {
		return "", false
	}
	mimeType := ""
	switch content.MsgType {
	case event.MsgAudio:
		mimeType = "audio/ogg"
	case event.MsgFile:
		if content.Info == nil || !strings.HasPrefix(strings.ToLower(content.Info.MimeType), "audio/") {
			return "", false
		}
		mimeType = content.Info.MimeType
	default:
		return "", false
	}
	if content.Info != nil && content.Info.MimeType != "" {
		mimeType = content.Info.MimeType
	}
	return mimeType, true
}

// incomingAudio downloads the voice note or audio attachment of a message,
// decrypting an encrypted media file (E2EE rooms). It returns nil for a
// non-audio message, an Audio without Data when the download failed, and an
// Audio with TooLarge when the file exceeds the shared cap.
func (a *Adapter) incomingAudio(parent context.Context, content *event.MessageEventContent) *unibot.Audio {
	mimeType, ok := matrixAudioMessage(content)
	if !ok {
		return nil
	}
	audio := &unibot.Audio{MIMEType: mimeType, FileName: content.GetFileName()}
	if content.Info != nil && content.Info.Size > unibot.MaxIncomingAudioBytes {
		audio.TooLarge = true
		return audio
	}
	uri := content.URL
	if content.File != nil {
		uri = content.File.URL
	}
	parsed, err := uri.Parse()
	if err != nil || parsed.IsEmpty() {
		return audio
	}
	ctx, cancel := context.WithTimeout(parent, mediaDownloadTimeout)
	defer cancel()
	resp, err := a.client.Download(ctx, parsed)
	if err != nil {
		a.cfg.Logger.WarnContext(ctx, "matrix audio download failed", slog.String("error", "request failed"))
		return audio
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		a.cfg.Logger.WarnContext(ctx, "matrix audio download failed", slog.Int("status", resp.StatusCode))
		return audio
	}
	var reader io.Reader = resp.Body
	var closer io.Closer
	if content.File != nil {
		if err := content.File.PrepareForDecryption(); err != nil {
			a.cfg.Logger.WarnContext(ctx, "matrix audio decrypt failed", slog.String("error", "prepare"))
			return audio
		}
		stream := content.File.DecryptStream(resp.Body)
		reader = stream
		closer = stream
	}
	data, readErr := io.ReadAll(io.LimitReader(reader, unibot.MaxIncomingAudioBytes+1))
	if readErr != nil {
		if closer != nil {
			_ = closer.Close()
		}
		a.cfg.Logger.WarnContext(ctx, "matrix audio download failed", slog.String("error", "read"))
		return audio
	}
	if len(data) > unibot.MaxIncomingAudioBytes {
		if closer != nil {
			_ = closer.Close()
		}
		audio.TooLarge = true
		return audio
	}
	if closer != nil {
		if err := closer.Close(); err != nil {
			a.cfg.Logger.WarnContext(ctx, "matrix audio decrypt failed", slog.String("error", "hash"))
			return audio
		}
	}
	audio.Data = data
	return audio
}

// Ack implements unibot.Acknowledger. A Matrix reaction needs no
// acknowledgement, so the call is accepted and ignored.
func (a *Adapter) Ack(context.Context, string, string, bool) error { return nil }

// matrixTypingTimeout is the m.typing timeout sent with each mark; the
// runtime refreshes it every few seconds while a handler is running, and a
// missed clear disappears once it elapses.
const matrixTypingTimeout = 5 * time.Second

// Typing implements unibot.TypingIndicator with the client-server typing
// endpoint (m.typing). typing=false clears the status immediately.
func (a *Adapter) Typing(ctx context.Context, address unibot.Address, typing bool) error {
	timeout := time.Duration(0)
	if typing {
		timeout = matrixTypingTimeout
	}
	if _, err := a.client.UserTyping(ctx, id.RoomID(address.ConversationID), typing, timeout); err != nil {
		return errors.New("matrix typing request failed")
	}
	return nil
}

func (a *Adapter) onReaction(ctx context.Context, evt *event.Event) {
	if evt.Sender == a.client.UserID {
		return // seed reaction from the bot itself
	}
	content := evt.Content.AsReaction()
	if content == nil {
		return
	}
	target := content.RelatesTo.EventID.String()
	key := content.RelatesTo.Key
	interaction, ok, err := a.interactions.ResolveMessageKey(ctx, unibot.PlatformMatrix, evt.RoomID.String(), target, key)
	if err != nil || !ok {
		a.cfg.Logger.InfoContext(ctx, "matrix reaction matches no action",
			slog.String("room_id", evt.RoomID.String()),
			slog.String("target", target),
			slog.String("key", key),
			slog.Any("error", err))
		return
	}
	if interaction.ExpectedUserID != "" && interaction.ExpectedUserID != evt.Sender.String() {
		a.cfg.Logger.InfoContext(ctx, "matrix reaction from another user ignored",
			slog.String("room_id", evt.RoomID.String()),
			slog.String("sender", evt.Sender.String()))
		return
	}
	a.emit(ctx, unibot.Event{
		Kind:           unibot.EventAction,
		Platform:       unibot.PlatformMatrix,
		RemoteUserID:   evt.Sender.String(),
		ConversationID: evt.RoomID.String(),
		RemoteEventID:  evt.ID.String(),
		ReceivedAt:     time.Now(),
		Action: &unibot.ActionEvent{
			ActionID:    interaction.ActionID,
			Payload:     interaction.Payload,
			PrincipalID: interaction.PrincipalID,
		},
	})
}

func (a *Adapter) onPollResponse(ctx context.Context, evt *event.Event) {
	if evt.Sender == a.client.UserID {
		return
	}
	content, ok := evt.Content.Parsed.(*event.PollResponseEventContent)
	if !ok || content == nil {
		return
	}
	pollID := content.RelatesTo.EventID.String()
	optionIDs := make([]string, 0, len(content.Response.Answers))
	var choiceID string
	var principalID unibot.PrincipalID
	for _, answerID := range content.Response.Answers {
		interaction, found, err := a.interactions.ResolveMessageKey(ctx, unibot.PlatformMatrix, evt.RoomID.String(), pollID, answerID)
		if err != nil || !found {
			continue
		}
		if interaction.ExpectedUserID != "" && interaction.ExpectedUserID != evt.Sender.String() {
			continue
		}
		if choiceID == "" {
			choiceID = interaction.ChoiceID
			principalID = interaction.PrincipalID
		}
		if interaction.ChoiceID != choiceID || interaction.PrincipalID != principalID {
			continue
		}
		optionIDs = append(optionIDs, interaction.OptionID)
	}
	if choiceID == "" || len(optionIDs) == 0 {
		return
	}
	a.emit(ctx, unibot.Event{
		Kind:           unibot.EventChoice,
		Platform:       unibot.PlatformMatrix,
		RemoteUserID:   evt.Sender.String(),
		ConversationID: evt.RoomID.String(),
		RemoteEventID:  evt.ID.String(),
		ReceivedAt:     time.Now(),
		Choice:         &unibot.ChoiceEvent{ChoiceID: choiceID, OptionIDs: optionIDs, PrincipalID: principalID},
	})
}

func (a *Adapter) emit(ctx context.Context, evt unibot.Event) {
	select {
	case a.events <- evt:
	case <-ctx.Done():
	}
}

func (a *Adapter) Send(ctx context.Context, address unibot.Address, message unibot.Message) (unibot.SentMessage, error) {
	if err := message.Validate(); err != nil {
		return unibot.SentMessage{}, err
	}
	roomID := id.RoomID(address.ConversationID)
	if message.Choice != nil {
		return a.sendChoice(ctx, roomID, address.RemoteUserID, message.Choice)
	}

	content, reactionMap, err := renderMessage(message)
	if err != nil {
		return unibot.SentMessage{}, unibot.PermanentError(err)
	}
	resp, err := a.client.SendMessageEvent(ctx, roomID, event.EventMessage, content, mautrix.ReqSendEvent{TransactionID: message.TransactionID})
	if err != nil {
		return unibot.SentMessage{}, sendError(err)
	}

	for reaction, action := range reactionMap {
		if err := a.interactions.PutMessageKey(ctx, unibot.PlatformMatrix, roomID.String(), resp.EventID.String(), reaction, unibot.Interaction{
			ActionID:       action.ID,
			ExpectedUserID: address.RemoteUserID,
			PrincipalID:    action.PrincipalID,
			Payload:        action.Payload,
			ExpiresAt:      time.Now().Add(actionTTL(action)),
		}); err != nil {
			return unibot.SentMessage{}, err
		}
		content := &event.ReactionEventContent{RelatesTo: event.RelatesTo{EventID: resp.EventID, Type: event.RelAnnotation, Key: reaction}}
		if _, err := a.client.SendMessageEvent(ctx, roomID, event.EventReaction, content, mautrix.ReqSendEvent{
			TransactionID: reactionTransactionID(message.TransactionID, reaction),
		}); err != nil {
			return unibot.SentMessage{}, fmt.Errorf("seed matrix reaction %q: %w", reaction, err)
		}
	}

	return unibot.SentMessage{
		Platform:        unibot.PlatformMatrix,
		RemoteUserID:    address.RemoteUserID,
		ConversationID:  roomID.String(),
		RemoteMessageID: resp.EventID.String(),
	}, nil
}

// reactionTransactionID derives the id of a seeded reaction from its message, so
// a repeated send does not add it twice.
func reactionTransactionID(message, reaction string) string {
	if message == "" {
		return ""
	}
	return fmt.Sprintf("%s-%x", message, reaction)
}

// sendError marks the answers a repeat cannot change: a broken event, or a room
// the bot is not in any more.
func sendError(err error) error {
	var httpErr mautrix.HTTPError
	if errors.As(err, &httpErr) {
		for _, status := range []int{http.StatusBadRequest, http.StatusForbidden, http.StatusNotFound, http.StatusRequestEntityTooLarge} {
			if httpErr.IsStatus(status) {
				return unibot.PermanentError(err)
			}
		}
	}
	return err
}

func (a *Adapter) sendChoice(ctx context.Context, roomID id.RoomID, remoteUserID string, choice *unibot.Choice) (unibot.SentMessage, error) {
	question := choice.Question
	if question == "" {
		question = "Choose an option"
	}
	maxSelections := choice.MaxSelections
	if maxSelections <= 0 {
		maxSelections = 1
	}
	kind := "org.matrix.msc3381.poll.undisclosed"
	if choice.Disclosed {
		kind = "org.matrix.msc3381.poll.disclosed"
	}

	options := make([]event.PollOption, 0, len(choice.Options))
	type mapping struct {
		wireID   string
		optionID string
	}
	mappings := make([]mapping, 0, len(choice.Options))
	for _, option := range choice.Options {
		wireID, err := unibot.RandomToken(12)
		if err != nil {
			return unibot.SentMessage{}, err
		}
		options = append(options, event.PollOption{
			ID:             wireID,
			MSC1767Message: event.MSC1767Message{Text: option.Label},
		})
		mappings = append(mappings, mapping{wireID: wireID, optionID: option.ID})
	}

	content := &event.PollStartEventContent{
		PollStart: event.PollStart{
			Kind:          kind,
			MaxSelections: maxSelections,
			Question:      event.MSC1767Message{Text: question},
			Answers:       options,
		},
	}
	resp, err := a.client.SendMessageEvent(ctx, roomID, event.EventUnstablePollStart, content)
	if err != nil {
		return unibot.SentMessage{}, err
	}
	for _, item := range mappings {
		if err := a.interactions.PutMessageKey(ctx, unibot.PlatformMatrix, roomID.String(), resp.EventID.String(), item.wireID, unibot.Interaction{
			ChoiceID:       choice.ID,
			OptionID:       item.optionID,
			ExpectedUserID: remoteUserID,
			ExpiresAt:      time.Now().Add(unibot.DefaultActionTTL),
		}); err != nil {
			return unibot.SentMessage{}, err
		}
	}
	return unibot.SentMessage{
		Platform:        unibot.PlatformMatrix,
		RemoteUserID:    remoteUserID,
		ConversationID:  roomID.String(),
		RemoteMessageID: resp.EventID.String(),
	}, nil
}

func renderMessage(message unibot.Message) (*event.MessageEventContent, map[string]unibot.Action, error) {
	// Body is the plain fallback Element shows when HTML rendering is
	// unavailable; FormattedBody is the rich variant.
	body := message.Text
	formatted := html.EscapeString(message.Text)
	formatted = strings.ReplaceAll(formatted, "\n", "<br>")
	if message.HTML != "" {
		formatted = htmlLineBreaks(message.HTML)
		if body == "" {
			body = unibot.HTMLToText(message.HTML)
		}
	}
	hasHTML := message.HTML != ""
	reactions := make(map[string]unibot.Action)
	used := make(map[string]struct{})
	fallback := []string{"1️⃣", "2️⃣", "3️⃣", "4️⃣", "5️⃣", "6️⃣", "7️⃣", "8️⃣", "9️⃣", "🔟"}
	fallbackIndex := 0
	var hints []string

	for _, row := range message.Actions {
		for _, action := range row {
			switch action.Kind {
			case unibot.ActionSubmit:
				icon := action.Icon
				if icon == "" {
					if fallbackIndex >= len(fallback) {
						return nil, nil, errors.New("Matrix reaction renderer supports at most 10 iconless actions")
					}
					icon = fallback[fallbackIndex]
					fallbackIndex++
				}
				if _, exists := used[icon]; exists {
					return nil, nil, fmt.Errorf("Matrix actions need unique reaction icons, duplicate %q", icon)
				}
				used[icon] = struct{}{}
				reactions[icon] = action
				hints = append(hints, icon+" — "+action.Label)
			case unibot.ActionURL, unibot.ActionOpenApp:
				prefix := action.Icon
				if prefix == "" {
					prefix = "🔗"
				}
				body += "\n" + prefix + " " + action.Label + ": " + action.URL
				formatted += "<br>" + html.EscapeString(prefix+" ") + `<a href="` + html.EscapeString(action.URL) + `">` + html.EscapeString(action.Label) + `</a>`
			default:
				return nil, nil, fmt.Errorf("unsupported action kind %q", action.Kind)
			}
			hasHTML = true
		}
	}

	if len(hints) > 0 {
		// The seeded reactions are the buttons; say so, or the line reads as
		// the bot reporting a result.
		body += "\n\n" + reactionHint
		formatted += "<br><br><i>" + html.EscapeString(reactionHint) + "</i><ul>"
		for _, hint := range hints {
			body += "\n• " + hint
			formatted += "<li>" + html.EscapeString(hint) + "</li>"
		}
		formatted += "</ul>"
	}

	content := &event.MessageEventContent{MsgType: event.MsgText, Body: body}
	if hasHTML {
		content.Format = event.FormatHTML
		content.FormattedBody = formatted
	}
	return content, reactions, nil
}

// reactionHint introduces the list of reactions that act as buttons.
const reactionHint = "Нажмите реакцию под сообщением:"

// htmlLineBreaks turns the newlines of unibot HTML (Telegram keeps them) into
// <br>: Matrix clients render formatted_body as real HTML and collapse them.
func htmlLineBreaks(value string) string {
	return strings.ReplaceAll(value, "\n", "<br>")
}

// actionTTL is how long a reaction or poll answer stays valid.
func actionTTL(action unibot.Action) time.Duration {
	if action.TTL <= 0 {
		return unibot.DefaultActionTTL
	}
	return action.TTL
}

func (a *Adapter) Edit(ctx context.Context, sent unibot.SentMessage, message unibot.Message) error {
	if message.Choice != nil {
		return errors.New("starter Matrix editor does not edit choice messages; re-send them instead")
	}
	content, err := editContent(sent.RemoteMessageID, message)
	if err != nil {
		return unibot.PermanentError(err)
	}
	_, err = a.client.SendMessageEvent(ctx, id.RoomID(sent.ConversationID), event.EventMessage, content, mautrix.ReqSendEvent{TransactionID: message.TransactionID})
	return sendError(err)
}

// editContent builds the replacement event. Link actions (URL and open_app)
// are rendered into the body and the formatted body, so an edited message
// keeps its deep link; submit actions need seeded reactions and are refused.
func editContent(target string, message unibot.Message) (*event.MessageEventContent, error) {
	body := message.Text
	formatted := html.EscapeString(message.Text)
	formatted = strings.ReplaceAll(formatted, "\n", "<br>")
	if message.HTML != "" {
		formatted = htmlLineBreaks(message.HTML)
		if body == "" {
			body = unibot.HTMLToText(message.HTML)
		}
	}
	hasHTML := message.HTML != ""
	for _, row := range message.Actions {
		for _, action := range row {
			switch action.Kind {
			case unibot.ActionURL, unibot.ActionOpenApp:
				prefix := action.Icon
				if prefix == "" {
					prefix = "🔗"
				}
				body += "\n" + prefix + " " + action.Label + ": " + action.URL
				formatted += "<br>" + html.EscapeString(prefix+" ") + `<a href="` + html.EscapeString(action.URL) + `">` + html.EscapeString(action.Label) + `</a>`
				hasHTML = true
			default:
				return nil, errors.New("starter Matrix editor only edits text and link messages; re-send interactive messages instead")
			}
		}
	}
	content := &event.MessageEventContent{MsgType: event.MsgText, Body: body}
	if hasHTML {
		content.Format = event.FormatHTML
		content.FormattedBody = formatted
	}
	content.SetEdit(id.EventID(target))
	// mautrix cuts a long fallback body at a byte offset, which splits
	// multi-byte characters; encryption then rejects the invalid UTF-8.
	content.Body = strings.ToValidUTF8(content.Body, "")
	return content, nil
}

func (a *Adapter) Delete(ctx context.Context, sent unibot.SentMessage) error {
	_, err := a.client.RedactEvent(ctx, id.RoomID(sent.ConversationID), id.EventID(sent.RemoteMessageID))
	return sendError(err)
}

type WidgetSpec struct {
	ID                string
	Name              string
	URL               string
	Type              string
	WaitForIframeLoad bool
	Data              map[string]any
}

// InstallElementWidget writes Element's widget room-state event. The bot must have
// enough power level in the room. A practical deployment can let the bot create the
// canonical DM room so it has permission to install/update its widget.
func (a *Adapter) InstallElementWidget(ctx context.Context, roomID string, spec WidgetSpec) error {
	if spec.ID == "" || spec.Name == "" || spec.URL == "" {
		return errors.New("widget id, name and url are required")
	}
	if spec.Type == "" {
		spec.Type = "m.custom"
	}

	matrixRoomID := id.RoomID(roomID)
	content := map[string]any{
		"id":                spec.ID,
		"name":              spec.Name,
		"type":              spec.Type,
		"url":               spec.URL,
		"creatorUserId":     a.client.UserID.String(),
		"waitForIframeLoad": spec.WaitForIframeLoad,
		"data":              spec.Data,
	}
	if _, err := a.client.SendStateEvent(
		ctx,
		matrixRoomID,
		event.NewEventType("im.vector.modular.widgets"),
		spec.ID,
		content,
	); err != nil {
		return fmt.Errorf("install Element widget: %w", err)
	}

	// Element stores widget placement separately from the widget definition.
	// Preserve layouts for other widgets in the room instead of overwriting the
	// entire io.element.widgets.layout event.
	layoutType := event.NewEventType("io.element.widgets.layout")
	layout := map[string]any{}
	if err := a.client.StateEvent(ctx, matrixRoomID, layoutType, "", &layout); err != nil && !errors.Is(err, mautrix.MNotFound) {
		return fmt.Errorf("load Element widget layout: %w", err)
	}

	widgets, ok := layout["widgets"].(map[string]any)
	if !ok || widgets == nil {
		widgets = map[string]any{}
		layout["widgets"] = widgets
	}
	widgets[spec.ID] = map[string]any{
		"container": "top",
		"index":     0,
		"width":     100,
		"height":    320,
	}

	if _, err := a.client.SendStateEvent(ctx, matrixRoomID, layoutType, "", layout); err != nil {
		return fmt.Errorf("set Element widget layout: %w", err)
	}
	return nil
}
