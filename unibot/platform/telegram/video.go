package telegram

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime/multipart"
	"os"
	"strconv"
	"strings"
	"time"

	unibot "github.com/maksimkurb/cublyverse/unibot"
)

var (
	_ unibot.VideoTransport  = (*Adapter)(nil)
	_ unibot.MentionAnswerer = (*Adapter)(nil)
)

// SendVideo implements unibot.VideoTransport: a local file is streamed with
// multipart/form-data, a stored one is sent by its file id and an address is
// downloaded by Telegram.
func (a *Adapter) SendVideo(ctx context.Context, address unibot.Address, video unibot.Video) (unibot.SentMessage, unibot.VideoFile, error) {
	var result tgMessage
	var err error
	switch {
	case video.Path != "":
		err = retryFlood(ctx, func() error { return a.uploadVideo(ctx, address, video, &result) })
	case video.URL != "":
		payload := map[string]any{"chat_id": chatIDValue(address.ConversationID), "video": video.URL, "supports_streaming": true}
		addCaption(payload, video.CaptionHTML)
		addDimensions(payload, video)
		if video.Silent {
			payload["disable_notification"] = true
		}
		err = a.callLong(ctx, "sendVideo", payload, &result)
	default:
		method, field := "sendVideo", "video"
		if video.File.Kind == unibot.VideoKindAnimation {
			method, field = "sendAnimation", "animation"
		}
		payload := map[string]any{"chat_id": chatIDValue(address.ConversationID), field: video.File.ID}
		addCaption(payload, video.CaptionHTML)
		if video.Silent {
			payload["disable_notification"] = true
		}
		err = a.callRetrying(ctx, method, payload, &result)
	}
	if err != nil {
		return unibot.SentMessage{}, unibot.VideoFile{}, videoError(err, video)
	}
	sent := unibot.SentMessage{
		Platform:        unibot.PlatformTelegram,
		RemoteUserID:    address.RemoteUserID,
		ConversationID:  address.ConversationID,
		RemoteMessageID: strconv.FormatInt(result.MessageID, 10),
	}
	// A video without sound may come back as an animation.
	switch {
	case result.Video != nil && result.Video.FileID != "":
		return sent, unibot.VideoFile{ID: result.Video.FileID, Kind: unibot.VideoKindVideo}, nil
	case result.Animation != nil && result.Animation.FileID != "":
		return sent, unibot.VideoFile{ID: result.Animation.FileID, Kind: unibot.VideoKindAnimation}, nil
	default:
		return sent, unibot.VideoFile{}, errors.New("telegram sendVideo: the answer has no video file")
	}
}

// uploadVideo streams one file. The body goes through a pipe, so the file is
// never held in memory.
func (a *Adapter) uploadVideo(ctx context.Context, address unibot.Address, video unibot.Video, result *tgMessage) error {
	file, err := os.Open(video.Path)
	if err != nil {
		return fmt.Errorf("open video: %w", err)
	}
	defer file.Close()

	reader, writer := io.Pipe()
	form := multipart.NewWriter(writer)
	req, err := a.newRequest(ctx, "sendVideo", form.FormDataContentType(), reader)
	if err != nil {
		return err
	}
	written := make(chan struct{})
	go func() {
		defer close(written)
		writer.CloseWithError(writeVideoForm(form, file, address, video))
	}()
	err = a.do(a.untimedClient(), req, "sendVideo", result)
	// Unblock the writer when the request ended before reading the whole body.
	_ = reader.CloseWithError(io.ErrClosedPipe)
	<-written
	return err
}

func writeVideoForm(form *multipart.Writer, file io.Reader, address unibot.Address, video unibot.Video) error {
	fields := map[string]string{
		"chat_id":            address.ConversationID,
		"supports_streaming": "true",
	}
	if video.CaptionHTML != "" {
		fields["caption"] = video.CaptionHTML
		fields["parse_mode"] = "HTML"
	}
	if video.Width > 0 && video.Height > 0 {
		fields["width"] = strconv.Itoa(video.Width)
		fields["height"] = strconv.Itoa(video.Height)
	}
	if seconds := int(video.Duration.Round(time.Second) / time.Second); seconds > 0 {
		fields["duration"] = strconv.Itoa(seconds)
	}
	if video.Silent {
		fields["disable_notification"] = "true"
	}
	for name, value := range fields {
		if err := form.WriteField(name, value); err != nil {
			return err
		}
	}
	part, err := form.CreateFormFile("video", "video.mp4")
	if err != nil {
		return err
	}
	if _, err := io.Copy(part, file); err != nil {
		return err
	}
	return form.Close()
}

// ReplaceWithVideo implements unibot.VideoTransport with editMessageMedia.
// Inline messages cannot receive an upload, so only stored files and addresses
// are accepted.
func (a *Adapter) ReplaceWithVideo(ctx context.Context, sent unibot.SentMessage, video unibot.Video) error {
	kind, source := video.File.Kind, video.File.ID
	if video.URL != "" {
		kind, source = unibot.VideoKindVideo, video.URL
	}
	if source == "" {
		return errors.New("telegram editMessageMedia needs a stored file or a url")
	}
	payload, err := messageTarget(sent)
	if err != nil {
		return err
	}
	media := map[string]any{"type": string(kind), "media": source}
	addCaption(media, video.CaptionHTML)
	if kind == unibot.VideoKindVideo {
		media["supports_streaming"] = true
	}
	if video.URL != "" {
		addDimensions(media, video)
	}
	payload["media"] = media
	if video.URL != "" {
		err = a.callLong(ctx, "editMessageMedia", payload, nil)
	} else {
		err = a.callRetrying(ctx, "editMessageMedia", payload, nil)
	}
	return videoError(err, video)
}

// AnswerMention implements unibot.MentionAnswerer with a text answer to a
// guest query. Buttons and choices are not supported there.
func (a *Adapter) AnswerMention(ctx context.Context, queryID string, message unibot.Message) (unibot.SentMessage, error) {
	if len(message.Actions) > 0 || message.Choice != nil {
		return unibot.SentMessage{}, errors.New("a mention answer cannot carry buttons")
	}
	content := map[string]any{
		"message_text":         textPayload(message),
		"link_preview_options": map[string]any{"is_disabled": true},
	}
	if message.HTML != "" {
		content["parse_mode"] = "HTML"
	}
	title := message.Text
	if title == "" {
		title = unibot.HTMLToText(message.HTML)
	}
	title, _, _ = strings.Cut(title, "\n")
	return a.answerGuest(ctx, queryID, map[string]any{
		"type": "article", "id": "1", "title": title, "input_message_content": content,
	})
}

// AnswerMentionVideo implements unibot.MentionAnswerer with a stored video.
func (a *Adapter) AnswerMentionVideo(ctx context.Context, queryID string, video unibot.Video) (unibot.SentMessage, error) {
	sent, err := a.answerGuest(ctx, queryID, storedVideoResult("1", "Video", video))
	return sent, videoError(err, video)
}

// storedVideoResult is the InlineQueryResultCached* object of a stored video.
func storedVideoResult(id, title string, video unibot.Video) map[string]any {
	result := map[string]any{"type": "video", "id": id, "title": title, "video_file_id": video.File.ID}
	if video.File.Kind == unibot.VideoKindAnimation {
		result = map[string]any{"type": "mpeg4_gif", "id": id, "title": title, "mpeg4_file_id": video.File.ID}
	}
	addCaption(result, video.CaptionHTML)
	return result
}

func (a *Adapter) answerGuest(ctx context.Context, queryID string, result map[string]any) (unibot.SentMessage, error) {
	// The API takes the result as a JSON object inside a JSON body.
	raw, err := json.Marshal(result)
	if err != nil {
		return unibot.SentMessage{}, err
	}
	var answer struct {
		InlineMessageID string `json:"inline_message_id"`
	}
	payload := map[string]any{"guest_query_id": queryID, "result": json.RawMessage(raw)}
	if err := a.callRetrying(ctx, "answerGuestQuery", payload, &answer); err != nil {
		return unibot.SentMessage{}, err
	}
	return unibot.SentMessage{Platform: unibot.PlatformTelegram, InlineMessageID: answer.InlineMessageID}, nil
}

func addCaption(payload map[string]any, caption string) {
	if caption != "" {
		payload["caption"] = caption
		payload["parse_mode"] = "HTML"
	}
}

func addDimensions(payload map[string]any, video unibot.Video) {
	if video.Width > 0 && video.Height > 0 {
		payload["width"], payload["height"] = video.Width, video.Height
	}
	if seconds := int(video.Duration.Round(time.Second) / time.Second); seconds > 0 {
		payload["duration"] = seconds
	}
}

// staleFileMarkers and unavailableMarkers are fragments of Bot API error
// descriptions, matched in lower case.
var (
	staleFileMarkers = []string{
		"wrong file identifier", "wrong remote file", "wrong file_id", "invalid file_id",
		"file reference", "file_reference", "document_invalid", "media_empty",
	}
	unavailableMarkers = []string{
		"bot was blocked", "user is deactivated", "can't initiate conversation", "chat not found",
	}
	rejectedURLMarkers = []string{
		"failed to get http url content", "http url specified", "wrong type of the web page",
		"webpage_", "media_empty", "file is too big", "url_invalid", "invalid file http url",
	}
)

// videoError maps a Bot API answer to the errors of unibot.
func videoError(err error, video unibot.Video) error {
	var apiErr *apiError
	if !errors.As(err, &apiErr) {
		return err
	}
	if video.URL != "" {
		// Telegram may repeat the address, which must not reach the logs.
		apiErr.description = strings.ReplaceAll(apiErr.description, video.URL, "<url>")
	}
	description := strings.ToLower(apiErr.description)
	contains := func(markers []string) bool {
		for _, marker := range markers {
			if strings.Contains(description, marker) {
				return true
			}
		}
		return false
	}
	switch {
	case video.File.ID != "" && contains(staleFileMarkers):
		return fmt.Errorf("%w: %w", unibot.ErrStaleFile, err)
	case contains(unavailableMarkers):
		return fmt.Errorf("%w: %w", unibot.ErrChatUnavailable, err)
	case video.URL != "" && contains(rejectedURLMarkers):
		return fmt.Errorf("%w: %w", unibot.ErrURLRejected, err)
	}
	return err
}
