package food

// Streaming voice (owner refinement, DESIGN §7): PCM frames are pumped to
// the STT while recognition partials stream back, then the agent answer
// streams reply deltas; the validated result is the same proposal the
// one-shot flow stores. Nothing is written before validation passes.
//
// Degradation: an STT that emits no partials yields only the transcript
// event; a chat endpoint without SSE falls back to the one-shot Complete
// (single done, no deltas or one extracted delta); an STT without a
// streaming client buffers the frames and transcribes in one shot.

import (
	"context"
	"errors"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/maksimkurb/cublyverse/internal/features/food/agent"
)

// ErrVoiceTooLong is the cancellation cause the HTTP layer uses when the
// streamed audio exceeds VoiceMaxAudioBytes; the service maps it to the
// too_long voice error.
var ErrVoiceTooLong = errors.New("food voice: audio too long")

// VoiceStreamInput is one streaming voice request: raw PCM16LE mono
// 16000 Hz frames until the channel closes, plus the screen context.
type VoiceStreamInput struct {
	Frames   <-chan []byte
	Screen   string
	Week     string
	RecipeID string
	Step     *int
}

// VoiceStreamEvent is one live update of VoiceStream: a recognition
// partial, the final transcript, an agent reasoning fragment, a tool-call
// preview (Name + accumulated args in Text), or an agent reply fragment.
type VoiceStreamEvent struct {
	Kind string // "partial" | "transcript" | "reasoning" | "tool" | "reply_delta"
	Text string
	Name string // tool name for Kind "tool"
}

// streamTranscriber is the streaming STT surface; *agent.STT implements it.
type streamTranscriber interface {
	TranscribeStream(ctx context.Context, format agent.AudioFormat, frames <-chan []byte, events chan<- agent.TranscriptEvent) error
}

// streamChat is the streaming chat surface; *agent.Chat implements it.
type streamChat interface {
	StreamComplete(ctx context.Context, r agent.ChatRequest) (<-chan agent.StreamDelta, error)
}

// VoiceStream handles one streaming voice request. emit receives partials,
// the final transcript and reply deltas as they arrive; the returned
// outcome is authoritative (the handler emits it as the done event).
func (s *Service) VoiceStream(ctx context.Context, userID, workspaceID string, in VoiceStreamInput, emit func(VoiceStreamEvent)) (VoiceOutcome, error) {
	if emit == nil {
		emit = func(VoiceStreamEvent) {}
	}
	screen := strings.TrimSpace(in.Screen)
	if screen == "" {
		screen = VoiceScreenHome
	}
	switch screen {
	case VoiceScreenHome, VoiceScreenWeek, VoiceScreenShop, VoiceScreenCook, VoiceScreenCatalog:
	default:
		return VoiceOutcome{}, invalid("Неизвестный экран «%s».", in.Screen)
	}
	if in.Frames == nil {
		return VoiceOutcome{}, invalid("Нет аудио.")
	}
	week := strings.TrimSpace(in.Week)
	if week != "" {
		monday, err := parsePlanDay(week)
		if err != nil {
			return VoiceOutcome{}, err
		}
		if monday.Weekday() != time.Monday {
			return VoiceOutcome{}, invalid("Неделя должна начинаться с понедельника.")
		}
	}
	if _, err := s.Space(ctx, userID, workspaceID); err != nil {
		return VoiceOutcome{}, err
	}
	if s.voiceSTT == nil || s.voiceChat == nil || !s.voiceSTT.Configured() || !s.voiceChat.Configured() {
		return VoiceOutcome{}, voiceErr(VoiceDisabled)
	}
	if week == "" {
		def, err := s.DefaultWeek(ctx, userID, workspaceID)
		if err != nil {
			return VoiceOutcome{}, err
		}
		week = def
	}
	release, err := s.voiceGate(ctx, userID, workspaceID)
	if err != nil {
		return VoiceOutcome{}, err
	}
	defer release()

	transcript, err := s.streamTranscript(ctx, in.Frames, emit)
	if err != nil {
		return VoiceOutcome{}, err
	}

	snapshot, err := s.voiceSnapshot(ctx, userID, workspaceID, screen, week, in.RecipeID)
	if err != nil {
		return VoiceOutcome{}, err
	}
	answer, err := s.streamAgentAnswer(ctx, snapshot, transcript, emit)
	if err != nil {
		return VoiceOutcome{}, err
	}
	return s.storeVoiceProposal(ctx, userID, workspaceID, screen, transcript, answer)
}

// streamTranscript pumps the frames through the streaming STT (or buffers
// them for a one-shot client) and forwards partials. The 2 MB cap is
// enforced by the HTTP pump cancelling the context with ErrVoiceTooLong;
// the buffer fallback enforces it here too.
func (s *Service) streamTranscript(ctx context.Context, frames <-chan []byte, emit func(VoiceStreamEvent)) (string, error) {
	format := agent.AudioFormat{Rate: 16000, Width: 2, Channels: 1}
	if stt, ok := s.voiceSTT.(streamTranscriber); ok {
		events := make(chan agent.TranscriptEvent, 8)
		done := make(chan error, 1)
		go func() { done <- stt.TranscribeStream(ctx, format, frames, events) }()
		var final string
		collect := func(ev agent.TranscriptEvent) {
			if ev.Final {
				final = ev.Text
				emit(VoiceStreamEvent{Kind: "transcript", Text: strings.TrimSpace(ev.Text)})
			} else if ev.Text != "" {
				emit(VoiceStreamEvent{Kind: "partial", Text: ev.Text})
			}
		}
		for {
			select {
			case ev, open := <-events:
				if !open {
					events = nil
					continue
				}
				collect(ev)
			case err := <-done:
				if err != nil {
					if errors.Is(context.Cause(ctx), ErrVoiceTooLong) {
						return "", voiceErr(VoiceTooLong)
					}
					return "", voiceErr(VoiceSTTFailed)
				}
				// The final event may still sit in the buffer when the
				// stream ends: drain before deciding.
				for {
					select {
					case ev, open := <-events:
						if !open {
							events = nil
						} else {
							collect(ev)
							continue
						}
					default:
					}
					break
				}
				if strings.TrimSpace(final) == "" {
					return "", voiceErr(VoiceSTTFailed)
				}
				return strings.TrimSpace(final), nil
			}
		}
	}
	var audio []byte
	for frame := range frames {
		audio = append(audio, frame...)
		if len(audio) > VoiceMaxAudioBytes {
			return "", voiceErr(VoiceTooLong)
		}
	}
	if len(audio) == 0 {
		return "", voiceErr(VoiceSTTFailed)
	}
	text, err := s.voiceSTT.Transcribe(ctx, audio, "audio/wav")
	if err != nil || strings.TrimSpace(text) == "" {
		return "", voiceErr(VoiceSTTFailed)
	}
	text = strings.TrimSpace(text)
	emit(VoiceStreamEvent{Kind: "transcript", Text: text})
	return text, nil
}

// streamAgentAnswer runs the voice agent, streaming reply deltas when the
// chat endpoint supports SSE and falling back to the one-shot Complete
// when it does not (no deltas, or one extracted from the full answer).
func (s *Service) streamAgentAnswer(ctx context.Context, snapshot, transcript string, emit func(VoiceStreamEvent)) (agent.ChatResponse, error) {
	req := agent.ChatRequest{
		Messages: []agent.Message{
			{Role: "system", Content: voiceSystemPrompt},
			{Role: "user", Content: "Просьба: " + transcript + "\n\nКонтекст:\n" + snapshot},
		},
		JSONMode: true,
	}
	if chat, ok := s.voiceChat.(streamChat); ok {
		deltas, err := chat.StreamComplete(ctx, req)
		if err == nil {
			var accumulated strings.Builder
			emitted := 0
			toolArgs := map[int]string{}
			toolNames := map[int]string{}
			for delta := range deltas {
				if delta.Reasoning != "" {
					emit(VoiceStreamEvent{Kind: "reasoning", Text: delta.Reasoning})
				}
				if delta.ToolName != "" || delta.ToolArgsDelta != "" {
					if delta.ToolName != "" {
						toolNames[delta.ToolIndex] = delta.ToolName
					}
					toolArgs[delta.ToolIndex] += delta.ToolArgsDelta
					emit(VoiceStreamEvent{Kind: "tool", Name: toolNames[delta.ToolIndex], Text: toolArgs[delta.ToolIndex]})
				}
				if delta.Content == "" {
					continue
				}
				accumulated.WriteString(delta.Content)
				if text, next := replyDeltaSuffix(accumulated.String(), emitted); text != "" {
					emitted = next
					emit(VoiceStreamEvent{Kind: "reply_delta", Text: text})
				}
			}
			if accumulated.Len() > 0 {
				return agent.ChatResponse{Content: accumulated.String()}, nil
			}
			// An empty stream is a failed call, not garbage: fall through
			// to the one-shot answer.
		}
	}
	resp, err := s.voiceChat.Complete(ctx, req)
	if err != nil {
		return agent.ChatResponse{}, voiceErr(VoiceAgentFail)
	}
	if text, _ := replyDeltaSuffix(resp.Content, 0); text != "" {
		emit(VoiceStreamEvent{Kind: "reply_delta", Text: text})
	}
	return resp, nil
}

// replyDeltaSuffix extracts the not-yet-emitted suffix of the JSON "reply"
// string value from a partially accumulated agent answer. Best-effort by
// design: any shape it cannot read yields no delta (the done event carries
// the authoritative reply). emitted is a byte length into the unescaped
// reply.
func replyDeltaSuffix(accumulated string, emitted int) (string, int) {
	i := strings.Index(accumulated, `"reply"`)
	if i < 0 {
		return "", emitted
	}
	rest := accumulated[i+len(`"reply"`):]
	colon := strings.Index(rest, ":")
	if colon < 0 {
		return "", emitted
	}
	rest = rest[colon+1:]
	rest = strings.TrimLeft(rest, " \t\r\n")
	if !strings.HasPrefix(rest, `"`) {
		return "", emitted
	}
	raw := rest[1:]
	end := scanJSONStringEnd(raw)
	full := unescapeJSONPartial(raw[:end])
	if len(full) <= emitted {
		return "", emitted
	}
	return full[emitted:], len(full)
}

// scanJSONStringEnd returns the index of the closing quote of a JSON string
// body (raw is the content after the opening quote), or len(raw) when the
// string has not closed yet.
func scanJSONStringEnd(raw string) int {
	for i := 0; i < len(raw); i++ {
		switch raw[i] {
		case '\\':
			i++
		case '"':
			return i
		}
	}
	return len(raw)
}

// unescapeJSONPartial unescapes a possibly truncated JSON string body: a
// trailing incomplete escape is dropped.
func unescapeJSONPartial(raw string) string {
	var b strings.Builder
	b.Grow(len(raw))
	for i := 0; i < len(raw); {
		c := raw[i]
		if c != '\\' {
			b.WriteByte(c)
			i++
			continue
		}
		if i+1 >= len(raw) {
			break
		}
		switch raw[i+1] {
		case '"', '\\', '/':
			b.WriteByte(raw[i+1])
			i += 2
		case 'n':
			b.WriteByte('\n')
			i += 2
		case 't':
			b.WriteByte('\t')
			i += 2
		case 'r':
			b.WriteByte('\r')
			i += 2
		case 'b':
			b.WriteByte('\b')
			i += 2
		case 'f':
			b.WriteByte('\f')
			i += 2
		case 'u':
			if i+6 > len(raw) {
				return b.String()
			}
			var v int
			ok := true
			for _, h := range raw[i+2 : i+6] {
				v *= 16
				switch {
				case h >= '0' && h <= '9':
					v += int(h - '0')
				case h >= 'a' && h <= 'f':
					v += int(h-'a') + 10
				case h >= 'A' && h <= 'F':
					v += int(h-'A') + 10
				default:
					ok = false
				}
			}
			if !ok {
				return b.String()
			}
			var tmp [utf8.UTFMax]byte
			n := utf8.EncodeRune(tmp[:], rune(v))
			b.Write(tmp[:n])
			i += 6
		default:
			i++
		}
	}
	return b.String()
}
