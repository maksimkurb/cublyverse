package food

// Text tool protocol outline (DESIGN section 7, FOOD_AGENT_TOOLS=text): the
// model answers in plain streamed text and, to propose changes, ends the
// answer with one fenced block:
//
//	Придумала вариант. ```proposal
//	{"ops":[...],"memories":[...]}
//	```
//
// The filter below strips such blocks out of the streamed visible text, even
// when a chunk boundary falls inside the opening fence, the word "proposal"
// or the closing fence. Text before and after a block stays visible.

import (
	"bytes"
	"encoding/json"
	"fmt"
	"strings"
)

const (
	proposalFenceOpen  = "```proposal"
	proposalFenceClose = "```"
)

// proposalFenceFilter is a streaming filter for ```proposal blocks. Push
// returns the visible text that became safe to show; Finish flushes the held
// tail and reports the completed blocks (and whether a block was left open).
type proposalFenceFilter struct {
	buf    string // held tail that may still become a fence
	inside bool
	block  strings.Builder
	blocks []string
}

// Push consumes one streamed chunk and returns the visible text to emit now.
func (f *proposalFenceFilter) Push(chunk string) string {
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
			f.blocks = append(f.blocks, f.block.String())
			f.block.Reset()
			f.inside = false
			f.buf = f.buf[i+len(proposalFenceClose):]
			continue
		}
		i := strings.Index(f.buf, proposalFenceOpen[:3])
		if i < 0 {
			keep := fenceHoldback(f.buf)
			out.WriteString(f.buf[:len(f.buf)-keep])
			f.buf = f.buf[len(f.buf)-keep:]
			break
		}
		kind, consumed := proposalFenceAt(f.buf[i:])
		switch kind {
		case fenceUndecided:
			out.WriteString(f.buf[:i])
			f.buf = f.buf[i:]
			return out.String()
		case fenceNotProposal:
			out.WriteString(f.buf[:i+3])
			f.buf = f.buf[i+3:]
		default:
			out.WriteString(f.buf[:i])
			f.inside = true
			f.buf = f.buf[i+consumed:]
		}
	}
	return out.String()
}

// Finish flushes the held tail: a completed payload list is returned with
// any unterminated block reported instead of being shown.
func (f *proposalFenceFilter) Finish() (visible string, blocks []string, unterminated bool) {
	if f.inside {
		f.block.WriteString(f.buf)
		f.buf = ""
		f.block.Reset()
		return "", f.blocks, true
	}
	if strings.HasPrefix(f.buf, proposalFenceClose) {
		if kind, _ := proposalFenceAt(f.buf); kind == fenceUndecided {
			f.buf = ""
			return "", f.blocks, true
		}
	}
	visible = f.buf
	f.buf = ""
	return visible, f.blocks, false
}

type fenceKind int

const (
	fenceNotProposal fenceKind = iota
	fenceUndecided
	fenceProposal
)

// proposalFenceAt classifies a fragment starting with ```. A proposal fence
// is the word "proposal" (optional spaces before it) followed by a delimiter
// (whitespace or the JSON opening brace). When the fragment ends inside the
// would-be fence it is undecided and must be held back.
func proposalFenceAt(s string) (fenceKind, int) {
	rest := s[len(proposalFenceClose):]
	spaces := 0
	for spaces < len(rest) && (rest[spaces] == ' ' || rest[spaces] == '\t') {
		spaces++
	}
	rest = rest[spaces:]
	const word = "proposal"
	if len(rest) < len(word) {
		if strings.HasPrefix(word, rest) {
			return fenceUndecided, 0
		}
		return fenceNotProposal, 0
	}
	if !strings.HasPrefix(rest, word) {
		return fenceNotProposal, 0
	}
	after := rest[len(word):]
	if after == "" {
		return fenceUndecided, 0
	}
	switch after[0] {
	case '\n', '\r', ' ', '\t', '{':
		return fenceProposal, len(proposalFenceClose) + spaces + len(word)
	default:
		return fenceNotProposal, 0
	}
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
