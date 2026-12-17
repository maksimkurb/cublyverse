package food

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"strings"
	"testing"
	"time"
)

// decodeLiveKitToken verifies the HS256 signature and returns header/claims.
func decodeLiveKitToken(t *testing.T, token, secret string) (map[string]any, map[string]any) {
	t.Helper()
	parts := strings.Split(token, ".")
	if len(parts) != 3 {
		t.Fatalf("token has %d parts, want 3", len(parts))
	}
	enc := base64.RawURLEncoding
	mac := hmac.New(sha256.New, []byte(secret))
	_, _ = mac.Write([]byte(parts[0] + "." + parts[1]))
	want := enc.EncodeToString(mac.Sum(nil))
	if !hmac.Equal([]byte(want), []byte(parts[2])) {
		t.Fatalf("token signature = %q, want %q", parts[2], want)
	}
	headerRaw, err := enc.DecodeString(parts[0])
	if err != nil {
		t.Fatalf("decode header: %v", err)
	}
	claimsRaw, err := enc.DecodeString(parts[1])
	if err != nil {
		t.Fatalf("decode claims: %v", err)
	}
	var header, claims map[string]any
	if err := json.Unmarshal(headerRaw, &header); err != nil {
		t.Fatalf("unmarshal header: %v", err)
	}
	if err := json.Unmarshal(claimsRaw, &claims); err != nil {
		t.Fatalf("unmarshal claims: %v", err)
	}
	return header, claims
}

func TestMintLiveKitToken(t *testing.T) {
	now := time.Date(2026, 12, 17, 9, 0, 0, 0, time.UTC)
	cfg := LiveKitConfig{URL: "wss://livekit.example", APIKey: "api-key", APISecret: "secret-key"}
	token, expires, err := mintLiveKitToken(cfg, "user-1", "room-1", `{"workspace_id":"ws-1","screen":"week","week":"2026-12-14"}`, now)
	if err != nil {
		t.Fatalf("mintLiveKitToken: %v", err)
	}
	if want := now.Add(LiveKitSessionTTL); !expires.Equal(want) {
		t.Errorf("expires = %v, want %v", expires, want)
	}
	header, claims := decodeLiveKitToken(t, token, cfg.APISecret)
	if header["alg"] != "HS256" || header["typ"] != "JWT" {
		t.Errorf("header = %v, want alg=HS256 typ=JWT", header)
	}
	if claims["iss"] != "api-key" || claims["sub"] != "user-1" {
		t.Errorf("iss/sub = %v/%v, want api-key/user-1", claims["iss"], claims["sub"])
	}
	if jti, _ := claims["jti"].(string); jti == "" {
		t.Error("jti is empty")
	}
	if nbf, _ := claims["nbf"].(float64); int64(nbf) != now.Unix() {
		t.Errorf("nbf = %v, want %d", claims["nbf"], now.Unix())
	}
	if exp, _ := claims["exp"].(float64); int64(exp) != now.Add(LiveKitSessionTTL).Unix() {
		t.Errorf("exp = %v, want %d", claims["exp"], now.Add(LiveKitSessionTTL).Unix())
	}
	video, _ := claims["video"].(map[string]any)
	for key, want := range map[string]any{
		"room": "room-1", "roomJoin": true, "canPublish": true, "canSubscribe": true, "canPublishData": true,
	} {
		if video[key] != want {
			t.Errorf("video.%s = %v, want %v", key, video[key], want)
		}
	}
	roomConfig, _ := claims["roomConfig"].(map[string]any)
	agents, _ := roomConfig["agents"].([]any)
	if len(agents) != 1 {
		t.Fatalf("roomConfig.agents = %v, want one dispatch", roomConfig["agents"])
	}
	agent, _ := agents[0].(map[string]any)
	if agent["agentName"] != DefaultLiveKitAgentName {
		t.Errorf("agentName = %v, want %q", agent["agentName"], DefaultLiveKitAgentName)
	}
	if agent["metadata"] != `{"workspace_id":"ws-1","screen":"week","week":"2026-12-14"}` {
		t.Errorf("agent metadata = %v", agent["metadata"])
	}

	// Custom agent names are preserved.
	cfg.AgentName = "food-voice"
	token, _, err = mintLiveKitToken(cfg, "user-1", "room-2", "", now)
	if err != nil {
		t.Fatal(err)
	}
	_, claims = decodeLiveKitToken(t, token, cfg.APISecret)
	roomConfig, _ = claims["roomConfig"].(map[string]any)
	agents, _ = roomConfig["agents"].([]any)
	agent, _ = agents[0].(map[string]any)
	if agent["agentName"] != "food-voice" {
		t.Errorf("agentName = %v, want food-voice", agent["agentName"])
	}
	if _, has := agent["metadata"]; has {
		t.Errorf("empty metadata must be omitted: %v", agent)
	}
}

func TestLiveKitConfigDefaults(t *testing.T) {
	if DefaultLiveKitAgentName != "voice" {
		t.Fatalf("DefaultLiveKitAgentName = %q, want voice", DefaultLiveKitAgentName)
	}
	if got := (LiveKitConfig{}).agentName(); got != "voice" {
		t.Errorf("empty agentName = %q, want voice", got)
	}
	if (LiveKitConfig{URL: "wss://x", APIKey: "k"}).Configured() {
		t.Error("Configured without secret must be false")
	}
	if !(LiveKitConfig{URL: "wss://x", APIKey: "k", APISecret: "s"}).Configured() {
		t.Error("Configured with all fields must be true")
	}
}
