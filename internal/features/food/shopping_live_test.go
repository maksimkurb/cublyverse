package food

import (
	"fmt"
	"strings"
	"testing"

	unibot "github.com/maksimkurb/cublyverse/unibot"
)

func TestShoppingLiveMessage(t *testing.T) {
	q := func(v float64) *float64 { return &v }
	list := ShoppingList{Week: "2026-12-14", Lines: []ShoppingLine{
		{Name: "молоко", Aisle: "dairy", AisleName: "Молочные продукты", Qty: q(1), Unit: "l"},
		{Name: "яйца", Aisle: "dairy", AisleName: "Молочные продукты", Qty: q(10), Unit: ""},
		{Name: "морковь", Aisle: "produce", AisleName: "Овощи", Qty: q(500), Unit: "g", Bought: true},
		{Name: "скрытое", Aisle: "produce", AisleName: "Овощи", Hidden: true},
		{Name: "соль", Aisle: "grocery", AisleName: "Бакалея", NoQty: true},
	}}
	message := ShoppingLiveMessage(list, "https://example.test/app/food?tab=shopping")
	if strings.Contains(message.Text, "скрытое") {
		t.Errorf("hidden line leaked into %q", message.Text)
	}
	if !strings.Contains(message.Text, "✅ морковь 500 г") {
		t.Errorf("bought line is not marked with ✅: %q", message.Text)
	}
	if !strings.Contains(message.Text, "🟧 молоко 1 л") || !strings.Contains(message.Text, "🟧 яйца 10") || !strings.Contains(message.Text, "🟧 соль") {
		t.Errorf("not-bought lines are not marked with 🟧: %q", message.Text)
	}
	if !strings.Contains(message.HTML, "✅ морковь 500 г") || !strings.Contains(message.HTML, "🟧 молоко 1 л") {
		t.Errorf("html does not carry the status emoji: %q", message.HTML)
	}
	if !strings.Contains(message.Text, "Молочные продукты\n🟧 молоко 1 л\n🟧 яйца 10") {
		t.Errorf("aisle section is not clean: %q", message.Text)
	}
	if strings.Contains(message.Text, "неделя с") {
		t.Errorf("single-list message still names a week: %q", message.Text)
	}
	if len(message.Actions) != 1 || len(message.Actions[0]) != 1 {
		t.Fatalf("actions = %+v, want one deep-link button", message.Actions)
	}
	action := message.Actions[0][0]
	if action.Kind != unibot.ActionOpenApp || action.URL != "https://example.test/app/food?tab=shopping" {
		t.Errorf("action = %+v, want an open_app deep link", action)
	}
}

func TestShoppingLiveMessageClips(t *testing.T) {
	var lines []ShoppingLine
	for i := 0; i < 400; i++ {
		lines = append(lines, ShoppingLine{
			Name:  fmt.Sprintf("продукт с довольно длинным названием %d", i),
			Aisle: "grocery", AisleName: "Бакалея", NoQty: true,
		})
	}
	message := ShoppingLiveMessage(ShoppingList{Week: "2026-12-14", Lines: lines}, "")
	if err := message.Validate(); err != nil {
		t.Fatalf("clipped message does not validate: %v", err)
	}
	if !strings.Contains(message.Text, "…и ещё ") || !strings.Contains(message.Text, "откройте список в приложении.") {
		t.Errorf("clipped message has no pointer to the app: %q", message.Text[len(message.Text)-120:])
	}
	if n := len([]rune(message.Text)); n > 4096 {
		t.Errorf("text is %d runes, over the messenger limit", n)
	}
	if n := len(message.HTML); n > 4096 {
		t.Errorf("html is %d bytes, over the messenger limit", n)
	}
	if len(message.Actions) != 0 {
		t.Errorf("actions = %+v, want none without a link", message.Actions)
	}
}

func TestShoppingLiveLink(t *testing.T) {
	svc := &Service{webAppURL: "https://host.test/app/"}
	if got, want := svc.ShoppingLiveLink("2026-12-14"), "https://host.test/app/food?tab=shopping"; got != want {
		t.Errorf("link = %q, want %q", got, want)
	}
	empty := &Service{}
	if got := empty.ShoppingLiveLink("2026-12-14"); got != "" {
		t.Errorf("link without a WebApp root = %q, want empty", got)
	}
}

func TestShoppingLiveMessageEmojiByteLimits(t *testing.T) {
	lines := make([]ShoppingLine, 0, 300)
	for i := 0; i < 300; i++ {
		lines = append(lines, ShoppingLine{
			Name:  fmt.Sprintf("продукт 🥕 с эмодзи %d", i),
			Aisle: "produce", AisleName: "Овощи", NoQty: true,
		})
	}
	message := ShoppingLiveMessage(ShoppingList{Lines: lines}, "")
	if err := message.Validate(); err != nil {
		t.Fatalf("emoji-heavy clipped message does not validate: %v", err)
	}
	if len(message.HTML) > unibot.MaxHTMLLength {
		t.Errorf("html is %d bytes, over %d", len(message.HTML), unibot.MaxHTMLLength)
	}
	if len(message.Text) > unibot.MaxHTMLLength {
		t.Errorf("text is %d bytes, over %d", len(message.Text), unibot.MaxHTMLLength)
	}
	if !strings.Contains(message.Text, "🟧 продукт 🥕") {
		t.Errorf("status emoji missing: %q", message.Text[:80])
	}
	if !strings.Contains(message.Text, "…и ещё ") {
		t.Error("emoji-heavy list was not clipped")
	}
}
