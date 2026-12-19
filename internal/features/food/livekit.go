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
	// Screen is home, week, shop, catalog or cook (empty reads as home); the
	// assistant route also accepts reminders, craft and profile.
	Screen string
	// Week is the Monday on the screen (empty reads as the current week).
	Week string
	// Timezone is the browser IANA zone, used by the cross-module assistant.
	Timezone string
}

// LiveKitVoiceSession is a freshly minted room token for the caller.
type LiveKitVoiceSession struct {
	URL       string
	Token     string
	Room      string
	Identity  string
	ExpiresAt time.Time
}

// LiveKitVoiceSession validates the space and screen context, opens the
// voice dialog of the room and mints a LiveKit access token that dispatches
// the configured voice agent with the dialog credentials in its metadata.
// Foreign and wrong-app spaces look unknown (workspace.ErrNotFound); an
// unconfigured server returns *VoiceError with code voice_disabled.
func (s *Service) LiveKitVoiceSession(ctx context.Context, userID, workspaceID string, in LiveKitVoiceInput) (LiveKitVoiceSession, error) {
	conv, err := s.openVoiceDialogContext(ctx, userID, workspaceID, in.Screen, in.Week, "", nil, in.Timezone)
	if err != nil {
		return LiveKitVoiceSession{}, err
	}
	return s.mintSessionForConversation(userID, conv)
}

// AssistantVoiceInput is the context of one cross-module assistant room.
type AssistantVoiceInput struct {
	// Screen selects the module: a food screen or reminders, craft, profile.
	Screen string
	// WorkspaceID is the selected workspace of the module (empty for profile).
	WorkspaceID string
	// Week is the food week context for food screens.
	Week string
	// Timezone is the browser IANA zone for interpreting dates and times.
	Timezone string
}

// AssistantLiveKitVoiceSession mints a LiveKit room for the shared assistant
// on any WebApp module. Food screens keep their food workspace and tools;
// reminders and craft validate their own workspace app; profile needs none.
func (s *Service) AssistantLiveKitVoiceSession(ctx context.Context, userID string, in AssistantVoiceInput) (LiveKitVoiceSession, error) {
	conv, err := s.openVoiceDialogContext(ctx, userID, in.WorkspaceID, in.Screen, in.Week, "", nil, in.Timezone)
	if err != nil {
		return LiveKitVoiceSession{}, err
	}
	return s.mintSessionForConversation(userID, conv)
}

func (s *Service) mintSessionForConversation(userID string, conv *voiceConversation) (LiveKitVoiceSession, error) {
	if !s.livekit.Configured() {
		s.CloseVoiceDialog(userID, conv.id)
		return LiveKitVoiceSession{}, voiceErr(VoiceDisabled)
	}
	token, err := s.registerVoiceDialogToken(conv)
	if err != nil {
		s.CloseVoiceDialog(userID, conv.id)
		return LiveKitVoiceSession{}, err
	}
	return s.mintLiveKitSession(conv, token)
}

func (s *Service) mintLiveKitSession(conv *voiceConversation, dialogToken string) (LiveKitVoiceSession, error) {
	metadata, err := json.Marshal(liveKitDispatchMetadata{
		WorkspaceID: conv.workspace,
		Screen:      conv.screen,
		Week:        conv.week,
		DialogID:    conv.id,
		DialogToken: dialogToken,
	})
	if err != nil {
		return LiveKitVoiceSession{}, fmt.Errorf("marshal livekit metadata: %w", err)
	}
	roomKey := conv.workspace
	if roomKey == "" {
		roomKey = "personal"
	}
	room := "cublyverse-" + roomKey + "-" + uuid.NewString()
	now := s.now().UTC()
	token, expiresAt, err := mintLiveKitToken(s.livekit, conv.userID, room, string(metadata), now)
	if err != nil {
		return LiveKitVoiceSession{}, err
	}
	return LiveKitVoiceSession{
		URL:       s.livekit.URL,
		Token:     token,
		Room:      room,
		Identity:  conv.userID,
		ExpiresAt: expiresAt,
	}, nil
}

// liveKitDispatchMetadata is the JSON metadata handed to the voice agent
// through RoomAgentDispatch.
type liveKitDispatchMetadata struct {
	WorkspaceID string `json:"workspace_id"`
	Screen      string `json:"screen"`
	Week        string `json:"week"`
	DialogID    string `json:"dialog_id"`
	DialogToken string `json:"dialog_token"`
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
