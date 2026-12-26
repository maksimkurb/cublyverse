package instagram

import (
	"github.com/maksimkurb/cublyverse/internal/bot"
	"github.com/maksimkurb/cublyverse/internal/feature"
	"github.com/maksimkurb/cublyverse/internal/mcpserver"
)

// Feature wires the service into the bot and the job runner. There are no MCP
// tools and no HTTP API.
type Feature struct{ service *Service }

var _ feature.Feature = (*Feature)(nil)

// NewFeature returns the feature around service.
func NewFeature(service *Service) *Feature { return &Feature{service: service} }

// Name is the stable feature identifier.
func (f *Feature) Name() string { return "instagram" }

// RegisterBot handles mentions, inline queries and private messages with a link.
func (f *Feature) RegisterBot(r *bot.Router) {
	r.Mention(f.service.handleMention)
	r.Inline(f.service.handleInlineQuery, f.service.handleInlineChosen)
	r.Action(actionRetry, f.service.handleRetry)
	r.Message(f.service.handleMessage)
}

// RegisterMCP implements feature.Feature; there are no tools.
func (f *Feature) RegisterMCP(*mcpserver.Server) {}

// Jobs returns the download job.
func (f *Feature) Jobs() []feature.Job { return []feature.Job{f.service} }
