package food

import (
	"strings"
	"testing"
)

// runFenceFilter feeds chunks through the filter and returns the visible
// concatenation, the proposal block payloads and the unterminated flag.
func runFenceFilter(chunks ...string) (string, []string, bool) {
	visible, blocks, unterminated := runToolFenceFilter(chunks...)
	var payloads []string
	for _, b := range blocks {
		if b.Kind == textBlockProposal {
			payloads = append(payloads, b.Payload)
		}
	}
	return visible, payloads, unterminated != ""
}

// runToolFenceFilter feeds chunks through the filter and returns the visible
// concatenation, all blocks and the unterminated kind.
func runToolFenceFilter(chunks ...string) (string, []textBlock, string) {
	f := &toolFenceFilter{}
	var b strings.Builder
	for _, c := range chunks {
		b.WriteString(f.Push(c))
	}
	visible, blocks, unterminated := f.Finish()
	b.WriteString(visible)
	return b.String(), blocks, unterminated
}

const fenceSample = "Придумала вариант: добавлю молоко.\n```proposal\n{\"ops\":[{\"op\":\"shop.add\",\"week\":\"2026-12-14\",\"name\":\"молоко\",\"qty\":2}],\"memories\":[]}\n```\nГотово, жми «Принять»."

const fenceSampleVisible = "Придумала вариант: добавлю молоко.\n\nГотово, жми «Принять»."

const fenceSamplePayload = "\n{\"ops\":[{\"op\":\"shop.add\",\"week\":\"2026-12-14\",\"name\":\"молоко\",\"qty\":2}],\"memories\":[]}\n"

// TestProposalFenceFilterEverySplit: the visible text and the extracted
// block are identical wherever the chunk boundary falls — including inside
// the opening fence, the word "proposal" and the closing fence.
func TestProposalFenceFilterEverySplit(t *testing.T) {
	for i := 0; i <= len(fenceSample); i++ {
		visible, blocks, unterminated := runFenceFilter(fenceSample[:i], fenceSample[i:])
		if unterminated {
			t.Fatalf("split %d: unterminated", i)
		}
		if visible != fenceSampleVisible {
			t.Fatalf("split %d: visible = %q, want %q", i, visible, fenceSampleVisible)
		}
		if len(blocks) != 1 || blocks[0] != fenceSamplePayload {
			t.Fatalf("split %d: blocks = %q, want the proposal payload", i, blocks)
		}
	}
	// One byte at a time (also splits multibyte runes).
	var chunks []string
	for i := 0; i < len(fenceSample); i++ {
		chunks = append(chunks, fenceSample[i:i+1])
	}
	visible, blocks, unterminated := runFenceFilter(chunks...)
	if unterminated || visible != fenceSampleVisible || len(blocks) != 1 || blocks[0] != fenceSamplePayload {
		t.Errorf("byte-at-a-time: visible = %q blocks = %q unterminated = %v", visible, blocks, unterminated)
	}
}

func TestProposalFenceFilterCases(t *testing.T) {
	for _, tc := range []struct {
		name         string
		input        string
		visible      string
		blocks       int
		unterminated bool
	}{
		{"plain", "Обычный ответ без блоков.", "Обычный ответ без блоков.", 0, false},
		{"other fence stays", "Смотри:\n```json\n{\"a\":1}\n```\nконец", "Смотри:\n```json\n{\"a\":1}\n```\nконец", 0, false},
		{"similar word stays", "```proposals — не то слово", "```proposals — не то слово", 0, false},
		{"partial backticks at end", "текст ``", "текст ``", 0, false},
		{"same line block", "ок ```proposal{\"ops\":[]}``` хвост", "ок  хвост", 1, false},
		{"block only", "```proposal\n{}\n```", "", 1, false},
		{"unterminated inside", "текст\n```proposal\n{\"ops\":[]}", "текст\n", 0, true},
		{"unterminated opening word", "текст\n```propo", "текст\n", 0, true},
		{"unterminated closing partial", "текст\n```proposal\n{}\n``", "текст\n", 0, true},
		{"two blocks", "```proposal\n{}\n```середина```proposal\n{}\n```", "середина", 2, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			visible, blocks, unterminated := runFenceFilter(tc.input)
			if visible != tc.visible {
				t.Errorf("visible = %q, want %q", visible, tc.visible)
			}
			if len(blocks) != tc.blocks {
				t.Errorf("blocks = %d, want %d", len(blocks), tc.blocks)
			}
			if unterminated != tc.unterminated {
				t.Errorf("unterminated = %v, want %v", unterminated, tc.unterminated)
			}
			// Byte-at-a-time must agree.
			var chunks []string
			for i := 0; i < len(tc.input); i++ {
				chunks = append(chunks, tc.input[i:i+1])
			}
			v2, b2, u2 := runFenceFilter(chunks...)
			if v2 != visible || len(b2) != len(blocks) || u2 != unterminated {
				t.Errorf("byte-at-a-time: visible = %q blocks = %d unterminated = %v", v2, len(b2), u2)
			}
		})
	}
}

func TestParseTextProposal(t *testing.T) {
	parsed, err := parseTextProposal("\n{\"ops\":[{\"op\":\"shop.add\",\"week\":\"2026-12-14\",\"name\":\"молоко\"}],\"memories\":[{\"text\":\"жирно\"}]}\n")
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	if len(parsed.Ops) != 1 || parsed.Ops[0].Op != OpShopAdd || len(parsed.Memories) != 1 {
		t.Errorf("parsed = %+v", parsed)
	}
	for _, bad := range []string{
		"{oops}",
		`{"ops":[],"extra":1}`,
		`{"ops":[]} {"ops":[]}`,
		`{"ops":"nope"}`,
	} {
		if _, err := parseTextProposal(bad); err == nil {
			t.Errorf("parseTextProposal(%q): want error", bad)
		}
	}
	parsed, err = parseTextProposal(`{}`)
	if err != nil {
		t.Fatalf("parse empty: %v", err)
	}
	if parsed.Ops == nil || parsed.Memories == nil {
		t.Errorf("empty slices must normalise: %+v", parsed)
	}
}

// TestToolFenceFilterSearchRegenerate: search and regenerate blocks are
// stripped from the visible text and reported with their kind, wherever the
// chunk boundary falls; look-alike words stay visible.
func TestToolFenceFilterSearchRegenerate(t *testing.T) {
	input := "Поищу.\n```search\n{\"queries\":[{\"dish_type\":\"main\"}]}\n```\nИ ```regenerate {\"day\":\"2026-12-18\"}``` хвост"
	wantVisible := "Поищу.\n\nИ  хвост"
	for i := 0; i <= len(input); i++ {
		visible, blocks, unterminated := runToolFenceFilter(input[:i], input[i:])
		if unterminated != "" {
			t.Fatalf("split %d: unterminated %q", i, unterminated)
		}
		if visible != wantVisible {
			t.Fatalf("split %d: visible = %q, want %q", i, visible, wantVisible)
		}
		if len(blocks) != 2 || blocks[0].Kind != textBlockSearch || blocks[1].Kind != textBlockRegenerate {
			t.Fatalf("split %d: blocks = %+v, want search+regenerate", i, blocks)
		}
		if !strings.Contains(blocks[0].Payload, "dish_type") || !strings.Contains(blocks[1].Payload, "2026-12-18") {
			t.Fatalf("split %d: payloads = %+v", i, blocks)
		}
	}
	for _, tc := range []struct {
		name         string
		input        string
		visible      string
		unterminated string
	}{
		{"searching stays", "```searching — не то", "```searching — не то", ""},
		{"unterminated search", "текст\n```search\n{\"queries\":[]}", "текст\n", textBlockSearch},
		{"unterminated regenerate word", "текст\n```regener", "текст\n", textBlockRegenerate},
	} {
		visible, blocks, unterminated := runToolFenceFilter(tc.input)
		if visible != tc.visible || unterminated != tc.unterminated || len(blocks) != 0 {
			t.Errorf("%s: visible = %q unterminated = %q blocks = %d, want %q/%q/0", tc.name, visible, unterminated, len(blocks), tc.visible, tc.unterminated)
		}
		// Byte-at-a-time must agree.
		var chunks []string
		for i := 0; i < len(tc.input); i++ {
			chunks = append(chunks, tc.input[i:i+1])
		}
		v2, b2, u2 := runToolFenceFilter(chunks...)
		if v2 != visible || len(b2) != len(blocks) || u2 != unterminated {
			t.Errorf("%s byte-at-a-time: visible = %q unterminated = %q blocks = %d", tc.name, v2, u2, len(b2))
		}
	}
}
