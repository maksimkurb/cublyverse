package telegram

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	unibot "github.com/maksimkurb/cublyverse/unibot"
	"github.com/maksimkurb/cublyverse/unibot/interaction/memory"
)

func TestSendErrors(t *testing.T) {
	for answer, want := range map[string]struct {
		permanent bool
		after     time.Duration
	}{
		`{"ok":false,"error_code":403,"description":"Forbidden: bot was blocked by the user"}`:                   {permanent: true},
		`{"ok":false,"error_code":400,"description":"Bad Request: chat not found"}`:                              {permanent: true},
		`{"ok":false,"error_code":401,"description":"Unauthorized"}`:                                             {},
		`{"ok":false,"error_code":429,"description":"Too Many Requests: retry","parameters":{"retry_after":17}}`: {after: 17 * time.Second},
		`<html>bad gateway</html>`: {},
	} {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { _, _ = io.WriteString(w, answer) }))
		adapter, err := New(Config{Token: "1:secret", BaseURL: server.URL}, memory.New())
		if err != nil {
			t.Fatal(err)
		}
		_, err = adapter.Send(context.Background(), unibot.Address{Platform: unibot.PlatformTelegram, ConversationID: "1"}, unibot.Message{Text: "x"})
		server.Close()
		if err == nil || unibot.IsPermanent(err) != want.permanent || unibot.RetryAfter(err) != want.after {
			t.Errorf("%s: %v, permanent %v, after %v", answer, err, unibot.IsPermanent(err), unibot.RetryAfter(err))
		}
	}
}
