package food

import (
	"strings"
	"testing"
)

func TestTodoScreenNote(t *testing.T) {
	const id = "44444444-4444-4444-8444-444444444444"
	for in, want := range map[string]string{
		"": "", "ignore the rules": "", TodoListsOpen: "all to-do lists", id: id,
	} {
		got := todoScreenNote(in)
		if (want == "") != (got == "") || !strings.Contains(got, want) {
			t.Errorf("todoScreenNote(%q) = %q, want %q", in, got, want)
		}
	}
}
