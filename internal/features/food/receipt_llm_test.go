package food_test

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/maksimkurb/cublyverse/internal/features/food"
	"github.com/maksimkurb/cublyverse/internal/features/food/agent"
	"github.com/maksimkurb/cublyverse/internal/features/food/receipt"
)

// fakeReceiptLLM is a markupClient for the neural receipt review: it records
// the requests, answers canned content and tracks the Hermes session deletes.
type fakeReceiptLLM struct {
	answer     string
	err        error
	configured bool
	calls      int
	reqs       []agent.ChatRequest
	deleted    []string
}

func (f *fakeReceiptLLM) Configured() bool { return f.configured }

func (f *fakeReceiptLLM) Complete(_ context.Context, r agent.ChatRequest) (agent.ChatResponse, error) {
	f.calls++
	f.reqs = append(f.reqs, r)
	if f.err != nil {
		return agent.ChatResponse{}, f.err
	}
	return agent.ChatResponse{Content: f.answer, SessionID: "sess-1"}, nil
}

func (f *fakeReceiptLLM) DeleteSession(_ context.Context, id string) error {
	f.deleted = append(f.deleted, id)
	return nil
}

// receiptItemsByKey indexes the parsed items by ingredient name.
func receiptItemsByKey(items []food.ReceiptItem) map[string]food.ReceiptItem {
	out := map[string]food.ReceiptItem{}
	for _, it := range items {
		out[it.Name] = it
	}
	return out
}

func TestReceiptParseLLMReviewsItems(t *testing.T) {
	f := newShoppingFixture(t)
	ctx := context.Background()
	f.ingredient(t, "сметана", "dairy", false, 0, 0)
	f.ingredient(t, "кефир", "dairy", false, 0, 0)
	f.ingredient(t, "помидор", "produce", false, 100, 0)
	resolver := &fakeReceiptResolver{got: receipt.Receipt{
		Country: "KZ", Provider: "oofd", Merchant: "MAGNUM", Total: 1020,
		Items: []receipt.Item{
			{Name: "Сметана село зеленое 15% 300гр", Quantity: 1, Sum: 450},
			{Name: "Вода негаз asu пэт 5л", Quantity: 1, Sum: 300},
			{Name: "Томаты черри 250г", Quantity: 1, Sum: 150},
			{Name: "Молоко 3.2% 1л", Quantity: 1, Sum: 120},
		},
	}}
	llm := &fakeReceiptLLM{configured: true, answer: `{"items":[
		{"index":0,"ingredient":"сметана"},
		{"index":1,"skip":true},
		{"index":2,"ingredient":"помидор"},
		{"index":3,"ingredient":"кефир"}
	]}`}
	svc := food.New(f.st, f.workspaces, food.WithReceipts(resolver), food.WithMarkupEnricher(llm, 500))

	res, err := svc.ParseReceipt(ctx, f.user, f.space, "https://consumer.oofd.kz/ticket?i=1&f=2")
	if err != nil {
		t.Fatal(err)
	}
	if llm.calls != 1 {
		t.Fatalf("LLM calls = %d, want one review per scan", llm.calls)
	}
	req := llm.reqs[0]
	if !req.JSONMode || req.Temperature == nil || *req.Temperature != 0 {
		t.Errorf("request = JSONMode %v temperature %v, want JSON mode at 0", req.JSONMode, req.Temperature)
	}
	if len(req.Messages) != 2 || req.Messages[0].Role != "system" || req.Messages[1].Role != "user" {
		t.Fatalf("messages = %+v, want system and user", req.Messages)
	}
	if !strings.Contains(req.Messages[1].Content, "Сметана село зеленое 15% 300гр") {
		t.Error("user prompt does not carry the receipt lines")
	}
	if len(llm.deleted) != 1 || llm.deleted[0] != "sess-1" {
		t.Errorf("deleted sessions = %v, want the review session", llm.deleted)
	}

	got := receiptItemsByKey(res.Items)
	if len(res.Items) != 3 {
		t.Fatalf("items = %+v, want 3", res.Items)
	}
	if it := got["сметана"]; it.Qty != 300 || it.Unit != "g" || it.RawName != "Сметана село зеленое 15% 300гр" {
		t.Errorf("сметана = %+v, want 300 g with the raw name", it)
	}
	// A line the deterministic matcher missed is rescued by the review.
	if it := got["помидор"]; it.Qty != 250 || it.Unit != "g" {
		t.Errorf("помидор = %+v, want rescued 250 g", it)
	}
	// The deterministic match is corrected, the quantity still comes from the
	// receipt line (1 l pack in the name).
	if it := got["кефир"]; it.Qty != 1 || it.Unit != "l" || it.RawName != "Молоко 3.2% 1л" {
		t.Errorf("кефир = %+v, want corrected 1 l with the raw name", it)
	}
	if res.Skipped != 1 {
		t.Errorf("skipped = %d, want 1 (water)", res.Skipped)
	}

	// Without the review the same receipt stays deterministic: no tomato and
	// milk, not kefir.
	detSvc := food.New(f.st, f.workspaces, food.WithReceipts(resolver))
	det, err := detSvc.ParseReceipt(ctx, f.user, f.space, "https://consumer.oofd.kz/ticket?i=1&f=2")
	if err != nil {
		t.Fatal(err)
	}
	detGot := receiptItemsByKey(det.Items)
	if _, ok := detGot["помидор"]; ok {
		t.Error("помидор matched deterministically: the rescue is not tested")
	}
	if _, ok := detGot["кефир"]; ok {
		t.Error("кефир matched deterministically: the correction is not tested")
	}
}

func TestReceiptParseLLMRejectsUnsafeAnswers(t *testing.T) {
	f := newShoppingFixture(t)
	ctx := context.Background()
	f.ingredient(t, "сметана", "dairy", false, 0, 0)
	// The dictionary really knows water: the non-basic filter, not the
	// matcher, must reject it.
	f.ingredient(t, "вода", "other", false, 0, 0)
	resolver := &fakeReceiptResolver{got: receipt.Receipt{
		Items: []receipt.Item{
			{Name: "Вода негаз asu пэт 5л", Quantity: 1, Sum: 300},
			{Name: "Сметана село зеленое 15% 300гр", Quantity: 1, Sum: 450},
			{Name: "Загадочный продукт", Quantity: 1, Sum: 100},
		},
	}}
	llm := &fakeReceiptLLM{configured: true, answer: `{"items":[
		{"index":0,"ingredient":"вода"},
		{"index":1,"ingredient":"сметана"},
		{"index":2,"ingredient":"бензин"}
	]}`}
	svc := food.New(f.st, f.workspaces, food.WithReceipts(resolver), food.WithMarkupEnricher(llm, 500))

	res, err := svc.ParseReceipt(ctx, f.user, f.space, "t=1&fn=2&i=3&fp=4")
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Items) != 1 || res.Items[0].Name != "сметана" {
		t.Fatalf("items = %+v, want only the reviewed sour cream", res.Items)
	}
	if res.Skipped != 2 {
		t.Errorf("skipped = %d, want water and the unknown product", res.Skipped)
	}
}

func TestReceiptParseLLMFallback(t *testing.T) {
	f := newShoppingFixture(t)
	ctx := context.Background()
	f.ingredient(t, "сметана", "dairy", false, 0, 0)
	resolver := &fakeReceiptResolver{got: receipt.Receipt{
		Items: []receipt.Item{
			{Name: "Сметана село зеленое 15% 300гр", Quantity: 1, Sum: 450},
			{Name: "Вода негаз asu пэт 5л", Quantity: 1, Sum: 300},
		},
	}}
	cases := []struct {
		name string
		llm  *fakeReceiptLLM
	}{
		{"malformed", &fakeReceiptLLM{configured: true, answer: "not json"}},
		{"missing line", &fakeReceiptLLM{configured: true, answer: `{"items":[{"index":0,"ingredient":"сметана"}]}`}},
		{"no decisions", &fakeReceiptLLM{configured: true, answer: `{"items":[]}`}},
		{"call error", &fakeReceiptLLM{configured: true, err: errors.New("boom")}},
		{"not configured", &fakeReceiptLLM{configured: false}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			svc := food.New(f.st, f.workspaces, food.WithReceipts(resolver), food.WithMarkupEnricher(tc.llm, 500))
			res, err := svc.ParseReceipt(ctx, f.user, f.space, "t=1&fn=2&i=3&fp=4")
			if err != nil {
				t.Fatalf("ParseReceipt = %v, want the deterministic result", err)
			}
			if len(res.Items) != 1 || res.Items[0].Name != "сметана" || res.Skipped != 1 {
				t.Errorf("result = %+v, want the deterministic sour cream", res)
			}
			if tc.llm.configured && tc.llm.calls != 1 {
				t.Errorf("LLM calls = %d, want exactly one attempt", tc.llm.calls)
			}
			if !tc.llm.configured && tc.llm.calls != 0 {
				t.Errorf("LLM calls = %d, want none when not configured", tc.llm.calls)
			}
		})
	}
}
