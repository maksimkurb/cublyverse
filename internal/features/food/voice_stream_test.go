package food_test

import (
	"context"
	"encoding/binary"
	"sync"
	"testing"

	"github.com/maksimkurb/cublyverse/internal/features/food"
	"github.com/maksimkurb/cublyverse/internal/features/food/agent"
)

// utteranceSTT is a buffered-path STT: it recognises one utterance per
// TranscribeUtterance call with scripted texts and must never see the
// one-shot Transcribe of the whole stream.
type utteranceSTT struct {
	mu     sync.Mutex
	texts  []string
	calls  int
	sizes  []int
	oneuse int
}

func (f *utteranceSTT) Configured() bool { return true }

func (f *utteranceSTT) Transcribe(_ context.Context, _ []byte, _ string) (string, error) {
	f.mu.Lock()
	f.oneuse++
	f.mu.Unlock()
	return "", nil
}

func (f *utteranceSTT) TranscribeUtterance(_ context.Context, _ agent.AudioFormat, pcm []byte) (string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls++
	f.sizes = append(f.sizes, len(pcm))
	if f.calls > len(f.texts) {
		return "", nil
	}
	return f.texts[f.calls-1], nil
}

// voiceFrames builds a frame channel: speech burst, hangover silence,
// speech burst, EOF (close). One frame is 100 ms of PCM16 mono 16 kHz.
func voiceFrames(speech1, silence, speech2 int) chan []byte {
	ch := make(chan []byte, speech1+silence+speech2)
	loud := make([]byte, 3200)
	for i := 0; i < len(loud); i += 2 {
		binary.LittleEndian.PutUint16(loud[i:], 12000)
	}
	for i := 0; i < speech1; i++ {
		ch <- loud
	}
	for i := 0; i < silence; i++ {
		ch <- make([]byte, 3200)
	}
	for i := 0; i < speech2; i++ {
		ch <- loud
	}
	close(ch)
	return ch
}

// TestVoiceStreamSegmentedBuffered covers the buffered fallback path: an
// STT without TranscribeStream still gets one call per silence-delimited
// segment, cumulative partials after each segment, and the full transcript
// at EOF.
func TestVoiceStreamSegmentedBuffered(t *testing.T) {
	stt := &utteranceSTT{texts: []string{"кончилось", "молоко"}}
	chat := &fakeChat{}
	f := newProposalFixture(t)
	f.food = food.New(f.st, f.workspaces, food.WithVoice(stt, chat))
	chat.Configure(voiceReplyOnly(t, "Записала."))

	var events []food.VoiceStreamEvent
	out, err := f.food.VoiceStream(context.Background(), f.owner, f.space, food.VoiceStreamInput{
		Frames: voiceFrames(5, 5, 4), Screen: "home", Week: f.monday,
	}, func(ev food.VoiceStreamEvent) { events = append(events, ev) })
	if err != nil {
		t.Fatalf("VoiceStream: %v", err)
	}
	if out.Transcript != "кончилось молоко" {
		t.Errorf("transcript = %q, want cumulative text", out.Transcript)
	}
	stt.mu.Lock()
	calls, oneuse, sizes := stt.calls, stt.oneuse, append([]int{}, stt.sizes...)
	stt.mu.Unlock()
	if calls != 2 || oneuse != 0 {
		t.Errorf("utterance calls = %d, one-shot calls = %d, want 2 and 0", calls, oneuse)
	}
	// Segment 1: 5 speech + 5 hangover frames; segment 2: 4 speech frames.
	wantSizes := []int{(5 + 5) * 3200, 4 * 3200}
	if len(sizes) == 2 && (sizes[0] != wantSizes[0] || sizes[1] != wantSizes[1]) {
		t.Errorf("segment sizes = %v, want %v", sizes, wantSizes)
	}
	var partials []string
	var joinedTranscript string
	for _, ev := range events {
		switch ev.Kind {
		case "partial":
			partials = append(partials, ev.Text)
		case "transcript":
			joinedTranscript = ev.Text
		}
	}
	if len(partials) != 2 || partials[0] != "кончилось" || partials[1] != "кончилось молоко" {
		t.Errorf("partials = %v, want cumulative after each segment", partials)
	}
	if joinedTranscript != "кончилось молоко" {
		t.Errorf("transcript event = %q", joinedTranscript)
	}
}

// TestVoiceStreamNoSpeech covers a stream of pure silence (and clicks
// below the minimum): no segment qualifies, the request fails as
// stt_failed and the STT is never called.
func TestVoiceStreamNoSpeech(t *testing.T) {
	stt := &utteranceSTT{texts: []string{"привет"}}
	chat := &fakeChat{}
	f := newProposalFixture(t)
	f.food = food.New(f.st, f.workspaces, food.WithVoice(stt, chat))
	chat.Configure(voiceReplyOnly(t, "Записала."))

	_, err := f.food.VoiceStream(context.Background(), f.owner, f.space, food.VoiceStreamInput{
		Frames: voiceFrames(2, 10, 0), Screen: "home", Week: f.monday,
	}, func(food.VoiceStreamEvent) {})
	if code := voiceErrCode(t, err); code != food.VoiceSTTFailed {
		t.Errorf("code = %q, want stt_failed for click-only audio", code)
	}
	stt.mu.Lock()
	defer stt.mu.Unlock()
	if stt.calls != 0 {
		t.Errorf("utterance calls = %d, want 0 for discarded clicks", stt.calls)
	}
}
