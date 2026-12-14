package agent

import (
	"log/slog"

	"github.com/maksimkurb/cublyverse/internal/config"
)

// FromConfig builds the clients from the food configuration. Either client may
// be unconfigured; check Configured before use. The enrich client uses the
// agent endpoint with FOOD_ENRICH_MODEL. Chat and enrich share the optional
// Hermes profile (FOOD_AGENT_PROFILE, e.g. the dedicated food profile);
// STT is a separate whisper endpoint and never carries a profile. Both chat
// clients get at least the planner timeout: the voice snapshot (week plan,
// pantry, shopping, candidates) plus the Hermes baseline prompt does not fit
// the 25 s voice timeout either — a live phone test died at exactly 25.0 s.
func FromConfig(c config.FoodConfig, logger *slog.Logger) (stt *STT, chat *Chat, enrich *Chat) {
	stt = NewSTT(Config{BaseURL: c.STT.BaseURL, APIKey: c.STT.APIKey, Model: c.STT.Model, Protocol: c.STTProtocol, Timeout: c.STTTimeout, Logger: logger})
	chatTimeout := c.AgentTimeout
	if c.PlannerTimeout > chatTimeout {
		chatTimeout = c.PlannerTimeout
	}
	chat = NewChat(Config{BaseURL: c.Agent.BaseURL, Profile: c.AgentProfile, APIKey: c.Agent.APIKey, Model: c.Agent.Model, Timeout: chatTimeout, Logger: logger})
	enrich = NewChat(Config{BaseURL: c.Agent.BaseURL, Profile: c.AgentProfile, APIKey: c.Agent.APIKey, Model: c.EnrichModel, Timeout: chatTimeout, Logger: logger})
	return stt, chat, enrich
}

// PlannerFromConfig builds the week-planning chat client: the same agent
// endpoint (Hermes) with the planner timeout (FOOD_AGENT_PLANNER_TIMEOUT,
// default 120 s — planning prompts are large and the endpoint has a huge
// baseline prompt, so the 25 s voice timeout is far too short).
func PlannerFromConfig(c config.FoodConfig, logger *slog.Logger) *Chat {
	timeout := c.PlannerTimeout
	if timeout < config.DefaultFoodPlannerTimeout {
		timeout = config.DefaultFoodPlannerTimeout
	}
	return NewChat(Config{BaseURL: c.Agent.BaseURL, Profile: c.AgentProfile, APIKey: c.Agent.APIKey, Model: c.Agent.Model, Timeout: timeout, Logger: logger})
}
