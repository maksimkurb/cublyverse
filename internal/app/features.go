package app

import (
	"context"
	"fmt"
	"log/slog"
	"runtime/debug"
	"time"

	"github.com/maksimkurb/cublyverse/internal/bot"
	"github.com/maksimkurb/cublyverse/internal/feature"
	"github.com/maksimkurb/cublyverse/internal/mcpserver"
)

// Job is a background task owned by a feature. Run blocks until ctx is
// cancelled; returning nil after cancellation is the normal shutdown path.
//
// It is an alias of feature.Job: the contracts live in internal/feature so the
// feature packages can implement them without importing internal/app.
type Job = feature.Job

// Feature is a self-contained product module. It exposes the very same service
// to the messenger bot, the HTTP API and MCP, so behaviour never diverges
// between the three entry points.
//
// It is an alias of feature.Feature.
type Feature = feature.Feature

// Registry holds every enabled feature.
type Registry struct {
	features []Feature
}

// NewRegistry returns a registry with the given features. M0 shipped no
// features; reminders is the first one.
func NewRegistry(features ...Feature) *Registry {
	return &Registry{features: features}
}

// Add registers a feature that is only enabled by the configuration.
func (r *Registry) Add(feature Feature) { r.features = append(r.features, feature) }

// Features returns the registered features in registration order.
func (r *Registry) Features() []Feature {
	out := make([]Feature, len(r.features))
	copy(out, r.features)
	return out
}

// Names returns the registered feature names.
func (r *Registry) Names() []string {
	out := make([]string, 0, len(r.features))
	for _, feature := range r.features {
		out = append(out, feature.Name())
	}
	return out
}

// Jobs collects the background jobs of every feature.
func (r *Registry) Jobs() []Job {
	var out []Job
	for _, feature := range r.features {
		out = append(out, feature.Jobs()...)
	}
	return out
}

// RegisterBot wires every feature into the bot router.
func (r *Registry) RegisterBot(router *bot.Router) {
	for _, feature := range r.features {
		feature.RegisterBot(router)
	}
}

// RegisterMCP wires every feature into the MCP server.
func (r *Registry) RegisterMCP(server *mcpserver.Server) {
	for _, feature := range r.features {
		feature.RegisterMCP(server)
	}
}

// Runner starts background jobs, one goroutine per job, and waits for them on
// shutdown.
type Runner struct {
	logger  *slog.Logger
	backoff func(failures int) time.Duration
	jobs    []Job
	done    chan struct{}
}

// Restart delays of a failed job: doubled after every failure, up to a minute.
// A job that ran for longer than restartHealthy starts over from the first one.
const (
	restartMin     = time.Second
	restartMax     = time.Minute
	restartHealthy = 10 * time.Minute
)

func restartBackoff(failures int) time.Duration {
	delay := restartMin
	for i := 1; i < failures && delay < restartMax; i++ {
		delay *= 2
	}
	return min(delay, restartMax)
}

// RunnerOption customises the runner.
type RunnerOption func(*Runner)

// WithRestartBackoff sets the delay before restart number failures (from 1).
func WithRestartBackoff(backoff func(failures int) time.Duration) RunnerOption {
	return func(r *Runner) { r.backoff = backoff }
}

// NewRunner returns a runner that logs through logger.
func NewRunner(logger *slog.Logger, opts ...RunnerOption) *Runner {
	r := &Runner{logger: logger, backoff: restartBackoff, done: make(chan struct{})}
	for _, opt := range opts {
		opt(r)
	}
	return r
}

// Start launches one goroutine per job. Every job stops when ctx is cancelled.
// A job that panics or returns an error before that is started again after a
// growing delay; a job that returns nil is finished and stays stopped.
func (r *Runner) Start(ctx context.Context, jobs []Job) {
	if r.logger == nil {
		r.logger = slog.Default()
	}
	if len(jobs) == 0 {
		close(r.done)
		return
	}

	r.jobs = jobs
	finished := make(chan struct{}, len(jobs))
	for _, job := range jobs {
		go func() {
			defer func() { finished <- struct{}{} }()
			r.supervise(ctx, job)
		}()
	}

	go func() {
		for range len(jobs) {
			<-finished
		}
		close(r.done)
	}()
}

// supervise runs one job until it finishes or ctx is cancelled.
func (r *Runner) supervise(ctx context.Context, job Job) {
	name := slog.String("job", job.Name())
	failures := 0
	for {
		r.logger.Info("background job started", name)
		started := time.Now()
		err := runJob(ctx, job)
		if err == nil {
			r.logger.Info("background job stopped", name)
			return
		}
		if ctx.Err() != nil {
			r.logger.Info("background job stopped", name, slog.String("error", err.Error()))
			return
		}
		if time.Since(started) >= restartHealthy {
			failures = 0
		}
		failures++
		delay := r.backoff(failures)
		r.logger.Error("background job failed, restarting", name, slog.String("error", err.Error()),
			slog.Int("failures", failures), slog.Duration("delay", delay))
		timer := time.NewTimer(delay)
		select {
		case <-ctx.Done():
			timer.Stop()
			return
		case <-timer.C:
		}
	}
}

// runJob runs a job once and turns a panic into an error with its stack.
func runJob(ctx context.Context, job Job) (err error) {
	defer func() {
		if recovered := recover(); recovered != nil {
			err = fmt.Errorf("panic: %v\n%s", recovered, debug.Stack())
		}
	}()
	return job.Run(ctx)
}

// jobFunc is a one-off background task run by the runner.
type jobFunc struct {
	name string
	run  func(ctx context.Context) error
}

func (j jobFunc) Name() string                  { return j.name }
func (j jobFunc) Run(ctx context.Context) error { return j.run(ctx) }

// Wait blocks until every job returned.
func (r *Runner) Wait() {
	<-r.done
}
