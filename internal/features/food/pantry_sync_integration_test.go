package food_test

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"sort"
	"strings"
	"testing"

	"github.com/maksimkurb/cublyverse/internal/features/food"
	"github.com/maksimkurb/cublyverse/internal/workspace"
)

func qty(v float64) *float64 { return &v }

// home lists the pantry as «name qty unit level place» lines.
func (f *pantryFixture) home(t *testing.T) []string {
	t.Helper()
	items, err := f.svc.ListPantry(context.Background(), f.user, f.space)
	if err != nil {
		t.Fatalf("list pantry: %v", err)
	}
	out := make([]string, 0, len(items))
	for _, it := range items {
		amount, unit := "-", "-"
		if it.Qty != nil {
			amount = fmt.Sprintf("%g", *it.Qty)
		}
		if it.Unit != nil {
			unit = *it.Unit
		}
		out = append(out, fmt.Sprintf("%s %s %s %s %s", it.Name, amount, unit, it.Level, it.Location))
	}
	sort.Strings(out)
	return out
}

func (f *pantryFixture) sync(t *testing.T, in food.PantrySyncInput) food.PantrySyncResult {
	t.Helper()
	res, err := f.svc.SyncPantry(context.Background(), f.user, f.space, in)
	if err != nil {
		t.Fatalf("sync: %v", err)
	}
	return res
}

func (f *pantryFixture) undo(t *testing.T, batch string) food.PantryUndoResult {
	t.Helper()
	res, err := f.svc.UndoPantryBatch(context.Background(), f.user, f.space, batch)
	if err != nil {
		t.Fatalf("undo: %v", err)
	}
	return res
}

func wantHome(t *testing.T, f *pantryFixture, want ...string) {
	t.Helper()
	sort.Strings(want)
	if got := f.home(t); !slices.Equal(got, want) {
		t.Errorf("home:\n  got  %q\n  want %q", got, want)
	}
}

func items(list ...food.PantrySyncItem) []food.PantrySyncItem { return list }

func TestSyncPantryQuantities(t *testing.T) {
	bananas := food.PantryInput{Name: "Бананы", Qty: qty(4), Unit: "pcs", Location: "fridge"}
	cases := []struct {
		name string
		seed []food.PantryInput
		item food.PantrySyncItem
		want []string
	}{
		{"set is absolute", []food.PantryInput{bananas}, food.PantrySyncItem{Name: "бананы", Qty: qty(2), Unit: "pcs"}, []string{"Бананы 2 pcs have fridge"}},
		{"add", []food.PantryInput{bananas}, food.PantrySyncItem{Name: "бананы", Qty: qty(2), Change: "add"}, []string{"Бананы 6 pcs have fridge"}},
		{"subtract", []food.PantryInput{bananas}, food.PantrySyncItem{Name: "бананы", Qty: qty(1), Unit: "шт", Change: "subtract"}, []string{"Бананы 3 pcs have fridge"}},
		{"subtract below zero", []food.PantryInput{bananas}, food.PantrySyncItem{Name: "бананы", Qty: qty(9), Change: "subtract"}, []string{"Бананы 0 pcs out fridge"}},
		{"named without quantity", []food.PantryInput{{Name: "Бананы", Qty: qty(4), Unit: "pcs", Level: "low", Location: "fridge"}}, food.PantrySyncItem{Name: "бананы"}, []string{"Бананы 4 pcs have fridge"}},
		{"out", []food.PantryInput{bananas}, food.PantrySyncItem{Name: "бананы", Level: "out"}, []string{"Бананы 0 pcs out fridge"}},
		{"out row comes back without the old zero", []food.PantryInput{{Name: "Бананы", Qty: qty(0), Unit: "pcs", Location: "fridge"}}, food.PantrySyncItem{Name: "бананы"}, []string{"Бананы - pcs have fridge"}},
		{"set converts to the said unit", []food.PantryInput{{Name: "Мука", Qty: qty(1), Unit: "kg"}}, food.PantrySyncItem{Name: "мука", Qty: qty(500), Unit: "g"}, []string{"Мука 500 g have pantry"}},
		{"add converts to the row unit", []food.PantryInput{{Name: "Мука", Qty: qty(1), Unit: "kg"}}, food.PantrySyncItem{Name: "мука", Qty: qty(500), Unit: "g", Change: "add"}, []string{"Мука 1.5 kg have pantry"}},
		{"subtract converts volume", []food.PantryInput{{Name: "Молоко", Qty: qty(1), Unit: "l"}}, food.PantrySyncItem{Name: "молоко", Qty: qty(1), Unit: "glass", Change: "subtract"}, []string{"молоко 0.75 l have fridge"}},
		{"add converts pieces by the product weight", []food.PantryInput{{Name: "Яйцо", Qty: qty(600), Unit: "g"}}, food.PantrySyncItem{Name: "яйцо", Qty: qty(2), Unit: "pcs", Change: "add"}, []string{"Яйцо 720 g have fridge"}},
		{"set replaces an incompatible unit", []food.PantryInput{{Name: "Мука", Qty: qty(1), Unit: "kg"}}, food.PantrySyncItem{Name: "мука", Qty: qty(2), Unit: "pack"}, []string{"Мука 2 pack have pantry"}},
		{"amount in the name", []food.PantryInput{bananas}, food.PantrySyncItem{Name: "Бананы 2 шт"}, []string{"Бананы 2 pcs have fridge"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			f := newPantryFixture(t)
			for _, in := range tc.seed {
				// Names as typed: the ingredient rows of the fixture match them.
				f.add(t, in)
			}
			res := f.sync(t, food.PantrySyncInput{Items: items(tc.item)})
			got := f.home(t)
			// Row names keep the text they were created with.
			for i := range got {
				got[i] = strings.ToLower(got[i])
			}
			want := make([]string, len(tc.want))
			for i, w := range tc.want {
				want[i] = strings.ToLower(w)
			}
			if !slices.Equal(got, want) {
				t.Fatalf("home = %q, want %q (result %+v)", got, want, res)
			}
			if res.BatchID == "" || res.ChangedCount != 1 || res.AddedCount != 0 || res.RemovedCount != 0 {
				t.Errorf("result = %+v, want one change", res)
			}
		})
	}
}

func TestSyncPantryResultAndUnchanged(t *testing.T) {
	f := newPantryFixture(t)
	f.add(t, food.PantryInput{Name: "Бананы", Qty: qty(4), Unit: "pcs", Location: "fridge"})
	f.add(t, food.PantryInput{Name: "Кефир", Location: "fridge"})
	f.add(t, food.PantryInput{Name: "Мука"})
	notified := f.notifier.count()

	res := f.sync(t, food.PantrySyncInput{Location: "fridge", Items: items(
		food.PantrySyncItem{Name: "бананы", Qty: qty(4), Unit: "pcs"},
		food.PantrySyncItem{Name: "сыр"},
	)})
	if res.Unchanged != 1 || res.AddedCount != 1 || res.ChangedCount != 0 || res.RemovedCount != 0 {
		t.Fatalf("result = %+v", res)
	}
	if res.Added[0].Name != "сыр" || res.Added[0].Location != "fridge" {
		t.Errorf("added = %+v", res.Added[0])
	}
	// Only the rows of the named place are leftovers.
	if !slices.Equal(res.Untouched, []string{"Кефир"}) || res.UntouchedTotal != 1 {
		t.Errorf("untouched = %v (%d)", res.Untouched, res.UntouchedTotal)
	}
	if n := f.notifier.count() - notified; n != 1 {
		t.Errorf("notified %d times, want 1", n)
	}

	// Nothing to change: no batch, nobody is notified.
	notified = f.notifier.count()
	res = f.sync(t, food.PantrySyncInput{Items: items(food.PantrySyncItem{Name: "Кефир"})})
	if res.BatchID != "" || res.Unchanged != 1 || f.notifier.count() != notified {
		t.Errorf("result = %+v, notified %d", res, f.notifier.count()-notified)
	}
}

func TestSyncPantryReplaceOnePlace(t *testing.T) {
	f := newPantryFixture(t)
	f.add(t, food.PantryInput{Name: "Молоко", Qty: qty(1), Unit: "l"})
	f.add(t, food.PantryInput{Name: "Кефир", Location: "fridge"})
	f.add(t, food.PantryInput{Name: "Сыр", Location: "fridge"})
	f.add(t, food.PantryInput{Name: "Горошек замороженный"})
	f.add(t, food.PantryInput{Name: "Мука"})

	res := f.sync(t, food.PantrySyncInput{Mode: "replace", Location: "fridge", Items: items(
		food.PantrySyncItem{Name: "молоко"},
		food.PantrySyncItem{Name: "сыр"},
	)})
	wantHome(t, f, "Молоко 1 l have fridge", "Сыр - - have fridge", "Горошек замороженный - - have freezer", "Мука - - have pantry")
	if res.RemovedCount != 1 || res.Removed[0].Name != "Кефир" || res.Unchanged != 2 || len(res.Untouched) != 0 {
		t.Errorf("result = %+v", res)
	}

	// The whole home.
	f.sync(t, food.PantrySyncInput{Mode: "replace", Items: items(food.PantrySyncItem{Name: "мука"})})
	wantHome(t, f, "Мука - - have pantry")
}

func TestSyncPantryRemove(t *testing.T) {
	f := newPantryFixture(t)
	f.add(t, food.PantryInput{Name: "Кефир", Location: "fridge"})
	cheese := f.add(t, food.PantryInput{Name: "Сыр", Location: "fridge"})
	f.add(t, food.PantryInput{Name: "Мука"})

	res := f.sync(t, food.PantrySyncInput{Remove: []string{"кефир", workspace.FormatID(cheese.ID), "ананас"}})
	wantHome(t, f, "Мука - - have pantry")
	if res.RemovedCount != 2 || len(res.Notes) != 1 || !strings.Contains(res.Notes[0], "ананас") {
		t.Errorf("result = %+v", res)
	}
}

func TestSyncPantryPlaces(t *testing.T) {
	f := newPantryFixture(t)
	f.add(t, food.PantryInput{Name: "Курица", Qty: qty(500), Unit: "g", Location: "fridge"})
	f.add(t, food.PantryInput{Name: "Бананы", Location: "fridge"})

	// A place that was not said finds the row anywhere.
	f.sync(t, food.PantrySyncInput{Items: items(food.PantrySyncItem{Name: "курица", Qty: qty(400), Unit: "g"})})
	wantHome(t, f, "Курица 400 g have fridge", "Бананы - - have fridge")

	// The cupboard and the fridge are one row; the freezer is another.
	f.sync(t, food.PantrySyncInput{Items: items(
		food.PantrySyncItem{Name: "бананы", Location: "pantry"},
		food.PantrySyncItem{Name: "курица", Qty: qty(1), Unit: "kg", Location: "freezer"},
	)})
	wantHome(t, f, "Курица 400 g have fridge", "Бананы - - have pantry", "курица 1 kg have freezer")
}

func TestSyncPantrySeveralRows(t *testing.T) {
	seed := func(t *testing.T) *pantryFixture {
		f := newPantryFixture(t)
		f.add(t, food.PantryInput{Name: "Курица", Qty: qty(500), Unit: "g", Location: "fridge"})
		f.add(t, food.PantryInput{Name: "Курица", Qty: qty(1), Unit: "kg", Location: "freezer"})
		return f
	}
	t.Run("set without a place asks", func(t *testing.T) {
		f := seed(t)
		_, err := f.svc.SyncPantry(context.Background(), f.user, f.space, food.PantrySyncInput{
			Items: items(food.PantrySyncItem{Name: "курица", Qty: qty(2), Unit: "kg"}, food.PantrySyncItem{Name: "мука"}),
		})
		var verr *food.ValidationError
		if !errors.As(err, &verr) || !strings.Contains(verr.Message, "морозилка") || !strings.Contains(verr.Message, "холодильник") {
			t.Fatalf("err = %v", err)
		}
		wantHome(t, f, "Курица 500 g have fridge", "Курица 1 kg have freezer")
	})
	t.Run("a mention keeps both", func(t *testing.T) {
		f := seed(t)
		res := f.sync(t, food.PantrySyncInput{Mode: "replace", Items: items(food.PantrySyncItem{Name: "курица"})})
		if res.BatchID != "" || res.Unchanged != 2 {
			t.Fatalf("result = %+v", res)
		}
	})
	t.Run("out takes both", func(t *testing.T) {
		f := seed(t)
		f.sync(t, food.PantrySyncInput{Items: items(food.PantrySyncItem{Name: "курица", Level: "out"})})
		wantHome(t, f, "Курица 0 g out fridge", "Курица 0 kg out freezer")
	})
	t.Run("add goes to one", func(t *testing.T) {
		f := seed(t)
		res := f.sync(t, food.PantrySyncInput{Items: items(food.PantrySyncItem{Name: "курица", Qty: qty(200), Unit: "g", Change: "add"})})
		if res.ChangedCount != 1 {
			t.Fatalf("result = %+v", res)
		}
	})
	t.Run("duplicates in one place fold into one amount", func(t *testing.T) {
		f := newPantryFixture(t)
		f.add(t, food.PantryInput{Name: "Бананы", Qty: qty(3), Unit: "pcs", Location: "fridge"})
		f.add(t, food.PantryInput{Name: "Бананы", Qty: qty(1), Unit: "pcs", Location: "fridge"})
		res := f.sync(t, food.PantrySyncInput{Items: items(food.PantrySyncItem{Name: "бананы", Qty: qty(2), Unit: "pcs"})})
		wantHome(t, f, "Бананы 2 pcs have fridge")
		if res.ChangedCount != 1 || res.RemovedCount != 1 {
			t.Errorf("result = %+v", res)
		}
	})
}

func TestSyncPantryTwoItemsOneRow(t *testing.T) {
	t.Run("set then add", func(t *testing.T) {
		f := newPantryFixture(t)
		f.add(t, food.PantryInput{Name: "Бананы", Qty: qty(4), Unit: "pcs", Location: "fridge"})
		f.sync(t, food.PantrySyncInput{Items: items(
			food.PantrySyncItem{Name: "бананы", Qty: qty(2)},
			food.PantrySyncItem{Name: "бананы", Qty: qty(1), Change: "add"},
		)})
		wantHome(t, f, "Бананы 3 pcs have fridge")
	})
	t.Run("the same name set twice", func(t *testing.T) {
		f := newPantryFixture(t)
		for _, in := range [][]food.PantrySyncItem{
			items(food.PantrySyncItem{Name: "бананы", Qty: qty(2)}, food.PantrySyncItem{Name: "Бананы", Qty: qty(3)}),
		} {
			_, err := f.svc.SyncPantry(context.Background(), f.user, f.space, food.PantrySyncInput{Items: in})
			var verr *food.ValidationError
			if !errors.As(err, &verr) || !strings.Contains(verr.Message, "дважды") {
				t.Fatalf("err = %v", err)
			}
		}
		wantHome(t, f)
	})
	t.Run("two names of one ingredient get two rows", func(t *testing.T) {
		f := newPantryFixture(t)
		f.add(t, food.PantryInput{Name: "Молоко", Qty: qty(1), Unit: "l"})
		f.sync(t, food.PantrySyncInput{Items: items(
			food.PantrySyncItem{Name: "молоко", Qty: qty(2), Unit: "l"},
			food.PantrySyncItem{Name: "свежее молоко", Qty: qty(3), Unit: "l"},
		)})
		wantHome(t, f, "Молоко 2 l have fridge", "свежее молоко 3 l have fridge")
	})
	t.Run("a new name said twice is one row", func(t *testing.T) {
		f := newPantryFixture(t)
		f.sync(t, food.PantrySyncInput{Items: items(
			food.PantrySyncItem{Name: "яйцо", Qty: qty(10), Unit: "pcs"},
			food.PantrySyncItem{Name: "яйцо", Location: "fridge"},
		)})
		wantHome(t, f, "яйцо 10 pcs have fridge")
	})
}

func TestSyncPantryRejects(t *testing.T) {
	cases := []struct {
		name string
		in   food.PantrySyncInput
		want string
	}{
		{"empty replace", food.PantrySyncInput{Mode: "replace"}, "replace"},
		{"nothing", food.PantrySyncInput{}, "Пустой список"},
		{"remove in replace", food.PantrySyncInput{Mode: "replace", Items: items(food.PantrySyncItem{Name: "мука"}), Remove: []string{"соль"}}, "remove"},
		{"incompatible add", food.PantrySyncInput{Items: items(food.PantrySyncItem{Name: "сыр"}, food.PantrySyncItem{Name: "мука", Qty: qty(1), Unit: "pack", Change: "add"})}, "нельзя"},
		{"subtract without amount", food.PantrySyncInput{Items: items(food.PantrySyncItem{Name: "мука", Change: "subtract"})}, "subtract"},
		{"bad unit", food.PantrySyncInput{Items: items(food.PantrySyncItem{Name: "мука", Qty: qty(1), Unit: "ведро"})}, "единица"},
		{"negative", food.PantrySyncInput{Items: items(food.PantrySyncItem{Name: "мука", Qty: qty(-1)})}, "количество"},
		{"removed and named", food.PantrySyncInput{Items: items(food.PantrySyncItem{Name: "мука"}), Remove: []string{"мука"}}, "и в remove"},
		{"unknown id", food.PantrySyncInput{Items: items(food.PantrySyncItem{Name: "мука", PantryID: "4be8d2b4-6b46-4d0b-9d6e-2f6a3c0d9a10"})}, "pantry_id"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			f := newPantryFixture(t)
			f.add(t, food.PantryInput{Name: "Мука", Qty: qty(1), Unit: "kg"})
			_, err := f.svc.SyncPantry(context.Background(), f.user, f.space, tc.in)
			var verr *food.ValidationError
			if !errors.As(err, &verr) || !strings.Contains(verr.Message, tc.want) {
				t.Fatalf("err = %v, want %q", err, tc.want)
			}
			wantHome(t, f, "Мука 1 kg have pantry")
		})
	}
}

func TestSyncPantryForeignWorkspace(t *testing.T) {
	f := newPantryFixture(t)
	f.add(t, food.PantryInput{Name: "Мука"})
	mine := f.sync(t, food.PantrySyncInput{Items: items(food.PantrySyncItem{Name: "сыр"})})
	stranger := f.env.user(t, "stranger")

	_, err := f.svc.SyncPantry(context.Background(), stranger, f.space, food.PantrySyncInput{Mode: "replace", Items: items(food.PantrySyncItem{Name: "соль"})})
	if !errors.Is(err, workspace.ErrNotFound) {
		t.Errorf("sync err = %v", err)
	}
	if _, err := f.svc.UndoPantryBatch(context.Background(), stranger, f.space, mine.BatchID); !errors.Is(err, workspace.ErrNotFound) {
		t.Errorf("undo err = %v", err)
	}
	// A batch is not reachable through another space.
	other, err := f.workspaces.Create(context.Background(), stranger, workspace.AppFood, "Чужие")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.svc.UndoPantryBatch(context.Background(), stranger, other.ID, mine.BatchID); !errors.Is(err, food.ErrPantryBatchNotFound) {
		t.Errorf("undo through another space = %v", err)
	}
	wantHome(t, f, "Мука - - have pantry", "сыр - - have pantry")
}

func TestUndoPantryBatch(t *testing.T) {
	f := newPantryFixture(t)
	f.add(t, food.PantryInput{Name: "Бананы", Qty: qty(4), Unit: "pcs", Location: "fridge"})
	kefir := f.add(t, food.PantryInput{Name: "Кефир", Location: "fridge"})
	before := f.home(t)

	res := f.sync(t, food.PantrySyncInput{Mode: "replace", Items: items(
		food.PantrySyncItem{Name: "бананы", Qty: qty(2)},
		food.PantrySyncItem{Name: "молоко", Qty: qty(1), Unit: "l"},
	)})
	notified := f.notifier.count()
	undone := f.undo(t, res.BatchID)
	if undone.Undone != 3 || len(undone.Skipped) != 0 || undone.AlreadyUndone {
		t.Fatalf("undo = %+v", undone)
	}
	if got := f.home(t); !slices.Equal(got, before) {
		t.Errorf("home = %q, want %q", got, before)
	}
	rows, err := f.svc.ListPantry(context.Background(), f.user, f.space)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.ContainsFunc(rows, func(r food.PantryItem) bool { return r.ID == kefir.ID }) {
		t.Error("the removed row did not return with its id")
	}
	if n := f.notifier.count() - notified; n != 1 {
		t.Errorf("notified %d times", n)
	}

	again := f.undo(t, res.BatchID)
	if !again.AlreadyUndone || again.Undone != 0 {
		t.Errorf("second undo = %+v", again)
	}
}

func TestUndoPantryBatchSkipsChangedRows(t *testing.T) {
	f := newPantryFixture(t)
	bananas := f.add(t, food.PantryInput{Name: "Бананы", Qty: qty(4), Unit: "pcs", Location: "fridge"})
	res := f.sync(t, food.PantrySyncInput{Items: items(
		food.PantrySyncItem{Name: "бананы", Qty: qty(2)},
		food.PantrySyncItem{Name: "сыр"},
	)})
	// Somebody ate one afterwards.
	if _, err := f.svc.AdjustPantry(context.Background(), f.user, f.space, workspace.FormatID(bananas.ID), "op-1", -1); err != nil {
		t.Fatal(err)
	}
	undone := f.undo(t, res.BatchID)
	if undone.Undone != 1 || !slices.Equal(undone.Skipped, []string{"Бананы"}) {
		t.Fatalf("undo = %+v", undone)
	}
	wantHome(t, f, "Бананы 1 pcs have fridge")
}

// A whole fridge read out in one go.
func TestSyncPantryLongList(t *testing.T) {
	f := newPantryFixture(t)
	f.add(t, food.PantryInput{Name: "Кефир", Location: "fridge"})
	var list []food.PantrySyncItem
	for i := range 80 {
		list = append(list, food.PantrySyncItem{Name: fmt.Sprintf("продукт номер %c%c", 'а'+i/10, 'а'+i%10), Qty: qty(float64(i + 1)), Unit: "pcs"})
	}
	res := f.sync(t, food.PantrySyncInput{Mode: "replace", Location: "fridge", Items: list})
	if res.AddedCount != 80 || res.RemovedCount != 1 {
		t.Fatalf("added %d, removed %d", res.AddedCount, res.RemovedCount)
	}
	if got := f.home(t); len(got) != 80 {
		t.Fatalf("rows = %d", len(got))
	}
	if undone := f.undo(t, res.BatchID); undone.Undone != 81 {
		t.Errorf("undo = %+v", undone)
	}
}
