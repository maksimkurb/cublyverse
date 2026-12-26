package unibot

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"
	"unicode/utf8"
)

// VideoKind is how the messenger stored a video. The kind of a stored file
// cannot change when it is sent again.
type VideoKind string

const (
	VideoKindVideo     VideoKind = "video"
	VideoKindAnimation VideoKind = "animation"
)

// VideoFile is a video that already lives in the messenger.
type VideoFile struct {
	ID   string
	Kind VideoKind
}

// MaxVideoCaptionRunes bounds the visible text of a video caption.
const MaxVideoCaptionRunes = 1024

// Video is a video message: exactly one of File, Path and URL is set.
type Video struct {
	File VideoFile
	// Path is a local MP4 file to upload.
	Path string
	// URL is an https address the messenger downloads the video from itself.
	// It may be secret or short-lived: transports keep it out of errors.
	URL           string
	Width, Height int
	Duration      time.Duration
	// CaptionHTML uses the subset of ValidateHTML.
	CaptionHTML string
	// Silent sends without a notification.
	Silent bool
}

// Validate checks the source and the caption.
func (v Video) Validate() error {
	sources := 0
	for _, source := range []string{v.File.ID, v.Path, v.URL} {
		if source != "" {
			sources++
		}
	}
	if sources != 1 {
		return errors.New("video needs exactly one of a file id, a path and a url")
	}
	if v.URL != "" && !strings.HasPrefix(v.URL, "https://") {
		return errors.New("video url must be https")
	}
	if v.File.ID != "" && v.File.Kind != VideoKindVideo && v.File.Kind != VideoKindAnimation {
		return fmt.Errorf("unknown video kind %q", v.File.Kind)
	}
	if err := ValidateHTML(v.CaptionHTML); err != nil {
		return fmt.Errorf("invalid caption: %w", err)
	}
	if n := utf8.RuneCountInString(HTMLToText(v.CaptionHTML)); n > MaxVideoCaptionRunes {
		return fmt.Errorf("caption is %d characters, max %d", n, MaxVideoCaptionRunes)
	}
	return nil
}

var (
	// ErrStaleFile: the messenger no longer accepts VideoFile.ID.
	ErrStaleFile = errors.New("messenger file is no longer valid")
	// ErrChatUnavailable: the user blocked the bot or never started the chat.
	ErrChatUnavailable = errors.New("chat is unavailable")
	// ErrURLRejected: the messenger could not use Video.URL, for example it
	// failed to download it. Uploading the file may still work.
	ErrURLRejected = errors.New("messenger could not use the video url")
)

// VideoTransport is an optional Transport capability: it sends videos.
type VideoTransport interface {
	// SendVideo returns the stored file, which later sends can reuse.
	SendVideo(ctx context.Context, address Address, video Video) (SentMessage, VideoFile, error)
	// ReplaceWithVideo turns a sent message into a video; Video.File and
	// Video.URL are accepted.
	ReplaceWithVideo(ctx context.Context, sent SentMessage, video Video) error
}

// MentionAnswerer is an optional Transport capability: it answers a mention in
// a chat the bot is not a member of. A mention can be answered once.
type MentionAnswerer interface {
	AnswerMention(ctx context.Context, queryID string, message Message) (SentMessage, error)
	AnswerMentionVideo(ctx context.Context, queryID string, video Video) (SentMessage, error)
}

// SendVideo sends a video to one chat.
func (r *Runtime) SendVideo(ctx context.Context, address Address, video Video) (SentMessage, VideoFile, error) {
	if err := video.Validate(); err != nil {
		return SentMessage{}, VideoFile{}, err
	}
	sender, err := videoTransport(r, address.Platform)
	if err != nil {
		return SentMessage{}, VideoFile{}, err
	}
	return sender.SendVideo(ctx, address, video)
}

// ReplaceWithVideo turns an already sent message into a video.
func (r *Runtime) ReplaceWithVideo(ctx context.Context, sent SentMessage, video Video) error {
	if err := video.Validate(); err != nil {
		return err
	}
	if video.Path != "" {
		return errors.New("a message cannot be replaced with an upload")
	}
	sender, err := videoTransport(r, sent.Platform)
	if err != nil {
		return err
	}
	return sender.ReplaceWithVideo(ctx, sent, video)
}

// AnswerMention answers a mention with a message.
func (r *Runtime) AnswerMention(ctx context.Context, platform Platform, queryID string, message Message) (SentMessage, error) {
	if err := message.Validate(); err != nil {
		return SentMessage{}, err
	}
	answerer, err := mentionAnswerer(r, platform)
	if err != nil {
		return SentMessage{}, err
	}
	return answerer.AnswerMention(ctx, queryID, message)
}

// AnswerMentionVideo answers a mention with a stored video.
func (r *Runtime) AnswerMentionVideo(ctx context.Context, platform Platform, queryID string, video Video) (SentMessage, error) {
	if err := video.Validate(); err != nil {
		return SentMessage{}, err
	}
	if video.File.ID == "" {
		return SentMessage{}, errors.New("a mention can only be answered with a stored video")
	}
	answerer, err := mentionAnswerer(r, platform)
	if err != nil {
		return SentMessage{}, err
	}
	return answerer.AnswerMentionVideo(ctx, queryID, video)
}

func videoTransport(r *Runtime, platform Platform) (VideoTransport, error) {
	transport, err := r.transport(platform)
	if err != nil {
		return nil, err
	}
	sender, ok := transport.(VideoTransport)
	if !ok {
		return nil, fmt.Errorf("%s does not support videos", platform)
	}
	return sender, nil
}

func mentionAnswerer(r *Runtime, platform Platform) (MentionAnswerer, error) {
	transport, err := r.transport(platform)
	if err != nil {
		return nil, err
	}
	answerer, ok := transport.(MentionAnswerer)
	if !ok {
		return nil, fmt.Errorf("%s does not support mentions", platform)
	}
	return answerer, nil
}
