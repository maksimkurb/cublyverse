package food

import "testing"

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
