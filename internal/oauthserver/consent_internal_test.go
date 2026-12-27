package oauthserver

import (
	"net/url"
	"slices"
	"testing"

	"github.com/maksimkurb/cublyverse/internal/auth"
)

// A scope outside the sections could never be granted through OAuth.
func TestEveryScopeHasASection(t *testing.T) {
	covered := []string{auth.ScopeProfileRead}
	for _, section := range scopeSections {
		covered = append(covered, section.read, section.write)
	}
	for _, scope := range auth.ScopeNames() {
		if !slices.Contains(covered, scope) {
			t.Errorf("scope %s is in no section of the consent page", scope)
		}
	}
}

func TestChosenScopes(t *testing.T) {
	cases := []struct {
		name, requested string
		form            url.Values
		want            []string
		ok              bool
	}{
		{"read only", "craft:read craft:write", url.Values{"access_craft": {"craft:read"}}, []string{"profile:read", "craft:read"}, true},
		{"more than asked", "craft:read", url.Values{"access_craft": {"craft:read craft:write"}}, nil, false},
		{"another section", "craft:read", url.Values{"access_health": {"health:read"}}, nil, false},
		{"no scope in the request offers all", "", url.Values{"access_food": {"food:read food:propose"}}, []string{"profile:read", "food:read", "food:propose"}, true},
		{"only the profile was asked for", "profile:read", nil, []string{"profile:read"}, true},
	}
	for _, c := range cases {
		got, ok := chosenScopes(offeredScopes(c.requested), c.form)
		if ok != c.ok || !slices.Equal(got, c.want) {
			t.Errorf("%s: %v, %v", c.name, got, ok)
		}
	}
}
