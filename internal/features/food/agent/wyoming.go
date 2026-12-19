package agent

import (
	"bufio"
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"strings"
	"time"
)

// Wyoming protocol (version 1.8) speech-to-text client: the cluster STT
// (wyoming-gigaam) speaks neither HTTP nor OpenAI, it speaks framed events
// over one TCP connection. One event on the wire is a JSON line
// {"type": ..., "version": ..., "data": {...}, "data_length": N,
// "payload_length": M} followed by the data bytes and the payload bytes.
// The canonical Wyoming reader takes data from the data bytes; ours also
// honours an inline "data" object and merges, so both server variants
// (inline-only and bytes-only) decode.
//
// Request flow: audio-start {rate,width,channels,timestamp}, one
// audio-chunk per PCM frame (data = format, payload = PCM), audio-stop {}.
// The server answers transcript-chunk partials, a final transcript and
// transcript-stop; an error event aborts. Audio is never logged.

const wyomingVersion = "1.8.0"

// wyomingChunkBytes caps one audio-chunk payload.
const wyomingChunkBytes = 16 << 10

// AudioFormat is the PCM shape of one utterance.
type AudioFormat struct {
	Rate     int
	Width    int
	Channels int
}

// TranscriptEvent is one recognition update of TranscribeStream: a partial
// (Final=false, a transcript-chunk) or the final transcript (Final=true).
type TranscriptEvent struct {
	Text  string
	Final bool
}

// wyomingTranscribe recognises audio in one shot over the streaming client.
// The context timeout is the configured one-shot budget (cfg.Timeout,
// default 120 s): a clip longer than that degrades to a deadline error,
// which the caller surfaces as an stt_failed voice error. Streaming does
// not use this cap — see streamIdleTimeout.
func (c *STT) wyomingTranscribe(ctx context.Context, audio []byte, mimeType string) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, c.b.cfg.Timeout)
	defer cancel()
	format, pcm, err := wyomingPCM(ctx, audio, mimeType)
	if err != nil {
		return "", err
	}
	return c.transcribeUtteranceStream(ctx, format, pcm)
}

// transcribeUtteranceStream runs one utterance over a fresh Wyoming
// connection through TranscribeStream and collects the final transcript
// (falling back to the accumulated transcript-chunks). The caller's
// context bounds the whole utterance.
func (c *STT) transcribeUtteranceStream(ctx context.Context, format AudioFormat, pcm []byte) (string, error) {
	frames := make(chan []byte, 4)
	go func() {
		defer close(frames)
		for len(pcm) > 0 {
			n := min(len(pcm), wyomingChunkBytes)
			frames <- pcm[:n]
			pcm = pcm[n:]
		}
	}()
	events := make(chan TranscriptEvent, 8)
	done := make(chan error, 1)
	go func() { done <- c.TranscribeStream(ctx, format, frames, events) }()
	var chunkText, finalText string
	collect := func(ev TranscriptEvent) {
		if ev.Final {
			finalText = ev.Text
		} else {
			// Each chunk is the latest full window decode: replace.
			chunkText = ev.Text
		}
	}
	for {
		select {
		case ev, ok := <-events:
			if !ok {
				events = nil
				continue
			}
			collect(ev)
		case err := <-done:
			if err != nil {
				return "", err
			}
			// The final event may still sit in the buffer when the
			// stream ends: drain before deciding.
			for {
				select {
				case ev, ok := <-events:
					if !ok {
						events = nil
					} else {
						collect(ev)
						continue
					}
				default:
				}
				break
			}
			if finalText != "" {
				return strings.TrimSpace(finalText), nil
			}
			return strings.TrimSpace(chunkText), nil
		}
	}
}

// wyomingStream runs one utterance: it forwards frames as audio-chunks
// while the server streams partials back on events, until the final
// transcript and transcript-stop (or EOF after a final), an error event,
// or the context ends. Frames are streamed, not buffered, so partials can
// arrive before the caller stops talking. The connection idle timeout is
// the configured timeout, refreshed by every event.
func (c *STT) wyomingStream(ctx context.Context, format AudioFormat, frames <-chan []byte, events chan<- TranscriptEvent) error {
	start := time.Now()
	dialer := net.Dialer{Timeout: c.b.cfg.Timeout}
	conn, err := dialer.DialContext(ctx, "tcp", c.addr)
	if err != nil {
		if errors.Is(ctx.Err(), context.DeadlineExceeded) {
			return fmt.Errorf("agent transcribe: %w", context.DeadlineExceeded)
		}
		return errors.New("agent transcribe: request failed")
	}
	defer conn.Close()
	c.refreshDeadline(ctx, conn)

	writeErr := make(chan error, 1)
	go func() {
		w := bufio.NewWriter(conn)
		timestamp := 0
		started := false
		for frame := range frames {
			if !started {
				started = true
				if err := writeWyomingEvent(w, "audio-start", audioData(format, timestamp), nil); err != nil {
					writeErr <- err
					return
				}
			}
			for len(frame) > 0 {
				n := min(len(frame), wyomingChunkBytes)
				if err := writeWyomingEvent(w, "audio-chunk", audioData(format, timestamp), frame[:n]); err != nil {
					writeErr <- err
					return
				}
				frame = frame[n:]
				timestamp += chunkMillis(format, n)
			}
			if err := w.Flush(); err != nil {
				writeErr <- err
				return
			}
			// A long utterance still being spoken must not die at the
			// idle deadline set at connect: streaming voice v2 segments
			// are pause-bounded, but one long run-on segment may exceed
			// the idle budget without any server event. Writes refresh
			// the deadline; after audio-stop no writes happen, so the
			// inference wait stays bounded by the idle timeout.
			c.refreshDeadline(ctx, conn)
		}
		if !started {
			if err := writeWyomingEvent(w, "audio-start", audioData(format, 0), nil); err != nil {
				writeErr <- err
				return
			}
		}
		if err := writeWyomingEvent(w, "audio-stop", nil, nil); err != nil {
			writeErr <- err
			return
		}
		if err := w.Flush(); err != nil {
			writeErr <- err
			return
		}
		if tcp, ok := conn.(*net.TCPConn); ok {
			_ = tcp.CloseWrite()
		}
		writeErr <- nil
	}()

	br := bufio.NewReader(conn)
	finalSeen, chunkSeen := false, false
	partialText := ""
	for {
		typ, data, err := readWyomingEvent(br)
		if err != nil {
			select {
			case werr := <-writeErr:
				if werr != nil && !errors.Is(werr, io.EOF) {
					return errors.New("agent transcribe: request failed")
				}
			default:
			}
			if errors.Is(ctx.Err(), context.DeadlineExceeded) || errors.Is(err, context.DeadlineExceeded) {
				c.b.logger.WarnContext(ctx, "food llm call failed", slog.String("op", "transcribe"), slog.Duration("duration", time.Since(start)))
				return fmt.Errorf("agent transcribe: %w", context.DeadlineExceeded)
			}
			// The connection idle deadline can fire a hair before the
			// context's own timer: a net timeout is a deadline too.
			var netErr net.Error
			if errors.As(err, &netErr) && netErr.Timeout() {
				c.b.logger.WarnContext(ctx, "food llm call failed", slog.String("op", "transcribe"), slog.Duration("duration", time.Since(start)))
				return fmt.Errorf("agent transcribe: %w", context.DeadlineExceeded)
			}
			if ctx.Err() != nil {
				return fmt.Errorf("agent transcribe: %w", ctx.Err())
			}
			if (finalSeen || chunkSeen) && errors.Is(err, io.EOF) {
				c.b.logger.InfoContext(ctx, "food llm call", slog.String("op", "transcribe"), slog.Int("status", 0), slog.Duration("duration", time.Since(start)))
				return nil
			}
			return errors.New("agent transcribe: request failed")
		}
		c.refreshDeadline(ctx, conn)
		switch typ {
		case "transcript-chunk":
			chunkSeen = true
			if text := eventText(data); text != "" {
				// A chunk is the latest window decode of the whole
				// utterance so far, not an append-only delta: the model
				// may correct earlier words, so replace, never append
				// (appending duplicated words on every correction).
				partialText = text
				if err := sendTranscript(ctx, events, TranscriptEvent{Text: partialText}); err != nil {
					return err
				}
			}
		case "transcript":
			finalSeen = true
			if err := sendTranscript(ctx, events, TranscriptEvent{Text: eventText(data), Final: true}); err != nil {
				return err
			}
		case "transcript-stop":
			c.b.logger.InfoContext(ctx, "food llm call", slog.String("op", "transcribe"), slog.Int("status", 200), slog.Duration("duration", time.Since(start)))
			return nil
		case "error":
			return errors.New("agent transcribe: server error")
		default:
			// Run/info events of a server variant: not a transcript.
		}
	}
}

func sendTranscript(ctx context.Context, events chan<- TranscriptEvent, ev TranscriptEvent) error {
	select {
	case events <- ev:
		return nil
	case <-ctx.Done():
		return fmt.Errorf("agent transcribe: %w", ctx.Err())
	}
}

// MinStreamIdleTimeout is the floor of the Wyoming streaming idle
// deadline: the gap between transcript events tolerated while the user is
// still speaking (gigaam-class engines emit nothing until audio-stop, then
// need inference time for the final transcript). A one-shot Timeout of
// 10 s must not kill a 20 s utterance, so the streaming idle budget is at
// least 60 s regardless of the configured one-shot timeout. For the
// segmented streaming path each segment is ≤8 s of speech, so its
// inference is seconds — the 60 s floor only bounds a slow engine.
const MinStreamIdleTimeout = 60 * time.Second

// streamIdleTimeout resolves the effective idle deadline of one streaming
// utterance: an explicit StreamIdleTimeout wins, otherwise the configured
// timeout raised to the 60 s floor.
func (b base) streamIdleTimeout() time.Duration {
	if b.cfg.StreamIdleTimeout > 0 {
		return b.cfg.StreamIdleTimeout
	}
	if b.cfg.Timeout > MinStreamIdleTimeout {
		return b.cfg.Timeout
	}
	return MinStreamIdleTimeout
}

// refreshDeadline bounds conn by the streaming idle timeout (refreshed by
// every server event) and, when the context carries an earlier deadline,
// by that too — the one-shot path caps the whole utterance through its
// context, the streaming path through the caller's overall deadline.
func (c *STT) refreshDeadline(ctx context.Context, conn net.Conn) {
	deadline := time.Now().Add(c.b.streamIdleTimeout())
	if d, ok := ctx.Deadline(); ok && d.Before(deadline) {
		deadline = d
	}
	_ = conn.SetDeadline(deadline)
}

func audioData(format AudioFormat, timestamp int) map[string]any {
	return map[string]any{
		"rate": format.Rate, "width": format.Width,
		"channels": format.Channels, "timestamp": timestamp,
	}
}

func chunkMillis(format AudioFormat, bytes int) int {
	per := format.Width * format.Channels
	if format.Rate <= 0 || per <= 0 {
		return 0
	}
	return bytes * 1000 / (format.Rate * per)
}

// eventText reads the recognised text of a transcript variant: text first,
// then message.
func eventText(data map[string]any) string {
	for _, key := range []string{"text", "message"} {
		if v, ok := data[key].(string); ok && v != "" {
			return v
		}
	}
	return ""
}

// wyomingHeader is the JSON line of one framed event.
type wyomingHeader struct {
	Type          string          `json:"type"`
	Version       string          `json:"version"`
	Data          json.RawMessage `json:"data,omitempty"`
	DataLength    int             `json:"data_length,omitempty"`
	PayloadLength int             `json:"payload_length,omitempty"`
}

func writeWyomingEvent(w *bufio.Writer, typ string, data map[string]any, payload []byte) error {
	header := wyomingHeader{Type: typ, Version: wyomingVersion, PayloadLength: len(payload)}
	var dataJSON []byte
	if len(data) > 0 {
		raw, err := json.Marshal(data)
		if err != nil {
			return err
		}
		dataJSON = raw
		header.Data = raw
		header.DataLength = len(raw)
	}
	line, err := json.Marshal(header)
	if err != nil {
		return err
	}
	if _, err := w.Write(line); err != nil {
		return err
	}
	if err := w.WriteByte('\n'); err != nil {
		return err
	}
	if _, err := w.Write(dataJSON); err != nil {
		return err
	}
	if _, err := w.Write(payload); err != nil {
		return err
	}
	return nil
}

// readWyomingEvent reads one framed event: the JSON line, the data bytes
// (merged over any inline data); the payload is discarded (the STT client
// only sends audio).
func readWyomingEvent(br *bufio.Reader) (string, map[string]any, error) {
	typ, data, _, err := readWyomingFrame(br)
	return typ, data, err
}

// readWyomingFrame is readWyomingEvent that also returns the payload bytes
// (the audio of a synthesised chunk).
func readWyomingFrame(br *bufio.Reader) (string, map[string]any, []byte, error) {
	line, err := br.ReadBytes('\n')
	if err != nil {
		return "", nil, nil, err
	}
	if len(line) > 1<<20 {
		return "", nil, nil, io.ErrUnexpectedEOF
	}
	var header wyomingHeader
	if err := json.Unmarshal(line, &header); err != nil {
		return "", nil, nil, err
	}
	data := map[string]any{}
	if len(header.Data) > 0 {
		_ = json.Unmarshal(header.Data, &data)
	}
	if header.DataLength > 0 {
		raw := make([]byte, header.DataLength)
		if _, err := io.ReadFull(br, raw); err != nil {
			return "", nil, nil, err
		}
		var fromBytes map[string]any
		if err := json.Unmarshal(raw, &fromBytes); err == nil {
			for k, v := range fromBytes {
				data[k] = v
			}
		}
	}
	var payload []byte
	if header.PayloadLength > 0 {
		if header.PayloadLength > 1<<20 {
			return "", nil, nil, io.ErrUnexpectedEOF
		}
		payload = make([]byte, header.PayloadLength)
		if _, err := io.ReadFull(br, payload); err != nil {
			return "", nil, nil, err
		}
	}
	return header.Type, data, payload, nil
}

// wyomingPCM extracts the PCM payload and its format from one-shot audio: a
// WAV container (the recorder of the WebApp) declares its real shape; a
// compressed format (Telegram/Matrix voice notes are OGG/Opus; the WebApp can
// also send WebM/Opus) is decoded with ffmpeg to 16 kHz mono PCM16LE, which is
// what the Wyoming STT server expects. A compressed clip whose decoded PCM
// exceeds 60 seconds is ErrAudioTooLong.
func wyomingPCM(ctx context.Context, audio []byte, mimeType string) (AudioFormat, []byte, error) {
	if len(audio) >= 12 && string(audio[:4]) == "RIFF" && string(audio[8:12]) == "WAVE" {
		return parseWAV(audio)
	}
	mime, _, _ := strings.Cut(mimeType, ";")
	switch strings.ToLower(strings.TrimSpace(mime)) {
	case "audio/wav", "audio/x-wav", "audio/wave":
		return AudioFormat{}, nil, errors.New("agent transcribe: audio is not WAV")
	}
	pcm, err := transcodePCM(ctx, audio)
	if err != nil {
		return AudioFormat{}, nil, err
	}
	return decodedPCMFormat, pcm, nil
}

// parseWAV walks the RIFF chunks of a PCM WAV file and returns its format
// and audio data. Non-PCM WAVs are rejected: the Wyoming server converts
// rates, but expects PCM samples.
func parseWAV(audio []byte) (AudioFormat, []byte, error) {
	var format AudioFormat
	var pcm []byte
	pos := 12
	for pos+8 <= len(audio) {
		id := string(audio[pos : pos+4])
		size := int(binary.LittleEndian.Uint32(audio[pos+4 : pos+8]))
		body := pos + 8
		if body+size > len(audio) {
			return AudioFormat{}, nil, errors.New("agent transcribe: truncated WAV")
		}
		switch id {
		case "fmt ":
			if size < 16 {
				return AudioFormat{}, nil, errors.New("agent transcribe: bad WAV")
			}
			if binary.LittleEndian.Uint16(audio[body:body+2]) != 1 {
				return AudioFormat{}, nil, errors.New("agent transcribe: WAV is not PCM")
			}
			format.Channels = int(binary.LittleEndian.Uint16(audio[body+2 : body+4]))
			format.Rate = int(binary.LittleEndian.Uint32(audio[body+4 : body+8]))
			format.Width = int(binary.LittleEndian.Uint16(audio[body+14:body+16])) / 8
		case "data":
			pcm = audio[body : body+size]
		}
		pos = body + size
		if size%2 == 1 {
			pos++
		}
	}
	if format.Rate <= 0 || format.Width <= 0 || format.Channels <= 0 || pcm == nil {
		return AudioFormat{}, nil, errors.New("agent transcribe: bad WAV")
	}
	return format, pcm, nil
}

// encodeWAV wraps raw PCM into a minimal WAV container (used by the OpenAI
// fallback of the streaming client).
func encodeWAV(format AudioFormat, pcm []byte) []byte {
	if format.Rate <= 0 {
		format = AudioFormat{Rate: 16000, Width: 2, Channels: 1}
	}
	block := format.Width * format.Channels
	var buf bytes.Buffer
	write := func(b []byte) { buf.Write(b) }
	var u32 [4]byte
	var u16 [2]byte
	put32 := func(v uint32) { binary.LittleEndian.PutUint32(u32[:], v); write(u32[:]) }
	put16 := func(v uint16) { binary.LittleEndian.PutUint16(u16[:], v); write(u16[:]) }
	write([]byte("RIFF"))
	put32(uint32(36 + len(pcm)))
	write([]byte("WAVEfmt "))
	put32(16)
	put16(1)
	put16(uint16(format.Channels))
	put32(uint32(format.Rate))
	put32(uint32(format.Rate * block))
	put16(uint16(block))
	put16(uint16(format.Width * 8))
	write([]byte("data"))
	put32(uint32(len(pcm)))
	write(pcm)
	return []byte(buf.String())
}
