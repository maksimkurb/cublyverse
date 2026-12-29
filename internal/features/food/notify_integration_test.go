package food

import (
	"context"
	"io"
	"log/slog"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/maksimkurb/cublyverse/internal/outbox/outboxtest"
	"github.com/maksimkurb/cublyverse/internal/store"
	"github.com/maksimkurb/cublyverse/internal/store/db"
	"github.com/maksimkurb/cublyverse/internal/store/testdb"
	"github.com/maksimkurb/cublyverse/internal/workspace"
	unibot "github.com/maksimkurb/cublyverse/unibot"
)

// fakeNotifyDelivery records what the scheduler sends; it is the fake clock's
// counterpart for the messenger side.
type fakeNotifyDelivery struct {
	mu         sync.Mutex
	sent       []sentNotify
	principals []string
}

type sentNotify struct {
	principal string
	message   unibot.Message
}

func (d *fakeNotifyDelivery) Send(_ context.Context, principalID string, message unibot.Message) ([]unibot.SentMessage, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.sent = append(d.sent, sentNotify{principal: principalID, message: message})
	d.principals = append(d.principals, principalID)
	return []unibot.SentMessage{{Platform: unibot.PlatformTelegram, RemoteMessageID: "1"}}, nil
}

func (d *fakeNotifyDelivery) Edit(_ context.Context, _ []unibot.SentMessage, _ unibot.Message) error {
	return nil
}

func (d *fakeNotifyDelivery) Delete(_ context.Context, _ []unibot.SentMessage) error {
	return nil
}

func (d *fakeNotifyDelivery) count() int {
	d.mu.Lock()
	defer d.mu.Unlock()
	return len(d.sent)
}

func (d *fakeNotifyDelivery) last() unibot.Message {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.sent[len(d.sent)-1].message
}

type notifyEnv struct {
	t        *testing.T
	st       *store.Store
	ws       *workspace.Service
	svc      *Service
	delivery *fakeNotifyDelivery
	now      time.Time
	owner    string
	space    string
}

func newNotifyEnv(t *testing.T, now time.Time) *notifyEnv {
	t.Helper()
	ctx := context.Background()
	url := testdb.StartMigrated(t)
	if err := store.Migrate(ctx, url, slog.New(slog.NewTextHandler(io.Discard, nil))); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	st, err := store.Open(ctx, url)
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	t.Cleanup(st.Close)
	ws := workspace.New(st)
	e := &notifyEnv{t: t, st: st, ws: ws, delivery: &fakeNotifyDelivery{}, now: now}
	e.svc = New(st, ws, WithClock(func() time.Time { return e.now }), WithQueue(outboxtest.New(e.delivery)))
	e.owner = e.user("owner")
	space, err := ws.Create(ctx, e.owner, workspace.AppFood, "Семья")
	if err != nil {
		t.Fatal(err)
	}
	e.space = space.ID
	e.exec(`INSERT INTO food_sources (code, name) VALUES ('manual', 'Свои рецепты') ON CONFLICT DO NOTHING`)
	e.exec(`INSERT INTO food_aisles (code, name, sort) VALUES ('produce', 'Овощи', 1), ('frozen', 'Заморозка', 2), ('other', 'Прочее', 9) ON CONFLICT (code) DO NOTHING`)
	return e
}

func (e *notifyEnv) user(subject string) string {
	e.t.Helper()
	email := subject + "@example.com"
	name := subject
	u, err := e.st.Queries().CreateUser(context.Background(), db.CreateUserParams{
		OidcIssuer: "https://idp.example.com", OidcSubject: subject, Email: &email, DisplayName: &name,
	})
	if err != nil {
		e.t.Fatalf("create user: %v", err)
	}
	_ = pgtype.UUID{}
	return workspace.FormatID(u.ID)
}

func (e *notifyEnv) exec(query string, args ...any) {
	e.t.Helper()
	if _, err := e.st.Pool().Exec(context.Background(), query, args...); err != nil {
		e.t.Fatalf("%s: %v", query, err)
	}
}

func (e *notifyEnv) tick() {
	e.t.Helper()
	job := &notifyJob{service: e.svc, logger: slog.New(slog.NewTextHandler(io.Discard, nil))}
	if err := job.Tick(context.Background()); err != nil {
		e.t.Fatalf("tick: %v", err)
	}
}

func (e *notifyEnv) enableWeekly() {
	e.t.Helper()
	weekly := true
	if _, err := e.svc.UpdateMemberPrefs(context.Background(), e.owner, e.space, MemberPrefsPatch{
		Notify: &NotifyPatch{Weekly: &weekly},
	}); err != nil {
		e.t.Fatalf("enable weekly: %v", err)
	}
}

func (e *notifyEnv) enableMorning() {
	e.t.Helper()
	morning := true
	if _, err := e.svc.UpdateMemberPrefs(context.Background(), e.owner, e.space, MemberPrefsPatch{
		Notify: &NotifyPatch{Morning: &morning},
	}); err != nil {
		e.t.Fatalf("enable morning: %v", err)
	}
}

// Sunday 2026-12-20 18:05 MSK: the default weekly slot with 5 minutes of lateness.
func weeklyNow() time.Time { return time.Date(2026, 12, 20, 15, 5, 0, 0, time.UTC) }

func TestNotifyWeeklySendsOnce(t *testing.T) {
	e := newNotifyEnv(t, weeklyNow())
	ctx := context.Background()
	e.enableWeekly()
	// One dish in the next week gives one open shopping line.
	var ing string
	if err := e.st.Pool().QueryRow(ctx,
		`INSERT INTO food_ingredients (name, aisle) VALUES ('морковь', 'produce') RETURNING id::text`).Scan(&ing); err != nil {
		t.Fatal(err)
	}
	var recipe string
	if err := e.st.Pool().QueryRow(ctx,
		`INSERT INTO food_recipes (source, source_id, title, servings) VALUES ('manual', 'r1', 'Суп', 2) RETURNING id::text`).Scan(&recipe); err != nil {
		t.Fatal(err)
	}
	e.exec(`INSERT INTO food_recipe_ingredients (recipe_id, pos, ingredient_id, raw, qty, unit, grams) VALUES ($1::uuid, 0, $2::uuid, 'морковь', 300, 'g', 300)`, recipe, ing)
	e.exec(`INSERT INTO food_plan_entries (workspace_id, day, slot, recipe_id, title_snapshot, servings) VALUES ($1, '2026-12-21', 'dinner', $2::uuid, 'Суп', 2)`, e.space, recipe)
	// The shopping list is explicit: add the recipe products with the button.
	if _, err := e.svc.AddShoppingRecipes(ctx, e.owner, e.space, "2026-12-21"); err != nil {
		t.Fatalf("add recipes: %v", err)
	}

	e.tick()
	if got := e.delivery.count(); got != 1 {
		t.Fatalf("sent = %d, want 1", got)
	}
	want := "План на неделю готов, в покупках 1 позиция"
	if got := e.delivery.last().Text; got != want {
		t.Fatalf("text = %q, want %q", got, want)
	}
	// A second run for the same date sends nothing.
	e.tick()
	if got := e.delivery.count(); got != 1 {
		t.Fatalf("sent after second tick = %d, want 1", got)
	}
}

func TestNotifyWeeklyEmptyWeekSendsNothing(t *testing.T) {
	e := newNotifyEnv(t, weeklyNow())
	e.enableWeekly()
	e.tick()
	if got := e.delivery.count(); got != 0 {
		t.Fatalf("sent = %d, want 0 for an empty week", got)
	}
}

func TestNotifyWeeklyLateSkips(t *testing.T) {
	// 20:05 MSK, more than 2 hours after the slot.
	late := time.Date(2026, 12, 20, 17, 5, 0, 0, time.UTC)
	e := newNotifyEnv(t, late)
	ctx := context.Background()
	e.enableWeekly()
	var recipe string
	if err := e.st.Pool().QueryRow(ctx,
		`INSERT INTO food_recipes (source, source_id, title, servings) VALUES ('manual', 'r1', 'Суп', 2) RETURNING id::text`).Scan(&recipe); err != nil {
		t.Fatal(err)
	}
	e.exec(`INSERT INTO food_plan_entries (workspace_id, day, slot, recipe_id, title_snapshot, servings) VALUES ($1, '2026-12-21', 'dinner', $2::uuid, 'Суп', 2)`, e.space, recipe)

	e.tick()
	if got := e.delivery.count(); got != 0 {
		t.Fatalf("sent = %d, want 0 when late", got)
	}
	// The skip is recorded: a run back inside the window still sends nothing.
	e.now = weeklyNow()
	e.tick()
	if got := e.delivery.count(); got != 0 {
		t.Fatalf("sent after a late skip = %d, want 0", got)
	}
}

func TestNotifyMorningListsFreezer(t *testing.T) {
	// Monday 2026-12-21 08:05 MSK.
	now := time.Date(2026, 12, 21, 5, 5, 0, 0, time.UTC)
	e := newNotifyEnv(t, now)
	ctx := context.Background()
	e.enableMorning()
	var ing string
	if err := e.st.Pool().QueryRow(ctx,
		`INSERT INTO food_ingredients (name, aisle) VALUES ('курица', 'produce') RETURNING id::text`).Scan(&ing); err != nil {
		t.Fatal(err)
	}
	var todayRecipe, tomorrowRecipe string
	if err := e.st.Pool().QueryRow(ctx,
		`INSERT INTO food_recipes (source, source_id, title, servings) VALUES ('manual', 'r1', 'Плов', 2) RETURNING id::text`).Scan(&todayRecipe); err != nil {
		t.Fatal(err)
	}
	if err := e.st.Pool().QueryRow(ctx,
		`INSERT INTO food_recipes (source, source_id, title, servings) VALUES ('manual', 'r2', 'Суп', 2) RETURNING id::text`).Scan(&tomorrowRecipe); err != nil {
		t.Fatal(err)
	}
	e.exec(`INSERT INTO food_recipe_ingredients (recipe_id, pos, ingredient_id, raw, qty, unit, grams) VALUES ($1::uuid, 0, $2::uuid, 'курица', 300, 'g', 300)`, todayRecipe, ing)
	e.exec(`INSERT INTO food_recipe_ingredients (recipe_id, pos, ingredient_id, raw, qty, unit, grams) VALUES ($1::uuid, 0, $2::uuid, 'курица', 200, 'g', 200)`, tomorrowRecipe, ing)
	e.exec(`INSERT INTO food_plan_entries (workspace_id, day, slot, recipe_id, title_snapshot, servings) VALUES ($1, '2026-12-21', 'dinner', $2::uuid, 'Плов', 2)`, e.space, todayRecipe)
	e.exec(`INSERT INTO food_plan_entries (workspace_id, day, slot, recipe_id, title_snapshot, servings) VALUES ($1, '2026-12-22', 'dinner', $2::uuid, 'Суп', 2)`, e.space, tomorrowRecipe)
	e.exec(`INSERT INTO food_pantry_items (workspace_id, ingredient_id, name, level, location) VALUES ($1, $2::uuid, 'курица', 'have', 'freezer')`, e.space, ing)

	e.tick()
	if got := e.delivery.count(); got != 1 {
		t.Fatalf("sent = %d, want 1", got)
	}
	want := "Сегодня готовим: Плов\nДостаньте из морозилки: курица"
	if got := e.delivery.last().Text; got != want {
		t.Fatalf("text = %q, want %q", got, want)
	}
	e.tick()
	if got := e.delivery.count(); got != 1 {
		t.Fatalf("sent after second tick = %d, want 1", got)
	}
}

func TestNotifyMorningEmptyDaySendsNothing(t *testing.T) {
	now := time.Date(2026, 12, 21, 5, 5, 0, 0, time.UTC)
	e := newNotifyEnv(t, now)
	e.enableMorning()
	e.tick()
	if got := e.delivery.count(); got != 0 {
		t.Fatalf("sent = %d, want 0 for an empty day", got)
	}
}

func TestNotifyOffByDefault(t *testing.T) {
	e := newNotifyEnv(t, weeklyNow())
	ctx := context.Background()
	var recipe string
	if err := e.st.Pool().QueryRow(ctx,
		`INSERT INTO food_recipes (source, source_id, title, servings) VALUES ('manual', 'r1', 'Суп', 2) RETURNING id::text`).Scan(&recipe); err != nil {
		t.Fatal(err)
	}
	e.exec(`INSERT INTO food_plan_entries (workspace_id, day, slot, recipe_id, title_snapshot, servings) VALUES ($1, '2026-12-21', 'dinner', $2::uuid, 'Суп', 2)`, e.space, recipe)
	e.tick()
	if got := e.delivery.count(); got != 0 {
		t.Fatalf("sent = %d, want 0 when disabled", got)
	}
}

func TestNotifyUsesSpaceTimezone(t *testing.T) {
	e := newNotifyEnv(t, weeklyNow())
	ctx := context.Background()
	e.enableWeekly()
	// The space lives in Almaty (UTC+6): 18:05 MSK is 21:05 there, past the
	// late threshold, so the same instant must not notify.
	e.exec(`INSERT INTO food_prefs (workspace_id, timezone) VALUES ($1, 'Asia/Almaty') ON CONFLICT (workspace_id) DO UPDATE SET timezone = excluded.timezone`, e.space)
	var recipe string
	if err := e.st.Pool().QueryRow(ctx,
		`INSERT INTO food_recipes (source, source_id, title, servings) VALUES ('manual', 'r1', 'Суп', 2) RETURNING id::text`).Scan(&recipe); err != nil {
		t.Fatal(err)
	}
	e.exec(`INSERT INTO food_plan_entries (workspace_id, day, slot, recipe_id, title_snapshot, servings) VALUES ($1, '2026-12-21', 'dinner', $2::uuid, 'Суп', 2)`, e.space, recipe)
	e.tick()
	if got := e.delivery.count(); got != 0 {
		t.Fatalf("sent = %d, want 0 for 21:05 in the space zone", got)
	}
}

func TestNotifyOnlyEnabledMembers(t *testing.T) {
	e := newNotifyEnv(t, weeklyNow())
	ctx := context.Background()
	// A second member never opts in.
	friend := e.user("friend")
	if err := e.ws.AddMember(ctx, e.owner, e.space, friend); err != nil {
		t.Fatal(err)
	}
	e.enableWeekly()
	var ing string
	if err := e.st.Pool().QueryRow(ctx,
		`INSERT INTO food_ingredients (name, aisle) VALUES ('морковь', 'produce') RETURNING id::text`).Scan(&ing); err != nil {
		t.Fatal(err)
	}
	var recipe string
	if err := e.st.Pool().QueryRow(ctx,
		`INSERT INTO food_recipes (source, source_id, title, servings) VALUES ('manual', 'r1', 'Суп', 2) RETURNING id::text`).Scan(&recipe); err != nil {
		t.Fatal(err)
	}
	e.exec(`INSERT INTO food_recipe_ingredients (recipe_id, pos, ingredient_id, raw, qty, unit, grams) VALUES ($1::uuid, 0, $2::uuid, 'морковь', 300, 'g', 300)`, recipe, ing)
	e.exec(`INSERT INTO food_plan_entries (workspace_id, day, slot, recipe_id, title_snapshot, servings) VALUES ($1, '2026-12-21', 'dinner', $2::uuid, 'Суп', 2)`, e.space, recipe)

	e.tick()
	if got := e.delivery.count(); got != 1 {
		t.Fatalf("sent = %d, want 1 (only the enabled member)", got)
	}
	e.delivery.mu.Lock()
	principal := e.delivery.principals[0]
	e.delivery.mu.Unlock()
	if principal != e.owner {
		t.Fatalf("delivered to %q, want the enabled member %q", principal, e.owner)
	}
}
