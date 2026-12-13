package food

import (
	"context"
	"log/slog"
	"time"

	"github.com/maksimkurb/cublyverse/internal/features/food/importer"
)

// Dictionary resolver job (F2-10, DESIGN §3 "Разбор ингредиентов"). Once a
// day the 200 most frequent unresolved ingredient names go to the LLM
// (FOOD_ENRICH_MODEL), which maps each to an approved ingredient or proposes
// a draft. Only one replica passes at a time (advisory lock); the pass runs
// only when the owner enabled background catalogue work (FOOD_IMPORT_SYNC=1)
// and the enrich endpoint is configured.

// ResolveInterval is how often the dictionary resolver passes.
const ResolveInterval = 24 * time.Hour

// WithResolver wires the LLM client of dictionary resolve passes and
// whether they run. sync mirrors FOOD_IMPORT_SYNC: without it the job stays
// idle and only `food ingredients resolve` works, on demand.
func WithResolver(client markupClient, sync bool) Option {
	return func(s *Service) {
		s.resolve = client
		s.resolveSync = sync
	}
}

// resolveJob runs one dictionary resolve pass a day.
type resolveJob struct {
	service *Service
	logger  *slog.Logger
}

// Name identifies the job in logs.
func (j *resolveJob) Name() string { return "food.resolve" }

// Run passes immediately and then every ResolveInterval until ctx ends.
func (j *resolveJob) Run(ctx context.Context) error {
	ticker := time.NewTicker(ResolveInterval)
	defer ticker.Stop()
	for {
		if err := j.pass(ctx); err != nil && ctx.Err() == nil {
			j.logger.ErrorContext(ctx, "food resolve failed", slog.String("error", err.Error()))
		}
		select {
		case <-ctx.Done():
			return nil
		case <-ticker.C:
		}
	}
}

// Tick runs one pass without waiting; tests call it directly.
func (j *resolveJob) Tick(ctx context.Context) error { return j.pass(ctx) }

func (j *resolveJob) pass(ctx context.Context) error {
	if !j.service.resolveSync {
		return nil
	}
	if j.service.resolve == nil || !j.service.resolve.Configured() {
		return nil
	}
	r := &importer.Resolver{Store: j.service.st, Log: j.logger, LockClass: LockClassFood}
	rep, err := r.Resolve(ctx, j.service.resolve, importer.MaxResolveNames)
	if err != nil {
		return err
	}
	if rep.Budgeted {
		j.logger.InfoContext(ctx, "food resolve skipped: the daily budget is spent")
	}
	return nil
}
