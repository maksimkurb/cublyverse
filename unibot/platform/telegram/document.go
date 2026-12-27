package telegram

import (
	"bytes"
	"context"
	"mime/multipart"
	"strconv"

	unibot "github.com/maksimkurb/cublyverse/unibot"
)

var _ unibot.DocumentTransport = (*Adapter)(nil)

// SendDocument implements unibot.DocumentTransport with sendDocument.
func (a *Adapter) SendDocument(ctx context.Context, address unibot.Address, document unibot.Document) (unibot.SentMessage, error) {
	var body bytes.Buffer
	form := multipart.NewWriter(&body)
	fields := [][2]string{
		{"chat_id", address.ConversationID},
		// A spreadsheet must stay a file, whatever Telegram thinks of its content.
		{"disable_content_type_detection", "true"},
	}
	if document.Caption != "" {
		fields = append(fields, [2]string{"caption", document.Caption})
	}
	for _, field := range fields {
		if err := form.WriteField(field[0], field[1]); err != nil {
			return unibot.SentMessage{}, err
		}
	}
	part, err := form.CreateFormFile("document", document.FileName)
	if err != nil {
		return unibot.SentMessage{}, err
	}
	if _, err := part.Write(document.Data); err != nil {
		return unibot.SentMessage{}, err
	}
	if err := form.Close(); err != nil {
		return unibot.SentMessage{}, err
	}

	var result tgMessage
	err = retryFlood(ctx, func() error {
		req, err := a.newRequest(ctx, "sendDocument", form.FormDataContentType(), bytes.NewReader(body.Bytes()))
		if err != nil {
			return err
		}
		return a.do(a.untimedClient(), req, "sendDocument", &result)
	})
	if err != nil {
		return unibot.SentMessage{}, videoError(err, unibot.Video{})
	}
	return unibot.SentMessage{
		Platform:        unibot.PlatformTelegram,
		RemoteUserID:    address.RemoteUserID,
		ConversationID:  address.ConversationID,
		RemoteMessageID: strconv.FormatInt(result.MessageID, 10),
	}, nil
}
