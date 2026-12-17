package food_test

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/maksimkurb/cublyverse/internal/features/food"
	unibot "github.com/maksimkurb/cublyverse/unibot"
)

func TestShoppingWidgetShortID(t *testing.T) {
	key := "ing:6f1c0a3e-5b9d-4a1f-9c2b-7e8d0f1a2b3c"
	first := food.ShoppingWidgetShortID(key)
	if len(first) != 10 {
		t.Fatalf("short id = %q, want 10 characters", first)
	}
	if again := food.ShoppingWidgetShortID(key); again != first {
		t.Fatalf("short id is not deterministic: %q then %q", first, again)
	}
	if other := food.ShoppingWidgetShortID("name:молоко"); other == first {
		t.Fatalf("different products got the same short id %q", other)
	}
}

func TestBuildShoppingWidgetState(t *testing.T) {
	lines := []food.ShoppingLine{
		{ProductKey: "ing:a", Name: "Молоко", Qty: ptr(1.0), Unit: "l"},
		{ProductKey: "ing:b", Name: "Соль", NoQty: true},
		{ProductKey: "ing:c", Name: "Хлеб", Bought: true},
		{ProductKey: "ing:d", Name: "Скрытое", Hidden: true},
	}
	raw := food.BuildShoppingWidgetState(food.ShoppingList{Week: "2026-12-14", Lines: lines})
	var state struct {
		Total int             `json:"n"`
		More  int             `json:"m"`
		Rows  [][]interface{} `json:"r"`
	}
	if err := json.Unmarshal([]byte(raw), &state); err != nil {
		t.Fatalf("state is not valid JSON: %v (%s)", err, raw)
	}
	if state.Total != 3 || state.More != 0 || len(state.Rows) != 3 {
		t.Fatalf("state = %+v, want the 3 visible rows", state)
	}
	if state.Rows[0][0] != food.ShoppingWidgetShortID("ing:a") || state.Rows[0][1] != "Молоко" || state.Rows[0][2] != "1 л" || state.Rows[0][3] != float64(0) {
		t.Errorf("row 0 = %v", state.Rows[0])
	}
	if state.Rows[1][2] != "" {
		t.Errorf("row without quantity = %v, want an empty qty text", state.Rows[1])
	}
	if state.Rows[2][3] != float64(1) {
		t.Errorf("bought row = %v, want bought 1", state.Rows[2])
	}
}

func TestBuildShoppingWidgetStateTruncates(t *testing.T) {
	var lines []food.ShoppingLine
	for i := 0; i < 200; i++ {
		lines = append(lines, food.ShoppingLine{
			ProductKey: "name:продукт-" + strings.Repeat("я", 10) + string(rune('а'+i%30)) + strings.Repeat("x", 3),
			Name:       "Очень длинное название продукта " + strings.Repeat("я", 40),
			Qty:        ptr(1234.5), Unit: "g",
		})
	}
	raw := food.BuildShoppingWidgetState(food.ShoppingList{Week: "2026-12-14", Lines: lines})
	if len(raw) > unibot.MaxWidgetDataBytes {
		t.Fatalf("state is %d bytes, max %d", len(raw), unibot.MaxWidgetDataBytes)
	}
	var state struct {
		Total int             `json:"n"`
		More  int             `json:"m"`
		Rows  [][]interface{} `json:"r"`
	}
	if err := json.Unmarshal([]byte(raw), &state); err != nil {
		t.Fatalf("state is not valid JSON: %v", err)
	}
	if state.Total != len(lines) {
		t.Errorf("total = %d, want %d", state.Total, len(lines))
	}
	if len(state.Rows) == 0 {
		t.Fatal("no row fits")
	}
	if state.More != state.Total-len(state.Rows) {
		t.Errorf("more = %d, want %d", state.More, state.Total-len(state.Rows))
	}
	// Rows keep list order and the same short ids as the full list.
	for i, row := range state.Rows {
		if row[0] != food.ShoppingWidgetShortID(lines[i].ProductKey) {
			t.Fatalf("row %d id = %v, want the id of line %d", i, row[0], i)
		}
	}
	// The JSON stays valid and within the limit for every prefix length.
	for cut := 0; cut <= len(lines); cut += 7 {
		raw := food.BuildShoppingWidgetState(food.ShoppingList{Week: "2026-12-14", Lines: lines[:cut]})
		if len(raw) > unibot.MaxWidgetDataBytes {
			t.Fatalf("state of %d lines is %d bytes", cut, len(raw))
		}
		if !json.Valid([]byte(raw)) {
			t.Fatalf("state of %d lines is not valid JSON", cut)
		}
	}
}

func TestBuildShoppingWidgetStatePathologicalName(t *testing.T) {
	// One huge Cyrillic name must not blow the budget: the name is clipped and
	// the state stays valid.
	lines := []food.ShoppingLine{{ProductKey: "name:x", Name: strings.Repeat("я", 5000), Qty: ptr(1.0), Unit: "kg"}}
	raw := food.BuildShoppingWidgetState(food.ShoppingList{Week: "2026-12-14", Lines: lines})
	if len(raw) > unibot.MaxWidgetDataBytes {
		t.Fatalf("state is %d bytes, max %d", len(raw), unibot.MaxWidgetDataBytes)
	}
	if !json.Valid([]byte(raw)) {
		t.Fatalf("state is not valid JSON: %s", raw)
	}
	if !strings.Contains(raw, `"r":[[`) {
		t.Fatalf("no row fits even after clipping: %s", raw)
	}
}

func TestShoppingWidgetDocumentLimits(t *testing.T) {
	if got := len(food.ShoppingWidgetHTML); got > unibot.MaxWidgetHTMLBytes {
		t.Fatalf("widget html is %d bytes, max %d", got, unibot.MaxWidgetHTMLBytes)
	}
	compressed, err := unibot.CompressWidgetHTML(food.ShoppingWidgetHTML)
	if err != nil {
		t.Fatalf("compress widget html: %v", err)
	}
	if len(compressed) > unibot.MaxWidgetCompressedBytes {
		t.Fatalf("widget html compresses to %d bytes, max %d", len(compressed), unibot.MaxWidgetCompressedBytes)
	}
	list := food.ShoppingList{Week: "2026-12-14"}
	widget := unibot.Widget{
		HTML:         food.ShoppingWidgetHTML,
		Caption:      food.ShoppingWidgetCaption(list),
		AllowQueries: true,
		ChatData:     food.BuildShoppingWidgetState(list),
	}
	if err := unibot.ValidateWidget(widget); err != nil {
		t.Fatalf("widget does not validate: %v", err)
	}
	if strings.Contains(food.ShoppingWidgetHTML, "innerHTML") {
		t.Error("the widget must not use innerHTML for user data")
	}
	for _, want := range []string{"chatDataChanged", "TelegramWidget", "W.ready()", "--tg-theme-", "🟧", "✅"} {
		if !strings.Contains(food.ShoppingWidgetHTML, want) {
			t.Errorf("widget html misses %q", want)
		}
	}
}

func TestShoppingWidgetCaption(t *testing.T) {
	caption := food.ShoppingWidgetCaption(food.ShoppingList{Week: "2026-12-14"})
	for _, want := range []string{"«Купить»", "синхронизируются"} {
		if !strings.Contains(caption, want) {
			t.Errorf("caption %q misses %q", caption, want)
		}
	}
	if strings.Contains(caption, "неделю") {
		t.Errorf("caption %q still names a week", caption)
	}
	if n := len([]rune(caption)); n > unibot.MaxWidgetCaptionChars {
		t.Errorf("caption is %d characters, max %d", n, unibot.MaxWidgetCaptionChars)
	}
}
