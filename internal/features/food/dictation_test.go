package food_test

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/maksimkurb/cublyverse/internal/features/food"
	"github.com/maksimkurb/cublyverse/internal/workspace"
)

// lengthSTT answers "s<N>" for a WAV of N whole seconds, so a test can tell
// which audio window each recognition covered.
type lengthSTT struct {
	mu    sync.Mutex
	calls []int
}

func (f *lengthSTT) Configured() bool { return true }

func (f *lengthSTT) Transcribe(_ context.Context, audio []byte, _ string) (string, error) {
	secs := (len(audio) - 44) / 32000
	f.mu.Lock()
	f.calls = append(f.calls, secs)
	f.mu.Unlock()
	return fmt.Sprintf("s%d", secs), nil
}

func (f *lengthSTT) seen() []int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]int(nil), f.calls...)
}

// loudPCM is secs seconds of a loud square wave.
func loudPCM(secs float64) []byte {
	n := int(secs*16000) * 2
	out := make([]byte, n)
	for i := 0; i < n; i += 2 {
		v := int16(9000)
		if (i/2/40)%2 == 0 {
			v = -9000
		}
		out[i], out[i+1] = byte(v), byte(uint16(v)>>8)
	}
	return out
}

func newDictationService(t *testing.T) (*food.Service, *lengthSTT) {
	t.Helper()
	stt := &lengthSTT{}
	return food.New(nil, nil, food.WithVoice(stt, &dialogFakeChat{})), stt
}

// TestDictationLiveThenFinalReplaces: the live text follows the audio while
// it streams and the final pass over the whole recording replaces it.
func TestDictationLiveThenFinalReplaces(t *testing.T) {
	svc, stt := newDictationService(t)
	ctx := context.Background()
	id, err := svc.DictationStart(ctx, "u1")
	if err != nil {
		t.Fatalf("start: %v", err)
	}
	var live string
	for i := 0; i < 4; i++ {
		if live, err = svc.DictationAudio("u1", id, loudPCM(0.5)); err != nil {
			t.Fatalf("audio: %v", err)
		}
	}
	deadline := time.Now().Add(2 * time.Second)
	for live == "" && time.Now().Before(deadline) {
		time.Sleep(20 * time.Millisecond)
		live, _ = svc.DictationAudio("u1", id, loudPCM(0.1))
	}
	if !strings.HasPrefix(live, "s") {
		t.Fatalf("no live text, got %q (calls %v)", live, stt.seen())
	}
	final, err := svc.DictationFinish(ctx, "u1", id)
	if err != nil {
		t.Fatalf("finish: %v", err)
	}
	if want := "s2"; final != want && final != "s3" { // whole audio ≈ 2.0–3.0 s
		t.Fatalf("final = %q, want a single pass over the whole recording", final)
	}
	if _, err := svc.DictationAudio("u1", id, loudPCM(0.1)); !errors.Is(err, workspace.ErrNotFound) {
		t.Fatalf("session must be gone after finish, got %v", err)
	}
}

// TestDictationFinalWindowsAreBounded: a long recording is recognised in
// windows no larger than 40 s and nothing is lost.
func TestDictationFinalWindowsAreBounded(t *testing.T) {
	svc, stt := newDictationService(t)
	ctx := context.Background()
	id, err := svc.DictationStart(ctx, "u1")
	if err != nil {
		t.Fatalf("start: %v", err)
	}
	for i := 0; i < 10; i++ {
		if _, err := svc.DictationAudio("u1", id, loudPCM(10)); err != nil {
			t.Fatalf("audio: %v", err)
		}
	}
	time.Sleep(100 * time.Millisecond)
	before := len(stt.seen())
	final, err := svc.DictationFinish(ctx, "u1", id)
	if err != nil {
		t.Fatalf("finish: %v", err)
	}
	total := 0
	for _, secs := range stt.seen()[before:] {
		if secs > 40 {
			t.Fatalf("window of %d s exceeds the 40 s bound", secs)
		}
		total += secs
	}
	if total < 98 || total > 100 || strings.Count(final, "s") < 3 {
		t.Fatalf("final windows cover %d s (%q), want the whole 100 s in ≥3 windows", total, final)
	}
}

// TestDictationSilenceAndOwner: silence is not recognised, a foreign user
// sees an unknown session, and one user may hold only three sessions.
func TestDictationSilenceAndOwner(t *testing.T) {
	svc, stt := newDictationService(t)
	ctx := context.Background()
	id, err := svc.DictationStart(ctx, "u1")
	if err != nil {
		t.Fatalf("start: %v", err)
	}
	if _, err := svc.DictationAudio("u2", id, loudPCM(0.5)); !errors.Is(err, workspace.ErrNotFound) {
		t.Fatalf("foreign user: %v", err)
	}
	if _, err := svc.DictationAudio("u1", id, make([]byte, 3*32000)); err != nil {
		t.Fatalf("audio: %v", err)
	}
	text, err := svc.DictationFinish(ctx, "u1", id)
	if err != nil || text != "" || len(stt.seen()) != 0 {
		t.Fatalf("silence: text=%q err=%v calls=%v", text, err, stt.seen())
	}
	for i := 0; i < 3; i++ {
		if _, err := svc.DictationStart(ctx, "u3"); err != nil {
			t.Fatalf("start %d: %v", i, err)
		}
	}
	if _, err := svc.DictationStart(ctx, "u3"); err == nil {
		t.Fatal("the fourth session must be refused")
	}
}
