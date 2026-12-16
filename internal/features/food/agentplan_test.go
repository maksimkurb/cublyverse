package food

import (
	"encoding/json"
	"github.com/maksimkurb/cublyverse/internal/features/food/suggest"
	"strings"
	"testing"
)

func TestParseAgentReply(t *testing.T) {
	cases := []struct {
		name    string
		content string
		wantErr bool
		need    bool
	}{
		{name: "plain", content: `{"assignments":[{"day":"2026-12-14","slot":"lunch","recipe_id":"r1"}],"need_more":false}`, need: false},
		{name: "need more", content: `{"need_more":true,"reason":"однообразно"}`, need: true},
		{name: "fenced", content: "```json\n{\"assignments\":[],\"need_more\":false}\n```"},
		{name: "prose around", content: "Вот план: {\"assignments\":[],\"need_more\":false} готово"},
		{name: "garbage", content: "не json", wantErr: true},
		{name: "empty", content: "", wantErr: true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			reply, err := parseAgentReply(tc.content)
			if tc.wantErr && err == nil {
				t.Fatalf("parseAgentReply(%q) = %+v, want error", tc.content, reply)
			}
			if !tc.wantErr && (err != nil || reply.NeedMore != tc.need) {
				t.Fatalf("parseAgentReply(%q) = %+v err=%v, want need_more=%v", tc.content, reply, err, tc.need)
			}
		})
	}
}

// The balance preset reaches the agent payload and gets one system line;
// a default run carries neither.
func TestAgentBalancePayload(t *testing.T) {
	for _, balance := range []string{BalanceFiber, BalanceProtein, BalanceLight} {
		payload := agentPromptPayload(nil, nil, nil, 0, 0, balance, "")
		if payload["balance"] != balance {
			t.Fatalf("balance=%q payload = %v, want the preset", balance, payload["balance"])
		}
		if line := agentBalanceLine(balance); !strings.HasPrefix(line, "\nBalance preset:") {
			t.Fatalf("balance=%q line = %q, want one preset line", balance, line)
		}
	}
	if payload := agentPromptPayload(nil, nil, nil, 0, 0, BalanceDefault, ""); payload["balance"] != nil {
		t.Fatalf("default payload carries balance %v, want none", payload["balance"])
	}
	if line := agentBalanceLine(BalanceDefault); line != "" {
		t.Fatalf("default line = %q, want empty", line)
	}
}

func TestAgentPromptPayloadInstructions(t *testing.T) {
	fiber := 7.5
	batch := []suggest.Candidate{{ID: "a", Title: "Суп", Fiber: &fiber}}
	for _, instructions := range []string{"", "без рыбы"} {
		payload := agentPromptPayload(nil, batch, nil, 0, 0, "", instructions)
		raw, err := json.Marshal(payload)
		if err != nil {
			t.Fatalf("marshal: %v", err)
		}
		want := instructions != ""
		if got := strings.Contains(string(raw), "household_instructions"); got != want {
			t.Errorf("instructions %q: household_instructions present = %v", instructions, got)
		}
		if got := strings.Contains(string(raw), "fiber_g"); got != want {
			t.Errorf("instructions %q: fiber_g present = %v", instructions, got)
		}
		if got := agentInstructionsLine(instructions) != ""; got != want {
			t.Errorf("instructions %q: system line present = %v", instructions, got)
		}
	}
}
