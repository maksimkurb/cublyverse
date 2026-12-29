package food

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/maksimkurb/cublyverse/internal/outbox"
	"github.com/maksimkurb/cublyverse/internal/store/db"
	"github.com/maksimkurb/cublyverse/internal/workspace"
	unibot "github.com/maksimkurb/cublyverse/unibot"
)

// notifyJob sends the weekly and morning notifications every NotifyInterval.
// Only one replica runs a pass at a time (advisory lock); every member is
// handled at most once per local date through food_notifications_sent.
type notifyJob struct {
	service *Service
	logger  *slog.Logger
}

// Name identifies the job in logs.
func (j *notifyJob) Name() string { return "food.notify" }

// Run ticks until ctx ends. A failed pass is logged and does not stop the job.
func (j *notifyJob) Run(ctx context.Context) error {
	ticker := time.NewTicker(NotifyInterval)
	defer ticker.Stop()
	for {
		if err := j.pass(ctx); err != nil && ctx.Err() == nil {
			j.logger.ErrorContext(ctx, "food notify failed", slog.String("error", err.Error()))
		}
		select {
		case <-ctx.Done():
			return nil
		case <-ticker.C:
		}
	}
}

// Tick runs one pass without the lock wait; tests call it directly.
func (j *notifyJob) Tick(ctx context.Context) error { return j.pass(ctx) }

func (j *notifyJob) pass(ctx context.Context) error {
	if j.service.queue == nil {
		return nil
	}
	release, ok, err := j.service.st.TryAdvisoryLock(ctx, LockClassFood, lockKeyNotify)
	if err != nil {
		return err
	}
	if !ok {
		return nil
	}
	defer release()

	now := j.service.now().UTC()
	candidates, err := j.service.st.Queries().ListFoodNotifyCandidates(ctx)
	if err != nil {
		return fmt.Errorf("list notify candidates: %w", err)
	}
	for _, c := range candidates {
		if err := j.notifyMember(ctx, c, now); err != nil && ctx.Err() == nil {
			j.logger.WarnContext(ctx, "food notify member failed",
				slog.String("workspace_id", workspace.FormatID(c.WorkspaceID)),
				slog.String("error", err.Error()))
		}
	}
	return nil
}

func (j *notifyJob) notifyMember(ctx context.Context, c db.ListFoodNotifyCandidatesRow, now time.Time) error {
	notify := decodeNotify(c.Notify)
	if !notify.Weekly && !notify.Morning {
		return nil
	}
	loc, err := time.LoadLocation(c.Timezone)
	if err != nil {
		loc = time.UTC
	}
	userID := workspace.FormatID(c.UserID)
	spaceID := workspace.FormatID(c.WorkspaceID)

	if sched := weeklySchedule(now, loc, notify); sched.Due || sched.Late {
		if err := j.notifyWeekly(ctx, c, userID, spaceID, sched, loc); err != nil {
			return err
		}
	}
	if sched := morningSchedule(now, loc, notify); sched.Due || sched.Late {
		if err := j.notifyMorning(ctx, c, userID, spaceID, sched, now, loc); err != nil {
			return err
		}
	}
	return nil
}

// sentRow reads whether the member already has a row for the kind and date.
func sentRow(ctx context.Context, q *db.Queries, c db.ListFoodNotifyCandidatesRow, kind, forDate string) (bool, error) {
	date, err := time.Parse("2006-01-02", forDate)
	if err != nil {
		return false, err
	}
	return q.ExistsFoodNotificationSent(ctx, db.ExistsFoodNotificationSentParams{
		WorkspaceID: c.WorkspaceID,
		UserID:      c.UserID,
		Kind:        kind,
		ForDate:     pgtype.Date{Time: date, Valid: true},
	})
}

func markSent(ctx context.Context, q *db.Queries, c db.ListFoodNotifyCandidatesRow, kind, forDate string) error {
	date, err := time.Parse("2006-01-02", forDate)
	if err != nil {
		return err
	}
	_, err = q.InsertFoodNotificationSent(ctx, db.InsertFoodNotificationSentParams{
		WorkspaceID: c.WorkspaceID,
		UserID:      c.UserID,
		Kind:        kind,
		ForDate:     pgtype.Date{Time: date, Valid: true},
	})
	return err
}

// enqueue queues a notification once per person, space and date, also when the
// process stops before markSent. A messenger that is down for longer than a run
// may be late makes it pointless.
func (j *notifyJob) enqueue(ctx context.Context, kind, userID, spaceID, forDate string, message unibot.Message) error {
	return j.service.queue.Enqueue(ctx, nil, outbox.Message{
		UserID: userID, Message: message, TTL: NotifyLateThreshold,
		Key: "food." + kind + ":" + spaceID + ":" + forDate,
	})
}

// notifyWeekly sends "План на неделю готов" for the next week. An empty week
// sends nothing and leaves no row, so a dish added later within the window
// still notifies. A late run only records the date.
func (j *notifyJob) notifyWeekly(ctx context.Context, c db.ListFoodNotifyCandidatesRow, userID, spaceID string, sched notifySchedule, loc *time.Location) error {
	q := j.service.st.Queries()
	sent, err := sentRow(ctx, q, c, NotifyWeekly, sched.ForDate)
	if err != nil || sent {
		return err
	}
	if sched.Late {
		return markSent(ctx, q, c, NotifyWeekly, sched.ForDate)
	}

	y, m, d := sched.Scheduled.Date()
	today := time.Date(y, m, d, 0, 0, 0, 0, time.UTC)
	monday := nextWeekMonday(today)
	sunday := monday.AddDate(0, 0, 6)
	count, err := q.CountFoodPlanWeekEntries(ctx, db.CountFoodPlanWeekEntriesParams{
		WorkspaceID: c.WorkspaceID,
		Day:         pgtype.Date{Time: monday, Valid: true},
		Day_2:       pgtype.Date{Time: sunday, Valid: true},
	})
	if err != nil {
		return fmt.Errorf("count next week entries: %w", err)
	}
	if count == 0 {
		return nil
	}
	list, err := j.service.ShoppingList(ctx, userID, spaceID, monday.Format("2006-01-02"))
	if err != nil {
		if errors.Is(err, workspace.ErrNotFound) {
			return nil
		}
		return fmt.Errorf("read shopping list: %w", err)
	}
	open := 0
	for _, line := range list.Lines {
		if !line.Bought && !line.Hidden {
			open++
		}
	}
	if err := j.enqueue(ctx, NotifyWeekly, userID, spaceID, sched.ForDate, weeklyMessage(open)); err != nil {
		return fmt.Errorf("send weekly notification: %w", err)
	}
	return markSent(ctx, q, c, NotifyWeekly, sched.ForDate)
}

// notifyMorning sends today's dishes with the freezer take-out list. A day
// without dishes sends nothing and leaves no row. A late run only records.
func (j *notifyJob) notifyMorning(ctx context.Context, c db.ListFoodNotifyCandidatesRow, userID, spaceID string, sched notifySchedule, now time.Time, loc *time.Location) error {
	q := j.service.st.Queries()
	sent, err := sentRow(ctx, q, c, NotifyMorning, sched.ForDate)
	if err != nil || sent {
		return err
	}
	if sched.Late {
		return markSent(ctx, q, c, NotifyMorning, sched.ForDate)
	}

	day, err := time.Parse("2006-01-02", sched.ForDate)
	if err != nil {
		return err
	}
	titles, err := q.ListFoodPlanDayTitles(ctx, db.ListFoodPlanDayTitlesParams{
		WorkspaceID: c.WorkspaceID,
		Day:         pgtype.Date{Time: day, Valid: true},
	})
	if err != nil {
		return fmt.Errorf("list day titles: %w", err)
	}
	var today []string
	for _, t := range titles {
		if t.Status != PlanPlanned {
			continue
		}
		today = append(today, t.TitleSnapshot)
	}
	if len(today) == 0 {
		return nil
	}
	freezer, err := j.freezerTakeout(ctx, c.WorkspaceID, day)
	if err != nil {
		return err
	}
	if err := j.enqueue(ctx, NotifyMorning, userID, spaceID, sched.ForDate, morningMessage(today, freezer)); err != nil {
		return fmt.Errorf("send morning notification: %w", err)
	}
	return markSent(ctx, q, c, NotifyMorning, sched.ForDate)
}

// freezerTakeout lists the names of the freezer rows whose ingredient is
// needed by a planned cook dish today or tomorrow.
func (j *notifyJob) freezerTakeout(ctx context.Context, wid pgtype.UUID, today time.Time) ([]string, error) {
	q := j.service.st.Queries()
	tomorrow := today.AddDate(0, 0, 1)
	recipes, err := q.ListFoodNotifyCookRecipes(ctx, db.ListFoodNotifyCookRecipesParams{
		WorkspaceID: wid,
		Day:         pgtype.Date{Time: today, Valid: true},
		Day_2:       pgtype.Date{Time: tomorrow, Valid: true},
	})
	if err != nil {
		return nil, fmt.Errorf("list cook recipes: %w", err)
	}
	if len(recipes) == 0 {
		return nil, nil
	}
	needed := map[pgtype.UUID]bool{}
	lines, err := q.FoodRecipeHaveLines(ctx, db.FoodRecipeHaveLinesParams{
		Ids:         recipes,
		WorkspaceID: wid,
	})
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, nil
		}
		return nil, fmt.Errorf("read recipe lines: %w", err)
	}
	for _, l := range lines {
		if l.IngredientID.Valid {
			needed[l.IngredientID] = true
		}
	}
	if len(needed) == 0 {
		return nil, nil
	}
	rows, err := q.ListFoodFreezerNames(ctx, wid)
	if err != nil {
		return nil, fmt.Errorf("list freezer rows: %w", err)
	}
	seen := map[string]bool{}
	var out []string
	for _, r := range rows {
		if needed[r.IngredientID] && !seen[r.Name] {
			seen[r.Name] = true
			out = append(out, r.Name)
		}
	}
	return out, nil
}
