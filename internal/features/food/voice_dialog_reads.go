package food

// Repeated reads of one turn. A model sometimes asks for the same data again
// in the next round; running it again costs time and draws the same card
// twice. Within one user turn a read-only tool with equivalent arguments runs
// once, until any write runs. Writes are never deduplicated.

import (
	"context"
	"encoding/json"
)

const (
	// repeatedReadNote is what the model gets instead of a second run.
	repeatedReadNote = `{"repeated":true,"note":"Этот же запрос уже выполнялся в этом ходе, и с тех пор ничего не менялось: результат выше. Не вызывай его снова, отвечай по нему."}`
	// repeatedReadClientResult closes the tool step on the client; the
	// `error` field keeps the chat from drawing a card for it.
	repeatedReadClientResult = `{"repeated":true,"error":"repeated_call"}`
)

// moduleReadOnlyProber is the optional capability of a VoiceModuleAssistant to
// tell which of its tools change nothing (MCP ReadOnlyHint).
type moduleReadOnlyProber interface {
	ReadOnlyTool(ctx context.Context, name string) bool
}

// readOnlyTool reports whether a server tool only reads. Unknown tools count
// as writes.
func (s *Service) readOnlyTool(ctx context.Context, conv *voiceConversation, name string) bool {
	if conv.isModule {
		prober, ok := s.voiceModules.(moduleReadOnlyProber)
		return ok && prober.ReadOnlyTool(ctx, name)
	}
	tool := voiceToolByName(name)
	return tool != nil && tool.ReadOnly
}

// readGuard remembers the successful reads of one user turn.
type readGuard struct{ seen map[string]string }

// repeated reports whether this read already ran and nothing was written since.
func (g *readGuard) repeated(name string, args json.RawMessage) bool {
	_, ok := g.seen[readKey(name, args)]
	return ok
}

// result is what the read brought the first time.
func (g *readGuard) result(name string, args json.RawMessage) string {
	return g.seen[readKey(name, args)]
}

// ran records an executed tool: a successful read is remembered, a write (even
// a failed one, which may have changed something) forgets all reads.
func (g *readGuard) ran(readOnly bool, name string, args json.RawMessage, result string, err error) {
	switch {
	case !readOnly:
		g.seen = nil
	case err == nil:
		if g.seen == nil {
			g.seen = map[string]string{}
		}
		g.seen[readKey(name, args)] = result
	}
}

// readKey identifies a call: key order, spacing, nulls and empty strings of the
// arguments do not matter.
func readKey(name string, args json.RawMessage) string {
	var decoded map[string]any
	if len(args) > 0 && json.Unmarshal(args, &decoded) != nil {
		return name + " " + string(args)
	}
	for key, value := range decoded {
		if value == nil || value == "" {
			delete(decoded, key)
		}
	}
	if len(decoded) == 0 {
		return name
	}
	canonical, err := json.Marshal(decoded)
	if err != nil {
		return name + " " + string(args)
	}
	return name + " " + string(canonical)
}
