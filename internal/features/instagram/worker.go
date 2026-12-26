package instagram

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"os"
	"path/filepath"
	"runtime/debug"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/maksimkurb/cublyverse/internal/features/instagram/extract"
	unibot "github.com/maksimkurb/cublyverse/unibot"
)

const (
	// stopGrace bounds all goodbye messages of a shutdown together.
	stopGrace = 5 * time.Second
	// finishTimeout bounds the last messages of one task.
	finishTimeout = 30 * time.Second
	// urlSendTimeout bounds one request during which Telegram downloads the
	// video itself.
	urlSendTimeout = 60 * time.Second
	tempPrefix     = "cublyverse-instagram-"
	maxAuthor      = 64
)

var errNoVideo = errors.New("the post has no video")

// Name implements feature.Job.
func (s *Service) Name() string { return "instagram.download" }

// Run downloads queued videos until ctx is cancelled; the queued and running
// ones then say that they were interrupted.
func (s *Service) Run(ctx context.Context) error {
	s.removeLeftovers()
	s.mu.Lock()
	s.stopped, s.stopBy = false, time.Time{}
	s.mu.Unlock()

	var wg sync.WaitGroup
	for range workers {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for {
				select {
				case <-ctx.Done():
					return
				case t := <-s.jobs:
					s.run(ctx, t)
				}
			}
		}()
	}

	<-ctx.Done()
	s.mu.Lock()
	s.stopped = true
	s.mu.Unlock()
	for drained := false; !drained; {
		select {
		case t := <-s.jobs:
			s.run(ctx, t)
		default:
			drained = true
		}
	}
	wg.Wait()
	return nil
}

// removeLeftovers deletes the temporary directories of a killed process.
func (s *Service) removeLeftovers() {
	root := s.tempRoot
	if root == "" {
		root = os.TempDir()
	}
	entries, err := os.ReadDir(root)
	if err != nil {
		return
	}
	for _, entry := range entries {
		name := entry.Name()
		if entry.IsDir() && (strings.HasPrefix(name, tempPrefix) || strings.HasPrefix(name, "cublyverse-ytdlp-")) {
			if err := os.RemoveAll(filepath.Join(root, name)); err != nil {
				s.logger.Warn("instagram: remove old temporary directory failed", slog.String("error", err.Error()))
			}
		}
	}
}

// run handles one queued task; ctx is the context of the job.
func (s *Service) run(ctx context.Context, t task) {
	s.mu.Lock()
	s.queued--
	m := s.messenger
	s.mu.Unlock()

	var st stats
	defer func() {
		if recovered := recover(); recovered != nil {
			s.logger.Error("instagram task panicked", slog.Any("panic", recovered), slog.String("stack", string(debug.Stack())))
			s.fail(ctx, m, t, st, fmt.Errorf("panic: %v", recovered))
		}
	}()

	if err := ctx.Err(); err != nil {
		s.fail(ctx, m, t, st, err)
		return
	}
	taskCtx, cancel := context.WithTimeout(ctx, taskTimeout)
	defer cancel()
	if err := s.process(taskCtx, m, t, &st); err != nil {
		s.fail(ctx, m, t, st, err)
		return
	}
	s.logDone(ctx, t.Request, st)
}

// fail turns the loading message into the text of the error.
func (s *Service) fail(ctx context.Context, m Messenger, t task, st stats, err error) {
	text, retry := textFailed, true
	switch {
	case ctx.Err() != nil:
		text = textInterrupted
	case errors.Is(err, extract.ErrUnavailable):
		text = textUnavailable
	case errors.Is(err, extract.ErrRestricted):
		text = textRestricted
	case errors.Is(err, extract.ErrRateLimited):
		text = textRateLimited
	case errors.Is(err, errTooLarge):
		text, retry = textTooLarge, false
	case errors.Is(err, errNoVideo):
		text, retry = textNoVideo, false
	case errors.Is(err, unibot.ErrChatUnavailable):
		text = textBlocked
	}
	s.logFailed(context.WithoutCancel(ctx), t.Request, st, err)
	editCtx, cancel := s.finishContext(ctx)
	defer cancel()
	short, full := errorMessage(text, t.Link), reasonMessage(text, t.Link, err)
	if retry {
		short, full = withRetry(short, t.Request, t.loading), withRetry(full, t.Request, t.loading)
	}
	// In a chat with other people the details would be noise: the caller gets
	// them in the private chat.
	interrupted := ctx.Err() != nil
	shown := short
	if !t.elsewhere() && !interrupted {
		shown = full
	}
	if editErr := m.Edit(editCtx, t.loading, shown); editErr != nil {
		s.logger.WarnContext(editCtx, "instagram: show the error failed", slog.String("error", editErr.Error()))
	}
	if t.elsewhere() && !interrupted && !errors.Is(err, unibot.ErrChatUnavailable) {
		if _, sendErr := m.SendToAddress(editCtx, t.Private, full); sendErr != nil {
			s.logger.WarnContext(editCtx, "instagram: send the reason failed", slog.String("error", sendErr.Error()))
		}
	}
}

// finishContext is for the last messages of a task, which must survive the
// cancellation of ctx. At shutdown all tasks share one deadline.
func (s *Service) finishContext(ctx context.Context) (context.Context, context.CancelFunc) {
	if ctx.Err() == nil {
		return context.WithTimeout(context.WithoutCancel(ctx), finishTimeout)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.stopBy.IsZero() {
		s.stopBy = time.Now().Add(stopGrace)
	}
	return context.WithDeadline(context.WithoutCancel(ctx), s.stopBy)
}

// process delivers the video of one task.
func (s *Service) process(ctx context.Context, m Messenger, t task, st *stats) error {
	// An earlier task may have uploaded the same post meanwhile.
	if cached, ok := s.cached(ctx, t.Link); ok {
		err := s.deliverCached(ctx, m, t, cached)
		if !errors.Is(err, unibot.ErrStaleFile) {
			st.cacheHit, st.route = true, "file_id"
			return err
		}
		s.forget(ctx, t.Link)
	}
	if entry, ok := s.urls.get(t.Link, s.now()); ok {
		st.cacheHit = true
		err := s.deliverURL(ctx, m, t, entry.url, entry.caption, st)
		if !s.tryOtherRoute(ctx, t, err) {
			return err
		}
		s.urls.drop(t.Link)
		st.cacheHit = false
	}

	post, err := s.extractPost(ctx, t.Link.Code, st)
	if err != nil {
		return err
	}
	item, number, total := pickVideo(post, t.Link.Slide)
	if item == nil {
		return errNoVideo
	}
	many := len(post.Items) > 1

	// Telegram downloads a small video itself. Without a known size the file
	// is downloaded and uploaded by us.
	address := item.VideoURLs[0]
	if size, err := s.size(ctx, address); err == nil && size <= maxURLBytes {
		st.bytes = size
		// Sizes and duration are left to Telegram: yt-dlp does not report them.
		err := s.deliverURL(ctx, m, t, address, caption(post.Author, t.Link, number, total, many, item.NoAudio), st)
		if !s.tryOtherRoute(ctx, t, err) {
			return err
		}
		s.logger.InfoContext(ctx, "instagram: uploading after the address was not accepted", slog.String("error", err.Error()))
	} else if ctx.Err() != nil {
		return ctx.Err()
	}
	st.route = "upload"

	dir, err := os.MkdirTemp(s.tempRoot, tempPrefix+"*")
	if err != nil {
		return fmt.Errorf("temporary directory: %w", err)
	}
	defer os.RemoveAll(dir)

	started := time.Now()
	path, err := s.fetch(ctx, item.VideoURLs, dir, st)
	st.download = time.Since(started)
	if err != nil {
		return err
	}
	info, err := s.probe(ctx, path)
	if err != nil {
		return err
	}
	text := caption(post.Author, t.Link, number, total, many, !info.HasAudio)

	started = time.Now()
	uploaded, file, err := m.SendVideo(ctx, t.Private, unibot.Video{
		Path: path, Width: info.Width, Height: info.Height, Duration: info.Duration,
		CaptionHTML: text, Silent: t.elsewhere(),
	})
	st.upload = time.Since(started)
	if err != nil {
		// In the private chat a sent message is the answer itself, even when
		// its file cannot be remembered.
		if !t.elsewhere() && uploaded.RemoteMessageID != "" {
			s.remove(ctx, m, t.loading)
		}
		return err
	}
	cached := CachedVideo{File: file, Caption: text}
	if err := s.cache.Put(context.WithoutCancel(ctx), t.Link, cached); err != nil {
		s.logger.WarnContext(ctx, "instagram cache write failed", slog.String("error", err.Error()))
	}

	if !t.elsewhere() {
		s.remove(ctx, m, t.loading)
		return nil
	}
	// The uploaded message stays when the replacement fails: the caller then
	// still has the video.
	if err := m.ReplaceWithVideo(ctx, t.loading, unibot.Video{File: file, CaptionHTML: text}); err != nil {
		return fmt.Errorf("replace the loading message: %w", err)
	}
	s.remove(ctx, m, uploaded)
	return nil
}

// deliverURL hands the CDN address to the messenger. A message elsewhere is
// replaced directly; nothing goes through the private chat of the caller.
func (s *Service) deliverURL(ctx context.Context, m Messenger, t task, address, text string, st *stats) error {
	st.route = "url"
	callCtx, cancel := context.WithTimeout(ctx, urlSendTimeout)
	defer cancel()
	video := unibot.Video{URL: address, CaptionHTML: text}
	started := time.Now()
	defer func() { st.upload = time.Since(started) }()

	if t.elsewhere() {
		if err := m.ReplaceWithVideo(callCtx, t.loading, video); err != nil {
			return err
		}
		// No file id comes back, so only the address can be remembered.
		s.urls.put(t.Link, address, text, s.now())
		return nil
	}
	sent, file, err := m.SendVideo(callCtx, t.Private, video)
	if err != nil {
		if sent.RemoteMessageID != "" {
			s.remove(ctx, m, t.loading)
		}
		return err
	}
	if err := s.cache.Put(context.WithoutCancel(ctx), t.Link, CachedVideo{File: file, Caption: text}); err != nil {
		s.logger.WarnContext(ctx, "instagram cache write failed", slog.String("error", err.Error()))
	}
	s.urls.drop(t.Link)
	s.remove(ctx, m, t.loading)
	return nil
}

// tryOtherRoute reports whether a failed delivery by address should go on with
// another source. It must not when the upload would fail the same way, and in
// the private chat it must not when the video may have arrived: a second
// sendVideo would send it twice. A message elsewhere can be replaced again safely.
func (s *Service) tryOtherRoute(ctx context.Context, t task, err error) bool {
	if err == nil || ctx.Err() != nil {
		return false
	}
	if errors.Is(err, unibot.ErrURLRejected) {
		return true
	}
	var netErr net.Error
	unknown := errors.Is(err, context.DeadlineExceeded) || errors.As(err, &netErr) ||
		errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF)
	return t.elsewhere() && unknown
}

func (s *Service) deliverCached(ctx context.Context, m Messenger, t task, cached CachedVideo) error {
	video := unibot.Video{File: cached.File, CaptionHTML: cached.Caption}
	if t.elsewhere() {
		return m.ReplaceWithVideo(ctx, t.loading, video)
	}
	if _, _, err := m.SendVideo(ctx, t.Private, video); err != nil {
		return err
	}
	s.remove(ctx, m, t.loading)
	return nil
}

// remove deletes a helper message; a failure only leaves it in the chat.
func (s *Service) remove(ctx context.Context, m Messenger, sent unibot.SentMessage) {
	deleteCtx, cancel := s.finishContext(ctx)
	defer cancel()
	if err := m.Delete(deleteCtx, sent); err != nil {
		s.logger.WarnContext(deleteCtx, "instagram: delete a message failed", slog.String("error", err.Error()))
	}
}

// extractPost runs one extraction at a time with a pause between them, so
// Instagram is not hammered.
func (s *Service) extractPost(ctx context.Context, code string, st *stats) (extract.Post, error) {
	select {
	case s.extracting <- struct{}{}:
		defer func() { <-s.extracting }()
	case <-ctx.Done():
		return extract.Post{}, ctx.Err()
	}
	if wait := time.Until(s.lastExtract.Add(s.pause)); wait > 0 {
		select {
		case <-time.After(wait):
		case <-ctx.Done():
			return extract.Post{}, ctx.Err()
		}
	}
	started := time.Now()
	post, err := s.extractor.Extract(ctx, code)
	s.lastExtract = time.Now()
	st.extract = s.lastExtract.Sub(started)
	return post, err
}

// fetch downloads the best variant that fits the size limit.
func (s *Service) fetch(ctx context.Context, urls []string, dir string, st *stats) (string, error) {
	var err error
	for i, address := range urls {
		path := filepath.Join(dir, fmt.Sprintf("%d.mp4", i))
		var size int64
		if size, err = s.download(ctx, address, path); err == nil {
			st.bytes = size
			return path, nil
		}
		if !errors.Is(err, errTooLarge) {
			return "", err
		}
		_ = os.Remove(path)
	}
	return "", err
}

// pickVideo returns the asked slide when it is a video, else the first video,
// with its number among the videos and their count.
func pickVideo(post extract.Post, slide int) (item *extract.Item, number, total int) {
	for i := range post.Items {
		if len(post.Items[i].VideoURLs) == 0 {
			continue
		}
		total++
		if item == nil || i == slide-1 {
			item, number = &post.Items[i], total
		}
	}
	return item, number, total
}

// caption is the HTML under the video.
func caption(author string, link Link, number, total int, manySlides, silent bool) string {
	text := fmt.Sprintf(captionUnknown, link.URL())
	if author != "" {
		if utf8.RuneCountInString(author) > maxAuthor {
			author = string([]rune(author)[:maxAuthor])
		}
		text = fmt.Sprintf(captionAuthor, unibot.EscapeHTML(author), link.URL())
	}
	if manySlides {
		text += "\n" + fmt.Sprintf(captionSlide, number, total)
	}
	if silent {
		text += "\n" + captionSilent
	}
	return text
}
