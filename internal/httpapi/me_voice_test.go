package httpapi

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/maksimkurb/cublyverse/internal/auth"
	"github.com/maksimkurb/cublyverse/internal/config"
)

// TestMeVoiceFlag checks that features.food_voice and features.livekit_voice
// follow the configuration and that no endpoint address or key reaches the Me
// object.
func TestMeVoiceFlag(t *testing.T) {
	cfg := config.FoodConfig{
		STT:   config.LLMEndpoint{BaseURL: "http://stt-host.internal", APIKey: "stt-secret-key", Model: "w"},
		Agent: config.LLMEndpoint{BaseURL: "http://agent-host.internal", APIKey: "agent-secret-key", Model: "a"},
	}
	lk := config.LiveKitConfig{
		URL: "wss://livekit-host.internal", APIKey: "livekit-api-key", APISecret: "livekit-secret-key", AgentName: "voice",
	}
	for _, tc := range []struct {
		name     string
		cfg      config.FoodConfig
		livekit  config.LiveKitConfig
		wantGot  bool
		wantLive bool
	}{
		{"configured", cfg, lk, true, true},
		{"empty", config.FoodConfig{}, config.LiveKitConfig{}, false, false},
		{"no agent", config.FoodConfig{STT: cfg.STT}, lk, false, true},
		{"partial livekit", cfg, config.LiveKitConfig{URL: lk.URL, APIKey: lk.APIKey}, true, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h := &handlers{deps: Deps{
				FoodVoice:    tc.cfg.VoiceEnabled(),
				LiveKitVoice: tc.livekit.Configured(),
			}}
			raw, err := json.Marshal(h.meFromProfile(auth.Profile{}))
			if err != nil {
				t.Fatal(err)
			}
			var me struct {
				Features struct {
					FoodVoice    bool `json:"food_voice"`
					LivekitVoice bool `json:"livekit_voice"`
				} `json:"features"`
			}
			if err := json.Unmarshal(raw, &me); err != nil || me.Features.FoodVoice != tc.wantGot || me.Features.LivekitVoice != tc.wantLive {
				t.Fatalf("me = %s (%v), want food_voice=%v livekit_voice=%v", raw, err, tc.wantGot, tc.wantLive)
			}
			for _, s := range []string{"secret-key", "internal", "livekit-api-key", "livekit-host"} {
				if strings.Contains(string(raw), s) {
					t.Errorf("me leaks %q: %s", s, raw)
				}
			}
		})
	}
}
