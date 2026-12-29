package matrix

import (
	"context"
	"io"
	"net/http"
	"slices"
	"testing"

	"github.com/maksimkurb/cublyverse/unibot/interaction/memory"

	unibot "github.com/maksimkurb/cublyverse/unibot"
)

// A repeated send uses the same transaction ids for the message and its seeded
// reactions, so the homeserver makes one message of both.
func TestRepeatedSendKeepsTheTransaction(t *testing.T) {
	var paths []string
	status := http.StatusOK
	adapter := newMediaAdapter(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		paths = append(paths, r.URL.EscapedPath())
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		_, _ = io.WriteString(w, `{"event_id":"$1","errcode":"M_FORBIDDEN","error":"not in the room"}`)
	}))
	adapter.interactions = memory.New()
	address := unibot.Address{Platform: unibot.PlatformMatrix, RemoteUserID: "@alice:example.org", ConversationID: "!room:example.org"}
	message := unibot.Message{Text: "x", TransactionID: "row-1", Actions: [][]unibot.Action{{{ID: "done", Label: "Готово", Icon: "✅", Kind: unibot.ActionSubmit}}}}
	for range 2 {
		if _, err := adapter.Send(context.Background(), address, message); err != nil {
			t.Fatal(err)
		}
	}
	if len(paths) != 4 || !slices.Equal(paths[:2], paths[2:]) || paths[0] == paths[1] {
		t.Errorf("requests %q", paths)
	}

	status = http.StatusForbidden
	if _, err := adapter.Send(context.Background(), address, message); !unibot.IsPermanent(err) {
		t.Errorf("a room without the bot: %v is not permanent", err)
	}
	status = http.StatusBadGateway
	if _, err := adapter.Send(context.Background(), address, message); err == nil || unibot.IsPermanent(err) {
		t.Errorf("a broken gateway: %v", err)
	}
}
