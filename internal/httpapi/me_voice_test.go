package httpapi

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/maksimkurb/cublyverse/internal/auth"
	"github.com/maksimkurb/cublyverse/internal/config"
)

// TestMeVoiceFlag checks that features.food_voice follows the configuration
// and that no endpoint address or key reaches the Me object.
func TestMeVoiceFlag(t *testing.T) {
	cfg := config.FoodConfig{
		STT:   config.LLMEndpoint{BaseURL: "http://stt-host.internal", APIKey: "stt-secret-key", Model: "w"},
		Agent: config.LLMEndpoint{BaseURL: "http://agent-host.internal", APIKey: "agent-secret-key", Model: "a"},
	}
	for _, tc := range []struct {
		name string
		cfg  config.FoodConfig
		want bool
	}{
		{"configured", cfg, true},
		{"empty", config.FoodConfig{}, false},
		{"no agent", config.FoodConfig{STT: cfg.STT}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h := &handlers{deps: Deps{FoodVoice: tc.cfg.VoiceEnabled()}}
			raw, err := json.Marshal(h.meFromProfile(auth.Profile{}))
			if err != nil {
				t.Fatal(err)
			}
			var me struct {
				Features struct {
					FoodVoice bool `json:"food_voice"`
				} `json:"features"`
			}
			if err := json.Unmarshal(raw, &me); err != nil || me.Features.FoodVoice != tc.want {
				t.Fatalf("me = %s (%v), want food_voice=%v", raw, err, tc.want)
			}
			for _, s := range []string{"secret-key", "internal"} {
				if strings.Contains(string(raw), s) {
					t.Errorf("me leaks %q: %s", s, raw)
				}
			}
		})
	}
}
