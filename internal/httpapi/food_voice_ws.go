package httpapi

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"golang.org/x/net/websocket"

	"github.com/maksimkurb/cublyverse/internal/features/food"
	"github.com/maksimkurb/cublyverse/internal/workspace"
)

// Voice dialog WebSocket (DESIGN section 7): GET
// /workspaces/{id}/food/voice/ws inside the session middleware (cookie or
// Bearer session; a personal access token is refused by the middleware like
// every food path). The browser sends a JSON control message
// ({type:"start"|"stop"|"text"|"accept"|"reject"|"cancel", ...}) or raw
// 16 kHz PCM16 binary frames between start and stop; the server answers
// with AG-UI-subset events (RUN_STARTED, TEXT_MESSAGE_*, TOOL_CALL_*,
// CUSTOM, RUN_FINISHED, RUN_ERROR). One conversation per user, size and
// idle limits, strict same-origin check.

const (
	// voiceWsIdleTimeout closes a socket silent for this long (the
	// conversation itself then idles out after the service TTL).
	voiceWsIdleTimeout = 10 * time.Minute
	// voiceWsMaxFrameBytes caps one incoming frame.
	voiceWsMaxFrameBytes = 256 << 10
	// voiceWsMaxControlBytes caps one JSON control message.
	voiceWsMaxControlBytes = 64 << 10
)

// Heartbeat of a dialog socket. The server pings every voiceWsPingInterval
// with a CUSTOM "ping" event; a client that answers {"type":"pong"} is then
// held to voiceWsDeadAfter of silence, so a socket that died without a close
// (a phone that dropped off the network) frees its dialog within seconds
// instead of waiting for the idle timeout. A client that never answers (an
// older bundle) keeps voiceWsIdleTimeout. Variables so tests can shorten them.
var (
	voiceWsPingInterval = 15 * time.Second
	voiceWsDeadAfter    = 40 * time.Second
)

// voiceWsFrame is one received WebSocket message.
type voiceWsFrame struct {
	binary bool
	data   []byte
}

var voiceWsCodec = websocket.Codec{
	Marshal: func(v any) ([]byte, byte, error) {
		data, _ := v.([]byte)
		return data, websocket.TextFrame, nil
	},
	Unmarshal: func(data []byte, payloadType byte, v any) error {
		frame, _ := v.(*voiceWsFrame)
		if frame == nil {
			return errors.New("voice ws: bad frame target")
		}
		frame.binary = payloadType == websocket.BinaryFrame
		frame.data = append(frame.data[:0], data...)
		return nil
	},
}

// voiceWsControl is one client control message.
type voiceWsControl struct {
	Type       string                `json:"type"`
	Text       string                `json:"text"`
	ProposalID string                `json:"proposal_id"`
	Ops        []food.ProposalOp     `json:"ops"`
	Memories   []food.ProposalMemory `json:"memories"`
}

// foodVoiceWs serves the voice dialog socket. Registered on apiMux like
// foodVoice and excluded from the strict codegen.
func (h *handlers) foodVoiceWs(w http.ResponseWriter, r *http.Request) {
	principal, ok := h.principalID(r.Context())
	if !ok {
		writeError(w, http.StatusUnauthorized, codeUnauthorized, msgLoginRequired)
		return
	}
	if h.deps.Food == nil {
		writeError(w, http.StatusInternalServerError, codeInternal, "Внутренняя ошибка сервера")
		return
	}
	workspaceID := r.PathValue("id")
	q := r.URL.Query()
	var step *int
	if raw := q.Get("step"); raw != "" {
		n, err := strconv.Atoi(raw)
		if err != nil {
			writeError(w, http.StatusBadRequest, codeBadRequest, "Некорректный шаг")
			return
		}
		step = &n
	}
	conversationID, err := h.deps.Food.OpenVoiceDialog(r.Context(), principal, workspaceID, q.Get("screen"), q.Get("week"), q.Get("recipe_id"), step)
	if err != nil {
		var verr *food.VoiceError
		var invalid *food.ValidationError
		switch {
		case errors.Is(err, workspace.ErrNotFound):
			writeError(w, http.StatusNotFound, codeNotFound, msgWorkspaceNotFound)
		case errors.As(err, &verr) && verr.Code == food.VoiceRateLimit:
			writeError(w, http.StatusConflict, codeConflict, "Слишком много голосовых диалогов")
		case errors.As(err, &verr):
			writeError(w, http.StatusServiceUnavailable, codeUnavailable, "Голос не настроен на сервере")
		case errors.As(err, &invalid):
			writeError(w, http.StatusBadRequest, codeBadRequest, invalid.Message)
		default:
			writeError(w, http.StatusInternalServerError, codeInternal, "Внутренняя ошибка сервера")
		}
		return
	}

	handlerRan := false
	server := websocket.Server{
		Handshake: func(cfg *websocket.Config, req *http.Request) error {
			// Strict origin: browsers send Origin on the handshake; it
			// must be present and name our own host.
			origin := req.Header.Get("Origin")
			u, err := url.Parse(origin)
			if origin == "" || err != nil || !strings.EqualFold(u.Host, req.Host) {
				return errors.New("voice ws: foreign origin")
			}
			cfg.Origin = u
			// Echo the first offered subprotocol (the Bearer token of a
			// Mini App rides there; the session middleware already
			// translated it into an Authorization header).
			if len(cfg.Protocol) > 0 {
				cfg.Protocol = cfg.Protocol[:1]
			}
			return nil
		},
		Handler: websocket.Handler(func(conn *websocket.Conn) {
			handlerRan = true
			h.serveFoodVoiceWs(conn, principal, workspaceID, conversationID, r.Context())
		}),
	}
	server.ServeHTTP(w, r)
	// A refused handshake never reaches the handler: free the dialog slot
	// the failed upgrade was holding.
	if !handlerRan {
		h.deps.Food.CloseVoiceDialog(principal, conversationID)
	}
}

// voiceWsWriter serialises event writes from the dialog goroutine and the
// control loop.
type voiceWsWriter struct {
	conn *websocket.Conn
	mu   sync.Mutex
}

func (w *voiceWsWriter) writeEvent(ev food.VoiceDialogEvent) {
	_ = w.send(ev)
}

// send writes one event and reports a failed write (a dead peer).
func (w *voiceWsWriter) send(ev food.VoiceDialogEvent) error {
	raw, err := json.Marshal(voiceDialogEventToWire(ev))
	if err != nil {
		return err
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	return connSend(w.conn, raw)
}

func connSend(conn *websocket.Conn, raw []byte) error {
	_ = conn.SetWriteDeadline(time.Now().Add(30 * time.Second))
	return voiceWsCodec.Send(conn, raw)
}

// voiceDialogEventToWire maps a service event to its AG-UI-subset JSON
// shape (field names follow the AG-UI spec).
func voiceDialogEventToWire(ev food.VoiceDialogEvent) map[string]any {
	out := map[string]any{"type": ev.Type}
	if ev.ThreadID != "" {
		out["threadId"] = ev.ThreadID
	}
	if ev.RunID != "" {
		out["runId"] = ev.RunID
	}
	if ev.MessageID != "" {
		out["messageId"] = ev.MessageID
	}
	switch ev.Type {
	case food.EventTextContent:
		out["delta"] = ev.Delta
	case food.EventToolCallStart:
		out["toolCallId"] = ev.ToolCallID
		out["toolCallName"] = ev.ToolName
	case food.EventToolCallEnd:
		out["toolCallId"] = ev.ToolCallID
	case food.EventCustom:
		out["name"] = ev.Name
		out["value"] = voiceCustomValue(ev)
	case food.EventRunError:
		out["message"] = ev.Message
		if ev.Code != "" {
			out["code"] = ev.Code
		}
	}
	return out
}

func voiceCustomValue(ev food.VoiceDialogEvent) any {
	if ev.Name == food.CustomProposal {
		if p, ok := ev.Value.(food.Proposal); ok {
			return proposalToAPI(p)
		}
	}
	return ev.Value
}

type voiceWsInbound struct {
	frame voiceWsFrame
	ctrl  voiceWsControl
	err   error
}

// serveFoodVoiceWs runs one dialog socket: a reader goroutine feeds
// frames; this loop owns recording/turn state and launches dialog turns
// in goroutines so «cancel» stays readable while the agent works.
func (h *handlers) serveFoodVoiceWs(conn *websocket.Conn, principal, workspaceID, conversationID string, parent context.Context) {
	ctx, cancel := context.WithCancel(parent)
	defer cancel()
	defer h.deps.Food.CloseVoiceDialog(principal, conversationID)
	defer func() { _ = conn.Close() }()
	conn.MaxPayloadBytes = voiceWsMaxFrameBytes
	writer := &voiceWsWriter{conn: conn}
	emit := writer.writeEvent

	// Heartbeat: ping the client; a failed write means the peer is gone.
	var ponged atomic.Bool
	go func() {
		ticker := time.NewTicker(voiceWsPingInterval)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				if err := writer.send(food.VoiceDialogEvent{Type: food.EventCustom, Name: "ping"}); err != nil {
					cancel()
					_ = conn.Close()
					return
				}
			}
		}
	}()

	inbound := make(chan voiceWsInbound, 32)
	go func() {
		defer close(inbound)
		for {
			idle := voiceWsIdleTimeout
			if ponged.Load() {
				idle = voiceWsDeadAfter
			}
			_ = conn.SetReadDeadline(time.Now().Add(idle))
			var frame voiceWsFrame
			if err := voiceWsCodec.Receive(conn, &frame); err != nil {
				inbound <- voiceWsInbound{err: err}
				return
			}
			if !frame.binary && len(frame.data) < 64 && bytes.Contains(frame.data, []byte(`"pong"`)) {
				ponged.Store(true)
				continue
			}
			if !frame.binary && len(frame.data) > voiceWsMaxControlBytes {
				inbound <- voiceWsInbound{err: errors.New("voice ws: control too large")}
				return
			}
			inbound <- voiceWsInbound{frame: frame}
		}
	}()

	var frames chan []byte
	var turnCancel context.CancelFunc
	var turnDone chan struct{}
	launchTurn := func(run func(context.Context) error) {
		turnCtx, stop := context.WithCancel(ctx)
		turnCancel = stop
		done := make(chan struct{})
		turnDone = done
		go func() {
			defer close(done)
			defer stop()
			_ = run(turnCtx)
		}()
	}

	for {
		select {
		case <-func() <-chan struct{} {
			if turnDone == nil {
				return nil
			}
			return turnDone
		}():
			turnDone = nil
			turnCancel = nil
			if frames != nil {
				// The turn ended while audio was still coming (error,
				// cancel): drop the rest of the recording.
				close(frames)
				frames = nil
			}
		case in, ok := <-inbound:
			if !ok || in.err != nil {
				if turnCancel != nil {
					turnCancel()
				}
				return
			}
			if in.frame.binary {
				if frames != nil {
					select {
					case frames <- append([]byte(nil), in.frame.data...):
					default:
						// Slow consumer: drop rather than block the
						// socket; the segmenter resyncs on pauses.
					}
				}
				continue
			}
			var ctrl voiceWsControl
			if err := json.Unmarshal(in.frame.data, &ctrl); err != nil {
				continue
			}
			switch ctrl.Type {
			case "start":
				if frames == nil && turnDone == nil {
					// The turn starts with the recording, not at «stop»:
					// the speech-to-text stream consumes frames as they
					// arrive, so partial transcripts are live.
					audioFrames := make(chan []byte, 256)
					frames = audioFrames
					launchTurn(func(turnCtx context.Context) error {
						return h.deps.Food.VoiceDialogAudio(turnCtx, principal, conversationID, audioFrames, emit)
					})
				}
			case "stop":
				if frames != nil {
					close(frames)
					frames = nil
				}
			case "text":
				if turnDone == nil && strings.TrimSpace(ctrl.Text) != "" {
					text := ctrl.Text
					launchTurn(func(turnCtx context.Context) error {
						return h.deps.Food.VoiceDialogText(turnCtx, principal, conversationID, text, emit)
					})
				}
			case "cancel":
				if turnCancel != nil {
					turnCancel()
				}
			case "accept":
				ctrlCopy := ctrl
				go h.resolveVoiceWsProposal(principal, workspaceID, conversationID, ctrlCopy, emit)
			case "reject":
				ctrlCopy := ctrl
				go h.resolveVoiceWsProposal(principal, workspaceID, conversationID, ctrlCopy, emit)
			default:
				// «hello» and unknown controls are ignored.
			}
		case <-ctx.Done():
			if turnCancel != nil {
				turnCancel()
			}
			return
		}
	}
}

// resolveVoiceWsProposal handles accept/reject controls off the read loop
// and answers with proposal_resolved / proposal_error CUSTOM events.
func (h *handlers) resolveVoiceWsProposal(principal, workspaceID, conversationID string, ctrl voiceWsControl, emit func(food.VoiceDialogEvent)) {
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	if ctrl.ProposalID == "" {
		return
	}
	if ctrl.Type == "reject" {
		proposal, err := h.deps.Food.RejectProposal(ctx, principal, workspaceID, ctrl.ProposalID)
		if err != nil {
			h.emitProposalError(emit, ctrl.ProposalID, err)
			return
		}
		h.deps.Food.NoteVoiceProposalResolution(principal, conversationID, ctrl.ProposalID, proposal.Status)
		emit(food.VoiceDialogEvent{Type: food.EventCustom, Name: food.CustomProposalResolved, Value: map[string]any{
			"proposal_id": ctrl.ProposalID, "status": proposal.Status,
		}})
		return
	}
	ops := ctrl.Ops
	memories := ctrl.Memories
	proposal, err := h.deps.Food.ResolveVoiceProposal(ctx, principal, workspaceID, ctrl.ProposalID, ops, memories)
	if err != nil {
		h.emitProposalError(emit, ctrl.ProposalID, err)
		return
	}
	h.deps.Food.NoteVoiceProposalResolution(principal, conversationID, ctrl.ProposalID, proposal.Status)
	emit(food.VoiceDialogEvent{Type: food.EventCustom, Name: food.CustomProposalResolved, Value: map[string]any{
		"proposal_id": ctrl.ProposalID, "status": proposal.Status,
	}})
}

func (h *handlers) emitProposalError(emit func(food.VoiceDialogEvent), proposalID string, err error) {
	code := "invalid"
	message := "Не удалось обработать предложение."
	var verr *food.VoiceError
	var invalid *food.ValidationError
	switch {
	case errors.As(err, &verr):
		code = verr.Code
	case errors.As(err, &invalid):
		code = "invalid"
		message = invalid.Message
	case errors.Is(err, workspace.ErrNotFound):
		code = "not_found"
		message = "Предложение не найдено."
	}
	emit(food.VoiceDialogEvent{Type: food.EventCustom, Name: food.CustomProposalError, Value: map[string]any{
		"proposal_id": proposalID, "code": code, "message": message,
	}})
}
