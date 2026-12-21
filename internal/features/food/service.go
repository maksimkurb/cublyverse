// Package food is the «Покушать» mini-app: meal plan, recipe catalogue,
// pantry and shopping list shared by the members of a food space. Its design
// is docs/food/DESIGN.md.
package food

import (
	"context"
	"errors"
	"github.com/maksimkurb/cublyverse/internal/features/food/agent"
	"sync"
	"time"

	"github.com/maksimkurb/cublyverse/internal/store"
	"github.com/maksimkurb/cublyverse/internal/workspace"
)

// Notifier tells the other members of a space that its data changed. Every
// method of the service that changes data calls it after the change is
// committed (DESIGN §6). The real implementation, built on pg_notify, arrives
// with F7-1; until then NopNotifier is used.
type Notifier interface {
	// Notify reports a change of kind (for example "plan" or "shopping") in the
	// space. A failure must not undo the change, so callers only log it.
	Notify(ctx context.Context, workspaceID, kind string) error
}

// NopNotifier is a Notifier that does nothing.
type NopNotifier struct{}

// Notify implements Notifier.
func (NopNotifier) Notify(context.Context, string, string) error { return nil }

// Service is the food business logic. The HTTP API, the bot and the MCP tools
// are thin adapters over it.
type Service struct {
	st         *store.Store
	workspaces *workspace.Service
	notifier   Notifier
	delivery   Delivery
	// widgetDelivery sends and updates Telegram HTML widgets of the shopping
	// list. It is optional: without it the text share still works.
	widgetDelivery WidgetDelivery
	// widgetSync tracks the background widget pushes so tests can wait for
	// them before closing the database.
	widgetSync sync.WaitGroup

	// importAnalysisMu guards importAnalysisAt, the start times of the
	// background failure analyses of the last hour (a cap on agent calls).
	importAnalysisMu sync.Mutex
	importAnalysisAt []time.Time
	// timerPhones rings the phones of one household (timers.go), only for
	// the members of timerPhonesSpace. Nil means timers send messages only.
	timerPhones      TimerPhones
	timerPhonesSpace string
	// timerDeviceTopic is the speaker that counts timers down
	// (timers_device.go); device, guarded by deviceMu, is what it was told.
	timerDeviceTopic string
	deviceMu         sync.Mutex
	device           deviceState

	// webAppURL is the absolute WebApp root ("https://host/app/") used by the
	// «Открыть» button of proposal bot messages. Empty means no link button:
	// the message still lists the changes.
	webAppURL string
	now       func() time.Time
	names     nameRecognizer
	// voiceSTT and voiceChat serve voice requests (F9-3). Nil (or
	// unconfigured) means voice is off and every request answers
	// voice_disabled. voiceLock serialises the requests of one user; nil
	// reads as a session-level advisory lock on the hash of the user id.
	voiceSTT  voiceTranscriber
	voiceChat voiceAgent
	// voiceToolsProtocol selects the dialog tool protocol ("text" default
	// or "openai", FOOD_AGENT_TOOLS); empty reads as text.
	voiceToolsProtocol string
	// voiceModules supplies the MCP-backed tools and screen context of the
	// other WebApp modules (reminders, craft, profile). Nil leaves those
	// screens unavailable while food voice keeps working.
	voiceModules VoiceModuleAssistant
	// voiceAuto* cache the "auto" probe (useOpenAITools).
	voiceAutoMu     sync.Mutex
	voiceAutoKnown  bool
	voiceAutoOpenAI bool
	// voiceCand caches the scored candidate pool of the voice snapshot.
	voiceCandMu sync.Mutex
	voiceCand   map[string]voiceCandidatePoolEntry
	// swapBackfillInFlight deduplicates the background lazy backfill of
	// ready-made swap options triggered by week reads (swap.go).
	swapBackfillMu       sync.Mutex
	swapBackfillInFlight map[string]bool
	// livekit holds the server-side LiveKit SFU settings of the live voice
	// sheet (URL, key, secret and dispatch agent). Unconfigured keeps
	// /food/voice/livekit answering voice_disabled.
	livekit LiveKitConfig
	// dictations are the live dictation sessions of the chat composer
	// (dictation.go), guarded by dictMu.
	dictMu     sync.Mutex
	dictations map[string]*dictationSession

	// tts speaks the assistant answers (speak.go); speaking counts the
	// running syntheses per user, guarded by speakMu.
	tts      *agent.TTS
	speakMu  sync.Mutex
	speaking map[string]int
	// Voice dialog conversations (WebSocket flow): in-memory histories
	// keyed by conversation id, one open dialog per user. Guarded by
	// voiceDialogsMu; entries expire after VoiceDialogTTL of idleness.
	voiceDialogsMu sync.Mutex
	voiceDialogs   map[string]*voiceConversation
	// voiceDialogTokens maps the internal worker token of a LiveKit room to
	// its dialog id. Bound to the dialog lifetime like the map above.
	voiceDialogTokens map[string]string
	// planner is the agent client for Hermes-assisted week planning (the
	// «ИИ-планировщик» pref). Nil (or unconfigured) means generation stays
	// purely deterministic. It carries its own, longer timeout.
	planner   voiceAgent
	voiceLock func(ctx context.Context, userID string) (release func(), ok bool, err error)
	// receipts resolves receipt QR codes into line items (Russian OFD API
	// and Kazakh OFD portals). Nil answers a clear configuration error.
	receipts receiptResolver
	// markup is the LLM client for step markup (F2-7); nil means the module
	// works without markup. markupLimit is the daily cap
	// (FOOD_ENRICH_DAILY_LIMIT).
	markup       markupClient
	markupLimit  int
	markupFlight markupState
	// resolve is the LLM client of the dictionary resolver (F2-10): the same
	// enrich endpoint. resolveSync mirrors FOOD_IMPORT_SYNC: without it the
	// daily job stays idle and only `food ingredients resolve` works.
	resolve     markupClient
	resolveSync bool
	// importFetch/importBrowser/importDraft serve recipe-from-link imports
	// (import_url.go): the SSRF-safe fetcher, the optional Camofox browser
	// and the agent chat for pages without recipe markup. importAsync
	// launches the pipeline goroutine; tests turn it off and drive
	// processImportJob themselves.
	importFetch   pageFetcher
	importBrowser browserFetcher
	importDraft   markupClient
	photos        photoStore // optional S3 store of imported-recipe photos
	importAsync   bool
	// photoSign maps a stored recipe photo to the address the client shows
	// (nil reads as no proxy: entries still carry the placeholder of sources
	// without photos, and nil otherwise).
	photoSign func(string) string
}

// Option customises the service.
type Option func(*Service)

// WithNotifier replaces the default no-op notifier.
func WithNotifier(n Notifier) Option {
	return func(s *Service) {
		if n != nil {
			s.notifier = n
		}
	}
}

// WithClock replaces the wall clock; tests use it to pin "today".
func WithClock(now func() time.Time) Option {
	return func(s *Service) {
		if now != nil {
			s.now = now
		}
	}
}

// WithWebAppURL sets the absolute WebApp root for the «Открыть» button of
// proposal bot messages. Without it the message still lists the changes.
func WithWebAppURL(url string) Option {
	return func(s *Service) {
		s.webAppURL = url
	}
}

// WithPhotoSign sets the imageproxy signer the plan and alternative entries
// show their dish photos through (DisplayPhoto). Nil means no proxy: entries
// of photo-less sources still carry the placeholder, others carry no photo.
func WithPhotoSign(sign func(string) string) Option {
	return func(s *Service) {
		s.photoSign = sign
	}
}

// New returns the service. Food spaces need no template: missing settings rows
// read as defaults, so nothing is registered with workspaces.OnCreate. It
// registers the cleanup for members who leave (workspaces.OnMemberRemoved).
func New(st *store.Store, workspaces *workspace.Service, opts ...Option) *Service {
	s := &Service{st: st, workspaces: workspaces, notifier: NopNotifier{}, now: time.Now, importAsync: true}
	for _, opt := range opts {
		opt(s)
	}
	if workspaces != nil {
		workspaces.OnMemberRemoved(workspace.AppFood, removeMemberData)
	}
	return s
}

// Space returns the food space the user is a member of. A foreign space, an
// unknown id and a space of another mini-app (a warehouse) are all
// workspace.ErrNotFound, so the id of a warehouse never opens food data.
func (s *Service) Space(ctx context.Context, userID, workspaceID string) (workspace.Workspace, error) {
	return s.workspaces.RequireApp(ctx, userID, workspaceID, workspace.AppFood)
}

// ResolveSpace finds the food space a client named by id or name and returns
// its id. An empty reference works when the user has exactly one food space,
// like the warehouse ResolveSpace.
func (s *Service) ResolveSpace(ctx context.Context, userID, ref string) (string, error) {
	space, err := s.workspaces.Resolve(ctx, userID, workspace.AppFood, ref)
	var invalidSpace *workspace.ValidationError
	if errors.As(err, &invalidSpace) {
		return "", invalid("%s", invalidSpace.Message)
	}
	if err != nil {
		return "", err
	}
	return space.ID, nil
}
