package matrix

import (
	"bytes"
	"context"
	"fmt"

	unibot "github.com/maksimkurb/cublyverse/unibot"
	"maunium.net/go/mautrix"
	"maunium.net/go/mautrix/crypto/attachment"
	"maunium.net/go/mautrix/event"
	"maunium.net/go/mautrix/id"
)

var _ unibot.DocumentTransport = (*Adapter)(nil)

// SendDocument implements unibot.DocumentTransport: the file is uploaded and
// sent as m.file. In an encrypted room the upload is encrypted too, and the
// media server learns neither its name nor its type.
func (a *Adapter) SendDocument(ctx context.Context, address unibot.Address, document unibot.Document) (unibot.SentMessage, error) {
	roomID := id.RoomID(address.ConversationID)
	content := &event.MessageEventContent{
		MsgType:  event.MsgFile,
		Body:     document.FileName,
		FileName: document.FileName,
		Info:     &event.FileInfo{MimeType: document.MIMEType, Size: len(document.Data)},
	}
	if document.Caption != "" {
		content.Body = document.Caption
	}

	encrypted := false
	if a.client.Crypto != nil {
		var err error
		if encrypted, err = a.client.StateStore.IsEncrypted(ctx, roomID); err != nil {
			return unibot.SentMessage{}, fmt.Errorf("check room encryption: %w", err)
		}
	}
	upload := mautrix.ReqUploadMedia{ContentBytes: document.Data, ContentType: document.MIMEType, FileName: document.FileName}
	var file *attachment.EncryptedFile
	if encrypted {
		file = attachment.NewEncryptedFile()
		data := bytes.Clone(document.Data)
		file.EncryptInPlace(data)
		upload = mautrix.ReqUploadMedia{ContentBytes: data, ContentType: "application/octet-stream"}
	}
	media, err := a.client.UploadMedia(ctx, upload)
	if err != nil {
		return unibot.SentMessage{}, fmt.Errorf("upload document: %w", err)
	}
	if encrypted {
		content.File = &event.EncryptedFileInfo{EncryptedFile: *file, URL: media.ContentURI.CUString()}
	} else {
		content.URL = media.ContentURI.CUString()
	}
	resp, err := a.client.SendMessageEvent(ctx, roomID, event.EventMessage, content)
	if err != nil {
		return unibot.SentMessage{}, err
	}
	return unibot.SentMessage{
		Platform:        unibot.PlatformMatrix,
		RemoteUserID:    address.RemoteUserID,
		ConversationID:  roomID.String(),
		RemoteMessageID: resp.EventID.String(),
	}, nil
}
