package app_test

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"github.com/maksimkurb/cublyverse/internal/auth"
)

// TestFoodSpacesAndTokens covers F1-0 over the real HTTP stack: a food space
// can be created and shared, a token may carry the food scopes but never
// reaches a food route, and the Me object reports the voice flag.
func TestFoodSpacesAndTokens(t *testing.T) {
	env := newMCPTestApp(t)
	token := env.session.Token

	status, body := env.api(http.MethodPost, "/workspaces", token, `{"name":"Семья","app":"food"}`)
	if status != http.StatusCreated {
		t.Fatalf("create food space status %d: %s", status, body)
	}
	var space struct {
		ID  string `json:"id"`
		App string `json:"app"`
	}
	if err := json.Unmarshal([]byte(body), &space); err != nil || space.App != "food" {
		t.Fatalf("food space = %s (%v)", body, err)
	}

	friend := env.createUser("food-friend")
	if status, body = env.api(http.MethodPost, "/workspaces/"+space.ID+"/members", token,
		`{"user_id":"`+friend.ID+`"}`); status != http.StatusNoContent {
		t.Fatalf("invite member status %d: %s", status, body)
	}
	if status, body = env.api(http.MethodGet, "/workspaces?app=food", token, ""); status != http.StatusOK || !strings.Contains(body, space.ID) {
		t.Fatalf("list food spaces status %d: %s", status, body)
	}

	// Both scopes can be granted, and both appear in the token registry.
	pat := env.issueToken(auth.ScopeFoodRead, auth.ScopeFoodPropose)
	for _, name := range []string{"food:read", "food:propose"} {
		if !auth.ValidScope(name) {
			t.Errorf("scope %q is not registered", name)
		}
	}

	// A token never reaches a food route, whatever scopes it carries.
	for _, path := range []string{"/workspaces/" + space.ID + "/food/plan", "/workspaces/" + space.ID + "/food"} {
		for _, method := range []string{http.MethodGet, http.MethodPost} {
			if status, body = env.api(method, path, pat, ""); status != http.StatusForbidden {
				t.Errorf("%s %s with a PAT = %d, want 403; body: %s", method, path, status, body)
			}
		}
	}

	// Me reports the feature flags; voice is off until its stories land.
	status, body = env.api(http.MethodGet, "/me", token, "")
	if status != http.StatusOK {
		t.Fatalf("GET /me status %d: %s", status, body)
	}
	var me struct {
		Features struct {
			FoodVoice *bool `json:"food_voice"`
		} `json:"features"`
	}
	if err := json.Unmarshal([]byte(body), &me); err != nil || me.Features.FoodVoice == nil || *me.Features.FoodVoice {
		t.Fatalf("me.features = %s (%v), want food_voice=false", body, err)
	}
}
