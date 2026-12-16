package food_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/maksimkurb/cublyverse/internal/features/food"
	"github.com/maksimkurb/cublyverse/internal/features/food/receipt"
	"github.com/maksimkurb/cublyverse/internal/workspace"
)

type fakeReceiptResolver struct {
	got  receipt.Receipt
	err  error
	last string
}

func (f *fakeReceiptResolver) Resolve(_ context.Context, raw string) (receipt.Receipt, error) {
	f.last = raw
	return f.got, f.err
}

func TestReceiptParseFiltersBasicCookingProducts(t *testing.T) {
	f := newShoppingFixture(t)
	ctx := context.Background()
	f.ingredient(t, "картофель", "produce", false, 100, 0)
	f.ingredient(t, "курица", "meat_fish", false, 1000, 0)
	f.ingredient(t, "конфеты", "grocery", false, 12, 0)
	f.ingredient(t, "сыр", "dairy", false, 0, 0)
	now := time.Date(2026, 12, 14, 12, 0, 0, 0, time.UTC)
	resolver := &fakeReceiptResolver{got: receipt.Receipt{
		Country: "KZ", Provider: "oofd", Merchant: "MAGNUM", Total: 2500,
		Items: []receipt.Item{
			{Name: "4600000000001 Картофель молодой 1 кг", Quantity: 1, Unit: "", Sum: 300},
			{Name: "Морковь фасовка", Quantity: 3, Unit: "шт", Sum: 150},
			{Name: "Курица заморская название_бренда", Quantity: 1, Unit: "кг", Sum: 1200},
			{Name: "Конфеты шоколадные", Quantity: 1, Sum: 300},
			{Name: "Зубная паста", Quantity: 1, Sum: 200},
			{Name: "Зубная щётка", Quantity: 1, Sum: 100},
			{Name: "Молоко 3.2% 1л", Quantity: 1, Sum: 120},
			{Name: "Сыр Российский 200г", Quantity: 1, Sum: 130},
		},
	}}
	svc := food.New(f.st, f.workspaces, food.WithClock(func() time.Time { return now }), food.WithReceipts(resolver))

	res, err := svc.ParseReceipt(ctx, f.user, f.space, "https://consumer.oofd.kz/ticket?i=1&f=2")
	if err != nil {
		t.Fatal(err)
	}
	if resolver.last == "" {
		t.Error("QR payload was not passed to the resolver")
	}
	got := map[string]food.ReceiptItem{}
	for _, it := range res.Items {
		got[it.Name] = it
	}
	if len(res.Items) != 5 {
		t.Fatalf("items = %+v, want 5 basic products", res.Items)
	}
	if res.Skipped != 3 {
		t.Errorf("skipped = %d, want 3 (конфеты, паста, щётка)", res.Skipped)
	}
	if it := got["картофель"]; it.Qty != 1 || it.Unit != "kg" || it.RawName != "4600000000001 Картофель молодой 1 кг" {
		t.Errorf("картофель = %+v, want 1 kg from pack", it)
	}
	if it := got["морковь"]; it.Qty != 3 || it.Unit != "pcs" {
		t.Errorf("морковь = %+v, want 3 pcs", it)
	}
	if it := got["курица"]; it.Qty != 1 || it.Unit != "kg" {
		t.Errorf("курица = %+v, want canonical курица, not the branded line", it)
	}
	if it := got["молоко"]; it.Qty != 1 || it.Unit != "l" {
		t.Errorf("молоко = %+v, want 1 l from pack", it)
	}
	if it := got["сыр"]; it.Qty != 200 || it.Unit != "g" {
		t.Errorf("сыр = %+v, want 200 g", it)
	}
	if res.Merchant != "MAGNUM" || res.Total == nil || *res.Total != 2500 {
		t.Errorf("summary = %q %v", res.Merchant, res.Total)
	}
}

func TestReceiptParseKazakhReceiptWaterAndSourCream(t *testing.T) {
	f := newShoppingFixture(t)
	ctx := context.Background()
	f.ingredient(t, "сметана", "dairy", false, 0, 0)
	resolver := &fakeReceiptResolver{got: receipt.Receipt{
		Country: "KZ", Provider: "oofd", Merchant: "MAGNUM", Total: 1788,
		Items: []receipt.Item{
			{Name: "Вода негаз asu пэт 5л", Quantity: 1, Sum: 300},
			{Name: "Сметана село зеленое 15% 300гр", Quantity: 1, Sum: 450},
		},
	}}
	svc := food.New(f.st, f.workspaces, food.WithReceipts(resolver))
	const qr = "http://consumer.oofd.kz?i=1552097719&f=270304763171&s=1788.00&t=20261216T181727"
	res, err := svc.ParseReceipt(ctx, f.user, f.space, qr)
	if err != nil {
		t.Fatal(err)
	}
	if resolver.last != qr {
		t.Errorf("QR payload = %q, want the raw receipt link", resolver.last)
	}
	if len(res.Items) != 1 {
		t.Fatalf("items = %+v, want only sour cream", res.Items)
	}
	it := res.Items[0]
	if it.Name != "сметана" || it.Qty != 300 || it.Unit != "g" {
		t.Errorf("sour cream = %+v, want сметана 300 g", it)
	}
	if it.RawName != "Сметана село зеленое 15% 300гр" {
		t.Errorf("raw name = %q", it.RawName)
	}
	if res.Skipped < 1 {
		t.Errorf("skipped = %d, want at least the water", res.Skipped)
	}
}

func TestReceiptParseErrors(t *testing.T) {
	f := newShoppingFixture(t)
	ctx := context.Background()
	resolver := &fakeReceiptResolver{err: receipt.ErrNotFound}
	svc := food.New(f.st, f.workspaces, food.WithReceipts(resolver))
	if _, err := svc.ParseReceipt(ctx, f.user, f.space, "t=20261214T1200&s=1&fn=1&i=1&fp=1&n=1"); !isValidation(err) {
		t.Errorf("not found err = %v, want validation", err)
	}
	resolver.err = receipt.ErrUnsupportedQR
	if _, err := svc.ParseReceipt(ctx, f.user, f.space, "nonsense"); !isValidation(err) {
		t.Errorf("unsupported err = %v, want validation", err)
	}
	resolver.err = errors.New("boom")
	if _, err := svc.ParseReceipt(ctx, f.user, f.space, "nonsense"); !isValidation(err) {
		t.Errorf("provider err = %v, want validation", err)
	}
	other := f.env.user(t, "stranger")
	if _, err := svc.ParseReceipt(ctx, other, f.space, "nonsense"); !errors.Is(err, workspace.ErrNotFound) {
		t.Errorf("foreign space err = %v, want not found", err)
	}
}

func TestReceiptApplyMergesIntoPantry(t *testing.T) {
	f := newShoppingFixture(t)
	ctx := context.Background()
	f.ingredient(t, "картофель", "produce", false, 100, 0)
	f.ingredient(t, "курица", "meat_fish", false, 1000, 0)
	f.exec(t, `UPDATE food_ingredients SET default_shelf_days = 30 WHERE id::text = $1`, f.ids["картофель"])
	now := time.Date(2026, 12, 14, 12, 0, 0, 0, time.UTC)
	svc := food.New(f.st, f.workspaces, food.WithClock(func() time.Time { return now }))

	// One potato row already exists; the receipt adds 500 g -> 1.5 kg in g.
	if _, err := svc.AddPantryItem(ctx, f.user, f.space, food.PantryInput{
		Name: "картофель", Qty: f64(1), Unit: "kg",
	}); err != nil {
		t.Fatal(err)
	}
	res, err := svc.ApplyReceiptItems(ctx, f.user, f.space, []food.ReceiptApplyItem{
		{IngredientID: f.ids["картофель"], Qty: f64(500), Unit: "g"},
		{IngredientID: f.ids["курица"], Qty: f64(2), Unit: "pcs"},
	})
	if err != nil {
		t.Fatal(err)
	}
	if res.Saved != 2 {
		t.Fatalf("saved = %d, want 2", res.Saved)
	}
	items, err := svc.ListPantry(ctx, f.user, f.space)
	if err != nil {
		t.Fatal(err)
	}
	var potato, chicken *food.PantryItem
	for i := range items {
		switch items[i].Name {
		case "картофель":
			potato = &items[i]
		case "курица":
			chicken = &items[i]
		}
	}
	if potato == nil || potato.Qty == nil || *potato.Qty != 1500 || potato.Unit == nil || *potato.Unit != "g" {
		t.Errorf("potato = %+v, want merged 1500 g", potato)
	}
	if potato != nil && (!potato.ExpiresOn.Valid || potato.ExpiresOn.Time.Format("2006-01-02") != "2027-01-13") {
		t.Errorf("potato expires = %v, want 2027-01-13", potato.ExpiresOn)
	}
	if chicken == nil || chicken.Qty == nil || *chicken.Qty != 2 || chicken.Unit == nil || *chicken.Unit != "pcs" {
		t.Errorf("chicken = %+v, want 2 pcs", chicken)
	}
	if chicken != nil && chicken.Location != "fridge" {
		t.Errorf("chicken location = %q, want fridge", chicken.Location)
	}

	// A second application of the same receipt sums the same-unit quantity.
	if _, err := svc.ApplyReceiptItems(ctx, f.user, f.space, []food.ReceiptApplyItem{
		{IngredientID: f.ids["курица"], Qty: f64(1), Unit: "pcs"},
	}); err != nil {
		t.Fatal(err)
	}
	items, _ = svc.ListPantry(ctx, f.user, f.space)
	for i := range items {
		if items[i].Name == "курица" {
			if items[i].Qty == nil || *items[i].Qty != 3 {
				t.Errorf("chicken after second receipt = %+v, want 3 pcs", items[i].Qty)
			}
		}
	}
}


