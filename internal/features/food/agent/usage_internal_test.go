package agent

import "testing"

func TestParseStreamUsage(t *testing.T) {
	got := parseStreamUsage(`{"choices":[],"usage":{"prompt_tokens":1200,"completion_tokens":40,"prompt_tokens_details":{"cached_tokens":1000}}}`)
	want := Usage{PromptTokens: 1200, CompletionTokens: 40, CachedTokens: 1000}
	if got != want {
		t.Fatalf("usage = %+v, want %+v", got, want)
	}
	if parseStreamUsage(`{"choices":[{"delta":{"content":"a"}}]}`) != (Usage{}) {
		t.Fatal("a chunk without usage must give zero")
	}
}
