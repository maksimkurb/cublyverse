package food_test

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/maksimkurb/cublyverse/internal/features/food"
	"github.com/maksimkurb/cublyverse/internal/features/food/agent"
	"github.com/maksimkurb/cublyverse/internal/workspace"
)

// decodeSessionToken verifies an HS256 LiveKit token from the outside.
func decodeSessionToken(t *testing.T, token, secret string) (map[string]any, map[string]any) {
	t.Helper()
	parts := strings.Split(token, ".")
	if len(parts) != 3 {
		t.Fatalf("token has %d parts, want 3", len(parts))
	}
	enc := base64.RawURLEncoding
	mac := hmac.New(sha256.New, []byte(secret))
	_, _ = mac.Write([]byte(parts[0] + "." + parts[1]))
	if want := enc.EncodeToString(mac.Sum(nil)); !hmac.Equal([]byte(want), []byte(parts[2])) {
		t.Fatalf("signature mismatch: got %q want %q", parts[2], want)
	}
	rawHeader, err := enc.DecodeString(parts[0])
	if err != nil {
		t.Fatal(err)
	}
	rawClaims, err := enc.DecodeString(parts[1])
	if err != nil {
		t.Fatal(err)
	}
	var header, claims map[string]any
	if err := json.Unmarshal(rawHeader, &header); err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(rawClaims, &claims); err != nil {
		t.Fatal(err)
	}
	return header, claims
}

func TestLiveKitVoiceSession(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	fixed := time.Date(2026, 12, 17, 9, 30, 0, 0, time.UTC)
	cfg := food.LiveKitConfig{URL: "wss://livekit.example/", APIKey: "api-key", APISecret: "super-secret-value", AgentName: "voice"}
	svc := food.New(e.st, e.workspaces,
		food.WithVoice(&utteranceSTT{}, &dialogFakeChat{rounds: [][]agent.StreamDelta{{{Content: "Хорошо."}}}}),
		food.WithLiveKit(cfg),
		food.WithClock(func() time.Time { return fixed }),
	)
	owner := e.user(t, "owner")
	stranger := e.user(t, "stranger")
	space, err := e.workspaces.Create(ctx, owner, workspace.AppFood, "Семья")
	if err != nil {
		t.Fatal(err)
	}
	warehouse, err := e.workspaces.Create(ctx, owner, workspace.AppWarehouse, "Склад")
	if err != nil {
		t.Fatal(err)
	}

	session, err := svc.LiveKitVoiceSession(ctx, owner, space.ID, food.LiveKitVoiceInput{Screen: "week"})
	if err != nil {
		t.Fatalf("LiveKitVoiceSession: %v", err)
	}
	if session.URL != "wss://livekit.example" {
		t.Errorf("URL = %q, want trimmed URL", session.URL)
	}
	if !strings.HasPrefix(session.Room, "cublyverse-"+space.ID+"-") {
		t.Errorf("Room = %q, want cublyverse-<workspace>-<uuid>", session.Room)
	}
	if session.Identity != owner {
		t.Errorf("Identity = %q, want %q", session.Identity, owner)
	}
	if want := fixed.Add(food.LiveKitSessionTTL); !session.ExpiresAt.Equal(want) {
		t.Errorf("ExpiresAt = %v, want %v", session.ExpiresAt, want)
	}
	if strings.Contains(session.Token, cfg.APISecret) {
		t.Fatal("token must not embed the API secret")
	}

	// Verify signature and claims independently.
	parts := strings.Split(session.Token, ".")
	if len(parts) != 3 {
		t.Fatalf("token parts = %d, want 3", len(parts))
	}
	header, claims := decodeSessionToken(t, session.Token, cfg.APISecret)
	if header["alg"] != "HS256" {
		t.Errorf("header = %v, want HS256", header)
	}
	if claims["iss"] != cfg.APIKey || claims["sub"] != owner {
		t.Errorf("iss/sub = %v/%v, want %q/%q", claims["iss"], claims["sub"], cfg.APIKey, owner)
	}
	video, _ := claims["video"].(map[string]any)
	if video["room"] != session.Room || video["roomJoin"] != true || video["canPublish"] != true ||
		video["canSubscribe"] != true || video["canPublishData"] != true {
		t.Errorf("video grant = %v", video)
	}
	roomConfig, _ := claims["roomConfig"].(map[string]any)
	agents, _ := roomConfig["agents"].([]any)
	if len(agents) != 1 {
		t.Fatalf("agents = %v, want one", roomConfig["agents"])
	}
	agent, _ := agents[0].(map[string]any)
	if agent["agentName"] != "voice" {
		t.Errorf("agentName = %v, want voice", agent["agentName"])
	}
	var meta struct {
		WorkspaceID string `json:"workspace_id"`
		Screen      string `json:"screen"`
		Week        string `json:"week"`
		DialogID    string `json:"dialog_id"`
		DialogToken string `json:"dialog_token"`
	}
	if err := json.Unmarshal([]byte(agent["metadata"].(string)), &meta); err != nil {
		t.Fatalf("metadata is not JSON: %v", err)
	}
	if meta.WorkspaceID != space.ID || meta.Screen != "week" || meta.Week != "2026-12-14" {
		t.Errorf("metadata = %+v, want workspace/screen/default week", meta)
	}
	if meta.DialogID == "" || meta.DialogToken == "" {
		t.Fatalf("metadata = %+v, want dialog credentials", meta)
	}
	dialog, ok := svc.VoiceDialogByToken(meta.DialogToken)
	if !ok || dialog.ID != meta.DialogID || dialog.UserID != owner || dialog.WorkspaceID != space.ID {
		t.Errorf("VoiceDialogByToken = %+v, %v; want dialog %s", dialog, ok, meta.DialogID)
	}

	// A second open gets a fresh room.
	second, err := svc.LiveKitVoiceSession(ctx, owner, space.ID, food.LiveKitVoiceInput{Screen: "shop", Week: "2026-12-21"})
	if err != nil {
		t.Fatal(err)
	}
	if second.Room == session.Room {
		t.Errorf("room reused: %q", second.Room)
	}

	// Foreign/wrong-app spaces look unknown; invalid context is a ValidationError.
	if _, err := svc.LiveKitVoiceSession(ctx, stranger, space.ID, food.LiveKitVoiceInput{}); !errors.Is(err, workspace.ErrNotFound) {
		t.Errorf("foreign space error = %v, want ErrNotFound", err)
	}
	if _, err := svc.LiveKitVoiceSession(ctx, owner, warehouse.ID, food.LiveKitVoiceInput{}); !errors.Is(err, workspace.ErrNotFound) {
		t.Errorf("warehouse space error = %v, want ErrNotFound", err)
	}
	for name, in := range map[string]food.LiveKitVoiceInput{
		"bad screen": {Screen: "settings"},
		"bad week":   {Week: "17.12.2026"},
		"not monday": {Week: "2026-12-15"},
	} {
		_, err := svc.LiveKitVoiceSession(ctx, owner, space.ID, in)
		var invalid *food.ValidationError
		if !errors.As(err, &invalid) {
			t.Errorf("%s: err = %v, want ValidationError", name, err)
		}
	}

	// Unconfigured LiveKit answers voice_disabled.
	_, err = e.food.LiveKitVoiceSession(ctx, owner, space.ID, food.LiveKitVoiceInput{})
	var voiceErr *food.VoiceError
	if !errors.As(err, &voiceErr) || voiceErr.Code != food.VoiceDisabled {
		t.Errorf("unconfigured error = %v, want voice_disabled", err)
	}
}
