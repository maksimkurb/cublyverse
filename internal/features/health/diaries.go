package health

import (
	"context"
	"fmt"
	"log/slog"
	"strings"
	"time"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/maksimkurb/cublyverse/internal/features/health/norms"
	"github.com/maksimkurb/cublyverse/internal/outbox"
	"github.com/maksimkurb/cublyverse/internal/store/db"
	"github.com/maksimkurb/cublyverse/internal/workspace"
	unibot "github.com/maksimkurb/cublyverse/unibot"
)

// Diary is a diary the caller can read.
type Diary struct {
	OwnerID   string
	Name      string
	AvatarURL string
	Mine      bool
	Assessed  bool
	GoalSys   int
	GoalDia   int
	// Hint is advice drawn from the last days; empty when there is none.
	Hint   string
	Latest *Reading
}

// Diaries returns the caller's diary and those opened to them.
func (s *Service) Diaries(ctx context.Context, userID, timezone string) ([]Diary, error) {
	user, err := workspace.ParseID(userID)
	if err != nil {
		return nil, ErrNotFound
	}
	loc, err := location(timezone)
	if err != nil {
		return nil, err
	}
	rows, err := s.st.Queries().ListHealthDiaries(ctx, user)
	if err != nil {
		return nil, fmt.Errorf("list diaries: %w", err)
	}
	out := make([]Diary, len(rows))
	for i, row := range rows {
		person, err := s.person(ctx, row.ID)
		if err != nil {
			return nil, err
		}
		diary := Diary{
			OwnerID: workspace.FormatID(row.ID), Name: personName(row.DisplayName, row.Email),
			AvatarURL: workspace.GravatarURL(value(row.Email), 96), Mine: row.ID == user, Assessed: person.Assessed(s.now()),
		}
		diary.GoalSys, diary.GoalDia = person.Goal()
		latest, err := s.st.Queries().PageHealthReadings(ctx, db.PageHealthReadingsParams{UserID: row.ID, PageSize: 1})
		if err != nil {
			return nil, fmt.Errorf("get latest reading: %w", err)
		}
		if len(latest) > 0 {
			reading := readingFromRow(person, latest[0])
			diary.Latest = &reading
		}
		if diary.Hint, err = s.hint(ctx, row.ID, person, loc); err != nil {
			return nil, err
		}
		out[i] = diary
	}
	return out, nil
}

// hint looks for a high blood pressure on different days of the last week.
func (s *Service) hint(ctx context.Context, owner pgtype.UUID, person norms.Person, loc *time.Location) (string, error) {
	now := s.now()
	if !person.Assessed(now) {
		return "", nil
	}
	today := bucketStart(now, BucketDay, loc)
	from := today.AddDate(0, 0, 1-hintDays)
	readings, err := s.period(ctx, owner, person, KindPressure, &from, nil)
	if err != nil {
		return "", err
	}
	days := map[time.Time]bool{}
	for _, reading := range readings {
		if norms.RepeatedlyHigh(reading.Systolic, reading.Diastolic) {
			days[bucketStart(reading.MeasuredAt, BucketDay, loc)] = true
		}
	}
	if len(days) < norms.RepeatedDays {
		return "", nil
	}
	return fmt.Sprintf("За последние %d дней давление было 140/90 или выше в %d разных %s. Покажите записи врачу.",
		hintDays, len(days), dayWord(len(days))), nil
}

// dayWord agrees «день» with a number from 2 to 7 after «в»: «в 2 разных дня».
func dayWord(n int) string {
	if n < 5 {
		return "дня"
	}
	return "дней"
}

// People returns the users a diary can be opened to.
func (s *Service) People(ctx context.Context, userID, query string) ([]workspace.Candidate, error) {
	user, err := workspace.ParseID(userID)
	if err != nil {
		return nil, ErrNotFound
	}
	// The same choice of people as for the to-do lists.
	rows, err := s.st.Queries().ListTodoPeople(ctx, db.ListTodoPeopleParams{UserID: user, Query: strings.TrimSpace(query)})
	if err != nil {
		return nil, fmt.Errorf("list people: %w", err)
	}
	out := make([]workspace.Candidate, len(rows))
	for i, row := range rows {
		out[i] = candidate(row.ID, row.DisplayName, row.Email)
	}
	return out, nil
}

// Viewers returns the people the caller opened their diary to.
func (s *Service) Viewers(ctx context.Context, userID string) ([]workspace.Candidate, error) {
	user, err := workspace.ParseID(userID)
	if err != nil {
		return nil, ErrNotFound
	}
	rows, err := s.st.Queries().ListHealthViewers(ctx, user)
	if err != nil {
		return nil, fmt.Errorf("list readers: %w", err)
	}
	out := make([]workspace.Candidate, len(rows))
	for i, row := range rows {
		out[i] = candidate(row.ID, row.DisplayName, row.Email)
	}
	return out, nil
}

// Share replaces the people who can read the caller's diary and tells the new
// ones about it. The message is best effort: the access is saved anyway.
func (s *Service) Share(ctx context.Context, userID string, userIDs []string) ([]workspace.Candidate, error) {
	user, err := workspace.ParseID(userID)
	if err != nil {
		return nil, ErrNotFound
	}
	if len(userIDs) > maxViewers {
		return nil, invalid("Открыть дневник можно не больше чем %d людям.", maxViewers)
	}
	people := []pgtype.UUID{}
	seen := map[pgtype.UUID]bool{user: true}
	for _, id := range userIDs {
		person, err := workspace.ParseID(id)
		if err != nil {
			return nil, invalid("Пользователь не найден.")
		}
		if !seen[person] {
			seen[person] = true
			people = append(people, person)
		}
	}
	added := []string{}
	err = s.st.InTx(ctx, func(q *db.Queries) error {
		known, err := q.CountUsersByIDs(ctx, people)
		if err != nil {
			return fmt.Errorf("check people: %w", err)
		}
		if known != int64(len(people)) {
			return invalid("Пользователь не найден.")
		}
		if err := q.KeepHealthViewers(ctx, db.KeepHealthViewersParams{OwnerID: user, ViewerIds: people}); err != nil {
			return fmt.Errorf("remove readers: %w", err)
		}
		for _, person := range people {
			rows, err := q.AddHealthViewer(ctx, db.AddHealthViewerParams{OwnerID: user, ViewerID: person})
			if err != nil {
				return fmt.Errorf("add a reader: %w", err)
			}
			if rows > 0 {
				added = append(added, workspace.FormatID(person))
			}
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	s.notify(ctx, user, added)
	return s.Viewers(ctx, userID)
}

func (s *Service) notify(ctx context.Context, owner pgtype.UUID, viewers []string) {
	if len(viewers) == 0 || s.queue == nil {
		return
	}
	// The access is saved: a closed page must not stop the messages.
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), notifyTimeout)
	defer cancel()
	row, err := s.st.Queries().GetUserByID(ctx, owner)
	if err != nil {
		s.logger.WarnContext(ctx, "health diary message failed", slog.String("error", err.Error()))
		return
	}
	const format = "%s делится с вами дневником здоровья. Вы можете смотреть записи, но не менять их."
	name := personName(row.DisplayName, row.Email)
	message := unibot.Message{Text: fmt.Sprintf(format, name), HTML: fmt.Sprintf(format, unibot.EscapeHTML(name))}
	if strings.HasPrefix(s.webAppURL, "https://") {
		message.Actions = [][]unibot.Action{{{
			ID: "health_open", Label: "Открыть дневник", Kind: unibot.ActionOpenApp, Style: unibot.ActionStylePrimary,
			URL: strings.TrimRight(s.webAppURL, "/") + "/health?tab=history&diary=" + workspace.FormatID(owner),
		}}}
	}
	for _, viewer := range viewers {
		if err := s.queue.Enqueue(ctx, nil, outbox.Message{UserID: viewer, Message: message}); err != nil {
			s.logger.WarnContext(ctx, "health diary message failed", slog.String("error", err.Error()))
		}
	}
}

// Leave gives up the access to a diary of somebody else.
func (s *Service) Leave(ctx context.Context, userID, ownerID string) error {
	viewer, owner, err := parseIDs(userID, ownerID)
	if err != nil {
		return err
	}
	rows, err := s.st.Queries().LeaveHealthDiary(ctx, db.LeaveHealthDiaryParams{OwnerID: owner, ViewerID: viewer})
	if err != nil {
		return fmt.Errorf("leave a diary: %w", err)
	}
	if rows == 0 {
		return ErrNotFound
	}
	return nil
}

func candidate(id pgtype.UUID, name, email *string) workspace.Candidate {
	return workspace.Candidate{
		UserID: workspace.FormatID(id), DisplayName: value(name), Email: value(email),
		AvatarURL: workspace.GravatarURL(value(email), 96),
	}
}

func personName(name, email *string) string {
	for _, candidate := range []*string{name, email} {
		if text := strings.TrimSpace(value(candidate)); text != "" {
			return text
		}
	}
	return noName
}
