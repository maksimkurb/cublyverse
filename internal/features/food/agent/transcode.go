package agent

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os/exec"
)

// ErrAudioTooLong reports a compressed clip whose decoded PCM exceeds the
// 60-second one-shot voice limit (MaxDecodedPCMBytes). The voice service maps
// it to the too_long voice error instead of an STT failure.
var ErrAudioTooLong = errors.New("agent transcribe: audio is too long")

// MaxDecodedPCMBytes is 60 seconds of 16 kHz mono PCM16LE (the one-shot voice
// duration limit of DESIGN section 7).
const MaxDecodedPCMBytes = 60 * 16000 * 2

// decodedPCMFormat is the shape every PCM stream sent to Wyoming STT uses.
var decodedPCMFormat = AudioFormat{Rate: 16000, Width: 2, Channels: 1}

// transcodePCM decodes compressed audio (OGG/Opus from Telegram and Matrix,
// WebM/Opus, MP3, M4A, ...) to 16 kHz mono PCM16LE with ffmpeg. Telegram voice
// notes and Matrix voice messages are OGG/Opus; the Wyoming STT server only
// accepts PCM, while the OpenAI HTTP endpoint takes the original container.
// The decoded stream is capped at MaxDecodedPCMBytes; an oversized result is
// ErrAudioTooLong. Input bytes are piped through stdin and never logged.
func transcodePCM(parent context.Context, audio []byte) ([]byte, error) {
	ctx, cancel := context.WithCancel(parent)
	defer cancel()
	cmd := exec.CommandContext(ctx, "ffmpeg",
		"-hide_banner", "-loglevel", "error", "-nostdin",
		"-i", "pipe:0",
		"-vn", "-f", "s16le", "-acodec", "pcm_s16le",
		"-ac", "1", "-ar", "16000",
		"pipe:1",
	)
	cmd.Stdin = bytes.NewReader(audio)
	cmd.Stderr = io.Discard
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return nil, errors.New("agent transcribe: audio decoder unavailable")
	}
	if err := cmd.Start(); err != nil {
		return nil, errors.New("agent transcribe: audio decoder unavailable")
	}
	pcm, readErr := io.ReadAll(io.LimitReader(stdout, MaxDecodedPCMBytes+1))
	if len(pcm) > MaxDecodedPCMBytes {
		// Stop the decoder instead of draining a long recording.
		cancel()
		_ = cmd.Wait()
		return nil, ErrAudioTooLong
	}
	waitErr := cmd.Wait()
	if parentErr := parent.Err(); parentErr != nil {
		if errors.Is(parentErr, context.DeadlineExceeded) {
			return nil, fmt.Errorf("agent transcribe: %w", context.DeadlineExceeded)
		}
		return nil, fmt.Errorf("agent transcribe: %w", parentErr)
	}
	if readErr != nil || waitErr != nil || len(pcm) == 0 {
		return nil, errors.New("agent transcribe: audio decode failed")
	}
	return pcm, nil
}
