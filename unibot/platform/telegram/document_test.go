package telegram

import (
	"context"
	"errors"
	"io"
	"net/http"
	"path"
	"testing"

	unibot "github.com/maksimkurb/cublyverse/unibot"
)

func TestSendDocument(t *testing.T) {
	calls := 0
	adapter := adapterFor(t, func(w http.ResponseWriter, r *http.Request) {
		calls++
		if path.Base(r.URL.Path) != "sendDocument" {
			t.Errorf("method = %s", r.URL.Path)
		}
		file, header, err := r.FormFile("document")
		if err != nil {
			t.Errorf("form file: %v", err)
			return
		}
		data, _ := io.ReadAll(file)
		if string(data) != "PK-bytes" || header.Filename != "zdorovie.xlsx" || r.FormValue("chat_id") != "42" || r.FormValue("caption") != "за декабрь" {
			t.Errorf("file %q named %q, form %v", data, header.Filename, r.MultipartForm.Value)
		}
		// The body must survive a repeat after flood control.
		if calls == 1 {
			_, _ = io.WriteString(w, `{"ok":false,"error_code":429,"description":"Too Many Requests","parameters":{"retry_after":1}}`)
			return
		}
		_, _ = io.WriteString(w, `{"ok":true,"result":{"message_id":7}}`)
	})
	sent, err := adapter.SendDocument(context.Background(), privateAddress(), unibot.Document{
		FileName: "zdorovie.xlsx", MIMEType: "application/zip", Data: []byte("PK-bytes"), Caption: "за декабрь",
	})
	if err != nil || sent.RemoteMessageID != "7" || calls != 2 {
		t.Fatalf("sent = %+v, calls = %d, err = %v", sent, calls, err)
	}
}

func TestSendDocumentToBlockedChat(t *testing.T) {
	adapter := adapterFor(t, func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.Copy(io.Discard, r.Body)
		_, _ = io.WriteString(w, `{"ok":false,"error_code":403,"description":"Forbidden: bot was blocked by the user"}`)
	})
	_, err := adapter.SendDocument(context.Background(), privateAddress(), unibot.Document{FileName: "a.json", MIMEType: "application/json", Data: []byte("{}")})
	if !errors.Is(err, unibot.ErrChatUnavailable) {
		t.Fatalf("err = %v", err)
	}
}
