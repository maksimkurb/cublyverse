package food

// Text tool protocol outline (DESIGN section 7, FOOD_AGENT_TOOLS=text): the
// model answers in plain streamed text and uses fenced blocks as its tools:
//
//	Придумала вариант. ```proposal
//	{"ops":[...],"memories":[...]}
//
//	```search {"queries":[{...criteria...}]}   (recipe search, mid-answer)
//	```regenerate {"day":"2026-12-18"}          (rebuild one day, mid-answer)
//	```pantry {"mode":"merge","items":[...]}    (write «Дома», mid-answer)
//	```tool {"name":"...","arguments":{...}}   (cross-module assistant tool)
//
// The filter below strips such blocks out of the streamed visible text, even
// when a chunk boundary falls inside the opening fence, the fence word or
// the closing fence. Text before and after a block stays visible.

import (
	"bytes"
	"encoding/json"
	"fmt"
	"strings"
)

// Fenced block kinds of the text protocol.
const (
	textBlockProposal   = "proposal"
	textBlockSearch     = "search"
	textBlockRegenerate = "regenerate"
	textBlockTool       = "tool"
	textBlockPantry     = "pantry"
)

// textBlockWords are the recognised fence words, in match order.
var textBlockWords = []string{textBlockProposal, textBlockSearch, textBlockRegenerate, textBlockTool, textBlockPantry}

const proposalFenceClose = "```"

// textBlock is one completed fenced block of a text-protocol answer.
type textBlock struct {
	Kind    string // proposal | search | regenerate | tool | pantry
	Payload string
}

// toolFenceFilter is a streaming filter for the fenced blocks above. Push
// returns the visible text that became safe to show; Finish flushes the held
// tail and reports the completed blocks (and the kind of any block left open).
type toolFenceFilter struct {
	buf    string // held tail that may still become a fence
	inside bool
	kind   string
	block  strings.Builder
	blocks []textBlock
}

// Push consumes one streamed chunk and returns the visible text to emit now.
func (f *toolFenceFilter) Push(chunk string) string {
	f.buf += chunk
	var out strings.Builder
	for {
		if f.inside {
			i := strings.Index(f.buf, proposalFenceClose)
			if i < 0 {
				keep := fenceHoldback(f.buf)
				f.block.WriteString(f.buf[:len(f.buf)-keep])
				f.buf = f.buf[len(f.buf)-keep:]
				break
			}
			f.block.WriteString(f.buf[:i])
			f.blocks = append(f.blocks, textBlock{Kind: f.kind, Payload: f.block.String()})
			f.block.Reset()
			f.inside = false
			f.kind = ""
			f.buf = f.buf[i+len(proposalFenceClose):]
			continue
		}
		i := strings.Index(f.buf, proposalFenceClose)
		if i < 0 {
			keep := fenceHoldback(f.buf)
			out.WriteString(f.buf[:len(f.buf)-keep])
			f.buf = f.buf[len(f.buf)-keep:]
			break
		}
		kind, consumed, state := textFenceAt(f.buf[i:])
		switch state {
		case fenceUndecided:
			out.WriteString(f.buf[:i])
			f.buf = f.buf[i:]
			return out.String()
		case fenceNotBlock:
			out.WriteString(f.buf[:i+3])
			f.buf = f.buf[i+3:]
		default:
			out.WriteString(f.buf[:i])
			f.inside = true
			f.kind = kind
			f.buf = f.buf[i+consumed:]
		}
	}
	return out.String()
}

// Finish flushes the held tail: the completed blocks are returned with the
// kind of any unterminated block ("" when none) instead of showing it.
func (f *toolFenceFilter) Finish() (visible string, blocks []textBlock, unterminatedKind string) {
	if f.inside {
		kind := f.kind
		f.block.Reset()
		f.buf = ""
		f.inside = false
		f.kind = ""
		return "", f.blocks, kind
	}
	if strings.HasPrefix(f.buf, proposalFenceClose) {
		if _, _, state := textFenceAt(f.buf); state == fenceUndecided {
			kind := partialFenceKind(f.buf)
			if kind == "" {
				kind = textBlockProposal
			}
			f.buf = ""
			return "", f.blocks, kind
		}
	}
	visible = f.buf
	f.buf = ""
	return visible, f.blocks, ""
}

type fenceState int

const (
	fenceNotBlock fenceState = iota
	fenceUndecided
	fenceBlock
)

// textFenceAt classifies a fragment starting with ```. A block fence is one
// of textBlockWords (optional spaces before it) followed by a delimiter
// (whitespace or the JSON opening brace/bracket). When the fragment ends
// inside the would-be fence it is undecided and must be held back.
func textFenceAt(s string) (word string, consumed int, state fenceState) {
	rest := s[len(proposalFenceClose):]
	spaces := 0
	for spaces < len(rest) && (rest[spaces] == ' ' || rest[spaces] == '\t') {
		spaces++
	}
	rest = rest[spaces:]
	for _, w := range textBlockWords {
		if len(rest) < len(w) {
			if strings.HasPrefix(w, rest) {
				return "", 0, fenceUndecided
			}
			continue
		}
		if !strings.HasPrefix(rest, w) {
			continue
		}
		after := rest[len(w):]
		if after == "" {
			return "", 0, fenceUndecided
		}
		switch after[0] {
		case '\n', '\r', ' ', '\t', '{', '[':
			return w, len(proposalFenceClose) + spaces + len(w), fenceBlock
		default:
			// A longer word starting with a known one (```proposals,
			// ```searching) stays visible text.
			return "", 0, fenceNotBlock
		}
	}
	return "", 0, fenceNotBlock
}

// partialFenceKind guesses the word of a held-back opening fence fragment
// (for the error note): the only known word it is a prefix of, else "".
func partialFenceKind(s string) string {
	rest := strings.TrimLeft(s[len(proposalFenceClose):], " \t")
	kind := ""
	for _, w := range textBlockWords {
		if strings.HasPrefix(w, rest) {
			if kind != "" {
				return ""
			}
			kind = w
		}
	}
	return kind
}

// fenceHoldback is the length of the longest suffix of s that is a proper
// prefix of the closing fence: those bytes could still grow into a fence
// with the next chunk.
func fenceHoldback(s string) int {
	for keep := len(proposalFenceClose) - 1; keep > 0; keep-- {
		if len(s) >= keep && strings.HasSuffix(s, proposalFenceClose[:keep]) {
			return keep
		}
	}
	return 0
}

// textProposal is the JSON payload of one ```proposal block: exactly the
// operation vocabulary of agent/submit_proposal.go (ops plus memories).
type textProposal struct {
	Ops      []ProposalOp     `json:"ops"`
	Memories []ProposalMemory `json:"memories"`
}

// parseTextProposal strictly decodes one block payload: known fields only,
// one JSON value.
func parseTextProposal(payload string) (textProposal, error) {
	var out textProposal
	dec := json.NewDecoder(bytes.NewReader([]byte(payload)))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&out); err != nil {
		return textProposal{}, fmt.Errorf("блок proposal не читается: %w", err)
	}
	if dec.More() {
		return textProposal{}, fmt.Errorf("блок proposal не читается: лишние данные после JSON")
	}
	if out.Ops == nil {
		out.Ops = []ProposalOp{}
	}
	if out.Memories == nil {
		out.Memories = []ProposalMemory{}
	}
	return out, nil
}
