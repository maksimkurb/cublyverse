package agent

import (
	"log/slog"

	"github.com/maksimkurb/cublyverse/internal/config"
)

// FromConfig builds the clients from the food configuration. Either client may
// be unconfigured; check Configured before use. The enrich client uses the
// agent endpoint with FOOD_ENRICH_MODEL.
func FromConfig(c config.FoodConfig, logger *slog.Logger) (stt *STT, chat *Chat, enrich *Chat) {
	stt = NewSTT(Config{BaseURL: c.STT.BaseURL, APIKey: c.STT.APIKey, Model: c.STT.Model, Timeout: c.STTTimeout, Logger: logger})
	chat = NewChat(Config{BaseURL: c.Agent.BaseURL, APIKey: c.Agent.APIKey, Model: c.Agent.Model, Timeout: c.AgentTimeout, Logger: logger})
	enrich = NewChat(Config{BaseURL: c.Agent.BaseURL, APIKey: c.Agent.APIKey, Model: c.EnrichModel, Timeout: c.AgentTimeout, Logger: logger})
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
	return NewChat(Config{BaseURL: c.Agent.BaseURL, APIKey: c.Agent.APIKey, Model: c.Agent.Model, Timeout: timeout, Logger: logger})
}
