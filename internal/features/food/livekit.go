package food

// LiveKit voice sessions (docs/food/DESIGN.md section 7): the WebApp asks the
// backend for a short-lived LiveKit access token for a unique room and joins
// it with the official LiveKit client; the browser publishes its microphone
// and plays the voice agent dispatched into the room. Minting stays a pure
// stdlib HS256 JWT operation here so no extra Go dependency is needed and the
// API secret never leaves the server.

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"
)

// LiveKitSessionTTL is how long a minted LiveKit access token stays valid.
const LiveKitSessionTTL = 10 * time.Minute

// DefaultLiveKitAgentName is dispatched into a room when no name is set.
const DefaultLiveKitAgentName = "voice"

// LiveKitConfig holds the server-side LiveKit settings. APIKey and APISecret
// sign room tokens and are never returned to the browser.
type LiveKitConfig struct {
	URL       string
	APIKey    string
	APISecret string
	AgentName string
}

// Configured reports whether a LiveKit session can be minted.
func (c LiveKitConfig) Configured() bool {
	return strings.TrimSpace(c.URL) != "" && strings.TrimSpace(c.APIKey) != "" && strings.TrimSpace(c.APISecret) != ""
}

// agentName returns the configured dispatch agent or the default.
func (c LiveKitConfig) agentName() string {
	if name := strings.TrimSpace(c.AgentName); name != "" {
		return name
	}
	return DefaultLiveKitAgentName
}

// WithLiveKit wires the LiveKit SFU settings of the voice sheet. Without a
// complete configuration every session request answers voice_disabled.
func WithLiveKit(c LiveKitConfig) Option {
	return func(s *Service) {
		c.URL = strings.TrimRight(strings.TrimSpace(c.URL), "/")
		c.APIKey = strings.TrimSpace(c.APIKey)
		c.APISecret = strings.TrimSpace(c.APISecret)
		c.AgentName = strings.TrimSpace(c.AgentName)
		s.livekit = c
	}
}

// LiveKitVoiceInput is the screen context of a new live voice session.
type LiveKitVoiceInput struct {
	// Screen is home, week, shop, catalog or cook (empty reads as home).
	Screen string
	// Week is the Monday on the screen (empty reads as the current week).
	Week string
}

// LiveKitVoiceSession is a freshly minted room token for the caller.
type LiveKitVoiceSession struct {
	URL       string
	Token     string
	Room      string
	Identity  string
	ExpiresAt time.Time
}

// LiveKitVoiceSession validates the space and screen context and mints a
// LiveKit access token for a new unique room, dispatching the configured
// voice agent with the screen context in its metadata. Foreign and wrong-app
// spaces look unknown (workspace.ErrNotFound); an unconfigured server returns
// *VoiceError with code voice_disabled.
func (s *Service) LiveKitVoiceSession(ctx context.Context, userID, workspaceID string, in LiveKitVoiceInput) (LiveKitVoiceSession, error) {
	screen := strings.TrimSpace(in.Screen)
	if screen == "" {
		screen = VoiceScreenHome
	}
	switch screen {
	case VoiceScreenHome, VoiceScreenWeek, VoiceScreenShop, VoiceScreenCook, VoiceScreenCatalog:
	default:
		return LiveKitVoiceSession{}, invalid("Неизвестный экран «%s».", in.Screen)
	}
	week := strings.TrimSpace(in.Week)
	if week != "" {
		monday, err := parsePlanDay(week)
		if err != nil {
			return LiveKitVoiceSession{}, err
		}
		if monday.Weekday() != time.Monday {
			return LiveKitVoiceSession{}, invalid("Неделя должна начинаться с понедельника.")
		}
	}
	if _, err := s.Space(ctx, userID, workspaceID); err != nil {
		return LiveKitVoiceSession{}, err
	}
	if !s.livekit.Configured() {
		return LiveKitVoiceSession{}, voiceErr(VoiceDisabled)
	}
	if week == "" {
		def, err := s.DefaultWeek(ctx, userID, workspaceID)
		if err != nil {
			return LiveKitVoiceSession{}, err
		}
		week = def
	}
	metadata, err := json.Marshal(liveKitDispatchMetadata{
		WorkspaceID: workspaceID,
		Screen:      screen,
		Week:        week,
	})
	if err != nil {
		return LiveKitVoiceSession{}, fmt.Errorf("marshal livekit metadata: %w", err)
	}
	room := "cublyverse-" + workspaceID + "-" + uuid.NewString()
	now := s.now().UTC()
	token, expiresAt, err := mintLiveKitToken(s.livekit, userID, room, string(metadata), now)
	if err != nil {
		return LiveKitVoiceSession{}, err
	}
	return LiveKitVoiceSession{
		URL:       s.livekit.URL,
		Token:     token,
		Room:      room,
		Identity:  userID,
		ExpiresAt: expiresAt,
	}, nil
}

// liveKitDispatchMetadata is the JSON metadata handed to the voice agent
// through RoomAgentDispatch.
type liveKitDispatchMetadata struct {
	WorkspaceID string `json:"workspace_id"`
	Screen      string `json:"screen"`
	Week        string `json:"week"`
}

type liveKitVideoGrant struct {
	Room           string `json:"room"`
	RoomJoin       bool   `json:"roomJoin"`
	CanPublish     bool   `json:"canPublish"`
	CanSubscribe   bool   `json:"canSubscribe"`
	CanPublishData bool   `json:"canPublishData"`
}

type liveKitRoomAgentDispatch struct {
	AgentName string `json:"agentName"`
	Metadata  string `json:"metadata,omitempty"`
}

type liveKitRoomConfiguration struct {
	Agents []liveKitRoomAgentDispatch `json:"agents"`
}

type liveKitClaims struct {
	Issuer     string                   `json:"iss"`
	Subject    string                   `json:"sub"`
	JTI        string                   `json:"jti"`
	NotBefore  int64                    `json:"nbf"`
	ExpiresAt  int64                    `json:"exp"`
	Video      liveKitVideoGrant        `json:"video"`
	RoomConfig liveKitRoomConfiguration `json:"roomConfig"`
}

type liveKitJWTHeader struct {
	Alg string `json:"alg"`
	Typ string `json:"typ"`
}

// mintLiveKitToken signs a standard LiveKit HS256 JWT. It uses encoding/json
// and crypto/hmac only, matching LiveKit's access token contract: issuer is
// the API key, subject the participant identity, and roomConfig.agents
// dispatches the voice agent into the unique room.
func mintLiveKitToken(cfg LiveKitConfig, identity, room, metadata string, now time.Time) (string, time.Time, error) {
	expiresAt := now.Add(LiveKitSessionTTL).UTC()
	claims := liveKitClaims{
		Issuer:    cfg.APIKey,
		Subject:   identity,
		JTI:       uuid.NewString(),
		NotBefore: now.UTC().Unix(),
		ExpiresAt: expiresAt.Unix(),
		Video: liveKitVideoGrant{
			Room:           room,
			RoomJoin:       true,
			CanPublish:     true,
			CanSubscribe:   true,
			CanPublishData: true,
		},
		RoomConfig: liveKitRoomConfiguration{
			Agents: []liveKitRoomAgentDispatch{{
				AgentName: cfg.agentName(),
				Metadata:  metadata,
			}},
		},
	}
	headerJSON, err := json.Marshal(liveKitJWTHeader{Alg: "HS256", Typ: "JWT"})
	if err != nil {
		return "", time.Time{}, fmt.Errorf("marshal livekit jwt header: %w", err)
	}
	claimsJSON, err := json.Marshal(claims)
	if err != nil {
		return "", time.Time{}, fmt.Errorf("marshal livekit jwt claims: %w", err)
	}
	enc := base64.RawURLEncoding
	signingInput := enc.EncodeToString(headerJSON) + "." + enc.EncodeToString(claimsJSON)
	mac := hmac.New(sha256.New, []byte(cfg.APISecret))
	_, _ = mac.Write([]byte(signingInput))
	signature := enc.EncodeToString(mac.Sum(nil))
	return signingInput + "." + signature, expiresAt, nil
}
