package food_test

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/maksimkurb/cublyverse/internal/features/food"
	"github.com/maksimkurb/cublyverse/internal/workspace"
)

func f64(v float64) *float64 { return &v }

func newPantry(t *testing.T, qty float64) (*env, string, string, string) {
	t.Helper()
	e := newEnv(t)
	ctx := context.Background()
	u := e.user(t, "owner")
	ws, err := e.workspaces.Create(ctx, u, workspace.AppFood, "Семья")
	if err != nil {
		t.Fatalf("create space: %v", err)
	}
	id := uuid.NewString()
	if _, err := e.food.CreatePantryItem(ctx, u, ws.ID, food.PantryItemInput{ID: id, Name: "Мука", Qty: f64(qty)}); err != nil {
		t.Fatalf("create item: %v", err)
	}
	return e, u, ws.ID, id
}

func wantConflict(t *testing.T, err error, code string) {
	t.Helper()
	var ce *food.ConflictError
	if !errors.As(err, &ce) || ce.Code != code {
		t.Fatalf("err = %v, want conflict %s", err, code)
	}
}

func TestConcurrentAdjustAdds(t *testing.T) {
	e, u, ws, id := newPantry(t, 0)
	ctx := context.Background()
	var wg sync.WaitGroup
	for i := 0; i < 2; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if _, err := e.food.AdjustPantryQty(ctx, u, ws, id, uuid.NewString(), 1); err != nil {
				t.Errorf("adjust: %v", err)
			}
		}()
	}
	wg.Wait()
	item, err := e.food.AdjustPantryQty(ctx, u, ws, id, uuid.NewString(), 0)
	if err != nil || item.Qty == nil || *item.Qty != 2 {
		t.Fatalf("qty = %v, %v; want 2", item.Qty, err)
	}
}

func TestAdjustFloorsAtZeroAndMarksOut(t *testing.T) {
	e, u, ws, id := newPantry(t, 1)
	item, err := e.food.AdjustPantryQty(context.Background(), u, ws, id, "op1", -5)
	if err != nil || *item.Qty != 0 || item.Level != "out" {
		t.Fatalf("got %v %v, %v; want 0 out", item.Qty, item.Level, err)
	}
}

func TestOpIDReplayAndConflict(t *testing.T) {
	e, u, ws, id := newPantry(t, 0)
	ctx := context.Background()
	if _, err := e.food.AdjustPantryQty(ctx, u, ws, id, "op1", 3); err != nil {
		t.Fatal(err)
	}
	item, err := e.food.AdjustPantryQty(ctx, u, ws, id, "op1", 3)
	if err != nil || *item.Qty != 3 {
		t.Fatalf("replay qty = %v, %v; want 3", item.Qty, err)
	}
	_, err = e.food.SetPantryLevel(ctx, u, ws, id, "op1", "low")
	wantConflict(t, err, food.CodeOpConflict)
	if item, _ = e.food.AdjustPantryQty(ctx, u, ws, id, "op2", 0); item.Level != "have" {
		t.Fatalf("level changed to %s", item.Level)
	}
	// Last write wins for marks.
	if item, err = e.food.SetPantryLevel(ctx, u, ws, id, "op3", "low"); err != nil || item.Level != "low" {
		t.Fatalf("set level: %v %v", item.Level, err)
	}
}

func TestClientIDCreateIsIdempotent(t *testing.T) {
	e, u, ws, id := newPantry(t, 1)
	ctx := context.Background()
	if _, err := e.food.CreatePantryItem(ctx, u, ws, food.PantryItemInput{ID: id, Name: "Мука", Qty: f64(1)}); err != nil {
		t.Fatalf("retry create: %v", err)
	}
	var n int
	if err := e.st.Pool().QueryRow(ctx, "SELECT count(*) FROM food_pantry_items").Scan(&n); err != nil || n != 1 {
		t.Fatalf("rows = %d, %v; want 1", n, err)
	}
}

func TestMissingRowIsRowDeleted(t *testing.T) {
	e, u, ws, _ := newPantry(t, 1)
	ctx := context.Background()
	missing := uuid.NewString()
	name := "x"
	_, err1 := e.food.AdjustPantryQty(ctx, u, ws, missing, "a", 1)
	_, err2 := e.food.SetPantryLevel(ctx, u, ws, missing, "b", "out")
	_, err3 := e.food.PatchPantryItem(ctx, u, ws, missing, food.PantryPatch{Name: &name})
	_, err4 := e.food.AdjustManualLineQty(ctx, u, ws, missing, "c", 1)
	for i, err := range []error{err1, err2, err3, err4} {
		if !errors.Is(err, food.ErrRowDeleted) {
			t.Fatalf("call %d: err = %v, want ErrRowDeleted", i, err)
		}
	}
	var items, ops int
	_ = e.st.Pool().QueryRow(ctx, "SELECT count(*) FROM food_pantry_items").Scan(&items)
	_ = e.st.Pool().QueryRow(ctx, "SELECT count(*) FROM food_applied_ops").Scan(&ops)
	if items != 1 || ops != 0 {
		t.Fatalf("items = %d ops = %d; want 1 and 0", items, ops)
	}
}

func TestCleanupAppliedOps(t *testing.T) {
	e, u, ws, id := newPantry(t, 0)
	ctx := context.Background()
	for _, op := range []string{"old", "new"} {
		if _, err := e.food.AdjustPantryQty(ctx, u, ws, id, op, 1); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := e.st.Pool().Exec(ctx, "UPDATE food_applied_ops SET applied_at = now() - interval '9 days' WHERE op_id = 'old'"); err != nil {
		t.Fatal(err)
	}
	n, err := food.CleanupAppliedOps(ctx, e.st, time.Now())
	if err != nil || n != 1 {
		t.Fatalf("removed %d, %v; want 1", n, err)
	}
}

func TestCheckVersion(t *testing.T) {
	if err := food.CheckVersion(2, 2, food.CodePlanChanged); err != nil {
		t.Fatal(err)
	}
	wantConflict(t, food.CheckVersion(3, 2, food.CodePlanChanged), food.CodePlanChanged)
}

func TestTryAdvisoryLock(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	rel, ok, err := e.st.TryAdvisoryLock(ctx, food.LockClassFood, 99)
	if err != nil || !ok {
		t.Fatalf("first lock: ok=%v err=%v", ok, err)
	}
	if _, ok2, err := e.st.TryAdvisoryLock(ctx, food.LockClassFood, 99); err != nil || ok2 {
		t.Fatalf("second lock: ok=%v err=%v; want not acquired", ok2, err)
	}
	rel3, ok3, _ := e.st.TryAdvisoryLock(ctx, food.LockClassFood, 100)
	if !ok3 {
		t.Fatal("another key must be free")
	}
	rel3()
	rel()
	rel2, ok, err := e.st.TryAdvisoryLock(ctx, food.LockClassFood, 99)
	if err != nil || !ok {
		t.Fatalf("after release: ok=%v err=%v", ok, err)
	}
	rel2()
}
