package food

import (
	"encoding/json"
	"reflect"
	"testing"
)

func TestRunEnableToolsRecordsModules(t *testing.T) {
	conv := &voiceConversation{}
	call := &voiceToolCall{conv: conv}
	if _, err := runEnableTools(call, json.RawMessage(`{"modules":["craft","reminders"]}`)); err != nil {
		t.Fatal(err)
	}
	if got, want := conv.enabledModuleList(), []string{"craft", "reminders"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("enabled = %v, want %v", got, want)
	}
	for _, bad := range []string{`{"modules":["food"]}`, `{"modules":[]}`} {
		if _, err := runEnableTools(call, json.RawMessage(bad)); err == nil {
			t.Errorf("%s: expected an error", bad)
		}
	}
}
