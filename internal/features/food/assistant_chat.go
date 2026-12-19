package food

// Text chat of the shared assistant over AG-UI (POST /assistant/chat). The
// browser keeps one thread id per chat; the server maps it to the same
// in-memory conversation the LiveKit voice dialog uses, so text and voice
// share one history and one set of tools.

import (
	"context"
	"errors"
	"regexp"
	"strings"

	"github.com/maksimkurb/cublyverse/internal/features/food/agent"
)

// clientToolAck is the tool result the model sees for a frontend tool.
const clientToolAck = `{"ok":true,"shown":true}`

// maxClientTools bounds the frontend tools one turn may declare.
const maxClientTools = 8

var chatThreadID = regexp.MustCompile(`^[A-Za-z0-9_-]{8,64}$`)

// AssistantChatInput is one text turn of the shared assistant.
type AssistantChatInput struct {
	ThreadID    string
	Screen      string
	WorkspaceID string
	Week        string
	Timezone    string
	Text        string
	// History holds earlier user/assistant text of the thread, used to
	// seed a conversation the server no longer has (restart, expiry).
	History []agent.Message
	// ClientTools are the frontend tools the browser declared.
	ClientTools []agent.Tool
}

func (c *voiceConversation) setClientTools(tools []agent.Tool) {
	c.clientToolsMu.Lock()
	defer c.clientToolsMu.Unlock()
	c.clientTools = tools
}

func (c *voiceConversation) clientToolList() []agent.Tool {
	c.clientToolsMu.Lock()
	defer c.clientToolsMu.Unlock()
	return c.clientTools
}

func (c *voiceConversation) isClientTool(name string) bool {
	c.clientToolsMu.Lock()
	defer c.clientToolsMu.Unlock()
	for _, t := range c.clientTools {
		if t.Name == name {
			return true
		}
	}
	return false
}

// withClientTools appends the frontend tools whose names do not clash with a
// server tool (a server tool always wins).
func withClientTools(tools, client []agent.Tool) []agent.Tool {
	if len(client) == 0 {
		return tools
	}
	taken := make(map[string]bool, len(tools))
	for _, t := range tools {
		taken[t.Name] = true
	}
	out := append([]agent.Tool(nil), tools...)
	for _, t := range client {
		if !taken[t.Name] {
			out = append(out, t)
		}
	}
	return out
}

// AssistantChatTurn runs one text turn of the thread and streams the events.
// A thread the server does not know yet opens a new conversation under the
// client's thread id; a known one is retargeted when the user moved to
// another screen or workspace.
func (s *Service) AssistantChatTurn(ctx context.Context, userID string, in AssistantChatInput, emit func(VoiceDialogEvent)) error {
	in.ThreadID = strings.TrimSpace(in.ThreadID)
	if !chatThreadID.MatchString(in.ThreadID) {
		return invalid("Некорректный идентификатор чата.")
	}
	conv, err := s.chatConversation(ctx, userID, in)
	if err != nil {
		return err
	}
	tools := make([]agent.Tool, 0, len(in.ClientTools))
	for _, t := range in.ClientTools {
		if strings.TrimSpace(t.Name) == "" || len(tools) >= maxClientTools {
			continue
		}
		tools = append(tools, t)
	}
	conv.setClientTools(tools)
	return s.VoiceDialogText(ctx, userID, conv.id, in.Text, emit)
}

// chatConversation returns the conversation of a chat thread, opening or
// retargeting it as needed.
func (s *Service) chatConversation(ctx context.Context, userID string, in AssistantChatInput) (*voiceConversation, error) {
	store := s.dialogStore()
	s.voiceDialogsMu.Lock()
	existing, ok := store[in.ThreadID]
	s.voiceDialogsMu.Unlock()
	if ok && existing.userID != userID {
		// Someone else's id: it looks unknown, and is never reused.
		return nil, invalid("Некорректный идентификатор чата.")
	}
	if ok && existing.screen == in.Screen && existing.workspace == in.WorkspaceID {
		return existing, nil
	}
	conv, err := s.openVoiceDialogContext(ctx, userID, in.WorkspaceID, in.Screen, in.Week, "", nil, in.Timezone)
	if err != nil {
		return nil, err
	}
	s.voiceDialogsMu.Lock()
	defer s.voiceDialogsMu.Unlock()
	delete(store, conv.id)
	conv.id = in.ThreadID
	switch {
	case ok:
		conv.messages = existing.messages
	default:
		for _, m := range in.History {
			conv.messages = append(conv.messages, m)
		}
	}
	store[conv.id] = conv
	return conv, nil
}

// TranscribeDictation recognises one recorded utterance for the chat
// composer (dictation): the text is put into the input box and sent by the
// browser as an ordinary chat message. It runs no model, so it takes no
// voice gate.
func (s *Service) TranscribeDictation(ctx context.Context, audio []byte, mime string) (string, error) {
	if s.voiceSTT == nil || !s.voiceSTT.Configured() {
		return "", voiceErr(VoiceDisabled)
	}
	got, err := s.voiceSTT.Transcribe(ctx, audio, mime)
	if err != nil {
		if errors.Is(err, agent.ErrAudioTooLong) {
			return "", voiceErr(VoiceTooLong)
		}
		return "", voiceErr(VoiceSTTFailed)
	}
	return strings.TrimSpace(got), nil
}
