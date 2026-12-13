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
