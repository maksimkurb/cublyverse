package instagram

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/maksimkurb/cublyverse/internal/bot"
	"github.com/maksimkurb/cublyverse/internal/features/instagram/extract"
	unibot "github.com/maksimkurb/cublyverse/unibot"
)

const (
	testCode = "AAAAAAA"
	testURL  = "https://www.instagram.com/p/AAAAAAA/"
)

// fakeMessenger records every call as one line.
type fakeMessenger struct {
	mu     sync.Mutex
	calls  []string
	videos []unibot.Video
	// messages are the texts that were sent or edited.
	messages []unibot.Message
	// fail returns the error of a call, by its name.
	fail  func(call string, v unibot.Video) error
	next  int
	noted chan struct{}
}

func (f *fakeMessenger) record(line string, v unibot.Video) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls = append(f.calls, line)
	if f.fail != nil {
		name, _, _ := strings.Cut(line, " ")
		return f.fail(name, v)
	}
	return nil
}

// textLine notes a text; the explanation of a failure is shortened to «reason».
func (f *fakeMessenger) textLine(call string, m unibot.Message) string {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.messages = append(f.messages, m)
	if strings.HasPrefix(m.Text, textReason) {
		return call + " reason"
	}
	return call + " " + m.Text
}

func source(v unibot.Video) string {
	switch {
	case v.Path != "":
		return "path"
	case v.URL != "":
		return "url:" + v.URL[strings.LastIndex(v.URL, "/")+1:]
	default:
		return "file:" + v.File.ID
	}
}

func (f *fakeMessenger) AnswerMention(_ context.Context, _ unibot.Platform, q string, m unibot.Message) (unibot.SentMessage, error) {
	err := f.record("answer "+q+" "+m.Text, unibot.Video{})
	return unibot.SentMessage{InlineMessageID: "inline"}, err
}

func (f *fakeMessenger) AnswerMentionVideo(_ context.Context, _ unibot.Platform, q string, v unibot.Video) (unibot.SentMessage, error) {
	err := f.record("answerVideo "+q+" "+source(v), v)
	return unibot.SentMessage{InlineMessageID: "inline"}, err
}

func (f *fakeMessenger) SendVideo(_ context.Context, to unibot.Address, v unibot.Video) (unibot.SentMessage, unibot.VideoFile, error) {
	f.mu.Lock()
	f.videos = append(f.videos, v)
	f.mu.Unlock()
	if v.Path != "" {
		if _, err := os.Stat(v.Path); err != nil {
			return unibot.SentMessage{}, unibot.VideoFile{}, err
		}
	}
	if err := f.record(fmt.Sprintf("sendVideo %s %s silent=%v", to.ConversationID, source(v), v.Silent), v); err != nil {
		return unibot.SentMessage{}, unibot.VideoFile{}, err
	}
	file := v.File
	if v.URL != "" {
		file = unibot.VideoFile{ID: "by-url", Kind: unibot.VideoKindVideo}
	}
	if file.ID == "" {
		file = unibot.VideoFile{ID: "new", Kind: unibot.VideoKindVideo}
	}
	return unibot.SentMessage{ConversationID: to.ConversationID, RemoteMessageID: "video"}, file, nil
}

func (f *fakeMessenger) ReplaceWithVideo(_ context.Context, sent unibot.SentMessage, v unibot.Video) error {
	f.mu.Lock()
	f.videos = append(f.videos, v)
	f.mu.Unlock()
	return f.record("replace "+sent.InlineMessageID+" "+source(v), v)
}

func (f *fakeMessenger) SendToAddress(_ context.Context, to unibot.Address, m unibot.Message) (unibot.SentMessage, error) {
	err := f.record(f.textLine("send "+to.ConversationID, m), unibot.Video{})
	return unibot.SentMessage{ConversationID: to.ConversationID, RemoteMessageID: "text"}, err
}

func (f *fakeMessenger) Edit(ctx context.Context, sent unibot.SentMessage, m unibot.Message) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	return f.record(f.textLine("edit "+sent.InlineMessageID+sent.RemoteMessageID, m), unibot.Video{})
}

func (f *fakeMessenger) Delete(_ context.Context, sent unibot.SentMessage) error {
	return f.record("delete "+sent.InlineMessageID+sent.RemoteMessageID, unibot.Video{})
}

func (f *fakeMessenger) log() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	out := f.calls
	f.calls = nil
	return out
}

type fakeExtractor struct {
	mu    sync.Mutex
	post  extract.Post
	err   error
	calls int
	block bool
}

func (f *fakeExtractor) Name() string { return "fake" }
func (f *fakeExtractor) Extract(ctx context.Context, _ string) (extract.Post, error) {
	f.mu.Lock()
	f.calls++
	post, err, block := f.post, f.err, f.block
	f.mu.Unlock()
	if block {
		<-ctx.Done()
		return extract.Post{}, ctx.Err()
	}
	return post, err
}

type memoryCache struct {
	mu   sync.Mutex
	rows map[Link]CachedVideo
}

func (c *memoryCache) Get(_ context.Context, l Link) (CachedVideo, bool, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	v, ok := c.rows[l]
	return v, ok, nil
}

func (c *memoryCache) Put(_ context.Context, l Link, v CachedVideo) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.rows[l] = v
	return nil
}

func (c *memoryCache) Delete(_ context.Context, l Link) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	delete(c.rows, l)
	return nil
}

type fakeBindings []unibot.Binding

func (b fakeBindings) Bindings(context.Context, unibot.PrincipalID) ([]unibot.Binding, error) {
	return b, nil
}

type rig struct {
	s         *Service
	messenger *fakeMessenger
	extractor *fakeExtractor
	cache     *memoryCache
	now       time.Time
	downloads []string
}

func newRig(t *testing.T) *rig {
	t.Helper()
	r := &rig{
		messenger: &fakeMessenger{},
		extractor: &fakeExtractor{post: extract.Post{Author: "invented.author", Items: []extract.Item{
			{VideoURLs: []string{"https://v.fbcdn.net/best.mp4", "https://v.fbcdn.net/low.mp4"}},
		}}},
		cache: &memoryCache{rows: map[Link]CachedVideo{}},
		now:   time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC),
	}
	r.s = New(Options{
		Extractor: r.extractor, Cache: r.cache,
		Bindings: fakeBindings{{PrincipalID: "u1", Platform: unibot.PlatformTelegram, RemoteUserID: "42", ConversationID: "42"}},
		Logger:   slog.New(slog.NewTextHandler(io.Discard, nil)),
	})
	r.s.AttachMessenger(r.messenger)
	r.s.tempRoot = t.TempDir()
	r.s.pause = 0
	r.s.now = func() time.Time { return r.now }
	// The size is unknown unless a test says otherwise, so videos are uploaded.
	r.s.size = func(context.Context, string) (int64, error) { return 0, errors.New("unknown") }
	r.s.download = func(_ context.Context, url, path string) (int64, error) {
		r.downloads = append(r.downloads, url)
		return 3, os.WriteFile(path, []byte("mp4"), 0o600)
	}
	r.s.probe = func(context.Context, string) (videoInfo, error) {
		return videoInfo{Width: 720, Height: 1280, Duration: time.Second, HasAudio: true}, nil
	}
	return r
}

// work processes the queued tasks and checks that no temporary file is left.
func (r *rig) work(t *testing.T) {
	t.Helper()
	for {
		select {
		case task := <-r.s.jobs:
			r.s.run(context.Background(), task)
		default:
			entries, err := os.ReadDir(r.s.tempRoot)
			if err != nil || len(entries) != 0 {
				t.Fatalf("temporary files are left: %v %v", entries, err)
			}
			return
		}
	}
}

func request(queryID string) Request {
	return Request{
		Principal: "u1",
		Private:   unibot.Address{Platform: unibot.PlatformTelegram, RemoteUserID: "42", ConversationID: "42"},
		QueryID:   queryID,
		Link:      Link{Code: testCode},
	}
}

func (r *rig) submit(t *testing.T, req Request) []string {
	t.Helper()
	if err := r.s.Submit(context.Background(), req); err != nil {
		t.Fatalf("Submit: %v", err)
	}
	r.work(t)
	return r.messenger.log()
}

func expect(t *testing.T, got []string, want ...string) {
	t.Helper()
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Fatalf("calls:\n%s\nwant:\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
}

const wantCaption = `🎬 @invented.author · <a href="` + testURL + `">Instagram</a>`

func TestUploadRouteBothChats(t *testing.T) {
	r := newRig(t)
	expect(t, r.submit(t, request("q1")),
		"answer q1 ⏳ Скачиваю видео…",
		"sendVideo 42 path silent=true",
		"replace inline file:new",
		"delete video",
	)
	if v := r.messenger.videos[0]; v.Width != 720 || v.Height != 1280 || v.CaptionHTML != wantCaption {
		t.Fatalf("video = %+v", v)
	}
	// The second request is answered from the cache without Instagram.
	expect(t, r.submit(t, request("q2")), "answerVideo q2 file:new")
	expect(t, r.submit(t, request("")), "sendVideo 42 file:new silent=false")
	if r.extractor.calls != 1 {
		t.Fatalf("extractions = %d, want 1", r.extractor.calls)
	}

	r = newRig(t)
	expect(t, r.submit(t, request("")),
		"send 42 ⏳ Скачиваю видео…",
		"sendVideo 42 path silent=false",
		"delete text",
	)
}

func TestStaleFileIDDownloadsAgain(t *testing.T) {
	for _, query := range []string{"q", ""} {
		r := newRig(t)
		r.cache.rows[Link{Code: testCode}] = CachedVideo{File: unibot.VideoFile{ID: "old", Kind: unibot.VideoKindVideo}, Caption: "c"}
		r.messenger.fail = func(_ string, v unibot.Video) error {
			if v.File.ID == "old" {
				return unibot.ErrStaleFile
			}
			return nil
		}
		calls := r.submit(t, request(query))
		if len(calls) < 3 || r.extractor.calls != 1 {
			t.Fatalf("calls = %q", calls)
		}
		if got := r.cache.rows[Link{Code: testCode}].File.ID; got != "new" {
			t.Fatalf("cached file = %q", got)
		}
	}
}

func TestErrorTexts(t *testing.T) {
	videoless := extract.Post{Items: []extract.Item{{}}}
	tests := []struct {
		name  string
		setup func(*rig)
		text  string
	}{
		{"unavailable", func(r *rig) { r.extractor.err = extract.ErrUnavailable }, textUnavailable},
		{"restricted", func(r *rig) { r.extractor.err = extract.ErrRestricted }, textRestricted},
		{"rate limit", func(r *rig) { r.extractor.err = extract.ErrRateLimited }, textRateLimited},
		{"broken", func(r *rig) { r.extractor.err = extract.ErrBroken }, textFailed},
		{"photo", func(r *rig) { r.extractor.post = videoless }, textNoVideo},
		{"too large", func(r *rig) {
			r.s.download = func(context.Context, string, string) (int64, error) { return 0, errTooLarge }
		}, textTooLarge},
		{"download", func(r *rig) {
			r.s.download = func(context.Context, string, string) (int64, error) { return 0, errors.New("cut") }
		}, textFailed},
		{"probe", func(r *rig) {
			r.s.probe = func(context.Context, string) (videoInfo, error) { return videoInfo{}, errors.New("no") }
		}, textFailed},
		{"blocked", func(r *rig) {
			r.messenger.fail = func(call string, _ unibot.Video) error {
				if call == "sendVideo" {
					return unibot.ErrChatUnavailable
				}
				return nil
			}
		}, textBlocked},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			r := newRig(t)
			tt.setup(r)
			calls := r.submit(t, request("q"))
			want := []string{"edit inline " + tt.text + "\n" + testURL, "send 42 reason"}
			if tt.text == textBlocked { // The private chat is what does not work.
				want = want[:1]
			}
			expect(t, calls[len(calls)-len(want):], want...)
			if last := r.messenger.messages[len(r.messenger.messages)-1]; !strings.Contains(last.Text, tt.text) {
				t.Fatalf("the reason does not explain the failure: %q", last.Text)
			}
			for _, m := range r.messenger.messages[1:] {
				if got, want := len(m.Actions) == 1, tt.text != textNoVideo && tt.text != textTooLarge; got != want {
					t.Fatalf("retry button = %v, want %v under %q", got, want, m.Text)
				}
			}
		})
	}
}

func TestReplaceFailureKeepsTheUpload(t *testing.T) {
	r := newRig(t)
	r.messenger.fail = func(call string, _ unibot.Video) error {
		if call == "replace" {
			return errors.New("no")
		}
		return nil
	}
	expect(t, r.submit(t, request("q")),
		"answer q ⏳ Скачиваю видео…",
		"sendVideo 42 path silent=true",
		"replace inline file:new",
		"edit inline "+textFailed+"\n"+testURL,
		"send 42 reason",
	)
}

func TestTooLargeTakesTheNextVariant(t *testing.T) {
	r := newRig(t)
	download := r.s.download
	r.s.download = func(ctx context.Context, url, path string) (int64, error) {
		if strings.Contains(url, "best") {
			return 0, errTooLarge
		}
		return download(ctx, url, path)
	}
	r.submit(t, request("q"))
	if len(r.downloads) != 1 || !strings.Contains(r.downloads[0], "low") {
		t.Fatalf("downloads = %q", r.downloads)
	}
}

func TestSilentAndCarouselCaption(t *testing.T) {
	r := newRig(t)
	r.extractor.post = extract.Post{Items: []extract.Item{
		{VideoURLs: []string{"https://v.fbcdn.net/1.mp4"}}, {}, {VideoURLs: []string{"https://v.fbcdn.net/3.mp4"}},
	}}
	r.s.probe = func(context.Context, string) (videoInfo, error) { return videoInfo{Width: 1, Height: 1}, nil }
	req := request("q")
	req.Link.Slide = 3
	r.submit(t, req)
	want := `🎬 <a href="` + testURL + `">Видео из Instagram</a>` + "\nВидео 2 из 2\n" + captionSilent
	if got := r.messenger.videos[0].CaptionHTML; got != want {
		t.Fatalf("caption = %q", got)
	}
	if !strings.HasSuffix(r.downloads[0], "3.mp4") {
		t.Fatalf("downloads = %q", r.downloads)
	}
}

func TestLimits(t *testing.T) {
	r := newRig(t)
	r.extractor.err = extract.ErrUnavailable
	for range burstLimit {
		r.submit(t, request("q"))
	}
	r.now = r.now.Add(4 * time.Minute)
	expect(t, r.submit(t, request("q")), "answer q Слишком много видео подряд. Попробуйте через 6 мин.\n"+testURL)
	r.now = r.now.Add(7 * time.Minute)
	if calls := r.submit(t, request("q")); calls[0] != "answer q "+textLoading {
		t.Fatalf("calls = %q", calls)
	}

	// The day limit outlasts the burst window.
	for range dayLimit {
		r.now = r.now.Add(2 * time.Minute)
		r.submit(t, request("q"))
	}
	if calls := r.submit(t, request("q")); !strings.Contains(calls[0], "Слишком много") {
		t.Fatalf("calls = %q", calls)
	}
}

func TestQueueFull(t *testing.T) {
	r := newRig(t)
	for i := range queueSize {
		req := request("q")
		req.Principal = unibot.PrincipalID(fmt.Sprint(i))
		if err := r.s.Submit(context.Background(), req); err != nil {
			t.Fatalf("Submit: %v", err)
		}
	}
	r.messenger.log()
	if err := r.s.Submit(context.Background(), request("q")); err != nil {
		t.Fatalf("Submit: %v", err)
	}
	expect(t, r.messenger.log(), "answer q "+textQueueFull+"\n"+testURL)
}

func TestShutdownSaysInterrupted(t *testing.T) {
	r := newRig(t)
	r.extractor.block = true
	for i := range 4 {
		req := request(fmt.Sprint("q", i))
		if err := r.s.Submit(context.Background(), req); err != nil {
			t.Fatalf("Submit: %v", err)
		}
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error)
	go func() { done <- r.s.Run(ctx) }()
	time.Sleep(20 * time.Millisecond)
	r.messenger.log()
	cancel()
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("Run: %v", err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("Run did not stop")
	}
	want := "edit inline " + textInterrupted + "\n" + testURL
	calls := r.messenger.log()
	if len(calls) != 4 {
		t.Fatalf("calls = %q", calls)
	}
	for _, call := range calls {
		if call != want {
			t.Fatalf("call = %q", call)
		}
	}
	if err := r.s.Submit(context.Background(), request("late")); err != nil {
		t.Fatalf("Submit: %v", err)
	}
	expect(t, r.messenger.log(), "answer late "+textInterrupted+"\n"+testURL)
}

func TestRunRemovesLeftovers(t *testing.T) {
	r := newRig(t)
	for _, name := range []string{tempPrefix + "1", "cublyverse-ytdlp-2", "other"} {
		if err := os.Mkdir(r.s.tempRoot+"/"+name, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if err := r.s.Run(ctx); err != nil {
		t.Fatalf("Run: %v", err)
	}
	entries, err := os.ReadDir(r.s.tempRoot)
	if err != nil || len(entries) != 1 || entries[0].Name() != "other" {
		t.Fatalf("left: %v %v", entries, err)
	}
}

// TestBotRouting covers the table of section 2.4 and the private chat.
func TestBotRouting(t *testing.T) {
	reel := "https://www.instagram.com/reel/AAAAAAA/"
	hint := "answer q Пришлите ссылку на видео: @test_bot https://www.instagram.com/reel/…"
	loading := "answer q " + textLoading
	mention := func(m unibot.MentionEvent) unibot.ResolvedEvent {
		m.QueryID, m.BotName = "q", "test_bot"
		return unibot.ResolvedEvent{
			Event:       unibot.Event{Kind: unibot.EventMention, Platform: unibot.PlatformTelegram, RemoteUserID: "42", Mention: &m},
			PrincipalID: "u1", Linked: true,
		}
	}
	message := func(platform unibot.Platform, links ...string) unibot.ResolvedEvent {
		return unibot.ResolvedEvent{
			Event: unibot.Event{
				Kind: unibot.EventMessage, Platform: platform, RemoteUserID: "42", ConversationID: "42",
				Message: &unibot.IncomingMessage{Text: "x", Links: links},
			},
			PrincipalID: "u1", Linked: true,
		}
	}
	stranger := mention(unibot.MentionEvent{Mentioned: true, Links: []string{reel}})
	stranger.Linked, stranger.PrincipalID = false, ""

	tests := []struct {
		name  string
		event unibot.ResolvedEvent
		want  []string
	}{
		{"no mention", mention(unibot.MentionEvent{Links: []string{reel}}), nil},
		{"reply to the bot without mention", mention(unibot.MentionEvent{ReplyToSelf: true, ReplyLinks: []string{reel}}), nil},
		{"own link", mention(unibot.MentionEvent{Mentioned: true, Links: []string{"https://example.com", reel}}), []string{loading}},
		{"own link in a reply to the bot", mention(unibot.MentionEvent{Mentioned: true, ReplyToSelf: true, Links: []string{reel}}), []string{loading}},
		{"link of the replied message", mention(unibot.MentionEvent{Mentioned: true, ReplyLinks: []string{reel}}), []string{loading}},
		{"mention in a reply to the bot", mention(unibot.MentionEvent{Mentioned: true, ReplyToSelf: true, ReplyLinks: []string{reel}}), nil},
		{"no link", mention(unibot.MentionEvent{Mentioned: true}), []string{hint}},
		{"share link", mention(unibot.MentionEvent{Mentioned: true, Links: []string{"https://www.instagram.com/share/reel/x"}}), []string{"answer q " + textShareLink}},
		{"story", mention(unibot.MentionEvent{Mentioned: true, Links: []string{"https://www.instagram.com/stories/a/1"}}), []string{"answer q " + textUnsupported}},
		{"stranger", stranger, nil},
		{"private link", message(unibot.PlatformTelegram, reel), []string{"send 42 " + textLoading}},
		{"private share link", message(unibot.PlatformTelegram, "https://instagram.com/share/x"), []string{"send 42 " + textShareLink}},
		{"private other link", message(unibot.PlatformTelegram, "https://example.com"), nil},
		{"matrix", message(unibot.PlatformMatrix, reel), nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			r := newRig(t)
			router := bot.NewRouter()
			NewFeature(r.s).RegisterBot(router)
			router.Fallback(func(context.Context, *unibot.Context, unibot.ResolvedEvent) error { return nil })
			if err := router.Handle(context.Background(), nil, tt.event); err != nil {
				t.Fatalf("Handle: %v", err)
			}
			expect(t, r.messenger.log(), tt.want...)
		})
	}
}
