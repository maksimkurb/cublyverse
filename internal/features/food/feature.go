package food

import (
	"log/slog"

	"github.com/maksimkurb/cublyverse/internal/bot"
	"github.com/maksimkurb/cublyverse/internal/feature"
	"github.com/maksimkurb/cublyverse/internal/mcpserver"
)

// Feature wires the food service into the application. The bot handler, MCP
// tools and background jobs are added by later stories.
type Feature struct {
	service *Service
}

var _ feature.Feature = (*Feature)(nil)

// NewFeature returns the feature around service. The docs generator passes nil.
func NewFeature(service *Service) *Feature { return &Feature{service: service} }

// Name is the stable feature identifier.
func (f *Feature) Name() string { return "food" }

// Service exposes the shared service to adapters outside the package.
func (f *Feature) Service() *Service { return f.service }

// RegisterBot registers the food.* proposal action prefix and the shopping
// widget query handler.
func (f *Feature) RegisterBot(router *bot.Router) {
	f.registerProposalBot(router)
	f.registerVoiceBot(router)
	f.registerWidgetBot(router)
}

// RegisterMCP registers the food tools (DESIGN §9).
func (f *Feature) RegisterMCP(server *mcpserver.Server) { f.registerMCP(server) }

// Jobs returns the applied-operations cleanup (F7-2), the notification
// sender (F12-1), the proposal expiry (F9-2), the rate-events cleanup
// (F9-3, shared with the import story F3-5) and the dictionary resolver
// (F2-10, only when background catalogue work is enabled and the enrich
// endpoint is configured).
func (f *Feature) Jobs() []feature.Job {
	if f.service == nil {
		return nil
	}
	jobs := []feature.Job{
		&opsCleanupJob{st: f.service.st, logger: slog.Default()},
		&notifyJob{service: f.service, logger: slog.Default()},
		&proposalsJob{st: f.service.st, logger: slog.Default()},
		&rateEventsJob{st: f.service.st, logger: slog.Default()},
		&importResumeJob{service: f.service, logger: slog.Default()},
		&timersJob{service: f.service, logger: slog.Default()},
	}
	if f.service.resolveSync && f.service.resolve != nil && f.service.resolve.Configured() {
		jobs = append(jobs, &resolveJob{service: f.service, logger: slog.Default()})
	}
	return jobs
}
