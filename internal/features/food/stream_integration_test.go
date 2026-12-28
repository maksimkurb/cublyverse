package food_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/maksimkurb/cublyverse/internal/features/food"
	"github.com/maksimkurb/cublyverse/internal/store/db"
	"github.com/maksimkurb/cublyverse/internal/workspace"
)

// streamFixture is a food space with reference data, a recorder-notified
// service for the method table, a pg_notify service for live delivery and a
// hub with injectable timing.
type streamFixture struct {
	*env
	rec     *recorder
	recSvc  *food.Service
	liveSvc *food.Service
	hub     *food.Hub
	user    string
	user2   string
	space   string
	monday  string
}

func newStreamFixture(t testing.TB, cfg food.StreamConfig) *streamFixture {
	t.Helper()
	e := newEnv(t)
	e.seedReference(t)
	e.exec(t, `INSERT INTO food_cuisines (code, name, familiar) VALUES ('other', 'Другая', false)`)
	rec := &recorder{}
	f := &streamFixture{
		env: e, rec: rec,
		recSvc:  food.New(e.st, e.workspaces, food.WithNotifier(rec)),
		liveSvc: food.New(e.st, e.workspaces, food.WithNotifier(food.NewPgNotifier(e.st))),
		monday:  "2026-12-14",
	}
	f.user = e.user(t, "owner")
	member := e.user(t, "member")
	space, err := e.workspaces.Create(context.Background(), f.user, workspace.AppFood, "Семья")
	if err != nil {
		t.Fatal(err)
	}
	f.space = space.ID
	if err := e.workspaces.AddMember(context.Background(), f.user, f.space, member); err != nil {
		t.Fatal(err)
	}
	f.user2 = member
	f.hub = food.NewHub(e.st, e.workspaces, cfg)
	f.hub.AttachService(f.liveSvc)
	f.hub.Start(context.Background())
	t.Cleanup(f.hub.Close)
	return f
}

func testStreamConfig() food.StreamConfig {
	return food.StreamConfig{
		KeepaliveInterval: time.Hour,
		PresenceInterval:  time.Hour,
		PresenceTTL:       75 * time.Second,
		ShoppingDelay:     300 * time.Millisecond,
		QueueSize:         256,
	}
}

// kindsSince returns the notifier kinds recorded after n.
func (r *recorder) kindsSince(n int) []string {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]string{}, r.kinds[n:]...)
}

// wire is the decoded SSE payload of one stream message.
type wire struct {
	Type     string `json:"type"`
	Entity   string `json:"entity"`
	Key      string `json:"key"`
	Op       string `json:"op"`
	Presence []struct {
		UserID      string `json:"user_id"`
		DisplayName string `json:"display_name"`
	} `json:"presence"`
	Snapshot json.RawMessage `json:"snapshot"`
}

// decodeFrame decodes one SSE frame payload.
func decodeFrame(t testing.TB, frame []byte) wire {
	t.Helper()
	const prefix = "data: "
	if !strings.HasPrefix(string(frame), prefix) {
		t.Fatalf("frame = %q, want data prefix", frame)
	}
	var w wire
	if err := json.Unmarshal([]byte(strings.TrimSpace(strings.TrimPrefix(string(frame), prefix))), &w); err != nil {
		t.Fatalf("decode frame: %v", err)
	}
	return w
}

// nextFrame reads one SSE frame and decodes the data payload.
func nextFrame(t testing.TB, sub *food.Subscription, timeout time.Duration) (wire, []byte) {
	t.Helper()
	timer := time.NewTimer(timeout)
	defer timer.Stop()
	select {
	case frame, ok := <-sub.C:
		if !ok {
			t.Fatal("stream closed while waiting for a frame")
		}
		raw := frame
		const prefix = "data: "
		if !strings.HasPrefix(string(raw), prefix) {
			t.Fatalf("frame = %q, want data prefix", raw)
		}
		body := []byte(strings.TrimSpace(strings.TrimPrefix(string(raw), prefix)))
		return decodeFrame(t, frame), body
	case <-timer.C:
		t.Fatal("timed out waiting for a stream frame")
	}
	return wire{}, nil
}

// waitForType skips keepalive/presence/shopping frames until want arrives.
func waitForType(t testing.TB, sub *food.Subscription, want string, timeout time.Duration) (wire, []byte) {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for {
		rest := time.Until(deadline)
		if rest <= 0 {
			t.Fatalf("timed out waiting for %q", want)
		}
		w, raw := nextFrame(t, sub, rest)
		if w.Type == want {
			return w, raw
		}
	}
}

// closedWithin reports whether the stream channel closes before timeout,
// discarding any frames queued ahead of the close.
func closedWithin(sub *food.Subscription, timeout time.Duration) bool {
	timer := time.NewTimer(timeout)
	defer timer.Stop()
	for {
		select {
		case _, ok := <-sub.C:
			if !ok {
				return true
			}
		case <-timer.C:
			return false
		}
	}
}

// waitClosed fails the test unless the stream closes before timeout.
func waitClosed(t testing.TB, sub *food.Subscription, timeout time.Duration) {
	t.Helper()
	if !closedWithin(sub, timeout) {
		t.Fatal("stream stayed open")
	}
}

func (f *streamFixture) catalogueRecipe(t testing.TB, title string) string {
	t.Helper()
	// dish_type soup and a short time make the recipe a planner candidate, so
	// the generate step of the method table has something to write.
	f.exec(t, `INSERT INTO food_recipes (source, source_id, title, servings, dish_type, cuisine, total_min) VALUES ('manual', $1, $2, 2, 'soup', 'russian', 30)`, uuid.NewString(), title)
	var id string
	if err := f.st.Pool().QueryRow(context.Background(), `SELECT id::text FROM food_recipes WHERE title = $1 ORDER BY id DESC LIMIT 1`, title).Scan(&id); err != nil {
		t.Fatal(err)
	}
	return id
}

// TestStreamMethodEventTable covers every mutating service method: each one
// must notify, with the kind the hub fans out. F3-2 own recipes are included;
// later stories extend the table with their own methods.
func TestStreamMethodEventTable(t *testing.T) {
	// A past week is not filled, so its date moves with the clock.
	nextWeek, _ := upcomingPlanDates()
	f := newStreamFixture(t, testStreamConfig())
	ctx := context.Background()
	recipe := f.catalogueRecipe(t, "Борщ")

	type step struct {
		name string
		kind string
		call func() error
	}
	ownID := ""
	manualID := uuid.NewString()
	manualWeek := "2026-12-14"
	steps := []step{
		{"update prefs", food.NotifyPrefs, func() error {
			_, err := f.recSvc.UpdatePrefs(ctx, f.user, f.space, food.PrefsPatch{Onboarded: true})
			return err
		}},
		{"update member prefs", food.NotifyPrefs, func() error {
			_, err := f.recSvc.UpdateMemberPrefs(ctx, f.user, f.space, food.MemberPrefsPatch{Onboarded: true})
			return err
		}},
		{"add pantry", "pantry", func() error {
			_, err := f.recSvc.AddPantryItem(ctx, f.user, f.space, food.PantryInput{Name: "мука"})
			return err
		}},
		{"update pantry", "pantry", func() error {
			it, err := f.recSvc.AddPantryItem(ctx, f.user, f.space, food.PantryInput{Name: "соль"})
			if err != nil {
				return err
			}
			_, err = f.recSvc.UpdatePantryItem(ctx, f.user, f.space, workspace.FormatID(it.ID), food.PantryUpdate{Level: ptr("low")})
			return err
		}},
		{"adjust pantry", "pantry", func() error {
			it, err := f.recSvc.AddPantryItem(ctx, f.user, f.space, food.PantryInput{Name: "сахар"})
			if err != nil {
				return err
			}
			_, err = f.recSvc.AdjustPantry(ctx, f.user, f.space, workspace.FormatID(it.ID), uuid.NewString(), 1)
			return err
		}},
		{"delete pantry", "pantry", func() error {
			it, err := f.recSvc.AddPantryItem(ctx, f.user, f.space, food.PantryInput{Name: "чай"})
			if err != nil {
				return err
			}
			return f.recSvc.DeletePantryItem(ctx, f.user, f.space, workspace.FormatID(it.ID))
		}},
		{"create pantry item", "pantry", func() error {
			_, err := f.recSvc.CreatePantryItem(ctx, f.user, f.space, food.PantryItemInput{ID: uuid.NewString(), Name: "кофе"})
			return err
		}},
		{"adjust pantry qty", "pantry", func() error {
			id := uuid.NewString()
			if _, err := f.recSvc.CreatePantryItem(ctx, f.user, f.space, food.PantryItemInput{ID: id, Name: "рис"}); err != nil {
				return err
			}
			_, err := f.recSvc.AdjustPantryQty(ctx, f.user, f.space, id, uuid.NewString(), 1)
			return err
		}},
		{"set pantry qty", "pantry", func() error {
			id := uuid.NewString()
			if _, err := f.recSvc.CreatePantryItem(ctx, f.user, f.space, food.PantryItemInput{ID: id, Name: "гречка"}); err != nil {
				return err
			}
			_, err := f.recSvc.SetPantryQty(ctx, f.user, f.space, id, uuid.NewString(), f64(2))
			return err
		}},
		{"set pantry level", "pantry", func() error {
			id := uuid.NewString()
			if _, err := f.recSvc.CreatePantryItem(ctx, f.user, f.space, food.PantryItemInput{ID: id, Name: "макароны"}); err != nil {
				return err
			}
			_, err := f.recSvc.SetPantryLevel(ctx, f.user, f.space, id, uuid.NewString(), "low")
			return err
		}},
		{"patch pantry", "pantry", func() error {
			id := uuid.NewString()
			if _, err := f.recSvc.CreatePantryItem(ctx, f.user, f.space, food.PantryItemInput{ID: id, Name: "овёс"}); err != nil {
				return err
			}
			_, err := f.recSvc.PatchPantryItem(ctx, f.user, f.space, id, food.PantryPatch{Name: ptr("овёс крупа")})
			return err
		}},
		{"create manual line", "shopping", func() error {
			_, err := f.recSvc.CreateManualLine(ctx, f.user, f.space, food.ManualLineInput{ID: uuid.NewString(), Name: "молоко"})
			return err
		}},
		{"adjust manual line", "shopping", func() error {
			id := uuid.NewString()
			if _, err := f.recSvc.CreateManualLine(ctx, f.user, f.space, food.ManualLineInput{ID: id, Name: "кефир"}); err != nil {
				return err
			}
			_, err := f.recSvc.AdjustManualLineQty(ctx, f.user, f.space, id, uuid.NewString(), 1)
			return err
		}},
		{"set manual line", "shopping", func() error {
			id := uuid.NewString()
			if _, err := f.recSvc.CreateManualLine(ctx, f.user, f.space, food.ManualLineInput{ID: id, Name: "ряженка"}); err != nil {
				return err
			}
			_, err := f.recSvc.SetManualLineQty(ctx, f.user, f.space, id, uuid.NewString(), f64(3))
			return err
		}},
		{"create manual lines", food.NotifyShopping, func() error {
			_, err := f.recSvc.CreateShoppingManualLines(ctx, f.user, f.space, []food.ShoppingManualInput{{ID: manualID, Week: manualWeek, Name: "творог"}})
			return err
		}},
		{"adjust manual line service", food.NotifyShopping, func() error {
			_, err := f.recSvc.AdjustShoppingManualLine(ctx, f.user, f.space, manualID, uuid.NewString(), 1)
			return err
		}},
		{"delete manual line", food.NotifyShopping, func() error {
			return f.recSvc.DeleteShoppingManualLine(ctx, f.user, f.space, manualID)
		}},
		{"set override", food.NotifyShopping, func() error {
			_, err := f.recSvc.SetShoppingOverride(ctx, f.user, f.space, "name:морковь", manualWeek, f64(1), ptr("kg"), false)
			return err
		}},
		{"set bought", food.NotifyShopping, func() error {
			_, err := f.recSvc.SetShoppingBought(ctx, f.user, f.space, "name:морковь", manualWeek, true, uuid.NewString())
			return err
		}},
		{"unset bought", "pantry", func() error {
			_, err := f.recSvc.SetShoppingBought(ctx, f.user, f.space, "name:морковь", manualWeek, false, uuid.NewString())
			return err
		}},
		{"create own recipe", food.NotifyRecipes, func() error {
			card, err := f.recSvc.CreateOwnRecipe(ctx, f.user, f.space, food.OwnRecipeInput{
				Title: "Свой суп", TotalMin: ptr(30), Ingredients: []string{"вода 500 мл"}, Steps: []string{"Вскипятить."},
			})
			if err != nil {
				return err
			}
			ownID = card.ID
			return nil
		}},
		{"update own recipe", food.NotifyRecipes, func() error {
			if ownID == "" {
				return errors.New("no own recipe")
			}
			_, err := f.recSvc.UpdateOwnRecipe(ctx, f.user, f.space, ownID, food.OwnRecipePatch{Description: ptr("Вкусный суп")})
			return err
		}},
		{"set feedback", food.NotifyFeedback, func() error {
			_, err := f.recSvc.SetFeedback(ctx, f.user, f.space, recipe, food.FeedbackInput{Stars: ptr(5), Note: ptr("Отличный борщ")})
			return err
		}},
		{"delete note", food.NotifyPrefs, func() error {
			me, err := f.recSvc.MemberPrefs(ctx, f.user, f.space)
			if err != nil {
				return err
			}
			if len(me.Notes) == 0 {
				return errors.New("no notes to delete")
			}
			return f.recSvc.DeleteNote(ctx, f.user, f.space, me.Notes[0].ID)
		}},
		{"set favorite", food.NotifyFavorite, func() error {
			return f.recSvc.SetFavorite(ctx, f.user, f.space, recipe)
		}},
		{"remove favorite", food.NotifyFavorite, func() error {
			return f.recSvc.RemoveFavorite(ctx, f.user, f.space, recipe)
		}},
		{"set plan slot", food.NotifyPlan, func() error {
			_, err := f.recSvc.SetPlanSlot(ctx, f.user, f.space, f.monday, "dinner", recipe, nil, nil, true, nil)
			return err
		}},
		{"generate plan", food.NotifyPlan, func() error {
			_, err := f.recSvc.GeneratePlan(ctx, f.user, f.space, food.GenerateInput{Week: nextWeek, Mode: food.GenerateEmpty})
			return err
		}},
		{"cook plan slot", food.NotifyPlan, func() error {
			_, err := f.recSvc.CookPlanSlot(ctx, f.user, f.space, f.monday, "dinner", food.CookInput{OpID: uuid.NewString()})
			return err
		}},
		{"reopen plan slot", food.NotifyPlan, func() error {
			_, err := f.recSvc.ReopenPlanSlot(ctx, f.user, f.space, f.monday, "dinner", nil)
			return err
		}},
		{"skip plan slot", food.NotifyPlan, func() error {
			_, err := f.recSvc.SkipPlanSlot(ctx, f.user, f.space, f.monday, "dinner", nil)
			return err
		}},
		{"move plan slot", food.NotifyPlan, func() error {
			_, err := f.recSvc.MovePlanSlot(ctx, f.user, f.space, f.monday, "dinner", "2026-12-15", "dinner", nil, false)
			return err
		}},
		{"clear plan slot", food.NotifyPlan, func() error {
			return f.recSvc.ClearPlanSlot(ctx, f.user, f.space, "2026-12-15", "dinner", nil)
		}},
		{"add comment", food.NotifyPlanComment, func() error {
			_, err := f.recSvc.AddPlanComment(ctx, f.user, f.space, f.monday, nil, "Купить хлеб")
			return err
		}},
		{"delete own recipe", food.NotifyRecipes, func() error {
			if ownID == "" {
				return errors.New("no own recipe")
			}
			return f.recSvc.DeleteOwnRecipe(ctx, f.user, f.space, ownID)
		}},
		{"create proposal", food.NotifyProposal, func() error {
			_, err := f.recSvc.CreateProposal(ctx, f.user, f.space, food.ProposalInput{
				Source: "mcp", Ops: []food.ProposalOp{{Op: food.OpPlanSet, Day: &f.monday, Slot: ptr("dinner"), RecipeID: &recipe}},
			})
			return err
		}},
		{"apply proposal", food.NotifyProposal, func() error {
			list, err := f.recSvc.ListProposals(ctx, f.user, f.space, "pending")
			if err != nil || len(list) == 0 {
				return errors.New("no pending proposal")
			}
			_, err = f.recSvc.ApplyProposal(ctx, f.user, f.space, list[0].ID, nil)
			return err
		}},
		{"reject proposal", food.NotifyProposal, func() error {
			p, err := f.recSvc.CreateProposal(ctx, f.user2, f.space, food.ProposalInput{
				Source: "mcp", Ops: []food.ProposalOp{{Op: food.OpPlanSet, Day: ptr("2026-12-15"), Slot: ptr("dinner"), RecipeID: &recipe}},
			})
			if err != nil {
				return err
			}
			_, err = f.recSvc.RejectProposal(ctx, f.user, f.space, p.ID)
			return err
		}},
	}
	for _, tc := range steps {
		before := f.rec.count()
		if err := tc.call(); err != nil {
			t.Errorf("%s: call failed: %v", tc.name, err)
			continue
		}
		kinds := f.rec.kindsSince(before)
		if len(kinds) == 0 {
			t.Errorf("%s: notifier calls = 0, want at least 1 (%q)", tc.name, tc.kind)
			continue
		}
		found := false
		for _, k := range kinds {
			if k == tc.kind {
				found = true
				break
			}
		}
		if !found {
			t.Errorf("%s: notifier kinds = %v, want one %q", tc.name, kinds, tc.kind)
		}
	}
	// A failed change notifies nothing: a stale version conflicts.
	if _, err := f.recSvc.SetPlanSlot(ctx, f.user, f.space, f.monday, "lunch", recipe, nil, nil, true, nil); err != nil {
		t.Fatalf("put lunch: %v", err)
	}
	before := f.rec.count()
	if _, err := f.recSvc.SetPlanSlot(ctx, f.user, f.space, f.monday, "lunch", recipe, nil, ptr(0), true, nil); err == nil {
		t.Fatal("stale set: want an error")
	}
	if got := f.rec.count() - before; got != 0 {
		t.Errorf("stale set notified %d times, want 0", got)
	}
}

// TestStreamTwoReplicasDelivery checks the cross-replica fan-out: a change
// committed through one service reaches the subscriber of another hub on the
// same database within 2 seconds.
func TestStreamTwoReplicasDelivery(t *testing.T) {
	f := newStreamFixture(t, testStreamConfig())
	ctx := context.Background()
	other := food.NewHub(f.st, f.workspaces, testStreamConfig())
	other.AttachService(f.liveSvc)
	other.Start(context.Background())
	t.Cleanup(other.Close)

	sub, err := other.Subscribe(ctx, f.user, f.space, f.monday)
	if err != nil {
		t.Fatal(err)
	}
	if w, _ := nextFrame(t, sub, 5*time.Second); w.Type != "snapshot" {
		t.Fatalf("first frame = %q, want snapshot", w.Type)
	}
	start := time.Now()
	if _, err := f.liveSvc.UpdatePrefs(ctx, f.user, f.space, food.PrefsPatch{Onboarded: true}); err != nil {
		t.Fatal(err)
	}
	w, _ := waitForType(t, sub, "change", 5*time.Second)
	if elapsed := time.Since(start); elapsed > 2*time.Second {
		t.Errorf("change arrived after %v, want within 2s", elapsed)
	}
	if w.Entity != food.NotifyPrefs {
		t.Errorf("entity = %q, want %q", w.Entity, food.NotifyPrefs)
	}
}

// TestStreamSnapshotFirstThenChange checks the subscribe ordering: the first
// frame is always the snapshot, and a change committed right after the
// subscribe still arrives (registration precedes the snapshot read, so the
// buffered event is replayed after it).
func TestStreamSnapshotFirstThenChange(t *testing.T) {
	f := newStreamFixture(t, testStreamConfig())
	ctx := context.Background()
	sub, err := f.hub.Subscribe(ctx, f.user, f.space, f.monday)
	if err != nil {
		t.Fatal(err)
	}
	if w, _ := nextFrame(t, sub, 5*time.Second); w.Type != "snapshot" {
		t.Fatalf("first frame = %q, want snapshot", w.Type)
	}
	if _, err := f.liveSvc.AddPantryItem(ctx, f.user, f.space, food.PantryInput{Name: "мука"}); err != nil {
		t.Fatal(err)
	}
	if w, _ := waitForType(t, sub, "change", 5*time.Second); w.Entity != "pantry" {
		t.Errorf("entity = %q, want pantry", w.Entity)
	}
}

// TestStreamRollbackEmitsNothing notifies inside a transaction that rolls
// back: the subscriber must see nothing.
func TestStreamRollbackEmitsNothing(t *testing.T) {
	f := newStreamFixture(t, testStreamConfig())
	ctx := context.Background()
	sub, err := f.hub.Subscribe(ctx, f.user, f.space, f.monday)
	if err != nil {
		t.Fatal(err)
	}
	if w, _ := nextFrame(t, sub, 5*time.Second); w.Type != "snapshot" {
		t.Fatalf("first frame = %q, want snapshot", w.Type)
	}
	boom := errors.New("boom")
	err = f.st.InTx(ctx, func(q *db.Queries) error {
		if _, err := q.NotifyFood(ctx, `{"ws":"`+f.space+`","e":"plan"}`); err != nil {
			return err
		}
		return boom
	})
	if !errors.Is(err, boom) {
		t.Fatalf("tx err = %v, want boom", err)
	}
	timer := time.NewTimer(300 * time.Millisecond)
	defer timer.Stop()
	for {
		select {
		case frame, ok := <-sub.C:
			if !ok {
				t.Fatal("stream closed after a rolled-back transaction")
			}
			w := decodeFrame(t, frame)
			if w.Type == "change" || w.Type == "shopping" {
				t.Fatalf("got a %q frame after a rolled-back transaction", w.Type)
			}
		case <-timer.C:
			return
		}
	}
}

// TestStreamListenerLossClosesStreams checks that losing the LISTEN
// connection closes every stream of the replica: the client must reconnect
// for a new snapshot.
func TestStreamListenerLossClosesStreams(t *testing.T) {
	f := newStreamFixture(t, testStreamConfig())
	ctx := context.Background()
	sub, err := f.hub.Subscribe(ctx, f.user, f.space, f.monday)
	if err != nil {
		t.Fatal(err)
	}
	if w, _ := nextFrame(t, sub, 5*time.Second); w.Type != "snapshot" {
		t.Fatalf("first frame = %q, want snapshot", w.Type)
	}
	f.hub.KillListenerForTest()
	if !closedWithin(sub, 5*time.Second) {
		t.Fatal("stream stayed open after the listener connection was lost")
	}
}

// TestStreamShoppingThrottle checks that the full shopping list is recomputed
// at most once per 300 ms no matter how often plan or pantry change.
func TestStreamShoppingThrottle(t *testing.T) {
	f := newStreamFixture(t, testStreamConfig())
	ctx := context.Background()
	sub, err := f.hub.Subscribe(ctx, f.user, f.space, f.monday)
	if err != nil {
		t.Fatal(err)
	}
	if w, _ := nextFrame(t, sub, 5*time.Second); w.Type != "snapshot" {
		t.Fatalf("first frame = %q, want snapshot", w.Type)
	}
	if _, err := f.liveSvc.AddPantryItem(ctx, f.user, f.space, food.PantryInput{Name: "мука"}); err != nil {
		t.Fatal(err)
	}
	first, _ := waitForType(t, sub, "shopping", 5*time.Second)
	_ = first
	if _, err := f.liveSvc.AddPantryItem(ctx, f.user, f.space, food.PantryInput{Name: "соль"}); err != nil {
		t.Fatal(err)
	}
	start := time.Now()
	second, _ := waitForType(t, sub, "shopping", 5*time.Second)
	_ = second
	// The second recompute must wait out the throttle window measured from
	// the change that triggered it (the change itself took a round trip).
	if elapsed := time.Since(start); elapsed < 250*time.Millisecond {
		t.Errorf("second shopping arrived after %v, want the 300 ms throttle", elapsed)
	}
}

// TestStreamKeepalive checks that an idle stream still gets a keepalive on
// the configured interval.
func TestStreamKeepalive(t *testing.T) {
	cfg := testStreamConfig()
	cfg.KeepaliveInterval = 50 * time.Millisecond
	f := newStreamFixture(t, cfg)
	ctx := context.Background()
	sub, err := f.hub.Subscribe(ctx, f.user, f.space, f.monday)
	if err != nil {
		t.Fatal(err)
	}
	if w, _ := nextFrame(t, sub, 5*time.Second); w.Type != "snapshot" {
		t.Fatalf("first frame = %q, want snapshot", w.Type)
	}
	if w, _ := waitForType(t, sub, "keepalive", 5*time.Second); w.Type != "keepalive" {
		t.Fatalf("frame = %q, want keepalive", w.Type)
	}
}

// TestStreamFullQueueOnPresenceTick checks that a client that stopped reading is
// dropped by the presence tick without blocking the hub for everybody else.
func TestStreamFullQueueOnPresenceTick(t *testing.T) {
	cfg := testStreamConfig()
	cfg.QueueSize = 2
	cfg.PresenceInterval = 50 * time.Millisecond
	f := newStreamFixture(t, cfg)
	stuck, err := f.hub.Subscribe(context.Background(), f.user, f.space, f.monday)
	if err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(10 * time.Second)
	for !stuck.Done() {
		if time.Now().After(deadline) {
			t.Fatal("a stream with a full queue stayed open")
		}
		time.Sleep(10 * time.Millisecond)
	}
	opened := make(chan error, 1)
	go func() {
		sub, err := f.hub.Subscribe(context.Background(), f.user2, f.space, f.monday)
		if err == nil {
			sub.Close()
		}
		opened <- err
	}()
	select {
	case err := <-opened:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("the hub is blocked after dropping a stuck stream")
	}
}

// TestStreamSessionExpiryCloses checks that a dead session (expired or
// revoked) closes the stream on the next keepalive, so the client refreshes
// its token and reconnects.
func TestStreamSessionExpiryCloses(t *testing.T) {
	cfg := testStreamConfig()
	cfg.KeepaliveInterval = 50 * time.Millisecond
	f := newStreamFixture(t, cfg)
	ctx := context.Background()
	sub, err := f.hub.Subscribe(ctx, f.user, f.space, f.monday)
	if err != nil {
		t.Fatal(err)
	}
	if w, _ := nextFrame(t, sub, 5*time.Second); w.Type != "snapshot" {
		t.Fatalf("first frame = %q, want snapshot", w.Type)
	}
	sub.SetSessionCheck(func(context.Context) bool { return false })
	if !closedWithin(sub, 5*time.Second) {
		t.Fatal("stream stayed open with an expired session")
	}
}

// TestStreamMemberRemovedCloses checks that a member who left the space is
// disconnected: the removal hook notifies inside its transaction, and the hub
// closes the leaver's streams.
func TestStreamMemberRemovedCloses(t *testing.T) {
	f := newStreamFixture(t, testStreamConfig())
	ctx := context.Background()
	sub, err := f.hub.Subscribe(ctx, f.user2, f.space, f.monday)
	if err != nil {
		t.Fatal(err)
	}
	if w, _ := nextFrame(t, sub, 5*time.Second); w.Type != "snapshot" {
		t.Fatalf("first frame = %q, want snapshot", w.Type)
	}
	if err := f.workspaces.RemoveMember(ctx, f.user, f.space, f.user2); err != nil {
		t.Fatal(err)
	}
	if !closedWithin(sub, 5*time.Second) {
		t.Fatal("leaver stream stayed open after RemoveMember")
	}
}

// TestStreamPresenceExpires checks that a member disappears from the presence
// list when their heartbeat goes stale (75 s by default, shrunk here).
func TestStreamPresenceExpires(t *testing.T) {
	cfg := testStreamConfig()
	cfg.PresenceTTL = 300 * time.Millisecond
	f := newStreamFixture(t, cfg)
	ctx := context.Background()
	sub, err := f.hub.Subscribe(ctx, f.user, f.space, f.monday)
	if err != nil {
		t.Fatal(err)
	}
	w, raw := nextFrame(t, sub, 5*time.Second)
	if w.Type != "snapshot" {
		t.Fatalf("first frame = %q, want snapshot", w.Type)
	}
	if !strings.Contains(string(raw), f.user) {
		t.Fatalf("snapshot presence has no subscriber: %s", raw)
	}
	sub.Close()
	time.Sleep(600 * time.Millisecond)
	sub2, err := f.hub.Subscribe(ctx, f.user2, f.space, f.monday)
	if err != nil {
		t.Fatal(err)
	}
	w2, _ := nextFrame(t, sub2, 5*time.Second)
	if w2.Type != "snapshot" {
		t.Fatalf("first frame = %q, want snapshot", w2.Type)
	}
	var snap struct {
		Presence []struct {
			UserID string `json:"user_id"`
		} `json:"presence"`
	}
	if err := json.Unmarshal(w2.Snapshot, &snap); err != nil {
		t.Fatalf("decode snapshot: %v", err)
	}
	for _, m := range snap.Presence {
		if m.UserID == f.user {
			t.Fatalf("stale member %s still present", f.user)
		}
	}
	found := false
	for _, m := range snap.Presence {
		if m.UserID == f.user2 {
			found = true
		}
	}
	if !found {
		t.Fatalf("subscriber missing from own snapshot presence: %+v", snap.Presence)
	}
}

// TestStreamSnapshotRedactsAlienNotes checks that the snapshot and the prefs
// events never carry somebody else's notes and notify settings: diets ride
// inside prefs members with no notes/notify keys, and me holds only the
// caller's own notes.
func TestStreamSnapshotRedactsAlienNotes(t *testing.T) {
	f := newStreamFixture(t, testStreamConfig())
	ctx := context.Background()
	const secret = "секретная заметка про торт"
	if _, err := f.liveSvc.SetFeedback(ctx, f.user2, f.space, f.catalogueRecipe(t, "Торт"), food.FeedbackInput{Note: ptr(secret)}); err != nil {
		t.Fatal(err)
	}
	me, err := f.liveSvc.MemberPrefs(ctx, f.user2, f.space)
	if err != nil {
		t.Fatal(err)
	}
	if len(me.Notes) == 0 {
		t.Fatal("member has no notes after feedback with a note")
	}
	sub, err := f.hub.Subscribe(ctx, f.user, f.space, f.monday)
	if err != nil {
		t.Fatal(err)
	}
	_, raw := nextFrame(t, sub, 5*time.Second)
	if strings.Contains(string(raw), secret) {
		t.Fatalf("snapshot carries somebody else's note")
	}
	var envelope struct {
		Snapshot *struct {
			Prefs struct {
				Members []map[string]json.RawMessage `json:"members"`
			} `json:"prefs"`
			Me map[string]json.RawMessage `json:"me"`
		} `json:"snapshot"`
	}
	if err := json.Unmarshal(bytes.TrimSpace(bytes.TrimPrefix(raw, []byte("data: "))), &envelope); err != nil {
		t.Fatalf("decode snapshot: %v", err)
	}
	if envelope.Snapshot == nil {
		t.Fatal("snapshot frame has no snapshot payload")
	}
	for _, member := range envelope.Snapshot.Prefs.Members {
		if _, ok := member["notes"]; ok {
			t.Fatalf("snapshot diet carries notes: %v", member)
		}
		if _, ok := member["notify"]; ok {
			t.Fatalf("snapshot diet carries notify: %v", member)
		}
	}
	if _, ok := envelope.Snapshot.Me["notify"]; !ok {
		t.Fatal("snapshot me has no own notify settings")
	}
	if _, err := f.liveSvc.UpdateMemberPrefs(ctx, f.user2, f.space, food.MemberPrefsPatch{Allergens: &[]string{"soy"}}); err != nil {
		t.Fatal(err)
	}
	w, rawChange := waitForType(t, sub, "change", 5*time.Second)
	if w.Entity != food.NotifyPrefs {
		t.Fatalf("entity = %q, want prefs", w.Entity)
	}
	if strings.Contains(string(rawChange), secret) || strings.Contains(string(rawChange), "notify") {
		t.Fatalf("prefs change carries personal data: %s", rawChange)
	}
}
