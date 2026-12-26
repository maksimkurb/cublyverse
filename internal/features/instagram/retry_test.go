package instagram

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/maksimkurb/cublyverse/internal/features/instagram/extract"
	unibot "github.com/maksimkurb/cublyverse/unibot"
)

// press presses «Повторить попытку» of a message that was shown as pressed.
func (r *rig) press(t *testing.T, m unibot.Message, pressed unibot.SentMessage) ([]string, error) {
	t.Helper()
	if len(m.Actions) != 1 || m.Actions[0][0].PrincipalID != "u1" || m.Actions[0][0].ID != actionRetry {
		t.Fatalf("no retry button of the caller under %q", m.Text)
	}
	event := inlineEvent(true)
	event.Action = &unibot.ActionEvent{ActionID: actionRetry, Payload: m.Actions[0][0].Payload, Sent: pressed}
	err := r.s.handleRetry(context.Background(), nil, event)
	r.work(t)
	return r.messenger.log(), err
}

func TestRetryInAnotherChat(t *testing.T) {
	r := newRig(t)
	r.extractor.err = extract.ErrRestricted
	r.choose(t, inlineDownload, testURL+"?img_index=2", true)
	shown, reason := r.messenger.messages[0], r.messenger.messages[1]
	for _, want := range []string{testURL, textRestricted, extract.ErrRestricted.Error()} {
		if !strings.Contains(reason.Text, want) {
			t.Errorf("the reason has no %q: %q", want, reason.Text)
		}
	}
	if strings.Contains(shown.Text, extract.ErrRestricted.Error()) {
		t.Errorf("the details are shown to the whole chat: %q", shown.Text)
	}
	inline := unibot.SentMessage{Platform: unibot.PlatformTelegram, InlineMessageID: "sent"}

	// A second failure explains itself again.
	calls, err := r.press(t, shown, inline)
	if err != nil {
		t.Fatal(err)
	}
	expect(t, calls, "edit sent "+textLoading, "edit sent "+textRestricted+"\n"+testURL, "send 42 reason")

	// The button in the private chat works on the message in the other chat.
	r.extractor.err = nil
	calls, err = r.press(t, reason, unibot.SentMessage{Platform: unibot.PlatformTelegram, ConversationID: "42", RemoteMessageID: "why"})
	if err != nil {
		t.Fatal(err)
	}
	expect(t, calls, "edit sent "+textLoading, "delete why",
		"sendVideo 42 path silent=true", "replace sent file:new", "delete video")
	if _, ok := r.cache.rows[Link{Code: testCode, Slide: 2}]; !ok {
		t.Fatal("the retry lost the slide")
	}
}

func TestRetryInThePrivateChat(t *testing.T) {
	r := newRig(t)
	r.extractor.err = extract.ErrBroken
	r.submit(t, request(""))
	failed := r.messenger.messages[1]
	message := unibot.SentMessage{Platform: unibot.PlatformTelegram, ConversationID: "42", RemoteMessageID: "text"}
	r.extractor.err = nil
	calls, err := r.press(t, failed, message)
	if err != nil {
		t.Fatal(err)
	}
	expect(t, calls, "edit text "+textLoading, "sendVideo 42 path silent=false", "delete text")
	// The video is in the cache now.
	if calls, err = r.press(t, failed, message); err != nil {
		t.Fatal(err)
	}
	expect(t, calls, "edit text "+textLoading, "sendVideo 42 file:new silent=false", "delete text")
}

func TestRetryOfAVideoDoesNothing(t *testing.T) {
	r := newRig(t)
	r.extractor.err = extract.ErrBroken
	r.choose(t, inlineDownload, testURL, true)
	reason := r.messenger.messages[1]
	r.messenger.fail = func(string, unibot.Video) error { return errors.New("there is no text in the message to edit") }
	calls, err := r.press(t, reason, unibot.SentMessage{ConversationID: "42", RemoteMessageID: "why"})
	if err == nil || r.extractor.calls != 1 {
		t.Fatalf("err = %v, extractions = %d", err, r.extractor.calls)
	}
	expect(t, calls, "edit sent "+textLoading)
}
