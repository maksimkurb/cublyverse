package todo_test

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/maksimkurb/cublyverse/internal/assistant"
	"github.com/maksimkurb/cublyverse/internal/features/food"
	"github.com/maksimkurb/cublyverse/internal/features/todo"
	"github.com/maksimkurb/cublyverse/internal/mcpserver"
)

// TestAssistantTools runs the tools the way the assistant does.
func TestAssistantTools(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	server := mcpserver.New(mcpserver.Deps{Version: "test"})
	todo.NewFeature(e.Service).RegisterMCP(server)
	kubi := assistant.New(server, nil, nil)
	run := func(user, name, args string) (string, error) {
		return kubi.Run(ctx, user, "", food.VoiceScreenReminders, name, json.RawMessage(args))
	}
	fails := func(user, name, args, want string) {
		t.Helper()
		if out, err := run(user, name, args); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s(%s) = %q, %v; want an error with %q", name, args, out, err, want)
		}
	}

	fails(e.owner, "todo_add", `{"list":"Дача","items":["Краска"]}`, "no such to-do list")
	fails(e.owner, "todo_add", `{"list":"Дача","items":["  "],"create_list":true}`, "Напишите")
	if lists := must[[]todo.List](t)(e.Lists(ctx, e.owner)); len(lists) != 0 {
		t.Fatalf("a bad item left a list behind: %+v", lists)
	}

	out := must[string](t)(run(e.owner, "todo_add", `{"list":"Дача","items":["Купить краску","Покрасить забор","Полить огурцы"],"create_list":true}`))
	var list struct {
		ID    string
		Items []struct {
			ID, Text string
			Done     bool
		}
	}
	if err := json.Unmarshal([]byte(out), &list); err != nil {
		t.Fatal(err)
	}
	if len(list.Items) != 3 || list.Items[0].Text != "Купить краску" || list.Items[2].Text != "Полить огурцы" {
		t.Fatalf("items keep the given order: %s", out)
	}

	// The title ignores the case; the only list needs no name.
	must[string](t)(run(e.owner, "todo_add", `{"list":"дача","items":["Грядки"]}`))
	must[string](t)(run(e.owner, "todo_add", `{"items":["Теплица"]}`))
	must[string](t)(run(e.owner, "todo_update", `{"list":"Дача","item":"`+list.Items[0].ID+`","done":true}`))
	if got := must[[]todo.List](t)(e.Lists(ctx, e.owner))[0].Items; len(got) != 5 || got[0].DoneAt == nil {
		t.Fatalf("after the changes: %+v", got)
	}

	fails(e.anna, "todo_lists", `{"list":"`+list.ID+`"}`, "no such to-do list")
	must[todo.List](t)(e.Create(ctx, e.owner, "Работа"))
	fails(e.owner, "todo_add", `{"items":["Отчёт"]}`, "«Работа»")
}
