package importer

import (
	"context"
	"errors"
	"fmt"
	"hash/fnv"
	"log/slog"
	"slices"
	"strings"
	"time"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/maksimkurb/cublyverse/internal/store"
	"github.com/maksimkurb/cublyverse/internal/store/db"
)

// Stage is one step of the pipeline that runs after a recipe is written:
// ingredient matching, features, allergens, duplicates (DESIGN §3). Each of
// the stories F2-4, F2-5, F2-8 and F2-6 adds its stage to DefaultStages.
type Stage struct {
	// Name is what `food recompute <name>` takes.
	Name string
	// Run processes the catalogue recipes with the given ids; a nil ids means
	// every catalogue recipe, in batches the stage chooses itself. During an
	// import q is the transaction of the batch, so a stage failure rolls the
	// batch back; in a recompute it is the plain connection pool.
	Run func(ctx context.Context, q *db.Queries, ids []pgtype.UUID) error
	// Finish, when set, runs once after an import ends, over the whole
	// catalogue: for results that depend on all the recipes (the mean rating
	// of a source, the main version of a group).
	Finish func(ctx context.Context, q *db.Queries) error
}

// Pipeline is the ordered list of stages.
type Pipeline struct{ stages []Stage }

// NewPipeline builds a pipeline that runs the stages in the given order.
func NewPipeline(stages ...Stage) *Pipeline { return &Pipeline{stages: stages} }

// DefaultStages is the list of the stages the module has, in order. Each of
// F2-5, F2-8 and F2-6 appends its own.
func DefaultStages() []Stage {
	// Rating runs before the duplicates: the main version is chosen by rating.
	return []Stage{IngredientsStage(), FeaturesStage(), AllergensStage(), RatingStage(), DedupeStage()}
}

// Finish runs the Finish hook of every stage that has one.
func (p *Pipeline) Finish(ctx context.Context, q *db.Queries) error {
	for _, s := range p.stages {
		if s.Finish == nil {
			continue
		}
		if err := s.Finish(ctx, q); err != nil {
			return fmt.Errorf("stage %s: %w", s.Name, err)
		}
	}
	return nil
}

// Names returns the stage names in order.
func (p *Pipeline) Names() []string {
	out := make([]string, len(p.stages))
	for i, s := range p.stages {
		out[i] = s.Name
	}
	return out
}

// Process runs every stage over the recipes with the given ids.
func (p *Pipeline) Process(ctx context.Context, q *db.Queries, ids []pgtype.UUID) error {
	for _, s := range p.stages {
		if err := s.Run(ctx, q, ids); err != nil {
			return fmt.Errorf("stage %s: %w", s.Name, err)
		}
	}
	return nil
}

// AllStages is the argument of Recompute that selects every stage.
const AllStages = "all"

// ErrUnknownStage is returned by Recompute for a name that is not a stage.
var ErrUnknownStage = errors.New("unknown stage")

// Recompute runs the named stages (or all of them) over every catalogue
// recipe already in the database, without reading any dataset. It returns the
// names of the stages that ran. Only one recompute runs at a time.
func (p *Pipeline) Recompute(ctx context.Context, st *store.Store, lockClass int32, log *slog.Logger, names ...string) ([]string, error) {
	var run []Stage
	for _, n := range names {
		if n == AllStages {
			run = slices.Clone(p.stages)
			break
		}
		i := slices.IndexFunc(p.stages, func(s Stage) bool { return s.Name == n })
		if i < 0 {
			return nil, fmt.Errorf("%w %q (stages: %s)", ErrUnknownStage, n, strings.Join(append(p.Names(), AllStages), ", "))
		}
		run = append(run, p.stages[i])
	}
	release, ok, err := st.TryAdvisoryLock(ctx, lockClass, lockKey("recompute"))
	if err != nil {
		return nil, err
	}
	if !ok {
		return nil, ErrLocked
	}
	defer release()
	var ran []string
	for _, s := range run {
		start := time.Now()
		if err := s.Run(ctx, st.Queries(), nil); err != nil {
			return ran, fmt.Errorf("stage %s: %w", s.Name, err)
		}
		log.Info("food recompute: stage done", "stage", s.Name, "duration", time.Since(start).Round(time.Millisecond))
		ran = append(ran, s.Name)
	}
	return ran, nil
}

// lockKey is the advisory lock key of a named job within the food lock class.
// The low bits keep it clear of the small constants other jobs use.
func lockKey(name string) int32 {
	h := fnv.New32a()
	h.Write([]byte("food_import_" + name))
	return int32(h.Sum32()&0x3fffffff) | 0x100
}
