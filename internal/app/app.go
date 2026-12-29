// Package app assembles the process: configuration, database, HTTP server,
// features and background jobs.
package app

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/maksimkurb/cublyverse/api"
	"github.com/maksimkurb/cublyverse/internal/assistant"
	"github.com/maksimkurb/cublyverse/internal/auth"
	"github.com/maksimkurb/cublyverse/internal/bot"
	"github.com/maksimkurb/cublyverse/internal/config"
	"github.com/maksimkurb/cublyverse/internal/features/craft"
	"github.com/maksimkurb/cublyverse/internal/features/craft/catalog"
	"github.com/maksimkurb/cublyverse/internal/features/food"
	"github.com/maksimkurb/cublyverse/internal/features/food/agent"
	"github.com/maksimkurb/cublyverse/internal/features/food/receipt"
	"github.com/maksimkurb/cublyverse/internal/features/food/urlimport"
	"github.com/maksimkurb/cublyverse/internal/features/health"
	"github.com/maksimkurb/cublyverse/internal/features/instagram"
	"github.com/maksimkurb/cublyverse/internal/features/instagram/extract"
	"github.com/maksimkurb/cublyverse/internal/features/reminders"
	"github.com/maksimkurb/cublyverse/internal/features/todo"
	"github.com/maksimkurb/cublyverse/internal/homeassistant"
	"github.com/maksimkurb/cublyverse/internal/httpapi"
	"github.com/maksimkurb/cublyverse/internal/imageproxy"
	"github.com/maksimkurb/cublyverse/internal/interaction/postgres"
	"github.com/maksimkurb/cublyverse/internal/mcpserver"
	"github.com/maksimkurb/cublyverse/internal/oauthserver"
	"github.com/maksimkurb/cublyverse/internal/objectstore"
	"github.com/maksimkurb/cublyverse/internal/outbox"
	"github.com/maksimkurb/cublyverse/internal/store"
	"github.com/maksimkurb/cublyverse/internal/version"
	"github.com/maksimkurb/cublyverse/internal/workspace"
	unibot "github.com/maksimkurb/cublyverse/unibot"
	matrixtransport "github.com/maksimkurb/cublyverse/unibot/platform/matrix"
	telegramtransport "github.com/maksimkurb/cublyverse/unibot/platform/telegram"
	webassets "github.com/maksimkurb/cublyverse/web"
)

const (
	// shutdownTimeout is how long in-flight requests get to finish after a
	// termination signal: an answer of the assistant takes a while.
	shutdownTimeout   = 30 * time.Second
	readHeaderTimeout = 5 * time.Second
	idleTimeout       = 2 * time.Minute
)

// App is a fully wired process.
type App struct {
	cfg      config.Config
	logger   *slog.Logger
	store    *store.Store
	registry *Registry
	jobs     *Runner
	server   *http.Server
	handler  http.Handler

	auth    *auth.Service
	runtime *unibot.Runtime
	router  *bot.Router
	mcp     *mcpserver.Server
	foodHub *food.Hub

	// delivery is the messenger side of the message queue; it is attached to the
	// runtime in startBot.
	delivery *messengerDelivery

	// instagram is nil when videos from Instagram are off.
	instagram *instagram.Service

	// extraJobs are the cleanup tasks of the identity layer and the
	// interaction registry; features bring their own through the registry.
	extraJobs []Job

	closeOnce sync.Once
}

// New opens the database, applies migrations, wires the features and builds
// the HTTP handler.
//
// Only DATABASE_URL is required: messenger transports that are not configured
// are skipped with a warning, so a bare database plus `serve` is enough to run
// the API and the WebApp. Transport startup additionally needs OIDC, because an
// unlinked user could not sign in otherwise.
func New(ctx context.Context, cfg config.Config, logger *slog.Logger) (*App, error) {
	if logger == nil {
		logger = cfg.NewLogger(nopWriter{})
	}

	// Migrations run before the pool is opened so a fresh database works with
	// a single start.
	if err := store.Migrate(ctx, cfg.DatabaseURL, logger); err != nil {
		return nil, err
	}

	st, err := store.Open(ctx, cfg.DatabaseURL)
	if err != nil {
		return nil, err
	}

	authService, err := auth.New(ctx, st, authConfig(cfg), logger)
	if err != nil {
		st.Close()
		return nil, fmt.Errorf("configure auth: %w", err)
	}

	// The reminders service is shared by every entry point: the HTTP API, the
	// bot commands and the scheduler. Messages of every feature go through one
	// queue; its messenger side is attached to the runtime in startBot.
	delivery := newMessengerDelivery(logger)
	delivery.profile = authService.Profile
	queue := outbox.New(st, delivery, logger, nil)
	reminderService := reminders.New(st,
		reminders.WithLogger(logger),
		reminders.WithQueue(queue),
	)

	// Reminders of the old n8n bot wait for a Telegram binding; the identity
	// service hands over the waiting rows when that binding appears. The claim
	// runs after the binding is committed and is best effort, so an import
	// problem never blocks a sign-in.
	authService.Legacy = reminderService

	workspaces := workspace.New(st)
	craftService := craft.New(st, workspaces)
	craftOpts := []craft.Option{}
	if cfg.Craft.CatalogSync {
		craftOpts = append(craftOpts, craft.WithCatalogSync(catalog.NewSyncer(st, logger), logger))
		logger.Info("craft catalogue sync enabled: official sources refresh weekly")
	}

	// Food notifications use the same message queue as reminders. The
	// step markup (F2-7) uses the shared agent endpoint with its own model.
	voiceSTT, voiceChat, enrich := agent.FromConfig(cfg.Food, logger)
	planner := agent.PlannerFromConfig(cfg.Food, logger)
	webAppURL := ""
	if cfg.PublicBaseURL != "" {
		webAppURL = cfg.PublicBaseURL + "/app/"
	}
	importBrowser := &urlimport.Browser{BaseURL: cfg.Food.ImportBrowserURL, APIKey: cfg.Food.ImportBrowserKey}
	foodOpts := []food.Option{}
	if s3 := cfg.Food.S3; (objectstore.Config{Endpoint: s3.Endpoint, Bucket: s3.Bucket, AccessKey: s3.AccessKey, SecretKey: s3.SecretKey}).Enabled() {
		photoStore, err := objectstore.New(objectstore.Config{Endpoint: s3.Endpoint, Bucket: s3.Bucket,
			AccessKey: s3.AccessKey, SecretKey: s3.SecretKey, Region: s3.Region, UseSSL: s3.UseSSL})
		if err != nil {
			return nil, fmt.Errorf("food photo store: %w", err)
		}
		foodOpts = append(foodOpts, food.WithPhotoStore(photoStore))
		logger.Info("food recipe photos go to the object store", slog.String("bucket", s3.Bucket))
	}
	foodService := food.New(st, workspaces, food.WithQueue(queue), food.WithWidgetDelivery(delivery), food.WithNotifier(food.NewPgNotifier(st)),
		food.WithMarkupEnricher(enrich, cfg.Food.EnrichDailyLimit), food.WithResolver(enrich, cfg.Food.ImportSync), food.WithVoice(voiceSTT, voiceChat), food.WithTTS(agent.NewTTS(cfg.Food.TTSBaseURL, cfg.Food.TTSVoice, 0)), food.WithVoiceToolsProtocol(cfg.Food.AgentTools), food.WithPlanner(planner), food.WithWebAppURL(webAppURL),
		food.WithURLImport(urlimport.NewFetcher(), importBrowser, planner),
		food.WithReceipts(receipt.NewClient(receipt.Options{UserAgent: cfg.Food.ImportUserAgent})),
		food.WithLiveKit(food.LiveKitConfig{
			URL:       cfg.LiveKit.URL,
			APIKey:    cfg.LiveKit.APIKey,
			APISecret: cfg.LiveKit.APISecret,
			AgentName: cfg.LiveKit.AgentNameOrDefault(),
		}))
	if ha := homeassistant.New(cfg.Food.HomeAssistantURL, cfg.Food.HomeAssistantToken); ha != nil && cfg.Food.HomeAssistantSpaceID != "" {
		foodOpts = append(foodOpts, food.WithTimerPhones(ha, cfg.Food.HomeAssistantSpaceID), food.WithTimerList(cfg.Food.HomeAssistantTimerList), food.WithTimerPlayer(cfg.Food.HomeAssistantTimerPlayer))
		logger.Info("food timers ring phones through Home Assistant")
	}
	for _, opt := range foodOpts {
		opt(foodService)
	}
	foodHub := food.NewHub(st, workspaces, food.DefaultStreamConfig())
	foodHub.AttachService(foodService)
	foodHub.Start(context.Background())

	todoService := todo.New(st, queue, webAppURL, logger)
	healthService := health.New(st, queue, delivery, webAppURL, logger)
	registry := NewRegistry(craft.NewFeature(craftService, craftOpts...), food.NewFeature(foodService), reminders.NewFeature(reminderService, logger,
		reminders.WithTickInterval(cfg.RemindersTickIntervalOr()),
	), todo.NewFeature(todoService), health.NewFeature(healthService))
	var instagramService *instagram.Service
	if path := cfg.Instagram.YTDLPPath; path != "" {
		instagramService = instagram.New(instagram.Options{
			Extractor: extract.NewChain(&extract.YTDLP{Path: path}, nil, nil),
			Cache:     instagram.NewStoreCache(st),
			Bindings:  authService,
			Logger:    logger,
		})
		registry.Add(instagram.NewFeature(instagramService))
	}
	logger.Info("features registered", slog.Any("features", registry.Names()))

	// The MCP endpoint is PAT only: the token resolves to the same principal the
	// HTTP API and the bot use, and the features register their tools through
	// the registry.
	// OAuth for MCP clients needs the public URL: it is the issuer and the root
	// of every resource identifier. Without it only personal tokens work.
	var oauth *oauthserver.Service
	mcpDeps := mcpserver.Deps{
		Version: version.String(),
		Logger:  logger,
		Profile: authService.Profile,
		Authenticate: func(ctx context.Context, r *http.Request) (auth.Session, bool) {
			return authService.ResolveAPIToken(ctx, auth.BearerToken(r), r)
		},
		Spaces: spacesOf(workspaces),
	}
	if cfg.PublicBaseURL != "" {
		oauth = oauthserver.New(oauthserver.Config{Issuer: cfg.PublicBaseURL, Logger: logger}, st, authService)
		mcpDeps.OAuth = oauth
	} else {
		logger.Warn("PUBLIC_BASE_URL is empty: MCP OAuth is disabled, personal access tokens only")
	}
	mcpServer := mcpserver.New(mcpDeps)
	registry.RegisterMCP(mcpServer)
	// The shared voice/cross-module assistant calls the feature MCP tools
	// in-process with the signed-in user's identity.
	food.WithVoiceModules(assistant.New(mcpServer, authService, workspaces))(foodService)

	interactions := postgres.New(st)

	application := &App{
		cfg:      cfg,
		logger:   logger,
		store:    st,
		registry: registry,
		jobs:     NewRunner(logger),
		auth:     authService,
		mcp:      mcpServer,
		foodHub:  foodHub,
		delivery: delivery,

		instagram: instagramService,
	}

	var oauthHandler http.Handler
	var connections httpapi.ConnectionService
	if oauth != nil {
		oauthHandler = oauth.Handler()
		connections = oauth
	}
	imageKey, err := imageproxy.LoadKey(ctx, st.Queries())
	if err != nil {
		st.Close()
		return nil, err
	}
	// Plan and alternative entries show their dish photos through the same
	// proxy as the recipe cards, so REST and the stream snapshot agree.
	photos := imageproxy.New(imageKey, logger, cfg.InsecureSkipVerifyHosts...)
	food.WithPhotoSign(photos.URL)(foodService)
	handler := httpapi.New(httpapi.Deps{
		Images:       photos,
		OAuth:        oauthHandler,
		Connections:  connections,
		Version:      version.String(),
		Logger:       logger,
		Ready:        st.Ping,
		Web:          webassets.Handler(),
		Spec:         api.OpenAPISpec,
		Auth:         authService,
		AuthPages:    authService.Handler(),
		Reminders:    reminderService,
		Todo:         todoService,
		Health:       healthService,
		Workspaces:   workspaces,
		Craft:        craftService,
		Food:         foodService,
		FoodHub:      foodHub,
		FoodVoice:    cfg.Food.VoiceEnabled(),
		AssistantTTS: cfg.Food.TTSBaseURL != "",
		LiveKitVoice: cfg.LiveKit.Configured() && cfg.Food.Agent.Configured(),
		MCP:          mcpServer.Handler(),
	})

	application.server = &http.Server{
		Addr:              cfg.HTTPAddr,
		Handler:           handler,
		ReadHeaderTimeout: readHeaderTimeout,
		IdleTimeout:       idleTimeout,
	}
	// The plan streams never end by themselves; their clients reconnect.
	application.server.RegisterOnShutdown(foodHub.Close)
	application.handler = handler

	if err := application.startBot(ctx, interactions); err != nil {
		st.Close()
		return nil, err
	}

	// Cleanup tasks are shared by every feature and the identity layer.
	application.extraJobs = []Job{
		queue,
		authService.CleanupJob(),
		interactions.CleanupJob(logger),
		jobFunc{name: "food.photos_to_object_store", run: func(ctx context.Context) error {
			foodService.MovePhotosToObjectStore(ctx)
			return nil
		}},
	}
	if oauth != nil {
		application.extraJobs = append(application.extraJobs, oauth.CleanupJob())
	}

	return application, nil
}

// startBot wires the messenger runtime when a transport and OIDC are
// configured: the bot router (core commands plus features), the transports and
// the runtime that orders and bounds event handling.
func (a *App) startBot(ctx context.Context, interactions unibot.InteractionStore) error {
	if !a.cfg.TelegramEnabled() && !a.cfg.MatrixEnabled() {
		if !a.cfg.TelegramEnabled() {
			a.logger.Warn("telegram transport disabled: TELEGRAM_BOT_TOKEN is not set")
		}
		if !a.cfg.MatrixEnabled() {
			a.logger.Warn("matrix transport disabled: MATRIX_HOMESERVER is not set")
		}
		return nil
	}
	if !a.auth.OIDCEnabled() {
		a.logger.Warn("messenger transports disabled: OIDC_ISSUER is not set, so nobody could sign in")
		return nil
	}

	// The router is the single messenger entry point: core commands plus
	// everything the features registered. It exists before the transports so
	// the Telegram adapter can publish the command menu on start.
	router := bot.NewRouter(
		bot.WithLogger(a.logger),
		bot.WithLoginLinks(a.auth),
		bot.WithWebAppURL(a.webAppURL()),
	)
	a.registry.RegisterBot(router)
	a.router = router

	transports, err := a.transports(interactions, router)
	if err != nil {
		return err
	}
	if len(transports) == 0 {
		return nil
	}

	runtime, err := unibot.NewRuntimeWithConfig(unibot.RuntimeConfig{
		Logger:         a.logger,
		HandlerTimeout: a.cfg.BotHandlerTimeoutOr(),
	}, a.auth, router.Handle, transports...)
	if err != nil {
		return fmt.Errorf("build messenger runtime: %w", err)
	}
	a.runtime = runtime
	// From now on reminders can reach the user; before this point a send fails
	// with a clear error and the scheduler retries on the next tick.
	a.delivery.attach(runtime)
	if a.instagram != nil {
		a.instagram.AttachMessenger(runtime)
	}

	// Tell the user in the chat once the binding is confirmed.
	a.auth.OnLinked = func(ctx context.Context, binding unibot.Binding) {
		message := unibot.Message{Text: "✅ Аккаунт привязан. Откройте приложение кнопкой ниже."}
		if url := a.webAppURL(); url != "" {
			message.Actions = [][]unibot.Action{{{
				ID:    "open_app",
				Label: "Открыть приложение",
				Icon:  "🧩",
				Kind:  unibot.ActionOpenApp,
				Style: unibot.ActionStylePrimary,
				URL:   url,
			}}}
		}
		if _, err := runtime.SendToAddress(ctx, unibot.Address{
			Platform:       binding.Platform,
			RemoteUserID:   binding.RemoteUserID,
			ConversationID: binding.ConversationID,
		}, message); err != nil {
			a.logger.Warn("post-link message failed", "platform", string(binding.Platform), "error", err)
		}
	}

	// Tell the user that the reminders of the old n8n bot are back. The
	// reminders already exist; the message is best effort.
	a.auth.OnLegacyImported = func(ctx context.Context, binding unibot.Binding, count int) {
		message := unibot.Message{Text: fmt.Sprintf("Импортировано напоминаний из старого бота: %d", count)}
		if _, err := runtime.SendToAddress(ctx, unibot.Address{
			Platform:       binding.Platform,
			RemoteUserID:   binding.RemoteUserID,
			ConversationID: binding.ConversationID,
		}, message); err != nil {
			a.logger.Warn("post-import message failed", "platform", string(binding.Platform), "error", err)
		}
	}
	return nil
}

// transports builds the messenger adapters that are configured.
func (a *App) transports(interactions unibot.InteractionStore, router *bot.Router) ([]unibot.Transport, error) {
	var transports []unibot.Transport
	if a.cfg.TelegramEnabled() {
		// Telegram accepts web_app menu buttons only over https, so the menu is
		// published only for a public https URL (local development is http).
		menuURL := ""
		if strings.HasPrefix(a.cfg.PublicBaseURL, "https://") {
			menuURL = a.webAppURL()
		}
		adapter, err := telegramtransport.New(telegramtransport.Config{
			Token:     a.cfg.Telegram.BotToken,
			Logger:    a.logger,
			Commands:  telegramCommands(router.Commands()),
			WebAppURL: menuURL,
			GuestMode: a.instagram != nil,
			// Mentions work in other chats without a Fragment username.
			InlineMode:        a.instagram != nil,
			InlinePlaceholder: "ссылка на рилс",
		}, interactions)
		if err != nil {
			return nil, fmt.Errorf("configure telegram transport: %w", err)
		}
		transports = append(transports, adapter)
	}
	if a.cfg.MatrixEnabled() {
		adapter, err := matrixtransport.New(matrixtransport.Config{
			Homeserver:   a.cfg.Matrix.Homeserver,
			Username:     a.cfg.Matrix.Username,
			Password:     a.cfg.Matrix.Password,
			CryptoDBPath: a.cfg.Matrix.CryptoDBPath,
			PickleKey:    []byte(a.cfg.Matrix.PickleKey),
			Logger:       a.logger,
		}, interactions)
		if err != nil {
			return nil, fmt.Errorf("configure matrix transport: %w", err)
		}
		transports = append(transports, adapter)
	}
	return transports, nil
}

// webAppURL is the absolute WebApp URL for messenger buttons.
func (a *App) webAppURL() string {
	if a.cfg.PublicBaseURL == "" {
		return ""
	}
	return a.cfg.PublicBaseURL + "/app/"
}

// telegramCommands maps the router commands to the Telegram command menu.
func telegramCommands(commands []bot.CommandInfo) []telegramtransport.Command {
	out := make([]telegramtransport.Command, 0, len(commands))
	for _, command := range commands {
		out = append(out, telegramtransport.Command{
			Command:     command.Name,
			Description: command.Description,
		})
	}
	return out
}

// authConfig maps the process configuration to the identity service.
func authConfig(cfg config.Config) auth.Config {
	return auth.Config{
		PublicBaseURL: cfg.PublicBaseURL,
		OIDC: auth.OIDCConfig{
			Issuer:       cfg.OIDC.Issuer,
			ClientID:     cfg.OIDC.ClientID,
			ClientSecret: cfg.OIDC.ClientSecret,
			RedirectURL:  cfg.OIDC.RedirectURL,
		},
		TelegramBotToken: cfg.Telegram.BotToken,
	}
}

// Handler returns the root HTTP handler. Tests use it without opening a
// listening socket.
func (a *App) Handler() http.Handler { return a.handler }

// Store returns the database store.
func (a *App) Store() *store.Store { return a.store }

// Auth returns the identity service.
func (a *App) Auth() *auth.Service { return a.auth }

// MCP returns the MCP server. Tests use it with the in-memory transport.
func (a *App) MCP() *mcpserver.Server { return a.mcp }

// Router returns the bot router, or nil when no messenger transport is
// configured.
func (a *App) Router() *bot.Router { return a.router }

// Run serves HTTP and, once no other process does, runs the messenger
// transports and the background jobs; it blocks until ctx is cancelled or a part
// fails. On shutdown the messengers and the jobs stop first and free their lock
// for the next process, while in-flight requests get up to shutdownTimeout.
func (a *App) Run(ctx context.Context) error {
	runCtx, cancel := context.WithCancel(ctx)
	defer cancel()

	serveErr := make(chan error, 1)
	go func() {
		a.logger.Info("http server listening", slog.String("addr", a.server.Addr))
		if err := a.server.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			serveErr <- fmt.Errorf("http server: %w", err)
		}
	}()

	background := make(chan struct{})
	var backgroundErr error
	go func() {
		defer close(background)
		backgroundErr = newLeader(a.store, a.logger).run(runCtx, a.runBackground)
	}()

	var runErr error
	select {
	case <-ctx.Done():
		a.logger.Info("shutdown requested")
	case err := <-serveErr:
		runErr = err
		a.logger.Error("http server failed", slog.String("error", err.Error()))
	case <-background:
	}
	cancel()

	shutdownCtx, shutdownCancel := context.WithTimeout(context.Background(), shutdownTimeout)
	defer shutdownCancel()
	if err := a.server.Shutdown(shutdownCtx); err != nil {
		a.logger.Error("http server shutdown failed", slog.String("error", err.Error()))
		if runErr == nil {
			runErr = fmt.Errorf("shutdown http server: %w", err)
		}
	}
	<-background
	if backgroundErr != nil {
		runErr = backgroundErr
	}
	return runErr
}

// runBackground runs the messenger transports and the jobs until ctx ends.
func (a *App) runBackground(ctx context.Context) error {
	if a.runtime != nil {
		if err := a.runtime.Start(ctx); err != nil {
			_ = a.runtime.Close()
			if ctx.Err() != nil {
				return nil
			}
			a.logger.Error("messenger runtime failed to start", slog.String("error", err.Error()))
			return fmt.Errorf("start messenger runtime: %w", err)
		}
		a.logger.Info("messenger runtime started")
	}
	a.jobs.Start(ctx, append(append([]Job{}, a.registry.Jobs()...), a.extraJobs...))

	<-ctx.Done()
	if a.runtime != nil {
		if err := a.runtime.Close(); err != nil {
			a.logger.Warn("messenger runtime close failed", slog.String("error", err.Error()))
		}
	}
	a.jobs.Wait()
	a.logger.Info("messengers and jobs stopped")
	return nil
}

// Close releases the database pool. It is safe to call more than once.
func (a *App) Close() {
	a.closeOnce.Do(func() {
		if a.runtime != nil {
			_ = a.runtime.Close()
		}
		if a.foodHub != nil {
			a.foodHub.Close()
		}
		if a.store != nil {
			a.store.Close()
		}
	})
}

// nopWriter discards logger output; it only exists for the defensive nil-logger
// branch in New.
type nopWriter struct{}

func (nopWriter) Write(p []byte) (int, error) { return len(p), nil }
