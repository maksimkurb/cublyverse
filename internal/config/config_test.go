package config

import (
	"bytes"
	"log/slog"
	"strings"
	"testing"
	"time"
)

// env returns a getenv function backed by a map, so tests never touch the real
// process environment.
func env(values map[string]string) func(string) string {
	return func(name string) string { return values[name] }
}

func TestLoadFromDefaults(t *testing.T) {
	cfg, err := LoadFrom(env(map[string]string{
		"DATABASE_URL": "postgres://user:pass@localhost:5432/cublyverse?sslmode=disable",
	}))
	if err != nil {
		t.Fatalf("LoadFrom: %v", err)
	}
	if got, want := cfg.HTTPAddr, DefaultHTTPAddr; got != want {
		t.Errorf("HTTPAddr = %q, want %q", got, want)
	}
	if got, want := cfg.LogFormat, LogFormatText; got != want {
		t.Errorf("LogFormat = %q, want %q", got, want)
	}
	if got, want := cfg.Matrix.CryptoDBPath, "matrix-crypto.db"; got != want {
		t.Errorf("Matrix.CryptoDBPath = %q, want %q", got, want)
	}
	if cfg.TelegramEnabled() {
		t.Error("TelegramEnabled() = true, want false without TELEGRAM_BOT_TOKEN")
	}
	if cfg.MatrixEnabled() {
		t.Error("MatrixEnabled() = true, want false without MATRIX_HOMESERVER")
	}
	if got, want := cfg.Bot.HandlerTimeout, DefaultBotHandlerTimeout; got != want {
		t.Errorf("Bot.HandlerTimeout = %v, want %v", got, want)
	}
	if got, want := cfg.Reminders.TickInterval, DefaultRemindersTickInterval; got != want {
		t.Errorf("Reminders.TickInterval = %v, want %v", got, want)
	}
	if got, want := cfg.Food.AgentTools, FoodAgentToolsAuto; got != want {
		t.Errorf("Food.AgentTools = %q, want %q (the auto default)", got, want)
	}
}

func TestFoodAgentTools(t *testing.T) {
	for value, want := range map[string]string{
		"":       FoodAgentToolsAuto,
		"auto":   FoodAgentToolsAuto,
		"text":   FoodAgentToolsText,
		"TEXT":   FoodAgentToolsText,
		"openai": FoodAgentToolsOpenAI,
		"OpenAI": FoodAgentToolsOpenAI,
	} {
		cfg, err := LoadFrom(env(map[string]string{
			"DATABASE_URL":     "postgres://localhost/cublyverse",
			"FOOD_AGENT_TOOLS": value,
		}))
		if err != nil {
			t.Fatalf("LoadFrom(FOOD_AGENT_TOOLS=%q): %v", value, err)
		}
		if cfg.Food.AgentTools != want {
			t.Errorf("FOOD_AGENT_TOOLS=%q: AgentTools = %q, want %q", value, cfg.Food.AgentTools, want)
		}
	}
	if _, err := LoadFrom(env(map[string]string{
		"DATABASE_URL":     "postgres://localhost/cublyverse",
		"FOOD_AGENT_TOOLS": "xml",
	})); err == nil || !strings.Contains(err.Error(), `FOOD_AGENT_TOOLS must be "auto", "text" or "openai"`) {
		t.Errorf("bad FOOD_AGENT_TOOLS: err = %v, want a validation error", err)
	}
}

func TestLoadFromValues(t *testing.T) {
	cfg, err := LoadFrom(env(map[string]string{
		"HTTP_ADDR":               "127.0.0.1:9000",
		"PUBLIC_BASE_URL":         "https://cublyverse.example.com/",
		"DATABASE_URL":            "postgresql://cublyverse@db:5432/cublyverse",
		"LOG_FORMAT":              "json",
		"OIDC_ISSUER":             "https://id.example.com",
		"OIDC_CLIENT_ID":          "cublyverse",
		"OIDC_CLIENT_SECRET":      "secret",
		"OIDC_REDIRECT_URL":       "https://cublyverse.example.com/auth/callback",
		"TELEGRAM_BOT_TOKEN":      "123:abc",
		"MATRIX_HOMESERVER":       "https://matrix.example.com",
		"MATRIX_USERNAME":         "cubly",
		"MATRIX_PASSWORD":         "pass",
		"MATRIX_PICKLE_KEY":       "pickle",
		"MATRIX_CRYPTO_DB":        "/tmp/crypto.db",
		"BOT_HANDLER_TIMEOUT":     "45s",
		"REMINDERS_TICK_INTERVAL": "5s",
	}))
	if err != nil {
		t.Fatalf("LoadFrom: %v", err)
	}
	if got, want := cfg.HTTPAddr, "127.0.0.1:9000"; got != want {
		t.Errorf("HTTPAddr = %q, want %q", got, want)
	}
	if got, want := cfg.PublicBaseURL, "https://cublyverse.example.com"; got != want {
		t.Errorf("PublicBaseURL = %q, want %q (trailing slash must be trimmed)", got, want)
	}
	if got, want := cfg.LogFormat, LogFormatJSON; got != want {
		t.Errorf("LogFormat = %q, want %q", got, want)
	}
	if got, want := cfg.OIDC.ClientID, "cublyverse"; got != want {
		t.Errorf("OIDC.ClientID = %q, want %q", got, want)
	}
	if got, want := cfg.OIDC.RedirectURL, "https://cublyverse.example.com/auth/callback"; got != want {
		t.Errorf("OIDC.RedirectURL = %q, want %q", got, want)
	}
	if !cfg.TelegramEnabled() {
		t.Error("TelegramEnabled() = false, want true")
	}
	if !cfg.MatrixEnabled() {
		t.Error("MatrixEnabled() = false, want true")
	}
	if got, want := cfg.Bot.HandlerTimeout, 45*time.Second; got != want {
		t.Errorf("Bot.HandlerTimeout = %v, want %v", got, want)
	}
	if got, want := cfg.Reminders.TickInterval, 5*time.Second; got != want {
		t.Errorf("Reminders.TickInterval = %v, want %v", got, want)
	}
}

func TestCraftCatalogSyncFlag(t *testing.T) {
	tests := map[string]bool{
		"":     false,
		"0":    false,
		"true": false,
		"1":    true,
		" 1 ":  true,
	}
	for value, want := range tests {
		cfg, err := LoadFrom(env(map[string]string{
			"DATABASE_URL":       "postgres://localhost/cublyverse",
			"CRAFT_CATALOG_SYNC": value,
		}))
		if err != nil {
			t.Fatalf("LoadFrom(%q): %v", value, err)
		}
		if got := cfg.Craft.CatalogSync; got != want {
			t.Errorf("CRAFT_CATALOG_SYNC=%q: CatalogSync = %v, want %v", value, got, want)
		}
	}
}

func TestLoadFromErrors(t *testing.T) {
	tests := []struct {
		name    string
		values  map[string]string
		wantErr []string
	}{
		{
			name:    "missing database url",
			values:  map[string]string{},
			wantErr: []string{"missing required environment variables", "DATABASE_URL"},
		},
		{
			name: "unknown log format",
			values: map[string]string{
				"DATABASE_URL": "postgres://localhost/cublyverse",
				"LOG_FORMAT":   "xml",
			},
			wantErr: []string{"invalid configuration", `LOG_FORMAT must be "text" or "json"`, "xml"},
		},
		{
			name: "database url with wrong scheme",
			values: map[string]string{
				"DATABASE_URL": "mysql://localhost/cublyverse",
			},
			wantErr: []string{"DATABASE_URL must be a postgres:// or postgresql:// URL"},
		},
		{
			name: "relative public base url",
			values: map[string]string{
				"DATABASE_URL":    "postgres://localhost/cublyverse",
				"PUBLIC_BASE_URL": "/app/",
			},
			wantErr: []string{"PUBLIC_BASE_URL must be an absolute URL"},
		},
		{
			name: "matrix homeserver without credentials",
			values: map[string]string{
				"DATABASE_URL":      "postgres://localhost/cublyverse",
				"MATRIX_HOMESERVER": "https://matrix.example.com",
			},
			wantErr: []string{
				"invalid configuration",
				"MATRIX_PASSWORD is required when MATRIX_HOMESERVER is set",
				"MATRIX_PICKLE_KEY is required when MATRIX_HOMESERVER is set",
				"MATRIX_USERNAME is required when MATRIX_HOMESERVER is set",
			},
		},
		{
			name: "oidc issuer without client id",
			values: map[string]string{
				"DATABASE_URL":    "postgres://localhost/cublyverse",
				"PUBLIC_BASE_URL": "https://cublyverse.example.com",
				"OIDC_ISSUER":     "https://id.example.com",
			},
			wantErr: []string{"OIDC_CLIENT_ID is required when OIDC_ISSUER is set"},
		},
		{
			name: "oidc issuer without any callback base",
			values: map[string]string{
				"DATABASE_URL":   "postgres://localhost/cublyverse",
				"OIDC_ISSUER":    "https://id.example.com",
				"OIDC_CLIENT_ID": "cublyverse",
			},
			wantErr: []string{"OIDC_REDIRECT_URL or PUBLIC_BASE_URL is required when OIDC_ISSUER is set"},
		},
		{
			name: "invalid bot handler timeout",
			values: map[string]string{
				"DATABASE_URL":        "postgres://localhost/cublyverse",
				"BOT_HANDLER_TIMEOUT": "soon",
			},
			wantErr: []string{"BOT_HANDLER_TIMEOUT must be a duration"},
		},
		{
			name: "invalid reminders tick interval",
			values: map[string]string{
				"DATABASE_URL":            "postgres://localhost/cublyverse",
				"REMINDERS_TICK_INTERVAL": "often",
			},
			wantErr: []string{"REMINDERS_TICK_INTERVAL must be a duration"},
		},
		{
			name: "relative oidc redirect url",
			values: map[string]string{
				"DATABASE_URL":      "postgres://localhost/cublyverse",
				"PUBLIC_BASE_URL":   "https://cublyverse.example.com",
				"OIDC_ISSUER":       "https://id.example.com",
				"OIDC_CLIENT_ID":    "cublyverse",
				"OIDC_REDIRECT_URL": "/auth/callback",
			},
			wantErr: []string{"OIDC_REDIRECT_URL must be an absolute http(s) URL"},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := LoadFrom(env(tt.values))
			if err == nil {
				t.Fatal("LoadFrom returned no error")
			}
			for _, want := range tt.wantErr {
				if !strings.Contains(err.Error(), want) {
					t.Errorf("error %q does not contain %q", err, want)
				}
			}
		})
	}
}

func TestNewLoggerFormats(t *testing.T) {
	tests := []struct {
		format  string
		wantSub string
	}{
		{format: LogFormatText, wantSub: "msg=hello"},
		{format: LogFormatJSON, wantSub: `"msg":"hello"`},
	}

	for _, tt := range tests {
		t.Run(tt.format, func(t *testing.T) {
			var buf bytes.Buffer
			logger := Config{LogFormat: tt.format}.NewLogger(&buf)
			logger.Info("hello", slog.String("key", "value"))
			if !strings.Contains(buf.String(), tt.wantSub) {
				t.Errorf("log output %q does not contain %q", buf.String(), tt.wantSub)
			}
		})
	}
}

func TestFoodConfig(t *testing.T) {
	base := map[string]string{"DATABASE_URL": "postgres://u:p@localhost/db", "PUBLIC_BASE_URL": "https://cv.example"}
	with := func(extra map[string]string) func(string) string {
		m := map[string]string{}
		for k, v := range base {
			m[k] = v
		}
		for k, v := range extra {
			m[k] = v
		}
		return env(m)
	}

	cfg, err := LoadFrom(with(nil))
	if err != nil {
		t.Fatal(err)
	}
	f := cfg.Food
	if f.VoiceEnabled() || f.EnrichDailyLimit != 500 || f.ImportDelay != 2500*time.Millisecond || f.ImportSync ||
		f.ImportUserAgent != "CublyverseBot/1.0 (+https://cv.example)" || f.STTTimeout != 120*time.Second || f.AgentTimeout != 25*time.Second {
		t.Errorf("defaults = %+v", f)
	}

	cfg, err = LoadFrom(with(map[string]string{
		"FOOD_STT_BASE_URL": "http://stt:8000/", "FOOD_STT_MODEL": "w",
		"FOOD_AGENT_BASE_URL": "http://hermes:9", "FOOD_AGENT_MODEL": "h", "FOOD_AGENT_API_KEY": "k",
		"FOOD_ENRICH_DAILY_LIMIT": "7", "FOOD_IMPORT_SYNC": "1", "FOOD_IMPORT_DELAY": "3s", "FOOD_AGENT_PROFILE": "food", "FOOD_STT_TIMEOUT": "45s",
	}))
	if err != nil {
		t.Fatal(err)
	}
	f = cfg.Food
	if !f.VoiceEnabled() || f.STT.BaseURL != "http://stt:8000" || f.EnrichModel != "h" || f.EnrichDailyLimit != 7 || !f.ImportSync || f.ImportDelay != 3*time.Second || f.AgentProfile != "food" || f.STTTimeout != 45*time.Second {
		t.Errorf("values = %+v", f)
	}

	cfg, _ = LoadFrom(with(map[string]string{"FOOD_STT_BASE_URL": "http://stt", "FOOD_STT_MODEL": "w", "FOOD_AGENT_BASE_URL": "http://a"}))
	if cfg.Food.VoiceEnabled() {
		t.Error("voice enabled without agent model")
	}

	// Wyoming STT: tcp address, no model needed for voice to be enabled.
	cfg, err = LoadFrom(with(map[string]string{
		"FOOD_STT_PROTOCOL": "wyoming", "FOOD_STT_BASE_URL": "tcp://stt:10300",
		"FOOD_AGENT_BASE_URL": "http://hermes:9", "FOOD_AGENT_MODEL": "h",
	}))
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Food.STTProtocol != STTProtocolWyoming || !cfg.Food.VoiceEnabled() {
		t.Errorf("wyoming voice = protocol %q enabled %v, want wyoming/true", cfg.Food.STTProtocol, cfg.Food.VoiceEnabled())
	}
	for name, extra := range map[string]map[string]string{
		"wyoming http url": {"FOOD_STT_PROTOCOL": "wyoming", "FOOD_STT_BASE_URL": "http://stt:10300"},
		"wyoming bad port": {"FOOD_STT_PROTOCOL": "wyoming", "FOOD_STT_BASE_URL": "tcp://stt:nope"},
		"bad protocol":     {"FOOD_STT_PROTOCOL": "grpc", "FOOD_STT_BASE_URL": "http://stt"},
	} {
		if _, err := LoadFrom(with(extra)); err == nil {
			t.Errorf("%s: want error", name)
		}
	}

	for name, extra := range map[string]map[string]string{
		"delay":         {"FOOD_IMPORT_DELAY": "1s"},
		"limit":         {"FOOD_ENRICH_DAILY_LIMIT": "x"},
		"urlbad":        {"FOOD_AGENT_BASE_URL": "not-a-url"},
		"badprofile":    {"FOOD_AGENT_PROFILE": "bad/profile"},
		"stttimeout":    {"FOOD_STT_TIMEOUT": "soon"},
		"stttimeout0":   {"FOOD_STT_TIMEOUT": "0s"},
		"stttimeoutneg": {"FOOD_STT_TIMEOUT": "-1s"},
		"agenttools":    {"FOOD_AGENT_TOOLS": "xml"},
	} {
		if _, err := LoadFrom(with(extra)); err == nil {
			t.Errorf("%s: want error", name)
		}
	}
}

func TestLiveKitConfig(t *testing.T) {
	base := map[string]string{"DATABASE_URL": "postgres://u:p@localhost/db"}
	with := func(extra map[string]string) func(string) string {
		m := map[string]string{}
		for k, v := range base {
			m[k] = v
		}
		for k, v := range extra {
			m[k] = v
		}
		return env(m)
	}

	cfg, err := LoadFrom(with(nil))
	if err != nil {
		t.Fatal(err)
	}
	if cfg.LiveKit.Configured() {
		t.Error("LiveKit configured by default")
	}
	if got, want := cfg.LiveKit.AgentName, DefaultLiveKitAgentName; got != want {
		t.Errorf("LiveKit.AgentName = %q, want %q", got, want)
	}

	cfg, err = LoadFrom(with(map[string]string{
		"LIVEKIT_URL":        "wss://livekit.cubly.ru/",
		"LIVEKIT_API_KEY":    "api-key",
		"LIVEKIT_API_SECRET": "super-secret",
		"LIVEKIT_AGENT_NAME": "voice",
	}))
	if err != nil {
		t.Fatal(err)
	}
	if !cfg.LiveKit.Configured() || cfg.LiveKit.URL != "wss://livekit.cubly.ru" || cfg.LiveKit.AgentName != "voice" {
		t.Errorf("LiveKit = %+v", cfg.LiveKit)
	}
	if cfg.LiveKit.AgentNameOrDefault() != "voice" {
		t.Errorf("AgentNameOrDefault = %q", cfg.LiveKit.AgentNameOrDefault())
	}

	// Empty agent name falls back to "voice" and ws:// works for local dev.
	cfg, err = LoadFrom(with(map[string]string{
		"LIVEKIT_URL": "ws://localhost:7880", "LIVEKIT_API_KEY": "k", "LIVEKIT_API_SECRET": "s",
		"LIVEKIT_AGENT_NAME": "  ",
	}))
	if err != nil {
		t.Fatal(err)
	}
	if cfg.LiveKit.AgentNameOrDefault() != DefaultLiveKitAgentName || !cfg.LiveKit.Configured() {
		t.Errorf("LiveKit = %+v", cfg.LiveKit)
	}

	// Programmatic config without an agent name still dispatches the default.
	if got := (LiveKitConfig{URL: "wss://x", APIKey: "k", APISecret: "s"}).AgentNameOrDefault(); got != DefaultLiveKitAgentName {
		t.Errorf("AgentNameOrDefault(empty) = %q, want %q", got, DefaultLiveKitAgentName)
	}

	for name, extra := range map[string]map[string]string{
		"url only":         {"LIVEKIT_URL": "wss://livekit.example"},
		"key only":         {"LIVEKIT_API_KEY": "k"},
		"secret only":      {"LIVEKIT_API_SECRET": "s"},
		"url and key":      {"LIVEKIT_URL": "wss://livekit.example", "LIVEKIT_API_KEY": "k"},
		"http url":         {"LIVEKIT_URL": "https://livekit.example", "LIVEKIT_API_KEY": "k", "LIVEKIT_API_SECRET": "s"},
		"relative url":     {"LIVEKIT_URL": "/livekit", "LIVEKIT_API_KEY": "k", "LIVEKIT_API_SECRET": "s"},
		"agent whitespace": {"LIVEKIT_URL": "wss://livekit.example", "LIVEKIT_API_KEY": "k", "LIVEKIT_API_SECRET": "s", "LIVEKIT_AGENT_NAME": "two words"},
	} {
		_, err := LoadFrom(with(extra))
		if err == nil {
			t.Errorf("%s: want validation error", name)
			continue
		}
		// Secrets must never be echoed in a configuration error.
		if strings.Contains(err.Error(), "super-secret") || strings.Contains(err.Error(), `"s"`) {
			t.Errorf("%s: error leaks a secret: %v", name, err)
		}
	}
}

func TestInstagramConfig(t *testing.T) {
	for value, want := range map[string]string{"": "", " /opt/yt-dlp/yt-dlp_linux ": "/opt/yt-dlp/yt-dlp_linux"} {
		cfg, err := LoadFrom(func(name string) string {
			switch name {
			case "DATABASE_URL":
				return "postgres://localhost/db"
			case "INSTAGRAM_YTDLP_PATH":
				return value
			}
			return ""
		})
		if err != nil || cfg.Instagram.YTDLPPath != want {
			t.Fatalf("path = %q, %v; want %q", cfg.Instagram.YTDLPPath, err, want)
		}
	}
}

func TestInsecureSkipVerifyHosts(t *testing.T) {
	load := func(value string) (Config, error) {
		return LoadFrom(env(map[string]string{
			"DATABASE_URL": "postgres://u:p@localhost/db", "INSECURE_SKIP_VERIFY_HOSTS_LIST": value,
		}))
	}
	for value, want := range map[string]string{
		"": "", "povarenok.ru": "povarenok.ru", " Povarenok.ru, ,example.com,": "povarenok.ru|example.com",
	} {
		cfg, err := load(value)
		if err != nil {
			t.Fatalf("%q: %v", value, err)
		}
		if got := strings.Join(cfg.InsecureSkipVerifyHosts, "|"); got != want {
			t.Errorf("%q = %q, want %q", value, got, want)
		}
	}
	for _, value := range []string{"https://povarenok.ru", "*.povarenok.ru", "povarenok.ru:443", "ru", "*"} {
		if _, err := load(value); err == nil {
			t.Errorf("%q: want an error", value)
		}
	}
}
