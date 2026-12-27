package matrix

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"testing"

	unibot "github.com/maksimkurb/cublyverse/unibot"
	"maunium.net/go/mautrix"
	"maunium.net/go/mautrix/event"
	"maunium.net/go/mautrix/id"
)

// fakeCrypto passes events through and keeps the content before encryption.
type fakeCrypto struct {
	mautrix.CryptoHelper
	content *event.MessageEventContent
}

func (f *fakeCrypto) Encrypt(_ context.Context, _ id.RoomID, _ event.Type, content any) (*event.EncryptedEventContent, error) {
	f.content, _ = content.(*event.MessageEventContent)
	return &event.EncryptedEventContent{Algorithm: id.AlgorithmMegolmV1}, nil
}

func TestSendDocument(t *testing.T) {
	document := unibot.Document{FileName: "zdorovie.json", MIMEType: "application/json", Data: []byte(`{"readings":[]}`), Caption: "за декабрь"}
	address := unibot.Address{Platform: unibot.PlatformMatrix, RemoteUserID: "@alice:example.org", ConversationID: "!room:example.org"}
	for _, encrypted := range []bool{false, true} {
		var uploaded, uploadType, uploadQuery string
		var sent map[string]any
		adapter := newMediaAdapter(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			body, _ := io.ReadAll(r.Body)
			if strings.Contains(r.URL.Path, "/upload") {
				uploaded, uploadType, uploadQuery = string(body), r.Header.Get("Content-Type"), r.URL.RawQuery
				_, _ = io.WriteString(w, `{"content_uri":"mxc://example.org/file1"}`)
				return
			}
			_ = json.Unmarshal(body, &sent)
			_, _ = io.WriteString(w, `{"event_id":"$file"}`)
		}))
		crypto := &fakeCrypto{}
		if encrypted {
			adapter.client.StateStore = mautrix.NewMemoryStateStore()
			if err := adapter.client.StateStore.SetEncryptionEvent(context.Background(), "!room:example.org", &event.EncryptionEventContent{Algorithm: id.AlgorithmMegolmV1}); err != nil {
				t.Fatal(err)
			}
			adapter.client.Crypto = crypto
		}
		result, err := adapter.SendDocument(context.Background(), address, document)
		if err != nil || result.RemoteMessageID != "$file" {
			t.Fatalf("encrypted=%v: sent = %+v, err = %v", encrypted, result, err)
		}
		if !encrypted {
			if uploaded != string(document.Data) || uploadType != document.MIMEType || sent["msgtype"] != "m.file" ||
				sent["url"] != "mxc://example.org/file1" || sent["filename"] != document.FileName || sent["body"] != document.Caption {
				t.Errorf("plain room: upload %q (%s), event %v", uploaded, uploadType, sent)
			}
			continue
		}
		if uploaded == string(document.Data) || strings.Contains(uploadQuery, "zdorovie") || uploadType != "application/octet-stream" {
			t.Errorf("the media server saw the file: %q, %s, %s", uploaded, uploadQuery, uploadType)
		}
		if crypto.content.File == nil || crypto.content.URL != "" {
			t.Fatalf("event of an encrypted room: %+v", crypto.content)
		}
		// A reader gets the keys from the JSON of the event.
		raw, err := json.Marshal(crypto.content.File)
		if err != nil {
			t.Fatal(err)
		}
		var file event.EncryptedFileInfo
		if err := json.Unmarshal(raw, &file); err != nil {
			t.Fatal(err)
		}
		data := []byte(uploaded)
		if err := file.DecryptInPlace(data); err != nil || string(data) != string(document.Data) {
			t.Errorf("decrypted %q, %v", data, err)
		}
	}
}
