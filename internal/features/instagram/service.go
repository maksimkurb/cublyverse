package instagram

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"math"
	"sync"
	"time"

	"github.com/maksimkurb/cublyverse/internal/features/instagram/extract"
	unibot "github.com/maksimkurb/cublyverse/unibot"
)

const (
	workers      = 2
	queueSize    = 16
	taskTimeout  = 4 * time.Minute
	extractPause = 3 * time.Second
)

// Messenger is the part of the messenger runtime the feature needs;
// *unibot.Runtime implements it.
type Messenger interface {
	AnswerInline(ctx context.Context, p unibot.Platform, queryID string, a unibot.InlineAnswer) error
	AnswerMention(ctx context.Context, p unibot.Platform, queryID string, m unibot.Message) (unibot.SentMessage, error)
	AnswerMentionVideo(ctx context.Context, p unibot.Platform, queryID string, v unibot.Video) (unibot.SentMessage, error)
	SendVideo(ctx context.Context, to unibot.Address, v unibot.Video) (unibot.SentMessage, unibot.VideoFile, error)
	ReplaceWithVideo(ctx context.Context, sent unibot.SentMessage, v unibot.Video) error
	SendToAddress(ctx context.Context, to unibot.Address, m unibot.Message) (unibot.SentMessage, error)
	Edit(ctx context.Context, sent unibot.SentMessage, m unibot.Message) error
	Delete(ctx context.Context, sent unibot.SentMessage) error
}

var _ Messenger = (*unibot.Runtime)(nil)

// Bindings lists the messenger accounts of a user; *auth.Service implements it.
type Bindings interface {
	Bindings(ctx context.Context, principal unibot.PrincipalID) ([]unibot.Binding, error)
}

// Request is one asked video.
type Request struct {
	Principal unibot.PrincipalID
	// Private is the private chat of the caller: the video is uploaded there.
	Private unibot.Address
	// QueryID answers a mention.
	QueryID string
	// Message already shows textLoading: the caller sent it through the inline
	// mode or pressed «Повторить попытку» under it.
	Message unibot.SentMessage
	Link    Link
}

// announced reports that Message is set.
func (r Request) announced() bool {
	return r.Message.InlineMessageID != "" || r.Message.RemoteMessageID != ""
}

// elsewhere reports a request from a chat that the bot cannot write to; the
// others came from Private.
func (r Request) elsewhere() bool { return r.QueryID != "" || r.Message.InlineMessageID != "" }

func (r Request) source() string {
	switch {
	case r.QueryID != "":
		return "guest"
	case r.elsewhere():
		return "inline"
	}
	return "private"
}

// Options configure the service.
type Options struct {
	Extractor extract.Extractor
	Cache     Cache
	Bindings  Bindings
	Logger    *slog.Logger
}

type task struct {
	Request
	// loading is the «Скачиваю видео…» message.
	loading unibot.SentMessage
}

// Service answers requests from the cache or queues them for the download job.
type Service struct {
	extractor extract.Extractor
	cache     Cache
	bindings  Bindings
	logger    *slog.Logger

	size     func(ctx context.Context, url string) (int64, error)
	download func(ctx context.Context, url, path string) (int64, error)
	probe    func(ctx context.Context, path string) (videoInfo, error)
	now      func() time.Time
	pause    time.Duration
	// tempRoot holds the temporary directories; empty means os.TempDir().
	tempRoot string

	// extracting is a one-slot lock: one yt-dlp process at a time.
	extracting  chan struct{}
	lastExtract time.Time // guarded by extracting

	jobs chan task
	urls urlCache

	mu        sync.Mutex
	messenger Messenger
	queued    int // reserved or waiting places of the queue
	stopped   bool
	stopBy    time.Time // deadline of the goodbye messages at shutdown
	history   map[string][]time.Time
}

// New returns the service. Without AttachMessenger every request fails.
func New(o Options) *Service {
	if o.Logger == nil {
		o.Logger = slog.Default()
	}
	cdn := newDownloader()
	return &Service{
		extractor: o.Extractor, cache: o.Cache, bindings: o.Bindings, logger: o.Logger,
		size:       cdn.Size,
		download:   cdn.Download,
		probe:      prober{Path: "ffprobe"}.Probe,
		now:        time.Now,
		pause:      extractPause,
		extracting: make(chan struct{}, 1),
		jobs:       make(chan task, queueSize),
		history:    map[string][]time.Time{},
	}
}

// AttachMessenger connects the messenger runtime, which is built after the
// features.
func (s *Service) AttachMessenger(m Messenger) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.messenger = m
}

func (s *Service) attached() Messenger {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.messenger
}

// Submit answers a request at once when it can (cached video or refusal) and
// otherwise says that the video is coming and queues it.
func (s *Service) Submit(ctx context.Context, r Request) error {
	m := s.attached()
	if m == nil {
		return errors.New("instagram: no messenger is attached")
	}
	user := string(r.Principal)

	s.mu.Lock()
	wait := s.userWait(user, s.now())
	s.mu.Unlock()
	if wait > 0 {
		s.logFailed(ctx, r, stats{}, errors.New("user limit"))
		return s.reply(ctx, m, r, fmt.Sprintf(textUserLimit, int(math.Ceil(wait.Minutes()))))
	}

	if done, err := s.answerFromCache(ctx, m, r); done {
		return err
	}

	s.mu.Lock()
	full, stopped := s.queued >= queueSize, s.stopped
	if !full && !stopped {
		s.queued++
		s.history[user] = append(s.history[user], s.now())
	}
	s.mu.Unlock()
	switch {
	case stopped:
		return s.reply(ctx, m, r, textInterrupted)
	case full:
		s.logFailed(ctx, r, stats{}, errors.New("queue is full"))
		return s.reply(ctx, m, r, textQueueFull)
	}

	loading := r.Message
	var err error
	if !r.announced() {
		loading, err = s.send(ctx, m, r, unibot.Message{Text: textLoading})
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if err != nil {
		s.queued--
		return fmt.Errorf("instagram: announce the download: %w", err)
	}
	if s.stopped {
		// The job stopped while the answer was on its way. The lock is held so
		// the goodbye cannot race with the drain of the queue.
		s.queued--
		editCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), stopGrace)
		defer cancel()
		return m.Edit(editCtx, loading, withRetry(errorMessage(textInterrupted, r.Link), r, loading))
	}
	// Never blocks: at most queueSize places are reserved.
	s.jobs <- task{Request: r, loading: loading}
	return nil
}

// answerFromCache sends a stored video. done is false when there is none, or
// the messenger no longer accepts it: the row is then removed.
func (s *Service) answerFromCache(ctx context.Context, m Messenger, r Request) (done bool, err error) {
	cached, ok := s.cached(ctx, r.Link)
	if !ok {
		return false, nil
	}
	video := unibot.Video{File: cached.File, CaptionHTML: cached.Caption}
	switch {
	case r.QueryID != "":
		_, err = m.AnswerMentionVideo(ctx, r.Private.Platform, r.QueryID, video)
	case r.elsewhere():
		err = m.ReplaceWithVideo(ctx, r.Message, video)
	default:
		if _, _, err = m.SendVideo(ctx, r.Private, video); err == nil && r.announced() {
			s.remove(ctx, m, r.Message)
		}
	}
	switch {
	case errors.Is(err, unibot.ErrStaleFile):
		s.forget(ctx, r.Link)
		return false, nil
	case err != nil:
		s.logFailed(ctx, r, stats{cacheHit: true}, err)
		return true, fmt.Errorf("instagram: send cached video: %w", err)
	}
	s.logDone(ctx, r, stats{cacheHit: true, route: "file_id"})
	return true, nil
}

// cached reads the cache; a database failure counts as a miss.
func (s *Service) cached(ctx context.Context, link Link) (CachedVideo, bool) {
	video, ok, err := s.cache.Get(ctx, link)
	if err != nil {
		s.logger.WarnContext(ctx, "instagram cache read failed", slog.String("error", err.Error()))
		return CachedVideo{}, false
	}
	return video, ok
}

func (s *Service) forget(ctx context.Context, link Link) {
	if err := s.cache.Delete(ctx, link); err != nil {
		s.logger.WarnContext(ctx, "instagram cache delete failed", slog.String("error", err.Error()))
	}
}

// send answers the request where it came from.
func (s *Service) send(ctx context.Context, m Messenger, r Request, message unibot.Message) (unibot.SentMessage, error) {
	if r.QueryID != "" {
		return m.AnswerMention(ctx, r.Private.Platform, r.QueryID, message)
	}
	if r.announced() {
		return r.Message, m.Edit(ctx, r.Message, message)
	}
	return m.SendToAddress(ctx, r.Private, message)
}

// reply refuses a request with an error text and the address of the post.
func (s *Service) reply(ctx context.Context, m Messenger, r Request, text string) error {
	message := errorMessage(text, r.Link)
	// The answer to a mention cannot carry buttons.
	if r.QueryID == "" {
		message = withRetry(message, r, r.Message)
	}
	_, err := s.send(ctx, m, r, message)
	return err
}

// errorMessage keeps the link in sight under an error.
func errorMessage(text string, link Link) unibot.Message {
	if link.Code != "" {
		text += "\n" + link.URL()
	}
	return unibot.Message{Text: text}
}

// stats are the fields of the one log event of a request.
type stats struct {
	// route is how the video got to the messenger: file_id, url or upload.
	route                     string
	cacheHit                  bool
	bytes                     int64
	extract, download, upload time.Duration
}

func (s *Service) attrs(r Request, st stats) []any {
	return []any{
		slog.String("source", r.source()),
		slog.String("extractor", s.extractor.Name()),
		slog.Bool("cache_hit", st.cacheHit),
		slog.String("route", st.route),
		slog.Int64("bytes", st.bytes),
		slog.Int64("extract_ms", st.extract.Milliseconds()),
		slog.Int64("download_ms", st.download.Milliseconds()),
		slog.Int64("upload_ms", st.upload.Milliseconds()),
	}
}

func (s *Service) logDone(ctx context.Context, r Request, st stats) {
	s.logger.InfoContext(ctx, "instagram video done", s.attrs(r, st)...)
}

// logFailed is the only place that logs the post code.
func (s *Service) logFailed(ctx context.Context, r Request, st stats, reason error) {
	s.logger.WarnContext(ctx, "instagram video failed", append(s.attrs(r, st),
		slog.String("code", r.Link.Code), slog.String("reason", reason.Error()))...)
}
