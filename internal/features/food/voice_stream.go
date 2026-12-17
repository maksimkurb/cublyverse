package food

// Streaming voice v2 (owner refinement, DESIGN §7): the PCM stream is
// split by silence into utterances (voice_segment.go), each utterance runs
// over its own STT connection and yields a cumulative partial, then the
// agent answer streams reply deltas; the validated result is the same
// proposal the one-shot flow stores. Nothing is written before validation
// passes. There is no duration limit for the speaker: the only bounds are
// the 900 s overall safety timeout of the HTTP handler and the matching
// audio cap below. Per-segment inference (after audio-stop) is bounded by
// that segment's Wyoming connection idle deadline (≥60 s); with the
// forced 8 s speech cap (voice_segment.go) a segment's inference is
// seconds, so the idle floor is a slow-engine safety bound, not a budget
// a normal segment can exhaust.
//
// Degradation: an STT without a streaming client segments the buffered
// stream and transcribes segment by segment; a chat endpoint without SSE
// falls back to the one-shot Complete (single done, no deltas or one
// extracted delta).

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"log/slog"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/maksimkurb/cublyverse/internal/features/food/agent"
)

// ErrVoiceTooLong is the cancellation cause the HTTP layer uses when the
// streamed audio exceeds VoiceStreamMaxAudioBytes; the service maps it to
// the too_long voice error.
var ErrVoiceTooLong = errors.New("food voice: audio too long")

// VoiceStreamMaxAudioBytes caps one streamed request at the 900 s hard
// safety bound (PCM16 mono 16 kHz = 32000 bytes/s), aligned with the HTTP
// handler's overall stream timeout. It is a safety cap, not a speaking
// limit: normal requests end by pause (client auto-stop) or the stop
// button long before it.
const VoiceStreamMaxAudioBytes = 900 * 16000 * 2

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

// utteranceTranscriber is the one-shot-per-utterance STT surface used by the
// buffered fallback for clients without streaming; *agent.STT implements it.
type utteranceTranscriber interface {
	TranscribeUtterance(ctx context.Context, format agent.AudioFormat, pcm []byte) (string, error)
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
	case VoiceScreenHome, VoiceScreenWeek, VoiceScreenShop, VoiceScreenCook, VoiceScreenCatalog, VoiceScreenChat:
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
	answer, err := s.streamAgentAnswer(ctx, snapshot, transcript, nil, "", emit)
	if err != nil {
		return VoiceOutcome{}, err
	}
	outcome, reason, err := s.storeVoiceProposalReason(ctx, userID, workspaceID, screen, transcript, answer)
	if reason == "" {
		return outcome, err
	}
	// One correction round: clear the streamed answer in the client and
	// resend the rejected answer with the validation reason.
	emit(VoiceStreamEvent{Kind: "retry"})
	corrected, cerr := s.streamAgentAnswer(ctx, snapshot, transcript, &answer, reason, emit)
	if cerr != nil {
		return outcome, err
	}
	out, _, verr := s.storeVoiceProposalReason(ctx, userID, workspaceID, screen, transcript, corrected)
	if verr == nil {
		return out, nil
	}
	if errors.Is(verr, voiceErr(VoiceRateLimit)) {
		return VoiceOutcome{}, verr
	}
	return outcome, err
}

// streamTranscript recognises the streamed audio by silence segmentation
// (streaming voice v2, DESIGN §7): the cluster STT emits nothing until
// audio-stop, so the PCM stream is split into utterances by energy VAD and
// each utterance runs over its own STT connection, forwarded live from the
// moment the segment qualifies (300 ms of speech). After every segment a
// cumulative partial is emitted; upload EOF finalises the trailing segment
// and yields the full transcript. The 900 s / VoiceStreamMaxAudioBytes cap
// is enforced by the HTTP pump cancelling the context with ErrVoiceTooLong
// and re-checked here.
func (s *Service) streamTranscript(ctx context.Context, frames <-chan []byte, emit func(VoiceStreamEvent)) (string, error) {
	format := agent.AudioFormat{Rate: 16000, Width: 2, Channels: 1}
	if stt, ok := s.voiceSTT.(streamTranscriber); ok {
		return s.segmentedStreamTranscript(ctx, stt, format, frames, emit)
	}
	return s.bufferedStreamTranscript(ctx, format, frames, emit)
}

// streamTranscriptError maps a segmentation failure to a voice error: the
// too-long cancellation keeps its code, anything else is an STT failure.
func streamTranscriptError(ctx context.Context, err error) error {
	if errors.Is(context.Cause(ctx), ErrVoiceTooLong) {
		return voiceErr(VoiceTooLong)
	}
	var verr *VoiceError
	if errors.As(err, &verr) {
		return verr
	}
	return voiceErr(VoiceSTTFailed)
}

// eachVoiceFrame slices the incoming chunks into 100 ms frames and calls fn
// per frame; a trailing partial frame at EOF is delivered as the last short
// frame, then fn(nil) signals EOF (the flush hook).
func eachVoiceFrame(ctx context.Context, frames <-chan []byte, fn func(frame []byte) error) error {
	var carry []byte
	for {
		select {
		case frame, ok := <-frames:
			if !ok {
				if len(carry) > 0 {
					if err := fn(append([]byte(nil), carry...)); err != nil {
						return err
					}
				}
				return fn(nil)
			}
			carry = append(carry, frame...)
			for len(carry) >= VoiceFrameBytes {
				frame := append([]byte(nil), carry[:VoiceFrameBytes]...)
				rest := append([]byte(nil), carry[VoiceFrameBytes:]...)
				carry = rest
				if err := fn(frame); err != nil {
					return err
				}
				if ctx.Err() != nil {
					return ctx.Err()
				}
			}
		case <-ctx.Done():
			return ctx.Err()
		}
	}
}

// joinVoiceParts joins recognised segment texts into the cumulative
// transcript (single spaces, empty segments skipped).
func joinVoiceParts(parts []string) string {
	var kept []string
	for _, part := range parts {
		if text := strings.TrimSpace(part); text != "" {
			kept = append(kept, text)
		}
	}
	return strings.Join(kept, " ")
}

// segmentedStreamTranscript is the live path: one TranscribeStream per
// qualified utterance, frames forwarded as they arrive, the final
// transcript collected per segment, cumulative partials emitted after each
// segment (and on intra-segment transcript-chunk events of engines that
// emit them).
func (s *Service) segmentedStreamTranscript(ctx context.Context, stt streamTranscriber, format agent.AudioFormat, frames <-chan []byte, emit func(VoiceStreamEvent)) (string, error) {
	type segResult struct {
		final, chunk string
		chunkEmitted bool
		err          error
	}
	seg := NewSegmenter()
	var parts []string
	var pending [][]byte // pre-qualification frames of the current segment
	inSegment := false
	var total int64
	var transcript string
	// Diagnostics for the log (counts only, never the texts): how much
	// audio arrived, over how long, and what the segmenter made of it.
	started := time.Now()
	var firstFrame time.Time
	var maxRMS float64
	segments, partials := 0, 0

	var segFrames chan []byte
	var segResultCh chan segResult
	var segCancel context.CancelFunc

	openSegment := func() {
		segFrames = make(chan []byte, 64)
		events := make(chan agent.TranscriptEvent, 8)
		result := make(chan segResult, 1)
		segResultCh = result
		prev := joinVoiceParts(parts)
		segCtx, cancel := context.WithCancel(ctx)
		segCancel = cancel
		done := make(chan error, 1)
		// Capture the channel locally: the outer variable is cleared by
		// finishSegment on the feeding goroutine.
		framesCh := segFrames
		go func() { done <- stt.TranscribeStream(segCtx, format, framesCh, events) }()
		go func() {
			var res segResult
			for ev := range events {
				if ev.Final {
					res.final = ev.Text
				} else if strings.TrimSpace(ev.Text) != "" {
					res.chunk = ev.Text
					res.chunkEmitted = true
					text := strings.TrimSpace(ev.Text)
					if prev != "" {
						text = prev + " " + text
					}
					partials++
					emit(VoiceStreamEvent{Kind: "partial", Text: text})
				}
			}
			res.err = <-done
			result <- res
			cancel()
		}()
	}

	sendFrame := func(frame []byte) error {
		select {
		case segFrames <- append([]byte(nil), frame...):
			return nil
		case <-ctx.Done():
			return ctx.Err()
		}
	}

	// finishSegment closes the current segment's frame channel (audio-stop)
	// and waits for its transcript. At hangover it emits the cumulative
	// partial; at EOF the caller emits the transcript event.
	finishSegment := func(atHangover bool) error {
		close(segFrames)
		segFrames = nil
		res := <-segResultCh
		segResultCh = nil
		if segCancel != nil {
			segCancel()
			segCancel = nil
		}
		if res.err != nil {
			return res.err
		}
		text := strings.TrimSpace(res.final)
		if text == "" {
			text = strings.TrimSpace(res.chunk)
		}
		if text == "" {
			return nil
		}
		parts = append(parts, text)
		segments++
		if atHangover && !res.chunkEmitted {
			partials++
			emit(VoiceStreamEvent{Kind: "partial", Text: joinVoiceParts(parts)})
		}
		return nil
	}

	err := eachVoiceFrame(ctx, frames, func(frame []byte) error {
		if frame == nil { // upload EOF: finalise the trailing segment
			seg.Flush()
			if segFrames != nil {
				if err := finishSegment(false); err != nil {
					return err
				}
			}
			transcript = joinVoiceParts(parts)
			if transcript == "" {
				return voiceErr(VoiceSTTFailed)
			}
			emit(VoiceStreamEvent{Kind: "transcript", Text: transcript})
			return nil
		}
		total += int64(len(frame))
		if firstFrame.IsZero() {
			firstFrame = time.Now()
		}
		if rms := FrameRMS(frame); rms > maxRMS {
			maxRMS = rms
		}
		if total > VoiceStreamMaxAudioBytes {
			return voiceErr(VoiceTooLong)
		}
		action := seg.Feed(frame)
		if action.Started {
			inSegment = true
			pending = nil
		}
		if !inSegment {
			return nil
		}
		if segFrames == nil {
			pending = append(pending, frame)
			if action.Qualified {
				openSegment()
				for _, buffered := range pending {
					if err := sendFrame(buffered); err != nil {
						return err
					}
				}
				pending = nil
			}
		} else if err := sendFrame(frame); err != nil {
			return err
		}
		if action.Ended != nil {
			if err := finishSegment(true); err != nil {
				return err
			}
			inSegment = false
			pending = nil
		}
		if action.Discarded {
			inSegment = false
			pending = nil
		}
		return nil
	})
	upload := time.Duration(0)
	if !firstFrame.IsZero() {
		upload = time.Since(firstFrame)
	}
	slog.InfoContext(ctx, "food voice stream",
		slog.Float64("audio_s", float64(total)/32000),
		slog.Duration("upload", upload),
		slog.Int("segments", segments),
		slog.Int("partials", partials),
		slog.Float64("max_rms", maxRMS),
		slog.Int("transcript_chars", len([]rune(transcript))),
		slog.Duration("transcribe_total", time.Since(started)))
	if err != nil {
		if segCancel != nil {
			segCancel()
		}
		// Best-effort decode of the too-long cause.
		if errors.Is(context.Cause(ctx), ErrVoiceTooLong) {
			return "", voiceErr(VoiceTooLong)
		}
		var verr *VoiceError
		if errors.As(err, &verr) {
			return "", verr
		}
		return "", streamTranscriptError(ctx, err)
	}
	return transcript, nil
}

// bufferedStreamTranscript is the fallback for an STT without a streaming
// client: the stream is segmented by the same VAD, then each utterance is
// recognised in one shot (TranscribeUtterance when available, else the
// one-shot Transcribe of a WAV-wrapped segment). Cumulative partials are
// emitted after each segment exactly like the live path.
func (s *Service) bufferedStreamTranscript(ctx context.Context, format agent.AudioFormat, frames <-chan []byte, emit func(VoiceStreamEvent)) (string, error) {
	seg := NewSegmenter()
	var allFrames [][]byte
	var segments []VoiceSegment
	var total int64
	err := eachVoiceFrame(ctx, frames, func(frame []byte) error {
		if frame == nil {
			if ended := seg.Flush(); ended != nil {
				segments = append(segments, *ended)
			}
			return nil
		}
		total += int64(len(frame))
		if total > VoiceStreamMaxAudioBytes {
			return voiceErr(VoiceTooLong)
		}
		allFrames = append(allFrames, frame)
		if action := seg.Feed(frame); action.Ended != nil {
			segments = append(segments, *action.Ended)
		}
		return nil
	})
	if err != nil {
		return "", streamTranscriptError(ctx, err)
	}
	if len(segments) == 0 {
		return "", voiceErr(VoiceSTTFailed)
	}
	var parts []string
	for _, segment := range segments {
		var pcm []byte
		for _, frame := range allFrames[segment.StartFrame:segment.EndFrame] {
			pcm = append(pcm, frame...)
		}
		text, err := s.transcribeSegment(ctx, format, pcm)
		if err != nil {
			return "", streamTranscriptError(ctx, err)
		}
		if strings.TrimSpace(text) == "" {
			continue
		}
		parts = append(parts, text)
		emit(VoiceStreamEvent{Kind: "partial", Text: joinVoiceParts(parts)})
	}
	transcript := joinVoiceParts(parts)
	if transcript == "" {
		return "", voiceErr(VoiceSTTFailed)
	}
	emit(VoiceStreamEvent{Kind: "transcript", Text: transcript})
	return transcript, nil
}

// transcribeSegment recognises one utterance on the buffered path.
func (s *Service) transcribeSegment(ctx context.Context, format agent.AudioFormat, pcm []byte) (string, error) {
	if utt, ok := s.voiceSTT.(utteranceTranscriber); ok {
		return utt.TranscribeUtterance(ctx, format, pcm)
	}
	return s.voiceSTT.Transcribe(ctx, encodeSegmentWAV(format, pcm), "audio/wav")
}

// encodeSegmentWAV wraps raw PCM16LE in a minimal WAV container (the
// buffered fallback's one-shot Transcribe expects a container or a raw
// stream its client understands; WAV is understood by both clients).
func encodeSegmentWAV(format agent.AudioFormat, pcm []byte) []byte {
	if format.Rate <= 0 {
		format = agent.AudioFormat{Rate: 16000, Width: 2, Channels: 1}
	}
	block := format.Width * format.Channels
	var buf bytes.Buffer
	buf.WriteString("RIFF")
	_ = binary.Write(&buf, binary.LittleEndian, uint32(36+len(pcm)))
	buf.WriteString("WAVEfmt ")
	_ = binary.Write(&buf, binary.LittleEndian, uint32(16))
	_ = binary.Write(&buf, binary.LittleEndian, uint16(1))
	_ = binary.Write(&buf, binary.LittleEndian, uint16(format.Channels))
	_ = binary.Write(&buf, binary.LittleEndian, uint32(format.Rate))
	_ = binary.Write(&buf, binary.LittleEndian, uint32(format.Rate*block))
	_ = binary.Write(&buf, binary.LittleEndian, uint16(block))
	_ = binary.Write(&buf, binary.LittleEndian, uint16(format.Width*8))
	buf.WriteString("data")
	_ = binary.Write(&buf, binary.LittleEndian, uint32(len(pcm)))
	buf.Write(pcm)
	return buf.Bytes()
}

// streamAgentAnswer runs the voice agent, streaming reply deltas when the
// chat endpoint supports SSE and falling back to the one-shot Complete
// when it does not (no deltas, or one extracted from the full answer).
func (s *Service) streamAgentAnswer(ctx context.Context, snapshot, transcript string, prev *agent.ChatResponse, reason string, emit func(VoiceStreamEvent)) (agent.ChatResponse, error) {
	req := voiceAgentRequest(transcript, snapshot, prev, reason)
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
