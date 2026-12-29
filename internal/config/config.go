// Package config loads the service configuration from the process environment.
//
// Every value has a single source of truth: an environment variable. The
// package validates the configuration before the process starts so that
// misconfiguration is reported once, in one message, instead of failing much
// later with a confusing runtime error.
package config

import (
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/url"
	"os"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
)

// DefaultHTTPAddr is used when HTTP_ADDR is not set.
const DefaultHTTPAddr = ":8080"

// DefaultBotHandlerTimeout bounds one bot handler run when
// BOT_HANDLER_TIMEOUT is not set. A voice message spends up to the STT and
// agent timeouts inside its handler, so the default leaves room for both.
const DefaultBotHandlerTimeout = 5 * time.Minute

// DefaultRemindersTickInterval is how often the reminders scheduler looks for
// due work when REMINDERS_TICK_INTERVAL is not set.
const DefaultRemindersTickInterval = 15 * time.Second

// Supported values for LOG_FORMAT.
const (
	LogFormatText = "text"
	LogFormatJSON = "json"
)

// Config is the complete process configuration.
type Config struct {
	// HTTPAddr is the listen address of the HTTP server, for example ":8080".
	HTTPAddr string
	// PublicBaseURL is the externally reachable base URL without a trailing
	// slash, for example "https://cublyverse.example.com". It may be empty
	// while running locally.
	PublicBaseURL string
	// DatabaseURL is the PostgreSQL connection string.
	DatabaseURL string
	// LogFormat is either LogFormatText or LogFormatJSON.
	LogFormat string
	// InsecureSkipVerifyHosts are the domains, subdomains included, whose TLS
	// certificate the image proxy does not check (INSECURE_SKIP_VERIFY_HOSTS_LIST,
	// comma separated). Empty checks every site.
	InsecureSkipVerifyHosts []string

	OIDC      OIDCConfig
	Telegram  TelegramConfig
	Matrix    MatrixConfig
	Bot       BotConfig
	Reminders RemindersConfig
	Craft     CraftConfig
	Food      FoodConfig
	LiveKit   LiveKitConfig
	Instagram InstagramConfig
}

// InstagramConfig holds the settings of videos from Instagram
// (docs/INSTAGRAM_VIDEO.md).
type InstagramConfig struct {
	// YTDLPPath is the yt-dlp executable (INSTAGRAM_YTDLP_PATH). Empty turns
	// the feature and Telegram Guest Mode off.
	YTDLPPath string
}

// BotConfig holds messenger-runtime settings.
type BotConfig struct {
	// HandlerTimeout bounds one bot handler run. Default 5 minutes.
	HandlerTimeout time.Duration
}

// RemindersConfig holds the reminders scheduler settings.
type RemindersConfig struct {
	// TickInterval is how often the scheduler looks for due reminders. Default
	// 15 seconds.
	TickInterval time.Duration
}

// CraftConfig holds the craft feature settings.
type CraftConfig struct {
	// CatalogSync enables the weekly refresh of the global craft catalogue from
	// the manufacturers' public data. It is off unless CRAFT_CATALOG_SYNC=1:
	// scraping is an operator decision, not a default of a local instance.
	CatalogSync bool
}

// DefaultLiveKitAgentName is the LiveKit agent dispatched to a food voice
// room when LIVEKIT_AGENT_NAME is empty.
const DefaultLiveKitAgentName = "voice"

// LiveKitConfig points the food voice WebApp at the LiveKit SFU. The URL is
// the public WebSocket address; the API key/secret sign short-lived access
// tokens on the server and are never exposed to clients or logs.
type LiveKitConfig struct {
	// URL is the public LiveKit WebSocket URL, for example
	// wss://livekit.cubly.ru.
	URL string
	// APIKey and APISecret sign the HS256 access tokens. Both are secret.
	APIKey    string
	APISecret string
	// AgentName is the LiveKit agent dispatched into each new room; defaults
	// to DefaultLiveKitAgentName when empty.
	AgentName string
}

// Configured reports whether the LiveKit URL, key and secret are all set.
func (c LiveKitConfig) Configured() bool {
	return c.URL != "" && c.APIKey != "" && c.APISecret != ""
}

// AgentNameOrDefault returns the configured agent name or the default.
func (c LiveKitConfig) AgentNameOrDefault() string {
	if name := strings.TrimSpace(c.AgentName); name != "" {
		return name
	}
	return DefaultLiveKitAgentName
}

// Defaults of the food module (docs/food/DESIGN.md section 8).
const (
	DefaultFoodEnrichDailyLimit = 500
	DefaultFoodImportDelay      = 2500 * time.Millisecond
	// MinFoodImportDelay is the floor of FOOD_IMPORT_DELAY: a faster crawl is a
	// configuration error, not a setting.
	MinFoodImportDelay = 2 * time.Second
	// DefaultFoodSTTTimeout bounds one call to the speech-to-text endpoint
	// (FOOD_STT_TIMEOUT): 120 s by default, because a streaming utterance
	// plus the final inference after audio-stop does not fit a one-shot
	// 10 s budget, and a longform inference over a long segment exceeded
	// the former 30 s budget and lost the transcript (prod 2026-12-14).
	// The streaming path now also forces segmentation at 8 s of speech,
	// so per-segment inference is seconds; the 120 s budget is the safety
	// bound for a slow engine.
	DefaultFoodSTTTimeout = 120 * time.Second
	// DefaultFoodAgentTimeout bounds one call to the chat endpoint; DESIGN
	// fixes it at 25 s.
	DefaultFoodAgentTimeout = 25 * time.Second
	// DefaultFoodPlannerTimeout bounds one Hermes week-planning call. The
	// agent endpoint carries a huge baseline prompt (~16k tokens on Hermes),
	// so planning needs far more than the 25 s voice timeout.
	DefaultFoodPlannerTimeout = 120 * time.Second
)

// STT wire protocols of FOOD_STT_PROTOCOL (DESIGN §7, §8).
const (
	// STTProtocolOpenAI is the OpenAI-compatible HTTP transcription endpoint.
	STTProtocolOpenAI = "openai"
	// STTProtocolWyoming is the Wyoming protocol (TCP) of self-hosted
	// engines like wyoming-gigaam; FOOD_STT_BASE_URL is tcp://host:port and
	// the model is optional (the server carries its own).
	STTProtocolWyoming = "wyoming"
)

// Tool protocols of FOOD_AGENT_TOOLS (the WebSocket voice dialog, DESIGN §7).
const (
	// FoodAgentToolsAuto is the default: the service reads the endpoint's
	// /v1/capabilities and uses OpenAI tools only where client tools are
	// passed through (a plain OpenAI-compatible provider), else text.
	FoodAgentToolsAuto = "auto"
	// FoodAgentToolsText: the model answers in plain streamed
	// text and proposes changes in a fenced ```proposal block. Providers
	// like the Hermes gateway stream text but ignore client OpenAI tools.
	FoodAgentToolsText = "text"
	// FoodAgentToolsOpenAI uses OpenAI client tools (food_* tool calls) for
	// providers that pass them through.
	FoodAgentToolsOpenAI = "openai"
)

// LLMEndpoint is one OpenAI-compatible endpoint: BaseURL without "/v1".
type LLMEndpoint struct {
	BaseURL string
	APIKey  string
	Model   string
}

// Configured reports whether the endpoint can be called. The key is optional:
// a self-hosted server may not need one.
func (e LLMEndpoint) Configured() bool { return e.BaseURL != "" && e.Model != "" }

// FoodConfig holds the food module settings. Every field is optional: the
// module works without any of them, only voice and LLM markup stay off.
type FoodConfig struct {
	// STT is the speech-to-text endpoint (FOOD_STT_*).
	STT LLMEndpoint
	// STTProtocol selects the STT wire protocol: STTProtocolOpenAI
	// (default, HTTP) or STTProtocolWyoming (TCP, tcp://host:port).
	STTProtocol string
	// HomeAssistantURL, HomeAssistantToken (a long-lived access token) and
	// HomeAssistantSpaceID (HOMEASSISTANT_*) let cooking timers ring phones;
	// only members of that food space may list or ring them.
	HomeAssistantURL     string
	HomeAssistantToken   string
	HomeAssistantSpaceID string
	// HomeAssistantTimerList (HOMEASSISTANT_TIMER_LIST) is the timer list of
	// the speaker that counts the timers down.
	HomeAssistantTimerList string
	// HomeAssistantTimerPlayer (HOMEASSISTANT_TIMER_PLAYER) is the media player
	// of that speaker; stopping it silences a ringing timer.
	HomeAssistantTimerPlayer string
	// TTSBaseURL is the Wyoming text-to-speech endpoint (FOOD_TTS_BASE_URL,
	// tcp://host:port); empty keeps the assistant silent. TTSVoice is the
	// optional speaker name (FOOD_TTS_VOICE).
	TTSBaseURL string
	TTSVoice   string
	// Agent is the chat endpoint for voice requests (FOOD_AGENT_*).
	Agent LLMEndpoint
	// EnrichModel is the model for step markup; FOOD_AGENT_MODEL when unset.
	EnrichModel string
	// EnrichDailyLimit is how many recipes get LLM markup per day.
	EnrichDailyLimit int
	// ImportSync enables background catalogue refresh.
	ImportSync bool
	// ImportDelay is the pause between requests to a source site.
	ImportDelay time.Duration
	// ImportUserAgent is sent by the crawler.
	ImportUserAgent string
	// STTTimeout and AgentTimeout bound one call to each endpoint.
	STTTimeout   time.Duration
	AgentTimeout time.Duration
	// PlannerTimeout bounds one agent-planning call (FOOD_AGENT_PLANNER_TIMEOUT);
	// zero falls back to DefaultFoodPlannerTimeout in the planner client.
	PlannerTimeout time.Duration
	// ImportBrowserURL/ImportBrowserKey configure the Camofox browser
	// fallback of the recipe-from-link import (FOOD_IMPORT_BROWSER_URL,
	// FOOD_IMPORT_BROWSER_KEY): when a site refuses plain HTTP, the page is
	// opened in a real browser tab and the rendered HTML is parsed. Both
	// optional; without the URL the fetch step fails with a clear message.
	ImportBrowserURL string
	ImportBrowserKey string
	// S3 stores the photos downloaded for imported recipes (S3_ENDPOINT,
	// S3_BUCKET, S3_ACCESS_KEY, S3_SECRET_KEY, optional S3_REGION and
	// S3_USE_SSL=1). Without it the bytes stay in the database.
	S3 S3Config
	// AgentProfile is an optional Hermes gateway profile name
	// (FOOD_AGENT_PROFILE): the food agent clients then call
	// {Agent.BaseURL}/p/{profile}/v1/... with the profile-scoped API key.
	AgentProfile string
	// AgentTools selects how the voice dialog proposes changes:
	// FoodAgentToolsText (default, a ```proposal fence in plain text) or
	// FoodAgentToolsOpenAI (OpenAI client tools).
	AgentTools string
}

// VoiceEnabled reports whether both the STT and the agent endpoints are set;
// it backs features.food_voice in GET /me. A Wyoming STT needs only its
// address: the server carries its own model.
func (f FoodConfig) VoiceEnabled() bool {
	sttOK := f.STT.Configured() || (f.STTProtocol == STTProtocolWyoming && f.STT.BaseURL != "")
	return sttOK && f.Agent.Configured()
}

// OIDCConfig holds the OpenID Connect client settings used for sign in.
type OIDCConfig struct {
	Issuer       string
	ClientID     string
	ClientSecret string
	// RedirectURL is the absolute /auth/callback URL registered at the
	// provider. It is derived from PUBLIC_BASE_URL when empty.
	RedirectURL string
}

// TelegramConfig holds the Telegram transport settings.
type TelegramConfig struct {
	BotToken string
}

// MatrixConfig holds the Matrix transport settings.
type MatrixConfig struct {
	Homeserver   string
	Username     string
	Password     string
	CryptoDBPath string
	PickleKey    string
}

// Load reads the configuration from the process environment.
func Load() (Config, error) {
	return LoadFrom(os.Getenv)
}

// LoadFrom reads the configuration using getenv. It keeps tests hermetic: no
// process environment is touched.
func LoadFrom(getenv func(string) string) (Config, error) {
	cfg := Config{
		HTTPAddr:                defaultString(getenv("HTTP_ADDR"), DefaultHTTPAddr),
		PublicBaseURL:           strings.TrimRight(strings.TrimSpace(getenv("PUBLIC_BASE_URL")), "/"),
		DatabaseURL:             strings.TrimSpace(getenv("DATABASE_URL")),
		LogFormat:               defaultString(getenv("LOG_FORMAT"), LogFormatText),
		InsecureSkipVerifyHosts: splitHosts(getenv("INSECURE_SKIP_VERIFY_HOSTS_LIST")),
		OIDC: OIDCConfig{
			Issuer:       strings.TrimSpace(getenv("OIDC_ISSUER")),
			ClientID:     strings.TrimSpace(getenv("OIDC_CLIENT_ID")),
			ClientSecret: strings.TrimSpace(getenv("OIDC_CLIENT_SECRET")),
			RedirectURL:  strings.TrimSpace(getenv("OIDC_REDIRECT_URL")),
		},
		Telegram: TelegramConfig{
			BotToken: strings.TrimSpace(getenv("TELEGRAM_BOT_TOKEN")),
		},
		Matrix: MatrixConfig{
			Homeserver:   strings.TrimSpace(getenv("MATRIX_HOMESERVER")),
			Username:     strings.TrimSpace(getenv("MATRIX_USERNAME")),
			Password:     strings.TrimSpace(getenv("MATRIX_PASSWORD")),
			CryptoDBPath: defaultString(getenv("MATRIX_CRYPTO_DB"), "matrix-crypto.db"),
			PickleKey:    getenv("MATRIX_PICKLE_KEY"),
		},
		Craft: CraftConfig{
			CatalogSync: strings.TrimSpace(getenv("CRAFT_CATALOG_SYNC")) == "1",
		},
		Instagram: InstagramConfig{
			YTDLPPath: strings.TrimSpace(getenv("INSTAGRAM_YTDLP_PATH")),
		},
		LiveKit: LiveKitConfig{
			URL:       trimBaseURL(getenv("LIVEKIT_URL")),
			APIKey:    strings.TrimSpace(getenv("LIVEKIT_API_KEY")),
			APISecret: strings.TrimSpace(getenv("LIVEKIT_API_SECRET")),
			AgentName: defaultString(getenv("LIVEKIT_AGENT_NAME"), DefaultLiveKitAgentName),
		},
	}
	handlerTimeout, err := durationFromEnv(getenv, "BOT_HANDLER_TIMEOUT", DefaultBotHandlerTimeout)
	if err != nil {
		return Config{}, err
	}
	cfg.Bot = BotConfig{HandlerTimeout: handlerTimeout}

	tickInterval, err := durationFromEnv(getenv, "REMINDERS_TICK_INTERVAL", DefaultRemindersTickInterval)
	if err != nil {
		return Config{}, err
	}
	cfg.Reminders = RemindersConfig{TickInterval: tickInterval}

	food, err := foodFromEnv(getenv, cfg.PublicBaseURL)
	if err != nil {
		return Config{}, err
	}
	cfg.Food = food

	if err := cfg.Validate(); err != nil {
		return Config{}, err
	}
	return cfg, nil
}

// domainName matches a lower-case domain of at least two labels: no scheme,
// port, path or wildcard.
var domainName = regexp.MustCompile(`^([a-z0-9-]+\.)+[a-z0-9-]+$`)

// splitHosts parses a comma separated list of domains, ignoring empty entries.
func splitHosts(raw string) []string {
	var hosts []string
	for _, host := range strings.Split(raw, ",") {
		if host = strings.ToLower(strings.TrimSpace(host)); host != "" {
			hosts = append(hosts, host)
		}
	}
	return hosts
}

// FoodFromEnv reads the FOOD_* variables of the process environment, for
// entry points (like `food ingredients resolve`) that need the food
// configuration without the whole server configuration.
func FoodFromEnv() (FoodConfig, error) {
	return foodFromEnv(os.Getenv, os.Getenv("PUBLIC_BASE_URL"))
}

// foodFromEnv reads the FOOD_* variables.
func foodFromEnv(getenv func(string) string, publicBaseURL string) (FoodConfig, error) {
	f := FoodConfig{
		STT: LLMEndpoint{
			BaseURL: trimBaseURL(getenv("FOOD_STT_BASE_URL")),
			APIKey:  strings.TrimSpace(getenv("FOOD_STT_API_KEY")),
			Model:   strings.TrimSpace(getenv("FOOD_STT_MODEL")),
		},
		Agent: LLMEndpoint{
			BaseURL: trimBaseURL(getenv("FOOD_AGENT_BASE_URL")),
			APIKey:  strings.TrimSpace(getenv("FOOD_AGENT_API_KEY")),
			Model:   strings.TrimSpace(getenv("FOOD_AGENT_MODEL")),
		},
		HomeAssistantURL:         trimBaseURL(getenv("HOMEASSISTANT_URL")),
		HomeAssistantToken:       strings.TrimSpace(getenv("HOMEASSISTANT_TOKEN")),
		HomeAssistantSpaceID:     strings.TrimSpace(getenv("HOMEASSISTANT_SPACE_ID")),
		HomeAssistantTimerList:   strings.TrimSpace(getenv("HOMEASSISTANT_TIMER_LIST")),
		HomeAssistantTimerPlayer: strings.TrimSpace(getenv("HOMEASSISTANT_TIMER_PLAYER")),
		TTSBaseURL:               trimBaseURL(getenv("FOOD_TTS_BASE_URL")),
		TTSVoice:                 strings.TrimSpace(getenv("FOOD_TTS_VOICE")),
		ImportSync:               strings.TrimSpace(getenv("FOOD_IMPORT_SYNC")) == "1",
		STTProtocol:              defaultString(strings.ToLower(strings.TrimSpace(getenv("FOOD_STT_PROTOCOL"))), STTProtocolOpenAI),
		AgentTools:               defaultString(strings.ToLower(strings.TrimSpace(getenv("FOOD_AGENT_TOOLS"))), FoodAgentToolsAuto),
		AgentTimeout:             DefaultFoodAgentTimeout,
	}
	sttTimeout, err := durationFromEnv(getenv, "FOOD_STT_TIMEOUT", DefaultFoodSTTTimeout)
	if err != nil {
		return FoodConfig{}, err
	}
	if strings.TrimSpace(getenv("FOOD_STT_TIMEOUT")) != "" && sttTimeout <= 0 {
		return FoodConfig{}, fmt.Errorf("FOOD_STT_TIMEOUT must be positive, got %q", getenv("FOOD_STT_TIMEOUT"))
	}
	f.STTTimeout = sttTimeout
	plannerTimeout, err := durationFromEnv(getenv, "FOOD_AGENT_PLANNER_TIMEOUT", DefaultFoodPlannerTimeout)
	if err != nil {
		return FoodConfig{}, err
	}
	f.PlannerTimeout = plannerTimeout
	f.AgentProfile = strings.TrimSpace(getenv("FOOD_AGENT_PROFILE"))
	f.EnrichModel = defaultString(getenv("FOOD_ENRICH_MODEL"), f.Agent.Model)

	f.EnrichDailyLimit = DefaultFoodEnrichDailyLimit
	if v := strings.TrimSpace(getenv("FOOD_ENRICH_DAILY_LIMIT")); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n < 0 {
			return FoodConfig{}, fmt.Errorf("FOOD_ENRICH_DAILY_LIMIT must be a non-negative integer, got %q", v)
		}
		f.EnrichDailyLimit = n
	}

	delay, err := durationFromEnv(getenv, "FOOD_IMPORT_DELAY", DefaultFoodImportDelay)
	if err != nil {
		return FoodConfig{}, err
	}
	f.ImportDelay = delay

	agent := "CublyverseBot/1.0"
	if publicBaseURL != "" {
		agent += " (+" + publicBaseURL + ")"
	}
	f.ImportUserAgent = defaultString(getenv("FOOD_IMPORT_USER_AGENT"), agent)
	f.ImportBrowserURL = trimBaseURL(getenv("FOOD_IMPORT_BROWSER_URL"))
	f.ImportBrowserKey = strings.TrimSpace(getenv("FOOD_IMPORT_BROWSER_KEY"))
	f.S3 = S3Config{
		Endpoint:  strings.TrimSpace(getenv("S3_ENDPOINT")),
		Bucket:    strings.TrimSpace(getenv("S3_BUCKET")),
		AccessKey: strings.TrimSpace(getenv("S3_ACCESS_KEY")),
		SecretKey: strings.TrimSpace(getenv("S3_SECRET_KEY")),
		Region:    strings.TrimSpace(getenv("S3_REGION")),
		UseSSL:    strings.TrimSpace(getenv("S3_USE_SSL")) == "1",
	}
	return f, nil
}

// S3Config is the object store of recipe photos.
type S3Config struct {
	Endpoint  string
	Bucket    string
	AccessKey string
	SecretKey string
	Region    string
	UseSSL    bool
}

// trimBaseURL drops spaces and trailing slashes from an endpoint address.
func trimBaseURL(v string) string { return strings.TrimRight(strings.TrimSpace(v), "/") }

// durationFromEnv parses a duration variable, falling back to fallback when it
// is empty. An invalid value is reported by name instead of being silently
// replaced.
func durationFromEnv(getenv func(string) string, name string, fallback time.Duration) (time.Duration, error) {
	value := strings.TrimSpace(getenv(name))
	if value == "" {
		return fallback, nil
	}
	parsed, err := time.ParseDuration(value)
	if err != nil {
		return 0, fmt.Errorf("%s must be a duration like 30s or 2m: %w", name, err)
	}
	return parsed, nil
}

// Validate reports the first group of problems found in the configuration.
// Missing required variables and invalid values are reported together so a
// single start attempt lists everything that has to be fixed.
func (c Config) Validate() error {
	var missing []string
	if c.DatabaseURL == "" {
		missing = append(missing, "DATABASE_URL")
	}
	if len(missing) > 0 {
		return fmt.Errorf("missing required environment variables: %s", strings.Join(missing, ", "))
	}

	var problems []string
	switch c.LogFormat {
	case LogFormatText, LogFormatJSON:
	default:
		problems = append(problems, fmt.Sprintf("LOG_FORMAT must be %q or %q, got %q", LogFormatText, LogFormatJSON, c.LogFormat))
	}
	if strings.TrimSpace(c.HTTPAddr) == "" {
		problems = append(problems, "HTTP_ADDR must not be empty")
	}
	if c.PublicBaseURL != "" {
		u, err := url.Parse(c.PublicBaseURL)
		if err != nil || u.Scheme == "" || u.Host == "" {
			problems = append(problems, fmt.Sprintf("PUBLIC_BASE_URL must be an absolute URL, got %q", c.PublicBaseURL))
		} else if u.Scheme != "http" && u.Scheme != "https" {
			problems = append(problems, fmt.Sprintf("PUBLIC_BASE_URL must use http or https, got %q", u.Scheme))
		}
	}
	if u, err := url.Parse(c.DatabaseURL); err != nil || (u.Scheme != "postgres" && u.Scheme != "postgresql") {
		problems = append(problems, "DATABASE_URL must be a postgres:// or postgresql:// URL")
	}
	for _, host := range c.InsecureSkipVerifyHosts {
		if !domainName.MatchString(host) {
			problems = append(problems, fmt.Sprintf("INSECURE_SKIP_VERIFY_HOSTS_LIST must list domains like \"example.com\", got %q", host))
		}
	}
	if c.OIDC.Issuer != "" {
		if c.OIDC.ClientID == "" {
			problems = append(problems, "OIDC_CLIENT_ID is required when OIDC_ISSUER is set")
		}
		if c.OIDC.RedirectURL == "" && c.PublicBaseURL == "" {
			problems = append(problems, "OIDC_REDIRECT_URL or PUBLIC_BASE_URL is required when OIDC_ISSUER is set")
		}
	}
	if c.OIDC.RedirectURL != "" && !isAbsoluteHTTPURL(c.OIDC.RedirectURL) {
		problems = append(problems, fmt.Sprintf("OIDC_REDIRECT_URL must be an absolute http(s) URL, got %q", c.OIDC.RedirectURL))
	}
	if c.Matrix.Homeserver != "" {
		for name, value := range map[string]string{
			"MATRIX_USERNAME":   c.Matrix.Username,
			"MATRIX_PASSWORD":   c.Matrix.Password,
			"MATRIX_PICKLE_KEY": c.Matrix.PickleKey,
		} {
			if value == "" {
				problems = append(problems, name+" is required when MATRIX_HOMESERVER is set")
			}
		}
	}
	if c.Bot.HandlerTimeout < 0 {
		problems = append(problems, "BOT_HANDLER_TIMEOUT must be positive")
	}
	if c.Reminders.TickInterval < 0 {
		problems = append(problems, "REMINDERS_TICK_INTERVAL must be positive")
	}
	switch c.Food.STTProtocol {
	case STTProtocolOpenAI, "":
		if c.Food.STT.BaseURL != "" && !isAbsoluteHTTPURL(c.Food.STT.BaseURL) {
			problems = append(problems, "FOOD_STT_BASE_URL must be an absolute http(s) URL")
		}
	case STTProtocolWyoming:
		if c.Food.STT.BaseURL != "" && !isTCPAddress(c.Food.STT.BaseURL) {
			problems = append(problems, "FOOD_STT_BASE_URL must be a tcp://host:port address for the wyoming protocol")
		}
	default:
		problems = append(problems, fmt.Sprintf("FOOD_STT_PROTOCOL must be %q or %q, got %q", STTProtocolOpenAI, STTProtocolWyoming, c.Food.STTProtocol))
	}
	if c.Food.Agent.BaseURL != "" && !isAbsoluteHTTPURL(c.Food.Agent.BaseURL) {
		problems = append(problems, "FOOD_AGENT_BASE_URL must be an absolute http(s) URL")
	}
	if c.Food.AgentProfile != "" && !validAgentProfile(c.Food.AgentProfile) {
		problems = append(problems, "FOOD_AGENT_PROFILE must be a profile name (a-z, 0-9, -, _) when set")
	}
	switch c.Food.AgentTools {
	case FoodAgentToolsAuto, FoodAgentToolsText, FoodAgentToolsOpenAI, "":
	default:
		problems = append(problems, fmt.Sprintf("FOOD_AGENT_TOOLS must be %q, %q or %q, got %q", FoodAgentToolsAuto, FoodAgentToolsText, FoodAgentToolsOpenAI, c.Food.AgentTools))
	}
	if c.Food.ImportBrowserURL != "" && !isAbsoluteHTTPURL(c.Food.ImportBrowserURL) {
		problems = append(problems, "FOOD_IMPORT_BROWSER_URL must be an absolute http(s) URL")
	}
	if c.Food.ImportDelay != 0 && c.Food.ImportDelay < MinFoodImportDelay {
		problems = append(problems, "FOOD_IMPORT_DELAY must be at least 2s")
	}
	if c.LiveKit.URL != "" || c.LiveKit.APIKey != "" || c.LiveKit.APISecret != "" {
		if c.LiveKit.URL == "" {
			problems = append(problems, "LIVEKIT_URL is required when LiveKit is configured")
		} else if !isAbsoluteWSURL(c.LiveKit.URL) {
			problems = append(problems, "LIVEKIT_URL must be an absolute ws(s) URL")
		}
		if c.LiveKit.APIKey == "" {
			problems = append(problems, "LIVEKIT_API_KEY is required when LiveKit is configured")
		}
		if c.LiveKit.APISecret == "" {
			problems = append(problems, "LIVEKIT_API_SECRET is required when LiveKit is configured")
		}
	}
	if strings.ContainsAny(c.LiveKit.AgentName, " \t\r\n") {
		problems = append(problems, "LIVEKIT_AGENT_NAME must not contain whitespace")
	}
	// Zero means unset for programmatically built configs (the STT client
	// falls back to DefaultFoodSTTTimeout); an explicit non-positive
	// FOOD_STT_TIMEOUT is already rejected in foodFromEnv.
	if c.Food.STTTimeout < 0 {
		problems = append(problems, "FOOD_STT_TIMEOUT must be positive")
	}

	if len(problems) > 0 {
		// Sorting keeps the message deterministic for tests and humans.
		slices.Sort(problems)
		return errors.New("invalid configuration: " + strings.Join(problems, "; "))
	}
	return nil
}

// NewLogger builds the process logger from the configured format. It is the
// only logger the process uses; log/slog is the single logging API.
func (c Config) NewLogger(w io.Writer) *slog.Logger {
	opts := &slog.HandlerOptions{Level: slog.LevelInfo}
	var handler slog.Handler
	if c.LogFormat == LogFormatJSON {
		handler = slog.NewJSONHandler(w, opts)
	} else {
		handler = slog.NewTextHandler(w, opts)
	}
	return slog.New(handler)
}

// TelegramEnabled reports whether the Telegram transport has a bot token.
func (c Config) TelegramEnabled() bool { return c.Telegram.BotToken != "" }

// MatrixEnabled reports whether the Matrix transport has a homeserver.
func (c Config) MatrixEnabled() bool { return c.Matrix.Homeserver != "" }

// BotHandlerTimeoutOr returns the configured handler timeout or the default.
func (c Config) BotHandlerTimeoutOr() time.Duration {
	if c.Bot.HandlerTimeout <= 0 {
		return DefaultBotHandlerTimeout
	}
	return c.Bot.HandlerTimeout
}

// RemindersTickIntervalOr returns the configured scheduler tick or the default.
func (c Config) RemindersTickIntervalOr() time.Duration {
	if c.Reminders.TickInterval <= 0 {
		return DefaultRemindersTickInterval
	}
	return c.Reminders.TickInterval
}

func defaultString(value, fallback string) string {
	value = strings.TrimSpace(value)
	if value == "" {
		return fallback
	}
	return value
}

// isAbsoluteHTTPURL reports whether value is an absolute http(s) URL with a
// host, which is what OIDC providers require for a redirect URI.
// validAgentProfile reports whether value is a plain Hermes profile name:
// lowercase letters, digits, dash and underscore (it becomes one URL path
// segment, /p/<profile>/).
func validAgentProfile(value string) bool {
	for _, r := range value {
		switch {
		case r >= 'a' && r <= 'z', r >= '0' && r <= '9', r == '-', r == '_':
		default:
			return false
		}
	}
	return value != ""
}

func isAbsoluteHTTPURL(value string) bool {
	u, err := url.Parse(value)
	if err != nil {
		return false
	}
	return (u.Scheme == "http" || u.Scheme == "https") && u.Host != ""
}

// isTCPAddress reports whether value is a tcp://host:port address (the port
// may be omitted, the dial then uses the Wyoming default only through the
// address the operator wrote).
// isAbsoluteWSURL reports whether value is an absolute ws:// or wss:// URL
// with a host, which is what the browser LiveKit client connects to.
func isAbsoluteWSURL(value string) bool {
	u, err := url.Parse(value)
	if err != nil {
		return false
	}
	return (u.Scheme == "ws" || u.Scheme == "wss") && u.Host != ""
}

func isTCPAddress(value string) bool {
	u, err := url.Parse(value)
	if err != nil || u.Scheme != "tcp" || u.Hostname() == "" {
		return false
	}
	if p := u.Port(); p != "" {
		n, err := strconv.Atoi(p)
		return err == nil && n >= 1 && n <= 65535
	}
	return true
}
