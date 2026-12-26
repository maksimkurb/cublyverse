package instagram

import (
	"context"
	"testing"

	"github.com/maksimkurb/cublyverse/internal/features/instagram/extract"
	unibot "github.com/maksimkurb/cublyverse/unibot"
)

func (f *fakeMessenger) AnswerInline(_ context.Context, _ unibot.Platform, q string, a unibot.InlineAnswer) error {
	if err := a.Validate(); err != nil {
		return err
	}
	line := "inline " + q
	if a.Hint != "" {
		line += " hint:" + a.Hint
	}
	var video unibot.Video
	for _, r := range a.Results {
		line += " " + r.ID
		if r.Video != nil {
			video = *r.Video
			line += " " + source(video)
		}
	}
	return f.record(line, video)
}

func inlineEvent(linked bool) unibot.ResolvedEvent {
	event := unibot.ResolvedEvent{Event: unibot.Event{Platform: unibot.PlatformTelegram, RemoteUserID: "42"}, Linked: linked}
	if linked {
		event.PrincipalID = "u1"
	}
	return event
}

func (r *rig) query(t *testing.T, text string, linked bool) []string {
	t.Helper()
	event := inlineEvent(linked)
	event.InlineQuery = &unibot.InlineQueryEvent{QueryID: "iq", Text: text}
	if err := r.s.handleInlineQuery(context.Background(), nil, event); err != nil {
		t.Fatal(err)
	}
	return r.messenger.log()
}

func (r *rig) choose(t *testing.T, id, text string, linked bool) []string {
	t.Helper()
	event := inlineEvent(linked)
	event.InlineChosen = &unibot.InlineChosenEvent{ResultID: id, Text: text,
		Sent: unibot.SentMessage{Platform: unibot.PlatformTelegram, InlineMessageID: "sent"}}
	if err := r.s.handleInlineChosen(context.Background(), nil, event); err != nil {
		t.Fatal(err)
	}
	r.work(t)
	return r.messenger.log()
}

func TestInlineQueryAnswers(t *testing.T) {
	r := newRig(t)
	expect(t, r.query(t, testURL, false), "inline iq hint:"+textInlineLogin)
	expect(t, r.query(t, "", true), "inline iq hint:"+textInlineHint)
	expect(t, r.query(t, "https://example.com/", true), "inline iq hint:"+textInlineHint)
	expect(t, r.query(t, "https://www.instagram.com/share/reel/abc", true), "inline iq hint:"+textInlineShare)
	expect(t, r.query(t, "https://www.instagram.com/someone/", true), "inline iq hint:"+textUnsupported)
	expect(t, r.query(t, "look "+testURL, true), "inline iq download")
	if r.extractor.calls != 0 {
		t.Fatalf("typing asked Instagram %d times", r.extractor.calls)
	}

	r.cache.rows[Link{Code: testCode}] = CachedVideo{File: unibot.VideoFile{ID: "old", Kind: unibot.VideoKindVideo}, Caption: "c"}
	expect(t, r.query(t, testURL, true), "inline iq cached file:old")
	r.messenger.fail = func(_ string, v unibot.Video) error {
		if v.File.ID == "old" {
			return unibot.ErrStaleFile
		}
		return nil
	}
	expect(t, r.query(t, testURL, true), "inline iq cached file:old", "inline iq download")
	if len(r.cache.rows) != 0 {
		t.Fatal("the stale file is still cached")
	}
}

func TestInlineChosenBecomesVideo(t *testing.T) {
	// Telegram downloads a small video itself; nothing reaches the private chat.
	r := newRig(t)
	r.s.size = func(context.Context, string) (int64, error) { return 1 << 20, nil }
	expect(t, r.choose(t, inlineDownload, testURL, true), "replace sent url:best.mp4")

	// Unknown size: uploaded through the private chat.
	r = newRig(t)
	expect(t, r.choose(t, inlineDownload, testURL, true),
		"sendVideo 42 path silent=true", "replace sent file:new", "delete video")
	// Another request made meanwhile filled the cache.
	expect(t, r.choose(t, inlineDownload, testURL, true), "replace sent file:new")

	r = newRig(t)
	r.extractor.err = extract.ErrUnavailable
	expect(t, r.choose(t, inlineDownload, testURL, true), "edit sent "+textUnavailable+"\n"+testURL)
	expect(t, r.choose(t, inlineCached, testURL, true))
	expect(t, r.choose(t, inlineDownload, testURL, false), "edit sent "+textStranger)
}

func TestInlineChosenRefusals(t *testing.T) {
	r := newRig(t)
	r.s.stopped = true
	expect(t, r.choose(t, inlineDownload, testURL, true), "edit sent "+textInterrupted+"\n"+testURL)
	r = newRig(t)
	r.s.queued = queueSize
	expect(t, r.choose(t, inlineDownload, testURL, true), "edit sent "+textQueueFull+"\n"+testURL)
}
