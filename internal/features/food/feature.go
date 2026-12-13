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

// RegisterBot registers the food.* proposal action prefix.
func (f *Feature) RegisterBot(router *bot.Router) { f.registerProposalBot(router) }

// RegisterMCP registers the food tools (DESIGN §9).
func (f *Feature) RegisterMCP(server *mcpserver.Server) { f.registerMCP(server) }

// Jobs returns the applied-operations cleanup (F7-2), the notification
// sender (F12-1), the proposal expiry (F9-2) and the rate-events cleanup
// (F9-3, shared with the import story F3-5).
func (f *Feature) Jobs() []feature.Job {
	if f.service == nil {
		return nil
	}
	return []feature.Job{
		&opsCleanupJob{st: f.service.st, logger: slog.Default()},
		&notifyJob{service: f.service, logger: slog.Default()},
		&proposalsJob{st: f.service.st, logger: slog.Default()},
		&rateEventsJob{st: f.service.st, logger: slog.Default()},
	}
}
