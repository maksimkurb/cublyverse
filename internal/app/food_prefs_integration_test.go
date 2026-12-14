package app_test

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"github.com/maksimkurb/cublyverse/internal/auth"
)

// TestFoodPrefsHTTP covers F4-1 over the real HTTP stack: reading and
// changing the shared and personal settings, privacy of notes and notify,
// 404 for a foreign space, 403 for a token.
func TestFoodPrefsHTTP(t *testing.T) {
	env := newMCPTestApp(t)
	owner := env.session.Token
	friend := env.createUser("prefs-friend")
	friendSession, err := env.app.Auth().CreateSession(context.Background(), friend.ID, auth.SessionKindBearer)
	if err != nil {
		t.Fatal(err)
	}
	stranger := env.createUser("prefs-stranger")
	strangerSession, err := env.app.Auth().CreateSession(context.Background(), stranger.ID, auth.SessionKindBearer)
	if err != nil {
		t.Fatal(err)
	}

	status, body := env.api(http.MethodPost, "/workspaces", owner, `{"name":"Семья","app":"food"}`)
	if status != http.StatusCreated {
		t.Fatalf("create space: %d %s", status, body)
	}
	var space struct {
		ID string `json:"id"`
	}
	_ = json.Unmarshal([]byte(body), &space)
	base := "/workspaces/" + space.ID + "/food/prefs"
	if status, body = env.api(http.MethodPost, "/workspaces/"+space.ID+"/members", owner, `{"user_id":"`+friend.ID+`"}`); status != http.StatusNoContent {
		t.Fatalf("invite: %d %s", status, body)
	}

	// Defaults, with the members listed and nothing personal in the answer.
	status, body = env.api(http.MethodGet, base, owner, "")
	if status != http.StatusOK || !strings.Contains(body, `"timezone":"Europe/Moscow"`) || !strings.Contains(body, `"servings":2`) {
		t.Fatalf("GET prefs = %d %s", status, body)
	}
	if strings.Contains(body, `"notes"`) || strings.Contains(body, `"notify"`) {
		t.Errorf("GET prefs leaks personal fields: %s", body)
	}

	// Two patches of different fields keep each other.
	if status, body = env.api(http.MethodPatch, base, owner, `{"weekday_max_min":30,"onboarded":true}`); status != http.StatusOK {
		t.Fatalf("PATCH prefs = %d %s", status, body)
	}
	status, body = env.api(http.MethodPatch, base, friendSession.Token, `{"timezone":"Asia/Almaty","meals":{"days":[["breakfast","lunch","dinner"],["breakfast","lunch","dinner"],["breakfast","lunch","dinner"],["breakfast","lunch","dinner"],["breakfast","lunch","dinner"],["breakfast","dinner"],["breakfast","dinner"]]}}`)
	if status != http.StatusOK {
		t.Fatalf("PATCH prefs by a member = %d %s", status, body)
	}
	var prefs struct {
		Timezone      string `json:"timezone"`
		WeekdayMaxMin int    `json:"weekday_max_min"`
		OnboardedAt   string `json:"onboarded_at"`
		Meals         struct {
			Days [][]string `json:"days"`
		} `json:"meals"`
	}
	_ = json.Unmarshal([]byte(body), &prefs)
	if prefs.Timezone != "Asia/Almaty" || prefs.WeekdayMaxMin != 30 || prefs.OnboardedAt == "" ||
		len(prefs.Meals.Days) != 7 || len(prefs.Meals.Days[0]) != 3 || len(prefs.Meals.Days[5]) != 2 {
		t.Errorf("prefs = %s", body)
	}
	if status, body = env.api(http.MethodPatch, base, owner, `{"timezone":"Mars/Base"}`); status != http.StatusBadRequest {
		t.Errorf("a bad time zone = %d %s, want 400", status, body)
	}

	// Personal settings: each member reads and changes only their own.
	if status, body = env.api(http.MethodPatch, base+"/me", friendSession.Token,
		`{"allergens":["milk"],"notify":{"weekly":true,"weekly_at":"sat 10:00"},"onboarded":true}`); status != http.StatusOK ||
		!strings.Contains(body, `"allergens":["milk"]`) || !strings.Contains(body, `"weekly_at":"sat 10:00"`) {
		t.Fatalf("PATCH prefs/me = %d %s", status, body)
	}
	if status, body = env.api(http.MethodPatch, base+"/me", friendSession.Token, `{"allergens":["dust"]}`); status != http.StatusBadRequest {
		t.Errorf("an unknown allergen = %d %s, want 400", status, body)
	}
	if status, body = env.api(http.MethodGet, base+"/me", owner, ""); status != http.StatusOK || strings.Contains(body, "milk") || strings.Contains(body, "sat 10:00") {
		t.Errorf("owner reads %d %s, want their own settings only", status, body)
	}
	// Everyone sees the friend's allergy in the shared read, but not notify.
	status, body = env.api(http.MethodGet, base, owner, "")
	if status != http.StatusOK || !strings.Contains(body, `"allergens":["milk"]`) || strings.Contains(body, "sat 10:00") || strings.Contains(body, `"notify"`) {
		t.Errorf("GET prefs = %d %s, want the allergy without notify", status, body)
	}

	// Notes: unknown is 404.
	if status, body = env.api(http.MethodDelete, base+"/me/notes/nope", owner, ""); status != http.StatusNotFound {
		t.Errorf("DELETE unknown note = %d %s, want 404", status, body)
	}

	// A foreign space looks unknown on every route.
	for _, route := range []struct{ method, path, body string }{
		{http.MethodGet, base, ""},
		{http.MethodPatch, base, `{"servings":3}`},
		{http.MethodGet, base + "/me", ""},
		{http.MethodPatch, base + "/me", `{"allergens":["milk"]}`},
		{http.MethodDelete, base + "/me/notes/n1", ""},
	} {
		if status, body = env.api(route.method, route.path, strangerSession.Token, route.body); status != http.StatusNotFound {
			t.Errorf("%s %s by a stranger = %d %s, want 404", route.method, route.path, status, body)
		}
	}

	// A token never reaches them.
	pat := env.issueToken(auth.ScopeFoodRead, auth.ScopeFoodPropose)
	for _, route := range []struct{ method, path string }{
		{http.MethodGet, base}, {http.MethodPatch, base}, {http.MethodGet, base + "/me"},
		{http.MethodPatch, base + "/me"}, {http.MethodDelete, base + "/me/notes/n1"},
	} {
		if status, body = env.api(route.method, route.path, pat, `{}`); status != http.StatusForbidden {
			t.Errorf("%s %s with a PAT = %d %s, want 403", route.method, route.path, status, body)
		}
	}
}
