package food

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"sync"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/maksimkurb/cublyverse/internal/store/db"
	"github.com/maksimkurb/cublyverse/internal/workspace"
)

// Asynchronous week generation (DESIGN §10): POST starts a job row and a
// worker goroutine; the client polls the job for stage and progress. One
// running job per workspace+week — a second POST returns the running job.
// The sync GeneratePlan core is unchanged for service-level callers.
const (
	generationJobStaleAfter = 10 * time.Minute
	generationJobStaleText  = "Генерация прервалась (сервер был недоступен или задача зависла). Соберите неделю ещё раз."
)

// GenerationJob is the persisted state of one async generation run.
type GenerationJob struct {
	ID          string
	WorkspaceID string
	Week        string
	Mode        string
	Status      string // running | done | error
	Stage       string
	Progress    float64
	Error       *string
	AgentUsed   bool
	AgentRounds int
	CreatedAt   time.Time
	UpdatedAt   time.Time
}

func generationJobFromRow(r db.FoodGenerationJob) GenerationJob {
	return GenerationJob{
		ID: workspace.FormatID(r.ID), WorkspaceID: workspace.FormatID(r.WorkspaceID),
		Week: formatPlanDay(r.Week.Time), Mode: r.Mode, Status: r.Status,
		Stage: r.Stage, Progress: r.Progress, Error: r.Error,
		AgentUsed: r.AgentUsed, AgentRounds: int(r.AgentRounds),
		CreatedAt: r.CreatedAt, UpdatedAt: r.UpdatedAt,
	}
}

// failStaleJobs marks running jobs nobody updated for staleAfter as error.
func (s *Service) failStaleJobs(ctx context.Context, wid pgtype.UUID) {
	_, err := s.st.Queries().FailStaleFoodGenerationJobs(ctx, db.FailStaleFoodGenerationJobsParams{
		WorkspaceID: wid, StaleSeconds: int64(generationJobStaleAfter / time.Second), Error: jobStrPtr(generationJobStaleText),
	})
	if err != nil {
		slog.Warn("food generation jobs: mark stale failed", slog.String("err", errKind(err)))
	}
}

func jobStrPtr(v string) *string { return &v }

func errKind(err error) string {
	if err == nil {
		return ""
	}
	return err.Error()
}

// StartGenerationJob validates the request, persists a running job (or
// returns the already running one for this workspace and week) and starts
// the worker goroutine. The returned bool reports whether this call created
// the job.
func (s *Service) StartGenerationJob(ctx context.Context, userID, workspaceID string, in GenerateInput) (GenerationJob, bool, error) {
	if in.Mode != GenerateEmpty && in.Mode != GenerateAll {
		return GenerationJob{}, false, invalid("Неизвестный режим «%s».", in.Mode)
	}
	if err := checkBalance(in.Balance); err != nil {
		return GenerationJob{}, false, err
	}
	wid, monday, err := s.planWeekRange(ctx, userID, workspaceID, in.Week)
	if err != nil {
		return GenerationJob{}, false, err
	}
	if _, err := generateDayOf(monday, in.Day); err != nil {
		return GenerationJob{}, false, err
	}
	uid, err := workspace.ParseID(userID)
	if err != nil {
		return GenerationJob{}, false, workspace.ErrNotFound
	}
	s.failStaleJobs(ctx, wid)
	q := s.st.Queries()
	row, err := q.CreateFoodGenerationJob(ctx, db.CreateFoodGenerationJobParams{
		WorkspaceID: wid, UserID: uid,
		Week: pgtype.Date{Time: monday, Valid: true}, Mode: in.Mode,
	})
	if err == nil {
		job := generationJobFromRow(row)
		input := in
		input.Week = formatPlanDay(monday)
		go s.runGenerationJob(job.ID, userID, workspaceID, input)
		return job, true, nil
	}
	if !errors.Is(err, pgx.ErrNoRows) {
		return GenerationJob{}, false, fmt.Errorf("create generation job: %w", err)
	}
	// A job is already running for this week: return it (idempotent POST).
	running, err := q.GetRunningFoodGenerationJob(ctx, db.GetRunningFoodGenerationJobParams{
		WorkspaceID: wid, Week: pgtype.Date{Time: monday, Valid: true},
	})
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			// The running job finished between the two calls: retry once
			// by recursing through the same path is overkill; report the
			// fresh latest job so the client follows it.
			latest, lerr := q.GetLatestFoodGenerationJob(ctx, db.GetLatestFoodGenerationJobParams{
				WorkspaceID: wid, Week: pgtype.Date{Time: monday, Valid: true},
			})
			if lerr != nil {
				return GenerationJob{}, false, fmt.Errorf("read latest generation job: %w", lerr)
			}
			return generationJobFromRow(latest), false, nil
		}
		return GenerationJob{}, false, fmt.Errorf("read running generation job: %w", err)
	}
	return generationJobFromRow(running), false, nil
}

// GenerationJobByID reads one job of the space (foreign workspace: 404).
func (s *Service) GenerationJobByID(ctx context.Context, userID, workspaceID, jobID string) (GenerationJob, error) {
	wid, _, err := s.planLocation(ctx, userID, workspaceID)
	if err != nil {
		return GenerationJob{}, err
	}
	s.failStaleJobs(ctx, wid)
	jid, err := workspace.ParseID(jobID)
	if err != nil {
		return GenerationJob{}, workspace.ErrNotFound
	}
	row, err := s.st.Queries().GetFoodGenerationJob(ctx, db.GetFoodGenerationJobParams{WorkspaceID: wid, ID: jid})
	if errors.Is(err, pgx.ErrNoRows) {
		return GenerationJob{}, workspace.ErrNotFound
	}
	if err != nil {
		return GenerationJob{}, fmt.Errorf("read generation job: %w", err)
	}
	return generationJobFromRow(row), nil
}

// CurrentGenerationJob returns the latest job of a week (resume polling
// after a reopen): the running one first, else the newest.
func (s *Service) CurrentGenerationJob(ctx context.Context, userID, workspaceID, week string) (GenerationJob, error) {
	wid, monday, err := s.planWeekRange(ctx, userID, workspaceID, week)
	if err != nil {
		return GenerationJob{}, err
	}
	s.failStaleJobs(ctx, wid)
	q := s.st.Queries()
	row, err := q.GetRunningFoodGenerationJob(ctx, db.GetRunningFoodGenerationJobParams{
		WorkspaceID: wid, Week: pgtype.Date{Time: monday, Valid: true},
	})
	if err == nil {
		return generationJobFromRow(row), nil
	}
	if !errors.Is(err, pgx.ErrNoRows) {
		return GenerationJob{}, fmt.Errorf("read running generation job: %w", err)
	}
	row, err = q.GetLatestFoodGenerationJob(ctx, db.GetLatestFoodGenerationJobParams{
		WorkspaceID: wid, Week: pgtype.Date{Time: monday, Valid: true},
	})
	if errors.Is(err, pgx.ErrNoRows) {
		return GenerationJob{}, workspace.ErrNotFound
	}
	if err != nil {
		return GenerationJob{}, fmt.Errorf("read latest generation job: %w", err)
	}
	return generationJobFromRow(row), nil
}

// runGenerationJob is the placement worker: background context (not the
// request one), the same generatePlan core with a progress callback that
// persists monotonic stage/progress, then done/error. Completion fires the
// usual plan NotifyPlan inside generatePlan.
func (s *Service) runGenerationJob(jobID, userID, workspaceID string, in GenerateInput) {
	ctx := context.Background()
	wid, err := workspace.ParseID(workspaceID)
	if err != nil {
		return
	}
	jid, err := workspace.ParseID(jobID)
	if err != nil {
		return
	}
	q := s.st.Queries()
	var mu sync.Mutex
	maxProgress := 0.0
	progress := func(stage string, p float64) {
		mu.Lock()
		if p < maxProgress {
			p = maxProgress
		} else {
			maxProgress = p
		}
		mu.Unlock()
		if p < 0 {
			p = 0
		}
		if p > 1 {
			p = 1
		}
		if _, err := q.UpdateFoodGenerationJobProgress(ctx, db.UpdateFoodGenerationJobProgressParams{
			WorkspaceID: wid, ID: jid, Stage: stage, Progress: p,
		}); err != nil {
			slog.Warn("food generation job: progress update failed", slog.String("err", errKind(err)))
		}
	}
	out, err := s.generatePlan(ctx, userID, workspaceID, in, progress)
	if err != nil {
		text := "Не удалось собрать неделю."
		var ve *ValidationError
		if errors.As(err, &ve) {
			text = ve.Message
		} else if errors.Is(err, workspace.ErrNotFound) {
			text = "Пространство не найдено."
		} else {
			slog.Warn("food generation job: failed", slog.String("err", errKind(err)))
		}
		if _, err := q.FailFoodGenerationJob(ctx, db.FailFoodGenerationJobParams{
			WorkspaceID: wid, ID: jid, Error: &text,
		}); err != nil {
			slog.Warn("food generation job: fail update failed", slog.String("err", errKind(err)))
		}
		return
	}
	if _, err := q.FinishFoodGenerationJob(ctx, db.FinishFoodGenerationJobParams{
		WorkspaceID: wid, ID: jid, AgentUsed: out.AgentUsed, AgentRounds: int32(out.AgentRounds),
	}); err != nil {
		slog.Warn("food generation job: finish update failed", slog.String("err", errKind(err)))
	}
}
