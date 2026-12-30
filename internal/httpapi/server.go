// Package httpapi implements the HTTP edge of the service: the generated
// OpenAPI server, the uniform error format, shared middleware, the health
// probes, the API documentation and the WebApp files.
//
// Handlers stay thin: business logic belongs to the feature services, which
// these handlers call.
package httpapi

import (
	"context"
	"github.com/maksimkurb/cublyverse/internal/features/food/agent"
	"log/slog"
	"net/http"
	"strconv"
	"strings"

	"github.com/maksimkurb/cublyverse/internal/auth"
	"github.com/maksimkurb/cublyverse/internal/features/craft"
	"github.com/maksimkurb/cublyverse/internal/features/food"
	"github.com/maksimkurb/cublyverse/internal/features/health"
	"github.com/maksimkurb/cublyverse/internal/features/reminders"
	"github.com/maksimkurb/cublyverse/internal/features/todo"
	"github.com/maksimkurb/cublyverse/internal/httpapi/gen"
	"github.com/maksimkurb/cublyverse/internal/imageproxy"
	"github.com/maksimkurb/cublyverse/internal/oauthserver"
	"github.com/maksimkurb/cublyverse/internal/workspace"
)

const (
	// apiBaseURL is the prefix of every operation declared in api/openapi.yaml.
	apiBaseURL = "/api/v1"
	// redirectTarget is where the site root sends the browser.
	redirectTarget = "/app/"
)

// Stable error codes used by the API. They are part of the contract and must
// not change; the human readable message may.
const (
	codeBadRequest      = "bad_request"
	codeNotFound        = "not_found"
	codeInternal        = "internal"
	codeUnauthorized    = "unauthorized"
	codeForbidden       = "forbidden"
	codeConflict        = "conflict"
	codeInvalidInitData = "invalid_init_data"
	codeUnavailable     = "unavailable"
	codeRateLimited     = "rate_limited"
)

// AuthService is the identity service the API depends on. It is an interface so
// the tests can substitute it, while the real implementation is *auth.Service.
type AuthService interface {
	// ResolveSession authenticates a request through the Bearer header or the
	// session cookie.
	ResolveSession(ctx context.Context, r *http.Request) (auth.Session, bool)
	// Profile returns the user and their messenger bindings.
	Profile(ctx context.Context, principalID string) (auth.Profile, error)
	// UpdateSettings stores the delivery mode and the hidden sections.
	UpdateSettings(ctx context.Context, principalID string, settings auth.Settings) (auth.Profile, error)
	// RevokeSession invalidates the session of the current request.
	RevokeSession(ctx context.Context, sessionID string) error
	// AuthenticateTelegram exchanges Mini App initData for a session.
	AuthenticateTelegram(ctx context.Context, initData string) (auth.TelegramAuthResult, error)
	// ClearedSessionCookie serialises an expired session cookie.
	ClearedSessionCookie() string
	// ListAPITokens returns every personal access token of a user.
	ListAPITokens(ctx context.Context, principalID string) ([]auth.APIToken, error)
	// CreateAPIToken issues a token and returns its only plaintext copy.
	CreateAPIToken(ctx context.Context, principalID, name string, scopes []string, expiresInDays *int) (auth.APIToken, string, error)
	// RevokeAPIToken invalidates a token of the user.
	RevokeAPIToken(ctx context.Context, principalID, id string) error
}

// ConnectionService lists and revokes OAuth authorizations of a user. The real
// implementation is *oauthserver.Service.
type ConnectionService interface {
	// Grants lists the live authorizations of a user.
	Grants(ctx context.Context, userID string) ([]oauthserver.Grant, error)
	// RevokeGrant revokes one; false means unknown or foreign.
	RevokeGrant(ctx context.Context, userID, grantID string) (bool, error)
}

// WorkspaceService is the workspace business logic. The real implementation is
// *workspace.Service.
type WorkspaceService interface {
	// Create makes a space of a mini-app owned by the user.
	Create(ctx context.Context, userID, app, name string) (workspace.Workspace, error)
	// CreateFromTemplate is Create with the chosen starting content.
	CreateFromTemplate(ctx context.Context, userID, app, name, template string) (workspace.Workspace, error)
	// List returns the spaces of the user, of one mini-app or of all of them
	// when app is empty.
	List(ctx context.Context, userID, app string) ([]workspace.Workspace, error)
	// Rename changes the name of a workspace.
	Rename(ctx context.Context, userID, workspaceID, name string) (workspace.Workspace, error)
	// Delete removes a workspace with everything in it.
	Delete(ctx context.Context, userID, workspaceID string) error
	// Members lists the members of a workspace.
	Members(ctx context.Context, userID, workspaceID string) ([]workspace.Member, error)
	// Candidates lists users who can still be added.
	Candidates(ctx context.Context, userID, workspaceID, query string) ([]workspace.Candidate, error)
	// AddMember adds an existing user; a repeated add is a no-op.
	AddMember(ctx context.Context, userID, workspaceID, newUserID string) error
	// RemoveMember removes one; the last member cannot be removed.
	RemoveMember(ctx context.Context, userID, workspaceID, memberID string) error
}

// FoodService is the «Покушать» business logic. The real implementation is
// *food.Service; operations are added by the stories that need them.
type FoodService interface {
	Timers(ctx context.Context, userID, workspaceID string) ([]food.Timer, error)
	StartTimer(ctx context.Context, userID, workspaceID, label string, seconds int) (food.Timer, error)
	CancelTimer(ctx context.Context, userID, workspaceID, timerID string) error
	TimerPhoneSettings(ctx context.Context, userID, workspaceID string) (food.TimerPhoneSettings, error)
	SetTimerPhone(ctx context.Context, userID, workspaceID, service, platform string) error
	SetTimerSpeakers(ctx context.Context, userID, workspaceID string, entityIDs []string) error
	TestTimerPhone(ctx context.Context, userID, workspaceID string) error
	// Space returns the food space of the user, or workspace.ErrNotFound for
	// a foreign space or a space of another mini-app.
	Space(ctx context.Context, userID, workspaceID string) (workspace.Workspace, error)
	// Prefs and UpdatePrefs read and change the shared settings; MemberDiets
	// lists what every member does not eat (never notes or notify).
	Prefs(ctx context.Context, userID, workspaceID string) (food.Prefs, error)
	UpdatePrefs(ctx context.Context, userID, workspaceID string, patch food.PrefsPatch) (food.Prefs, error)
	MemberDiets(ctx context.Context, userID, workspaceID string) ([]food.MemberDiet, error)
	// MemberPrefs, UpdateMemberPrefs and DeleteNote act only on the caller's
	// own personal settings.
	MemberPrefs(ctx context.Context, userID, workspaceID string) (food.MemberPrefs, error)
	UpdateMemberPrefs(ctx context.Context, userID, workspaceID string, patch food.MemberPrefsPatch) (food.MemberPrefs, error)
	DeleteNote(ctx context.Context, userID, workspaceID, noteID string) error
	// Ingredient dictionary lookup for the settings pickers (F8-6).
	SearchIngredients(ctx context.Context, userID, workspaceID, query string, limit int) ([]food.IngredientRef, error)
	// The "at home" rows (F6-1).
	ListPantry(ctx context.Context, userID, workspaceID string) ([]food.PantryItem, error)
	AddPantryItem(ctx context.Context, userID, workspaceID string, in food.PantryInput) (food.PantryItem, error)
	UpdatePantryItem(ctx context.Context, userID, workspaceID, itemID string, up food.PantryUpdate) (food.PantryItem, error)
	AdjustPantry(ctx context.Context, userID, workspaceID, itemID, opID string, delta float64) (food.PantryItem, error)
	DeletePantryItem(ctx context.Context, userID, workspaceID, itemID string) error
	UndoPantryBatch(ctx context.Context, userID, workspaceID, batchID string) (food.PantryUndoResult, error)
	// Search and card (F3-1).
	SearchRecipes(ctx context.Context, userID, workspaceID string, filter food.SearchFilter) (food.RecipeList, error)
	RecipeCard(ctx context.Context, userID, workspaceID, recipeID string, servings *int) (food.RecipeCard, error)
	// Own recipes of the space (F3-2).
	CreateOwnRecipe(ctx context.Context, userID, workspaceID string, in food.OwnRecipeInput) (food.RecipeCard, error)
	UpdateOwnRecipe(ctx context.Context, userID, workspaceID, recipeID string, in food.OwnRecipePatch) (food.RecipeCard, error)
	DeleteOwnRecipe(ctx context.Context, userID, workspaceID, recipeID string) error
	// Recipe from a link (URL import).
	ImportRecipeURL(ctx context.Context, userID, workspaceID, rawURL string) (food.RecipeImport, error)
	GetRecipeImport(ctx context.Context, userID, workspaceID, jobID string) (food.RecipeImport, error)
	RecipePhoto(ctx context.Context, userID, workspaceID, photoID string) ([]byte, error)
	SignedRecipePhoto(ctx context.Context, workspaceID, photoID string) ([]byte, error)
	// Plan reading and edits (F5-1).
	WeekPlan(ctx context.Context, userID, workspaceID, week string) (food.WeekPlan, error)
	SetPlanSlot(ctx context.Context, userID, workspaceID, day, slot, recipeID string, servings *int, version *int, allowAllergen bool, leftoverDays *int) (food.PlanEntry, error)
	SwapPlanSlot(ctx context.Context, userID, workspaceID, day, slot, recipeID string, version *int, allowAllergen bool) (food.PlanEntry, error)
	ClearPlanSlot(ctx context.Context, userID, workspaceID, day, slot string, version *int) error
	PlanComments(ctx context.Context, userID, workspaceID, week string) ([]food.PlanComment, error)
	AddPlanComment(ctx context.Context, userID, workspaceID, day string, slot *string, text string) (food.PlanComment, error)
	DeletePlanComment(ctx context.Context, userID, workspaceID, commentID string) error
	// Slot marks and the write-off (F6-4).
	WriteoffPreview(ctx context.Context, userID, workspaceID, day, slot string) (food.PlanEntry, []food.WriteoffProposal, error)
	CookPlanSlot(ctx context.Context, userID, workspaceID, day, slot string, in food.CookInput) (food.PlanEntry, error)
	SkipPlanSlot(ctx context.Context, userID, workspaceID, day, slot string, version *int) (food.PlanEntry, error)
	ReopenPlanSlot(ctx context.Context, userID, workspaceID, day, slot string, version *int) (food.PlanEntry, error)
	PutDinnerOnLunch(ctx context.Context, userID, workspaceID, day string, version, lunchVersion *int) (food.PlanEntry, error)
	MovePlanSlot(ctx context.Context, userID, workspaceID, day, slot, toDay, toSlot string, version *int, confirmUnsafe bool) (food.PlanEntry, error)
	// Ratings, reasons and favourites (F3-3). SetFeedback replaces the
	// caller's whole feedback row; favorites are shared by the space.
	SetFeedback(ctx context.Context, userID, workspaceID, recipeID string, in food.FeedbackInput) (food.MyFeedback, error)
	SetFavorite(ctx context.Context, userID, workspaceID, recipeID string) error
	RemoveFavorite(ctx context.Context, userID, workspaceID, recipeID string) error
	// Week planner (F5-2). Generation is an async job over the deterministic
	// planner (GeneratePlan stays the sync service core for other callers);
	// SlotAlternatives ranks replacements for one slot.
	StartGenerationJob(ctx context.Context, userID, workspaceID string, in food.GenerateInput) (food.GenerationJob, bool, error)
	GenerationJobByID(ctx context.Context, userID, workspaceID, jobID string) (food.GenerationJob, error)
	CurrentGenerationJob(ctx context.Context, userID, workspaceID, week string) (food.GenerationJob, error)
	SlotAlternatives(ctx context.Context, userID, workspaceID, day, slot string, seed *int64) (food.Alternatives, error)
	SlotAlternativesWithLimit(ctx context.Context, userID, workspaceID, day, slot string, seed *int64, limit int) (food.Alternatives, error)
	// Shopping list (F6-2): the list is user-managed; the plan and pantry
	// only annotate its rows.
	ShoppingList(ctx context.Context, userID, workspaceID, week string) (food.ShoppingList, error)
	AddShoppingRecipes(ctx context.Context, userID, workspaceID, week string) (food.ShoppingRecipeAddResult, error)
	CreateShoppingManualLines(ctx context.Context, userID, workspaceID string, items []food.ShoppingManualInput) ([]food.ShoppingManualLine, error)
	DeleteShoppingManualLine(ctx context.Context, userID, workspaceID, lineID string) error
	AdjustShoppingManualLine(ctx context.Context, userID, workspaceID, lineID, opID string, delta float64) (food.ShoppingManualLine, error)
	RenameShoppingLine(ctx context.Context, userID, workspaceID, productKey, name string) (string, error)
	SetShoppingOverride(ctx context.Context, userID, workspaceID, productKey, week string, qty *float64, unit *string, hidden bool) (food.ShoppingOverride, error)
	// Bought mark of a shopping row (F6-3): stores the purchase and the
	// "Дома" row, or takes both back.
	SetShoppingBought(ctx context.Context, userID, workspaceID, productKey, week string, bought bool, opID string) (food.ShoppingPurchase, error)
	// Shopping list as plain text (F6-5): aisles in the order of the space,
	// without bought and hidden rows.
	ExportShoppingList(ctx context.Context, userID, workspaceID, week string) (string, error)
	// Shared shopping list (WebApp rework): the export text through the bot
	// to every member of the space, with the name of who shared it.
	ShareShoppingList(ctx context.Context, userID, workspaceID, week string) (food.ShareResult, error)
	// Interactive Telegram widget of the shopping list (WebApp rework):
	// sent to the caller or to every member with a Telegram binding, with
	// the state tracked so taps and WebApp changes stay in sync.
	ShareShoppingWidget(ctx context.Context, userID, workspaceID, week, audience string) (food.ShoppingWidgetResult, error)
	// Live shopping message with a deep link to the app: sent through each
	// member's own delivery mode (Telegram and/or Matrix) and edited in place
	// after later changes.
	ShareShoppingLive(ctx context.Context, userID, workspaceID, week, audience string) (food.ShoppingLiveResult, error)
	// ClearShoppingList empties a week's list (lines, edits and bought marks).
	ClearShoppingList(ctx context.Context, userID, workspaceID, week string) (int, error)
	// Receipt QR parsing into basic cooking products and adding the reviewed
	// ones to "Дома".
	ParseReceipt(ctx context.Context, userID, workspaceID, rawQR string) (food.ReceiptParseResult, error)
	ApplyReceiptItems(ctx context.Context, userID, workspaceID string, items []food.ReceiptApplyItem) (food.ReceiptApplyResult, error)
	// Proposals (F9-2): agent suggestions that a person confirms.
	CreateProposal(ctx context.Context, userID, workspaceID string, in food.ProposalInput) (food.Proposal, error)
	ListProposals(ctx context.Context, userID, workspaceID, status string) ([]food.Proposal, error)
	GetProposal(ctx context.Context, userID, workspaceID, proposalID string) (food.Proposal, error)
	ApplyProposal(ctx context.Context, userID, workspaceID, proposalID string, skipMemories []int) (food.Proposal, error)
	RejectProposal(ctx context.Context, userID, workspaceID, proposalID string) (food.Proposal, error)
	ApplyPersonalProposal(ctx context.Context, userID, workspaceID, proposalID string, skipMemories []int) (food.Proposal, error)
	DropPersonalProposal(ctx context.Context, userID, workspaceID, proposalID string) (food.Proposal, error)
	UndoProposal(ctx context.Context, userID, workspaceID, proposalID string) (food.Proposal, error)
	// Voice request (F9-3): audio or a corrected transcript becomes a
	// pending proposal of the speaker (or a bare reply when the agent
	// changes nothing). Failures that the client shows arrive as
	// *food.VoiceError; anything else is an internal failure.
	Voice(ctx context.Context, userID, workspaceID string, in food.VoiceInput) (food.VoiceOutcome, error)
	// VoiceStream is the streaming variant: PCM frames in, NDJSON events
	// (partials, transcript, reply deltas, done) out.
	VoiceStream(ctx context.Context, userID, workspaceID string, in food.VoiceStreamInput, emit func(food.VoiceStreamEvent)) (food.VoiceOutcome, error)
	// Voice dialog: one in-memory conversation per LiveKit room,
	// AG-UI-subset events out, edited proposal resolution back in.
	CloseVoiceDialog(userID, conversationID string)
	VoiceDialogByToken(token string) (food.VoiceDialogSession, bool)
	VoiceDialogText(ctx context.Context, userID, conversationID, text string, emit func(food.VoiceDialogEvent)) error
	// AssistantChatTurn runs one AG-UI text turn of the shared assistant.
	AssistantChatTurn(ctx context.Context, userID string, in food.AssistantChatInput, emit func(food.VoiceDialogEvent)) error
	// Live dictation of the chat composer (food/dictation.go).
	DictationStart(ctx context.Context, userID string) (string, error)
	DictationAudio(userID, id string, pcm []byte) (string, error)
	DictationFinish(ctx context.Context, userID, id string) (string, error)
	DictationCancel(userID, id string)
	// Speak streams the synthesised PCM16 of a phrase (food/speak.go).
	Speak(ctx context.Context, userID, text string, onFormat func(agent.TTSFormat) error, onAudio func([]byte) error) error
	ResolveVoiceProposal(ctx context.Context, userID, workspaceID, proposalID string, ops []food.ProposalOp, memories []food.ProposalMemory) (food.Proposal, error)
	NoteVoiceProposalResolution(userID, conversationID string, proposalID, status string)
	// LiveKitVoiceSession mints a short-lived LiveKit room token for the
	// live voice sheet of the food module.
	LiveKitVoiceSession(ctx context.Context, userID, workspaceID string, in food.LiveKitVoiceInput) (food.LiveKitVoiceSession, error)
	// AssistantLiveKitVoiceSession mints a LiveKit room token for the shared
	// assistant of any WebApp module (food screens, reminders, craft, profile).
	AssistantLiveKitVoiceSession(ctx context.Context, userID string, in food.AssistantVoiceInput) (food.LiveKitVoiceSession, error)
}

// CraftService is the craft supplies business logic. The real implementation is
// *craft.Service.
type CraftService interface {
	// Categories, Manufacturers, ListUnits and CatalogSources describe how a
	// warehouse is configured.
	Categories(ctx context.Context, userID, workspaceID string) ([]craft.Category, error)
	Manufacturers(ctx context.Context, userID, workspaceID string) ([]craft.Manufacturer, error)
	ListUnits(ctx context.Context, userID, workspaceID string) ([]craft.Unit, error)
	CatalogSources(ctx context.Context, userID, workspaceID string) ([]craft.CatalogSource, error)
	// SaveCategory creates (empty id) or changes a category.
	SaveCategory(ctx context.Context, userID, workspaceID, id string, input craft.CategoryInput) (craft.Category, error)
	DeleteCategory(ctx context.Context, userID, workspaceID, id string) error
	SaveManufacturer(ctx context.Context, userID, workspaceID, id, name, website string) (craft.Manufacturer, error)
	DeleteManufacturer(ctx context.Context, userID, workspaceID, id string) error
	SaveUnit(ctx context.Context, userID, workspaceID, id, name string) (craft.Unit, error)
	DeleteUnit(ctx context.Context, userID, workspaceID, id string) error
	SetCatalogSources(ctx context.Context, userID, workspaceID string, sources []string) ([]craft.CatalogSource, error)
	// SearchCatalog searches the global catalogue and private items.
	SearchCatalog(ctx context.Context, userID, workspaceID string, filter craft.CatalogFilter) ([]craft.Item, error)
	// GetItem returns one visible catalogue item.
	GetItem(ctx context.Context, userID, workspaceID, itemID string) (craft.Item, error)
	// CreateItem adds a private catalogue item.
	CreateItem(ctx context.Context, userID, workspaceID string, input craft.ItemInput) (craft.Item, error)
	// UpdateItem replaces a private catalogue item.
	UpdateItem(ctx context.Context, userID, workspaceID, itemID string, input craft.ItemInput) (craft.Item, error)
	// DeleteItem removes a private item with its stock.
	DeleteItem(ctx context.Context, userID, workspaceID, itemID string) error
	// LinkToCatalog moves the stock of a private item to another item.
	LinkToCatalog(ctx context.Context, userID, workspaceID, privateID, targetID string) (craft.StockEntry, error)
	// ListInventory lists the stock of the workspace.
	ListInventory(ctx context.Context, userID, workspaceID string, filter craft.CatalogFilter) ([]craft.StockEntry, error)
	// SetQty sets the stock to an absolute value.
	SetQty(ctx context.Context, userID, workspaceID, itemID string, qty float64, reason string) (craft.StockEntry, error)
	// Adjust changes the stock by a delta.
	Adjust(ctx context.Context, userID, workspaceID, itemID string, delta float64, reason string) (craft.StockEntry, error)
	// UpdateStockMeta changes the location and notes of a stock row.
	UpdateStockMeta(ctx context.Context, userID, workspaceID, itemID, location, notes string) error
	// RemoveFromInventory removes a stock row.
	RemoveFromInventory(ctx context.Context, userID, workspaceID, itemID string) error
	// ListWishes returns the wish list of a workspace, filtered by status.
	ListWishes(ctx context.Context, userID, workspaceID string, filter craft.WishFilter) ([]craft.Wish, error)
	// AddWish adds a wish list entry: a catalogue item or free text.
	AddWish(ctx context.Context, userID, workspaceID string, input craft.WishInput) (craft.Wish, error)
	// UpdateWish changes the quantity, priority, note and status of an entry.
	UpdateWish(ctx context.Context, userID, workspaceID, wishID string, input craft.WishUpdate) (craft.Wish, error)
	// DeleteWish removes an entry with its shop links.
	DeleteWish(ctx context.Context, userID, workspaceID, wishID string) error
	// AddWishLink attaches a shop page to a wish.
	AddWishLink(ctx context.Context, userID, workspaceID, wishID string, input craft.WishLinkInput) (craft.WishLink, error)
	// RemoveWishLink removes one shop page of a wish.
	RemoveWishLink(ctx context.Context, userID, workspaceID, wishID, linkID string) error
	// MarkBought marks a wish as bought, optionally adding it to the stock.
	MarkBought(ctx context.Context, userID, workspaceID, wishID string, addToStock bool) (craft.Wish, error)
	// CreateProject creates an empty project.
	CreateProject(ctx context.Context, userID, workspaceID string, input craft.ProjectInput) (craft.Project, error)
	// ListProjects returns the projects of a workspace.
	ListProjects(ctx context.Context, userID, workspaceID string) ([]craft.Project, error)
	// GetProject returns one project with its materials.
	GetProject(ctx context.Context, userID, workspaceID, projectID string) (craft.Project, error)
	// UpdateProject replaces the name and notes of a project.
	UpdateProject(ctx context.Context, userID, workspaceID, projectID string, input craft.ProjectInput) (craft.Project, error)
	// DeleteProject removes a project with its material plan.
	DeleteProject(ctx context.Context, userID, workspaceID, projectID string) error
	// SetProjectMaterial sets the planned quantity of a material.
	SetProjectMaterial(ctx context.Context, userID, workspaceID, projectID, itemID string, qtyPlanned *float64) (craft.Project, error)
	// RemoveProjectMaterial drops a material from a project plan.
	RemoveProjectMaterial(ctx context.Context, userID, workspaceID, projectID, itemID string) error
	// UseMaterial withdraws stock for a project and records the usage.
	UseMaterial(ctx context.Context, userID, workspaceID, projectID, itemID string, qty float64) (craft.Project, error)
	// ShortageToWishlist adds the project shortage to the wish list.
	ShortageToWishlist(ctx context.Context, userID, workspaceID, projectID string) ([]craft.Wish, error)
}

// Deps are the collaborators the HTTP layer needs.
type Deps struct {
	// Version is reported by GET /api/v1/health.
	Version string
	// Logger receives request logs and handler errors.
	Logger *slog.Logger
	// Ready reports whether the service can serve traffic (for example, the
	// database is reachable). It backs /readyz.
	Ready func(ctx context.Context) error
	// Web serves the compiled WebApp at /app/. It may be nil, in which case
	// /app/ is not mounted.
	Web http.Handler
	// Spec is the raw OpenAPI document served at /api/openapi.yaml.
	Spec []byte
	// Auth is the identity service. Without it every session-protected
	// operation answers 401 and the sign-in pages are not mounted.
	Auth AuthService
	// AuthPages serves /auth/*: the OIDC round trip, the confirmation page and
	// the Mini App initData check.
	AuthPages http.Handler
	// Reminders serves the reminders feature. Without it the reminders
	// operations answer 500: it is always wired by internal/app.
	Reminders reminders.API
	// Todo serves the to-do lists. It is always wired by internal/app.
	Todo *todo.Service
	// Health serves the health diary. It is always wired by internal/app.
	Health *health.Service
	// MCP serves the Model Context Protocol endpoint at /mcp. It performs its
	// own personal access token authentication, so it is mounted outside the
	// session middleware.
	MCP http.Handler
	// OAuth serves the authorization server of the MCP endpoint: /oauth/* and
	// the /.well-known/ discovery documents. Nil when PUBLIC_BASE_URL is not
	// set, in which case MCP accepts personal access tokens only.
	OAuth http.Handler
	// Connections backs the list of connected applications. Nil (OAuth
	// disabled) makes the list empty.
	Connections ConnectionService
	// Workspaces backs the workspace and member operations. It is always wired
	// by internal/app.
	Workspaces WorkspaceService
	// Food backs the food operations. It is always wired by internal/app.
	Food FoodService
	// FoodHub fans the food live-update stream to the open SSE connections.
	// It is always wired by internal/app.
	FoodHub *food.Hub
	// Craft backs the catalogue, stock and reference operations. It is always
	// wired by internal/app.
	Craft CraftService
	// FoodVoice is reported as features.food_voice in GET /me: true when the
	// speech-to-text and agent endpoints are configured.
	FoodVoice bool
	// AssistantTTS is reported as features.assistant_tts in GET /me: true when
	// the text-to-speech endpoint is configured.
	AssistantTTS bool
	// LiveKitVoice is reported as features.livekit_voice in GET /me: true when
	// the LiveKit URL, API key and secret are configured. Never expose the
	// address or credentials, only this flag.
	LiveKitVoice bool
	// Images proxies product photos. Without it items carry no proxied address.
	Images ImageProxy
}

// ImageProxy signs picture addresses and serves them at GET /api/v1/images. It
// checks its own signature, so it is mounted outside the session middleware.
type ImageProxy interface {
	http.Handler
	URL(raw string) string
	// SignedPath signs a local API path for an <img> without a session.
	SignedPath(path string) string
	// ValidPath checks the signature SignedPath issued for the path.
	ValidPath(path, signature string) bool
}

// New builds the root HTTP handler: API, probes, documentation and the WebApp.
//
// Unknown paths answer with the shared JSON error payload, so clients never
// have to parse an HTML error page.
func New(deps Deps) http.Handler {
	if deps.Logger == nil {
		deps.Logger = slog.Default()
	}

	mux := http.NewServeMux()
	h := &handlers{deps: deps}

	// Both error hooks answer with the shared Error payload instead of the
	// generated plain text, and log the reason.
	rejectRequest := func(w http.ResponseWriter, r *http.Request, err error) {
		deps.Logger.WarnContext(r.Context(), "http request rejected",
			slog.String("error", err.Error()),
			slog.String("request_id", RequestIDFrom(r.Context())),
		)
		writeError(w, http.StatusBadRequest, codeBadRequest, "Некорректный запрос")
	}
	failRequest := func(w http.ResponseWriter, r *http.Request, err error) {
		deps.Logger.ErrorContext(r.Context(), "http handler failed",
			slog.String("error", err.Error()),
			slog.String("request_id", RequestIDFrom(r.Context())),
		)
		writeError(w, http.StatusInternalServerError, codeInternal, "Внутренняя ошибка сервера")
	}

	// The generated operations live on their own mux so the session middleware
	// only touches /api/v1/* and never static files. The base path is stripped
	// by the mount below, so the generated patterns are "/health", "/me", …
	apiMux := http.NewServeMux()
	// The live-update stream speaks SSE, not JSON, so it is excluded from the
	// strict codegen and registered here, inside the session middleware.
	if deps.FoodHub != nil {
		apiMux.HandleFunc("GET /workspaces/{id}/food/stream", h.foodStream)
	}
	// The voice request speaks SSE too: same registration, same exclusion.
	apiMux.HandleFunc("POST /workspaces/{id}/food/voice", h.foodVoice)
	apiMux.HandleFunc("POST /workspaces/{id}/food/voice/stream", h.foodVoiceStream)
	// The assistant chat is an AG-UI run: SSE out, same exclusion.
	apiMux.HandleFunc("POST /assistant/chat", h.assistantChat)
	apiMux.HandleFunc("POST /assistant/dictation", h.assistantDictationStart)
	apiMux.HandleFunc("POST /assistant/dictation/{id}/audio", h.assistantDictationAudio)
	apiMux.HandleFunc("POST /assistant/dictation/{id}/finish", h.assistantDictationFinish)
	apiMux.HandleFunc("DELETE /assistant/dictation/{id}", h.assistantDictationCancel)
	apiMux.HandleFunc("POST /assistant/speak", h.assistantSpeak)
	strict := gen.NewStrictHandlerWithOptions(h, nil, gen.StrictHTTPServerOptions{
		RequestErrorHandlerFunc:  rejectRequest,
		ResponseErrorHandlerFunc: failRequest,
	})
	gen.HandlerWithOptions(strict, gen.StdHTTPServerOptions{
		BaseRouter:       apiMux,
		ErrorHandlerFunc: rejectRequest,
	})
	// Keep the JSON error contract for API paths the specification does not
	// describe.
	apiMux.HandleFunc("/", notFound)
	apiChain := http.StripPrefix(apiBaseURL, cacheRecipePhotos(h.sessionMiddleware(limitClientErrorBody(apiMux))))
	mux.Handle("/api/v1/", apiChain)
	// Internal LiveKit voice worker bridge (not exported by the public API
	// surface and authenticated with the per-dialog token in LiveKit room
	// dispatch metadata).
	if deps.Food != nil {
		mux.HandleFunc("POST /internal/food/voice/turn", h.foodVoiceInternalTurn)
		mux.HandleFunc("POST /internal/food/voice/resolve", h.foodVoiceInternalResolve)
		mux.HandleFunc("POST /internal/food/voice/close", h.foodVoiceInternalClose)
	}
	// A stored recipe photo with the signature issued next to the card needs
	// no session; without a valid signature the usual session rules apply.
	mux.HandleFunc("GET "+apiBaseURL+"/workspaces/{id}/food/recipe-photos/{pid}", func(w http.ResponseWriter, r *http.Request) {
		if deps.Images != nil && deps.Images.ValidPath(r.URL.Path, r.URL.Query().Get("s")) {
			if data, err := deps.Food.SignedRecipePhoto(r.Context(), r.PathValue("id"), r.PathValue("pid")); err == nil {
				w.Header().Set("Content-Type", "image/jpeg")
				w.Header().Set("Cache-Control", "private, max-age=86400")
				w.Header().Set("X-Content-Type-Options", "nosniff")
				w.Header().Set("Content-Length", strconv.Itoa(len(data)))
				_, _ = w.Write(data)
				return
			}
		}
		apiChain.ServeHTTP(w, r)
	})
	if deps.Images != nil {
		mux.Handle("GET "+imageproxy.Path, deps.Images)
	}

	if deps.AuthPages != nil {
		mux.Handle("/auth/", deps.AuthPages)
	}

	// The MCP endpoint authenticates personal access tokens itself and therefore
	// sits outside the API prefix and its session middleware.
	if deps.MCP != nil {
		mux.Handle("/mcp", deps.MCP)
		mux.Handle("/mcp/", deps.MCP)
	}

	if deps.OAuth != nil {
		mux.Handle("/oauth/", deps.OAuth)
		mux.Handle("/.well-known/", deps.OAuth)
	}

	mux.HandleFunc("GET /healthz", h.healthz)
	mux.HandleFunc("GET /readyz", h.readyz)
	mux.HandleFunc("GET /api/openapi.yaml", h.openapi)
	mux.HandleFunc("GET /api/docs", h.docs)
	mux.HandleFunc("GET /api/docs/", h.docs)

	if deps.Web != nil {
		mux.Handle("/app/", http.StripPrefix("/app", deps.Web))
		mux.HandleFunc("GET /app", redirectTo(redirectTarget))
	}

	// "/{$}" matches only the site root, while "/" catches every path that no
	// other pattern handles and answers with the JSON error payload.
	mux.HandleFunc("GET /{$}", redirectTo(redirectTarget))
	mux.HandleFunc("/", notFound)

	return RequestID(LogRequest(deps.Logger, Recover(deps.Logger, mux)))
}

func notFound(w http.ResponseWriter, r *http.Request) {
	writeError(w, http.StatusNotFound, codeNotFound, "Страница не найдена")
}

func redirectTo(target string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, target, http.StatusFound)
	}
}

// cacheRecipePhotos sets the private browser cache header for the stored
// recipe-photo endpoint: the bytes never change for an id, and the endpoint
// itself checks workspace membership, so a private long cache is safe.
func cacheRecipePhotos(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.Contains(r.URL.Path, "/food/recipe-photos/") {
			w.Header().Set("Cache-Control", "private, max-age=86400")
			w.Header().Set("X-Content-Type-Options", "nosniff")
		}
		next.ServeHTTP(w, r)
	})
}
