package food_test

import (
	"context"
	"encoding/json"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/maksimkurb/cublyverse/internal/features/food"
	"github.com/maksimkurb/cublyverse/internal/features/food/agent"
	"github.com/maksimkurb/cublyverse/internal/store/db"
	"github.com/maksimkurb/cublyverse/internal/workspace"
)

// fakeSTT is a scripted speech-to-text endpoint for the voice tests.
type fakeSTT struct {
	mu         sync.Mutex
	configured bool
	text       string
	err        error
	calls      int
	lastAudio  []byte
	lastMime   string
	// block, when non-nil, gates Transcribe until closed (concurrency test).
	block chan struct{}
	// entered closes (if non-nil) on the first Transcribe entry.
	entered chan struct{}
	once    sync.Once
}

func (f *fakeSTT) Configure(text string) { f.configured = true; f.text = text }

func (f *fakeSTT) Configured() bool { return f.configured }

func (f *fakeSTT) Transcribe(ctx context.Context, audio []byte, mime string) (string, error) {
	f.mu.Lock()
	f.calls++
	f.lastAudio = append([]byte{}, audio...)
	f.lastMime = mime
	f.mu.Unlock()
	f.once.Do(func() {
		if f.entered != nil {
			close(f.entered)
		}
	})
	if f.block != nil {
		select {
		case <-ctx.Done():
			return "", ctx.Err()
		case <-f.block:
		}
	}
	if f.err != nil {
		return "", f.err
	}
	return f.text, nil
}

func (f *fakeSTT) Calls() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.calls
}

// fakeChat is a scripted chat endpoint for the voice tests.
type fakeChat struct {
	mu         sync.Mutex
	configured bool
	answer     agent.ChatResponse
	answers    []agent.ChatResponse
	err        error
	calls      int
	messages   []agent.Message
	tools      int
}

func (f *fakeChat) Configure(answer agent.ChatResponse) { f.configured = true; f.answer = answer }

func (f *fakeChat) Configured() bool { return f.configured }

func (f *fakeChat) Complete(ctx context.Context, r agent.ChatRequest) (agent.ChatResponse, error) {
	f.mu.Lock()
	f.calls++
	f.messages = append([]agent.Message{}, r.Messages...)
	f.tools = len(r.Tools)
	f.mu.Unlock()
	if f.err != nil {
		return agent.ChatResponse{}, f.err
	}
	if len(f.answers) > 0 {
		next := f.answers[0]
		f.answers = f.answers[1:]
		return next, nil
	}
	return f.answer, nil
}

func (f *fakeChat) Calls() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.calls
}

// lastUserMessage returns the last user message sent to the fake agent.
func (f *fakeChat) lastUserMessage() string {
	f.mu.Lock()
	defer f.mu.Unlock()
	for i := len(f.messages) - 1; i >= 0; i-- {
		if f.messages[i].Role == "user" {
			return f.messages[i].Content
		}
	}
	return ""
}

// voiceAnswer encodes a submit_proposal call like the model would send it.
func voiceAnswer(t testing.TB, reply string, ops []food.ProposalOp, memories []food.ProposalMemory) agent.ChatResponse {
	t.Helper()
	rawOps, err := json.Marshal(ops)
	if err != nil {
		t.Fatal(err)
	}
	rawMem, err := json.Marshal(memories)
	if err != nil {
		t.Fatal(err)
	}
	args, err := json.Marshal(map[string]json.RawMessage{
		"reply":    json.RawMessage(`"` + reply + `"`),
		"ops":      rawOps,
		"memories": rawMem,
	})
	if err != nil {
		t.Fatal(err)
	}
	// The production request is JSON mode (Hermes drops client tools); the
	// parser still accepts the legacy tool call, covered in httpapi tests.
	return agent.ChatResponse{Content: string(args)}
}

func voiceReplyOnly(t testing.TB, reply string) agent.ChatResponse {
	return voiceAnswer(t, reply, nil, nil)
}

// voiceFixture wires the proposal fixture space with scripted STT and agent.
func voiceFixture(t testing.TB, stt *fakeSTT, chat *fakeChat) *proposalFixture {
	t.Helper()
	f := newProposalFixture(t)
	f.food = food.New(f.st, f.workspaces, food.WithVoice(stt, chat))
	stt.Configure("кончилось молоко")
	return f
}

func voiceErrCode(t testing.TB, err error) string {
	t.Helper()
	var verr *food.VoiceError
	if !errors.As(err, &verr) {
		t.Fatalf("err = %v, want a voice error", err)
	}
	return verr.Code
}

func rateCount(t testing.TB, f *proposalFixture, user string) int64 {
	t.Helper()
	uid, err := workspace.ParseID(user)
	if err != nil {
		t.Fatal(err)
	}
	n, err := f.st.Queries().CountFoodRateEventsSince(context.Background(), db.CountFoodRateEventsSinceParams{
		UserID: uid, Kind: "voice", At: time.Now().Add(-time.Hour),
	})
	if err != nil {
		t.Fatal(err)
	}
	return n
}

func proposalCount(t *testing.T, f *proposalFixture) int {
	t.Helper()
	var n int
	if err := f.st.Pool().QueryRow(context.Background(), `SELECT count(*) FROM food_proposals`).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}
