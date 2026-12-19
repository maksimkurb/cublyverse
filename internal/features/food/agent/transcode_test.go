package agent

import (
	"bytes"
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// fakeFFmpeg puts an executable named ffmpeg on PATH that records stdin to
// inputPath and writes outputPath to stdout. It lets tests verify the
// transcoding path without a real audio codec.
func fakeFFmpeg(t *testing.T, outputPath, inputPath string) {
	t.Helper()
	dir := t.TempDir()
	script := "#!/bin/sh\ncat > '" + inputPath + "'\ncat '" + outputPath + "'\n"
	path := filepath.Join(dir, "ffmpeg")
	if err := os.WriteFile(path, []byte(script), 0o755); err != nil {
		t.Fatalf("write fake ffmpeg: %v", err)
	}
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
}

// TestWyomingDecodesCompressedAudio covers the bot voice path: a compressed
// clip (OGG/Opus) is transcoded to 16 kHz mono PCM16LE for the Wyoming STT
// server, which receives the decoded bytes while the original travels through
// ffmpeg stdin.
func TestWyomingDecodesCompressedAudio(t *testing.T) {
	dir := t.TempDir()
	output := filepath.Join(dir, "decoded.pcm")
	input := filepath.Join(dir, "input.bin")
	pcm := make([]byte, 6400)
	for i := range pcm {
		pcm[i] = byte(i % 251)
	}
	if err := os.WriteFile(output, pcm, 0o600); err != nil {
		t.Fatal(err)
	}
	fakeFFmpeg(t, output, input)

	addr, pcmCh, formatCh := fakeWyomingServer(t, "ok")
	audio := []byte("ogg-opus-bytes")
	text, err := wyomingClient(addr, 5*time.Second).Transcribe(context.Background(), audio, "audio/ogg")
	if err != nil {
		t.Fatalf("Transcribe: %v", err)
	}
	if text != "борщ со сметаной" {
		t.Fatalf("text = %q, want the final transcript", text)
	}
	select {
	case got := <-formatCh:
		if got != decodedPCMFormat {
			t.Errorf("audio-start format = %+v, want %+v", got, decodedPCMFormat)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("no audio-start seen")
	}
	select {
	case got := <-pcmCh:
		if !bytes.Equal(got, pcm) {
			t.Fatalf("Wyoming PCM = %d bytes, want decoded PCM (%d)", len(got), len(pcm))
		}
	case <-time.After(2 * time.Second):
		t.Fatal("no audio-stop seen")
	}
	gotInput, err := os.ReadFile(input)
	if err != nil {
		t.Fatalf("read fake ffmpeg input: %v", err)
	}
	if !bytes.Equal(gotInput, audio) {
		t.Errorf("ffmpeg stdin = %q, want original audio", gotInput)
	}
}

// TestTranscodeTooLong rejects decoded PCM over 60 seconds without keeping
// the overflow.
func TestTranscodeTooLong(t *testing.T) {
	output := filepath.Join(t.TempDir(), "long.pcm")
	if err := os.WriteFile(output, make([]byte, MaxDecodedPCMBytes+1), 0o600); err != nil {
		t.Fatal(err)
	}
	fakeFFmpeg(t, output, filepath.Join(t.TempDir(), "input.bin"))
	_, err := transcodePCM(context.Background(), []byte("audio"))
	if !errors.Is(err, ErrAudioTooLong) {
		t.Fatalf("err = %v, want ErrAudioTooLong", err)
	}
}

// TestTranscodeWithRealFFmpeg is an end-to-end check of the ffmpeg invocation
// with an OGG/Opus clip; it skips when the environment cannot build opus.
func TestTranscodeWithRealFFmpeg(t *testing.T) {
	if _, err := exec.LookPath("ffmpeg"); err != nil {
		t.Skip("ffmpeg is not installed")
	}
	clip, err := exec.Command("ffmpeg",
		"-hide_banner", "-loglevel", "error",
		"-f", "lavfi", "-i", "sine=frequency=440:duration=0.2",
		"-c:a", "libopus", "-f", "ogg", "pipe:1",
	).Output()
	if err != nil || len(clip) == 0 {
		t.Skipf("real ffmpeg cannot encode opus in this environment: %v", err)
	}
	pcm, err := transcodePCM(context.Background(), clip)
	if err != nil {
		t.Fatalf("transcodePCM: %v", err)
	}
	if len(pcm) == 0 || len(pcm) > MaxDecodedPCMBytes {
		t.Fatalf("decoded PCM = %d bytes, want 0 < size <= %d", len(pcm), MaxDecodedPCMBytes)
	}
	if len(pcm)%2 != 0 {
		t.Errorf("decoded PCM length %d is not whole 16-bit samples", len(pcm))
	}
}

// TestWyomingPCMRejectsInvalidWAV keeps the explicit WAV MIME check: an
// audio/wav payload that is not a WAV container is rejected without invoking
// the decoder.
func TestWyomingPCMRejectsInvalidWAV(t *testing.T) {
	dir := t.TempDir()
	marker := filepath.Join(dir, "called")
	fakeFFmpeg(t, marker, filepath.Join(dir, "in"))
	_, _, err := wyomingPCM(context.Background(), []byte("not a wav"), "audio/wav; codecs=1")
	if err == nil || !strings.Contains(err.Error(), "not WAV") {
		t.Fatalf("err = %v, want the not-WAV error", err)
	}
	if _, statErr := os.Stat(marker); !errors.Is(statErr, os.ErrNotExist) {
		t.Fatalf("the decoder ran for an invalid WAV: %v", statErr)
	}
}
