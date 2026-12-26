// Package todo implements the to-do lists of the reminders section. A list
// belongs to its owner, who picks the people who see and change it; access is
// per list, unlike the spaces of internal/workspace.
//
// Every method is scoped by the caller: a list that is not shared with them is
// indistinguishable from an unknown one.
package todo

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/url"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/maksimkurb/cublyverse/internal/store"
	"github.com/maksimkurb/cublyverse/internal/store/db"
	"github.com/maksimkurb/cublyverse/internal/workspace"
	unibot "github.com/maksimkurb/cublyverse/unibot"
)

// Limits of the feature. The lists of a user are loaded in one response, so
// they stay bounded.
const (
	MaxTitleRunes = 80
	MaxTextRunes  = 500
	MaxLists      = 50
	MaxItems      = 300
	MaxPeople     = 50
)

// notifyTimeout bounds the messages of one sharing.
const notifyTimeout = 30 * time.Second

var (
	// ErrNotFound means the list or item does not exist, is not shared with
	// the caller, or needs its owner.
	ErrNotFound = errors.New("todo: not found")
	// ErrOwner means the owner tried to leave their own list.
	ErrOwner = errors.New("todo: the owner cannot leave the list")
)

// ValidationError is a client mistake with a message fit for the user.
type ValidationError struct{ Message string }

func (e *ValidationError) Error() string { return e.Message }

// List is a to-do list with everything the screen shows.
type List struct {
	ID        string
	Title     string
	IsOwner   bool
	Members   []Member
	Items     []Item
	CreatedAt time.Time
}

// Member is a person with access to a list.
type Member struct {
	UserID    string
	Name      string
	AvatarURL string
}

// Item is one thing to do.
type Item struct {
	ID     string
	Text   string
	DoneAt *time.Time
	DoneBy string
}

// ItemPatch changes the given fields of an item.
type ItemPatch struct {
	Text *string
	Done *bool
}

// ShareResult tells who learned about a shared list.
type ShareResult struct {
	List      List
	Notified  int
	Unreached []string
}

// Delivery sends a message to a user the way they chose.
type Delivery interface {
	Send(ctx context.Context, principalID string, message unibot.Message) ([]unibot.SentMessage, error)
}

// Service is the to-do list business logic.
type Service struct {
	st        *store.Store
	delivery  Delivery
	webAppURL string
	logger    *slog.Logger
}

// New returns the service. webAppURL is the WebApp root ("https://host/app/");
// without it the messages carry no button.
func New(st *store.Store, delivery Delivery, webAppURL string, logger *slog.Logger) *Service {
	if logger == nil {
		logger = slog.Default()
	}
	return &Service{st: st, delivery: delivery, webAppURL: webAppURL, logger: logger}
}

// Lists returns every list the user has access to, oldest first.
func (s *Service) Lists(ctx context.Context, userID string) ([]List, error) {
	uid, err := workspace.ParseID(userID)
	if err != nil {
		return nil, ErrNotFound
	}
	rows, err := s.st.Queries().ListTodoLists(ctx, uid)
	if err != nil {
		return nil, fmt.Errorf("list to-do lists: %w", err)
	}
	return load(ctx, s.st.Queries(), uid, rows)
}

// Create makes an empty private list.
func (s *Service) Create(ctx context.Context, userID, title string) (List, error) {
	title, err := cleanText(title, MaxTitleRunes, "Введите название списка.", "Название")
	if err != nil {
		return List{}, err
	}
	uid, err := workspace.ParseID(userID)
	if err != nil {
		return List{}, ErrNotFound
	}
	var out List
	err = s.st.InTx(ctx, func(q *db.Queries) error {
		count, err := q.CountOwnedTodoLists(ctx, uid)
		if err != nil {
			return fmt.Errorf("count to-do lists: %w", err)
		}
		if count >= MaxLists {
			return invalid("Больше %d списков создать нельзя: удалите ненужные.", MaxLists)
		}
		row, err := q.CreateTodoList(ctx, db.CreateTodoListParams{OwnerID: uid, Title: title})
		if err != nil {
			return fmt.Errorf("create to-do list: %w", err)
		}
		if _, err := q.AddTodoListMember(ctx, db.AddTodoListMemberParams{ListID: row.ID, UserID: uid}); err != nil {
			return fmt.Errorf("add the owner: %w", err)
		}
		out, err = loadOne(ctx, q, uid, row)
		return err
	})
	return out, err
}

// Rename changes the title for everybody.
func (s *Service) Rename(ctx context.Context, userID, listID, title string) (List, error) {
	title, err := cleanText(title, MaxTitleRunes, "Введите название списка.", "Название")
	if err != nil {
		return List{}, err
	}
	return s.change(ctx, userID, listID, func(q *db.Queries, list db.TodoList, _ pgtype.UUID) error {
		return q.RenameTodoList(ctx, db.RenameTodoListParams{ID: list.ID, Title: title})
	})
}

// Delete removes a list for everybody; only the owner may do it.
func (s *Service) Delete(ctx context.Context, userID, listID string) error {
	uid, id, err := parseIDs(userID, listID)
	if err != nil {
		return err
	}
	rows, err := s.st.Queries().DeleteTodoList(ctx, db.DeleteTodoListParams{ID: id, OwnerID: uid})
	if err != nil {
		return fmt.Errorf("delete to-do list: %w", err)
	}
	if rows == 0 {
		return ErrNotFound
	}
	return nil
}

// Leave takes a shared list away from the caller.
func (s *Service) Leave(ctx context.Context, userID, listID string) error {
	uid, id, err := parseIDs(userID, listID)
	if err != nil {
		return err
	}
	list, err := s.st.Queries().GetTodoList(ctx, db.GetTodoListParams{ID: id, UserID: uid})
	if err != nil {
		return notFound(err, "get to-do list")
	}
	if list.OwnerID == uid {
		return ErrOwner
	}
	if _, err := s.st.Queries().RemoveTodoListMember(ctx, db.RemoveTodoListMemberParams{ListID: id, UserID: uid}); err != nil {
		return fmt.Errorf("leave to-do list: %w", err)
	}
	return nil
}

// AddItem adds an item to the end of the list.
func (s *Service) AddItem(ctx context.Context, userID, listID, text string) (List, error) {
	return s.AddItems(ctx, userID, listID, []string{text})
}

// AddItems adds several items in the given order, all or none of them.
func (s *Service) AddItems(ctx context.Context, userID, listID string, texts []string) (List, error) {
	texts, err := cleanItems(texts)
	if err != nil {
		return List{}, err
	}
	return s.change(ctx, userID, listID, func(q *db.Queries, list db.TodoList, uid pgtype.UUID) error {
		count, err := q.CountTodoItems(ctx, list.ID)
		if err != nil {
			return err
		}
		if int(count)+len(texts) > MaxItems {
			return invalid("В списке может быть не больше %d дел: уберите выполненные.", MaxItems)
		}
		for _, text := range texts {
			if err := q.CreateTodoItem(ctx, db.CreateTodoItemParams{ListID: list.ID, Text: text, CreatedBy: uid}); err != nil {
				return err
			}
		}
		return nil
	})
}

func cleanItems(texts []string) ([]string, error) {
	if len(texts) == 0 {
		return nil, invalid("Напишите, что нужно сделать.")
	}
	out := make([]string, len(texts))
	for i, text := range texts {
		var err error
		if out[i], err = cleanText(text, MaxTextRunes, "Напишите, что нужно сделать.", "Дело"); err != nil {
			return nil, err
		}
	}
	return out, nil
}

// UpdateItem marks an item or changes its text.
func (s *Service) UpdateItem(ctx context.Context, userID, listID, itemID string, patch ItemPatch) (List, error) {
	if patch.Text != nil {
		text, err := cleanText(*patch.Text, MaxTextRunes, "Напишите, что нужно сделать.", "Дело")
		if err != nil {
			return List{}, err
		}
		patch.Text = &text
	}
	item, err := workspace.ParseID(itemID)
	if err != nil {
		return List{}, ErrNotFound
	}
	return s.change(ctx, userID, listID, func(q *db.Queries, list db.TodoList, uid pgtype.UUID) error {
		rows, err := q.UpdateTodoItem(ctx, db.UpdateTodoItemParams{
			ID: item, ListID: list.ID, UserID: uid, Text: patch.Text, Done: patch.Done,
		})
		return oneRow(rows, err)
	})
}

// DeleteItem removes one item.
func (s *Service) DeleteItem(ctx context.Context, userID, listID, itemID string) (List, error) {
	item, err := workspace.ParseID(itemID)
	if err != nil {
		return List{}, ErrNotFound
	}
	return s.change(ctx, userID, listID, func(q *db.Queries, list db.TodoList, _ pgtype.UUID) error {
		rows, err := q.DeleteTodoItem(ctx, db.DeleteTodoItemParams{ID: item, ListID: list.ID})
		return oneRow(rows, err)
	})
}

// ClearDone removes every done item.
func (s *Service) ClearDone(ctx context.Context, userID, listID string) (List, error) {
	return s.change(ctx, userID, listID, func(q *db.Queries, list db.TodoList, _ pgtype.UUID) error {
		return q.DeleteDoneTodoItems(ctx, list.ID)
	})
}

// People returns the users a list can be shared with.
func (s *Service) People(ctx context.Context, userID, query string) ([]workspace.Candidate, error) {
	uid, err := workspace.ParseID(userID)
	if err != nil {
		return nil, ErrNotFound
	}
	rows, err := s.st.Queries().ListTodoPeople(ctx, db.ListTodoPeopleParams{UserID: uid, Query: strings.TrimSpace(query)})
	if err != nil {
		return nil, fmt.Errorf("list people: %w", err)
	}
	out := make([]workspace.Candidate, 0, len(rows))
	for _, row := range rows {
		email := deref(row.Email)
		out = append(out, workspace.Candidate{
			UserID: workspace.FormatID(row.ID), DisplayName: deref(row.DisplayName),
			Email: email, AvatarURL: workspace.GravatarURL(email, 96),
		})
	}
	return out, nil
}

// Share replaces the people of a list and tells the new ones about it. A
// person the bot cannot reach still gets access and is named in the result.
func (s *Service) Share(ctx context.Context, userID, listID string, userIDs []string) (ShareResult, error) {
	uid, id, err := parseIDs(userID, listID)
	if err != nil {
		return ShareResult{}, err
	}
	if len(userIDs) > MaxPeople {
		return ShareResult{}, invalid("Поделиться можно не больше чем с %d людьми.", MaxPeople)
	}
	people := []pgtype.UUID{}
	seen := map[pgtype.UUID]bool{uid: true}
	for _, value := range userIDs {
		person, err := workspace.ParseID(value)
		if err != nil {
			return ShareResult{}, invalid("Пользователь не найден.")
		}
		if !seen[person] {
			seen[person] = true
			people = append(people, person)
		}
	}

	result := ShareResult{Unreached: []string{}}
	added := map[string]bool{}
	err = s.st.InTx(ctx, func(q *db.Queries) error {
		row, err := q.LockTodoList(ctx, db.LockTodoListParams{ID: id, UserID: uid})
		if err != nil {
			return notFound(err, "lock to-do list")
		}
		if row.OwnerID != uid {
			return ErrNotFound
		}
		known, err := q.CountUsersByIDs(ctx, people)
		if err != nil {
			return fmt.Errorf("check people: %w", err)
		}
		if known != int64(len(people)) {
			return invalid("Пользователь не найден.")
		}
		if err := q.KeepTodoListMembers(ctx, db.KeepTodoListMembersParams{ListID: id, UserIds: append(people, uid)}); err != nil {
			return fmt.Errorf("remove people: %w", err)
		}
		for _, person := range people {
			rows, err := q.AddTodoListMember(ctx, db.AddTodoListMemberParams{ListID: id, UserID: person})
			if err != nil {
				return fmt.Errorf("add a person: %w", err)
			}
			if rows > 0 {
				added[workspace.FormatID(person)] = true
			}
		}
		result.List, err = loadOne(ctx, q, uid, row)
		return err
	})
	if err != nil {
		return ShareResult{}, err
	}

	// The access is saved: a closed page must not stop the messages.
	sendCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), notifyTimeout)
	defer cancel()
	message := s.shareMessage(result.List, userID)
	for _, member := range result.List.Members {
		if !added[member.UserID] {
			continue
		}
		if err := s.send(sendCtx, member.UserID, message); err != nil {
			s.logger.Warn("to-do list message failed", slog.String("list_id", listID), slog.String("error", err.Error()))
			result.Unreached = append(result.Unreached, member.Name)
			continue
		}
		result.Notified++
	}
	return result, nil
}

func (s *Service) send(ctx context.Context, userID string, message unibot.Message) error {
	if s.delivery == nil {
		return errors.New("no messenger delivery")
	}
	_, err := s.delivery.Send(ctx, userID, message)
	return err
}

// shareMessage tells a person that a list was opened for them.
func (s *Service) shareMessage(list List, ownerID string) unibot.Message {
	owner := noName
	for _, member := range list.Members {
		if member.UserID == ownerID {
			owner = member.Name
		}
	}
	const format = "%s делится с вами списком дел «%s»."
	message := unibot.Message{
		Text: fmt.Sprintf(format, owner, list.Title),
		HTML: fmt.Sprintf(format, unibot.EscapeHTML(owner), "<b>"+unibot.EscapeHTML(list.Title)+"</b>"),
	}
	if strings.HasPrefix(s.webAppURL, "https://") {
		link := strings.TrimRight(s.webAppURL, "/") + "/reminders?tab=lists&list=" + url.QueryEscape(list.ID)
		message.Actions = [][]unibot.Action{{
			{ID: "todo_open", Label: "Открыть список", Kind: unibot.ActionOpenApp, URL: link, Style: unibot.ActionStylePrimary},
		}}
	}
	return message
}

// change runs fn over a locked list the caller has access to and returns the
// list as it is afterwards.
func (s *Service) change(ctx context.Context, userID, listID string, fn func(q *db.Queries, list db.TodoList, uid pgtype.UUID) error) (List, error) {
	uid, id, err := parseIDs(userID, listID)
	if err != nil {
		return List{}, err
	}
	var out List
	err = s.st.InTx(ctx, func(q *db.Queries) error {
		row, err := q.LockTodoList(ctx, db.LockTodoListParams{ID: id, UserID: uid})
		if err != nil {
			return notFound(err, "lock to-do list")
		}
		if err := fn(q, row, uid); err != nil {
			return fmt.Errorf("change to-do list: %w", err)
		}
		if row, err = q.GetTodoList(ctx, db.GetTodoListParams{ID: id, UserID: uid}); err != nil {
			return notFound(err, "get to-do list")
		}
		out, err = loadOne(ctx, q, uid, row)
		return err
	})
	return out, err
}

func loadOne(ctx context.Context, q *db.Queries, uid pgtype.UUID, row db.TodoList) (List, error) {
	lists, err := load(ctx, q, uid, []db.TodoList{row})
	if err != nil {
		return List{}, err
	}
	return lists[0], nil
}

// load adds the people and items to lists in two queries.
func load(ctx context.Context, q *db.Queries, uid pgtype.UUID, rows []db.TodoList) ([]List, error) {
	out := make([]List, len(rows))
	ids := make([]pgtype.UUID, len(rows))
	index := make(map[pgtype.UUID]*List, len(rows))
	for i, row := range rows {
		out[i] = List{
			ID: workspace.FormatID(row.ID), Title: row.Title, IsOwner: row.OwnerID == uid,
			Members: []Member{}, Items: []Item{}, CreatedAt: row.CreatedAt,
		}
		ids[i] = row.ID
		index[row.ID] = &out[i]
	}
	if len(rows) == 0 {
		return out, nil
	}
	members, err := q.ListTodoListMembers(ctx, ids)
	if err != nil {
		return nil, fmt.Errorf("list to-do people: %w", err)
	}
	for _, row := range members {
		list := index[row.ListID]
		email := deref(row.Email)
		list.Members = append(list.Members, Member{
			UserID: workspace.FormatID(row.ID), Name: personName(deref(row.DisplayName), email),
			AvatarURL: workspace.GravatarURL(email, 96),
		})
	}
	items, err := q.ListTodoItems(ctx, ids)
	if err != nil {
		return nil, fmt.Errorf("list to-do items: %w", err)
	}
	for _, row := range items {
		item := Item{ID: workspace.FormatID(row.ID), Text: row.Text}
		if row.DoneAt.Valid {
			at := row.DoneAt.Time
			item.DoneAt = &at
		}
		if row.DoneBy.Valid {
			item.DoneBy = workspace.FormatID(row.DoneBy)
		}
		list := index[row.ListID]
		list.Items = append(list.Items, item)
	}
	return out, nil
}

const noName = "Без имени"

func personName(name, email string) string {
	for _, value := range []string{strings.TrimSpace(name), email} {
		if value != "" {
			return value
		}
	}
	return noName
}

func cleanText(value string, limit int, empty, what string) (string, error) {
	value = strings.TrimSpace(value)
	if value == "" {
		return "", invalid("%s", empty)
	}
	if utf8.RuneCountInString(value) > limit {
		return "", invalid("%s: не больше %d символов.", what, limit)
	}
	return value, nil
}

func invalid(format string, args ...any) error {
	return &ValidationError{Message: fmt.Sprintf(format, args...)}
}

func parseIDs(userID, listID string) (uid, id pgtype.UUID, err error) {
	if uid, err = workspace.ParseID(userID); err != nil {
		return uid, id, ErrNotFound
	}
	if id, err = workspace.ParseID(listID); err != nil {
		return uid, id, ErrNotFound
	}
	return uid, id, nil
}

func notFound(err error, what string) error {
	if errors.Is(err, pgx.ErrNoRows) {
		return ErrNotFound
	}
	return fmt.Errorf("%s: %w", what, err)
}

func oneRow(rows int64, err error) error {
	if err == nil && rows == 0 {
		return ErrNotFound
	}
	return err
}

func deref(value *string) string {
	if value == nil {
		return ""
	}
	return *value
}
