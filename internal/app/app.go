package app

import (
	"context"
	"io/fs"
	"net"
	"net/http"
	"sync"
	"time"

	"slimebot/internal/auth"
	"slimebot/internal/config"
	"slimebot/internal/constants"
	"slimebot/internal/logging"
	"slimebot/internal/platforms"
	"slimebot/internal/platforms/bluebubbles"
	"slimebot/internal/platforms/dingtalk"
	"slimebot/internal/platforms/discord"
	"slimebot/internal/platforms/email"
	"slimebot/internal/platforms/feishu"
	"slimebot/internal/platforms/googlechat"
	"slimebot/internal/platforms/homeassistant"
	"slimebot/internal/platforms/irc"
	"slimebot/internal/platforms/line"
	"slimebot/internal/platforms/matrix"
	"slimebot/internal/platforms/mattermost"
	"slimebot/internal/platforms/ntfy"
	"slimebot/internal/platforms/qqbot"
	"slimebot/internal/platforms/signal"
	"slimebot/internal/platforms/simplex"
	"slimebot/internal/platforms/slack"
	"slimebot/internal/platforms/sms"
	"slimebot/internal/platforms/teams"
	"slimebot/internal/platforms/telegram"
	"slimebot/internal/platforms/webhook"
	"slimebot/internal/platforms/wecom"
	"slimebot/internal/platforms/weixin"
	"slimebot/internal/platforms/whatsapp"
	"slimebot/internal/platforms/yuanbao"
	"slimebot/internal/server/controller"
	"slimebot/internal/server/router"
	"slimebot/internal/server/ws"
	schedulesvc "slimebot/internal/services/schedule"
	"slimebot/internal/services/terminal"
	"slimebot/web"
)

// App holds process-level dependencies and manages the HTTP server, platform workers, and background resource lifecycle.
type App struct {
	terminalManager *terminal.Manager
	httpServer      *http.Server
	listener        net.Listener
	platformManager *platforms.Manager
	scheduleRunner  *schedulesvc.Scheduler
	core            *Core
	cliToken        string
	startCancelMu   sync.Mutex
	startCancel     context.CancelFunc
}

// New builds repositories, services, controller, and background components needed to run the app.
func New(cfg config.Config) (*App, error) {
	return newApp(cfg, "")
}

// NewDesktop runs the full server with an ephemeral local token and no password account.
func NewDesktop(cfg config.Config, desktopToken string) (*App, error) {
	return newApp(cfg, desktopToken)
}

func newApp(cfg config.Config, desktopToken string) (*App, error) {
	core, err := newCore(cfg, desktopToken != "")
	if err != nil {
		return nil, err
	}
	ok := false
	defer func() {
		if !ok {
			core.Close(context.Background())
		}
	}()
	tokenManager, err := auth.NewTokenManager(cfg.JWTSecret, cfg.JWTExpireMinutes)
	if err != nil {
		return nil, err
	}

	platformManager, err := wirePlatformManager(core)
	if err != nil {
		return nil, err
	}

	subDist, err := fs.Sub(web.DistFS, "dist")
	if err != nil {
		return nil, err
	}
	httpController := wireHTTPController(core, tokenManager)
	httpController.SetPlatformManager(platformManager)
	wsController := ws.NewController(core.ChatService, core.PlanService, cfg.Frontend)
	engine := router.New(cfg, tokenManager, httpController, wsController, subDist,
		router.RouterConfig{DesktopToken: desktopToken})
	terminals := wireTerminal(httpController, wsController, core)

	addr := ":" + cfg.ServerPort
	if desktopToken != "" {
		addr = "127.0.0.1:0"
	}
	logging.Info("server_listening", "addr", addr)

	app := &App{
		terminalManager: terminals,
		httpServer: &http.Server{
			Addr:              addr,
			Handler:           engine,
			ReadHeaderTimeout: 10 * time.Second,
			ReadTimeout:       30 * time.Second,
			IdleTimeout:       120 * time.Second,
		},
		platformManager: platformManager,
		scheduleRunner:  schedulesvc.NewScheduler(core.ScheduleService, 30*time.Second),
		core:            core,
	}
	core.ScheduleService.SetRunner(scheduleChatRunner{core: core})
	core.WarmupInBackground(context.Background())

	rc := buildRunContext(false)
	core.ChatService.SetRunContext(rc)
	configureSkillSources(core, rc.IsCLI, rc.WorkingDir)

	ok = true
	return app, nil
}

// NewHeadless builds a CLI headless app without a platform runtime or SPA.
// Returns the app instance and the generated CLI token.
func NewHeadless(cfg config.Config) (*App, error) {
	core, err := NewCore(cfg)
	if err != nil {
		return nil, err
	}
	ok := false
	defer func() {
		if !ok {
			core.Close(context.Background())
		}
	}()

	tokenManager, err := auth.NewTokenManager(cfg.JWTSecret, cfg.JWTExpireMinutes)
	if err != nil {
		return nil, err
	}

	cliToken := auth.GenerateCLIToken()

	httpController := wireHTTPController(core, tokenManager)
	platformManager, err := wirePlatformManager(core)
	if err != nil {
		return nil, err
	}
	httpController.SetPlatformManager(platformManager)
	wsController := ws.NewController(core.ChatService, core.PlanService)
	engine := router.New(cfg, tokenManager, httpController, wsController, nil,
		router.RouterConfig{
			CLIToken: cliToken,
			Headless: true,
		},
	)
	terminals := wireTerminal(httpController, wsController, core)

	app := &App{
		terminalManager: terminals,
		httpServer: &http.Server{
			Addr:              "127.0.0.1:0", // localhost only, OS assigns port
			Handler:           engine,
			ReadHeaderTimeout: 10 * time.Second,
			ReadTimeout:       30 * time.Second,
			IdleTimeout:       120 * time.Second,
		},
		core:     core,
		cliToken: cliToken,
	}
	core.WarmupInBackground(context.Background())

	rc := buildRunContext(true)
	core.ChatService.SetRunContext(rc)
	configureSkillSources(core, rc.IsCLI, rc.WorkingDir)

	ok = true
	return app, nil
}

// CLIToken returns the CLI auth token (headless mode only).
func (a *App) CLIToken() string {
	return a.cliToken
}

// Addr returns the HTTP server's actual listen address. Call after Start.
func (a *App) Addr() string {
	if a.listener == nil {
		return ""
	}
	return a.listener.Addr().String()
}

// Run starts platform workers and the HTTP server, then cleans up resources on exit.
func (a *App) Run(ctx context.Context) error {
	a.startPlatforms(ctx)
	if a.scheduleRunner != nil {
		a.scheduleRunner.Start(ctx)
	}
	err := a.startHTTPServer(ctx)
	shutdownCtx, cancel := context.WithTimeout(context.Background(), 12*time.Second)
	defer cancel()
	a.cleanup(shutdownCtx)
	return err
}

// Start starts the HTTP server without blocking; use Addr() for the listen address after return.
func (a *App) Start(ctx context.Context) error {
	ln, err := net.Listen("tcp", a.httpServer.Addr)
	if err != nil {
		return err
	}
	a.listener = ln
	a.startPlatforms(ctx)
	if a.scheduleRunner != nil {
		a.scheduleRunner.Start(ctx)
	}

	go func() {
		if err := a.httpServer.Serve(ln); err != nil && err != http.ErrServerClosed {
			logging.Error("http_server_error", "err", err)
		}
	}()

	go func() {
		<-ctx.Done()
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = a.httpServer.Shutdown(shutdownCtx)
	}()

	return nil
}

// Close shuts down resources owned by the app.
func (a *App) Close(ctx context.Context) {
	a.startCancelMu.Lock()
	cancel := a.startCancel
	a.startCancel = nil
	a.startCancelMu.Unlock()
	if cancel != nil {
		cancel()
	}

	shutdownCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	_ = a.httpServer.Shutdown(shutdownCtx)
	a.cleanup(ctx)
}

func (a *App) setStartCancel(cancel context.CancelFunc) {
	a.startCancelMu.Lock()
	defer a.startCancelMu.Unlock()
	a.startCancel = cancel
}

// startHTTPServer runs the HTTP server until the context is cancelled or the server errors.
func (a *App) startHTTPServer(ctx context.Context) error {
	ln, err := net.Listen("tcp", a.httpServer.Addr)
	if err != nil {
		return err
	}
	a.listener = ln
	logging.Info("server_listening", "addr", ln.Addr().String())

	errCh := make(chan error, 1)
	go func() {
		if err := a.httpServer.Serve(ln); err != nil && err != http.ErrServerClosed {
			errCh <- err
			return
		}
		errCh <- nil
	}()

	select {
	case <-ctx.Done():
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if err := a.httpServer.Shutdown(shutdownCtx); err != nil {
			return err
		}
		return <-errCh
	case err := <-errCh:
		return err
	}
}

// cleanup closes memory, MCP, and other background resources to avoid lingering handles on exit.
func (a *App) cleanup(ctx context.Context) {
	if a.platformManager != nil {
		stopCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 6*time.Second)
		defer cancel()
		if err := a.platformManager.StopAll(stopCtx); err != nil {
			logging.Warn("message_platform_stop_failed", "err", err)
		}
	}
	if a.scheduleRunner != nil {
		stopCtx := ctx
		if stopCtx.Err() != nil {
			var cancel context.CancelFunc
			stopCtx, cancel = context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
		}
		if err := a.scheduleRunner.Stop(stopCtx); err != nil {
			logging.Warn("scheduled_tasks_stop_timeout", "err", err)
		}
	}
	if a.terminalManager != nil {
		deadline, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		a.terminalManager.CloseAll(deadline)
	}
	a.core.Close(ctx)
}

func (a *App) startPlatforms(ctx context.Context) {
	if a.platformManager != nil {
		if err := a.platformManager.Start(ctx); err != nil {
			logging.Warn("message_platform_start_failed", "err", err)
		}
	}
}

func wirePlatformManager(core *Core) (*platforms.Manager, error) {
	dispatcher := platforms.NewDispatcher(core.ChatService, platforms.NewApprovalBroker())
	manager := platforms.NewManager(core.Repo, platforms.AdapterDeps{Dispatcher: dispatcher, Uploads: core.ChatUpload})
	factories := map[string]platforms.AdapterFactory{
		constants.TelegramPlatformName: telegram.NewRuntimeAdapter,
		"feishu":                       feishu.NewRuntimeAdapter,
		"dingtalk":                     dingtalk.NewRuntimeAdapter,
		"wecom":                        wecom.NewRuntimeAdapter,
		"wecom_callback":               wecom.NewCallbackRuntimeAdapter,
		"weixin":                       weixin.NewRuntimeAdapter,
		"qqbot":                        qqbot.NewRuntimeAdapter,
		"yuanbao":                      yuanbao.NewRuntimeAdapter,
		"discord":                      discord.NewRuntimeAdapter,
		"slack":                        slack.NewRuntimeAdapter,
		"whatsapp_cloud":               whatsapp.NewCloudRuntimeAdapter,
		"whatsapp":                     whatsapp.NewBridgeRuntimeAdapter,
		"teams":                        teams.NewRuntimeAdapter,
		"line":                         line.NewRuntimeAdapter,
		"google_chat":                  googlechat.NewRuntimeAdapter,
		"mattermost":                   mattermost.NewRuntimeAdapter,
		"matrix":                       matrix.NewRuntimeAdapter,
		"signal":                       signal.NewRuntimeAdapter,
		"bluebubbles":                  bluebubbles.NewRuntimeAdapter,
		"email":                        email.NewRuntimeAdapter,
		"sms":                          sms.NewRuntimeAdapter,
		"irc":                          irc.NewRuntimeAdapter,
		"ntfy":                         ntfy.NewRuntimeAdapter,
		"simplex":                      simplex.NewRuntimeAdapter,
		"homeassistant":                homeassistant.NewRuntimeAdapter,
		"webhook":                      webhook.NewRuntimeAdapter,
	}
	for _, spec := range platforms.Catalog() {
		if err := manager.Register(spec.ID, factories[spec.ID]); err != nil {
			return nil, err
		}
	}
	return manager, nil
}

func wireHTTPController(core *Core, tokenManager *auth.TokenManager) *controller.HTTPController {
	httpController := controller.NewHTTPController(
		core.AuthService,
		core.SessionService,
		core.SettingsService,
		core.LLMConfigService,
		core.MCPConfigService,
		core.PlatformService,
		core.PlanService,
		core.SkillPackage,
		core.SkillRuntime,
		core.ChatUpload,
		tokenManager,
	)
	httpController.SetChatContextUsageService(core.ChatService)
	httpController.SetFileCheckpointService(core.ChatService)
	httpController.SetSessionWorkbenchService(core.SessionService)
	httpController.SetACPServices(core.ACPConfigService, core.ACPClient, core.ChatService.ResetACPSession)
	httpController.SetCooperativeService(core.ChatService.CooperativeService())
	httpController.SetAgentsInstructionsService(core.AgentsService)
	httpController.SetUpdateService(core.UpdateService)
	httpController.SetMemoryService(core.MemoryService)
	httpController.SetScheduleService(core.ScheduleService)
	httpController.SetTaskCenterService(core)
	httpController.SetBackgroundTaskService(core.ChatService)
	httpController.SetUsageService(core.UsageService)
	httpController.SetPrivacyService(core.PrivacyService)
	return httpController
}

func wireTerminal(httpController *controller.HTTPController, wsController *ws.Controller, core *Core) *terminal.Manager {
	manager := terminal.NewManager()
	httpController.SetTerminalService(manager, core.SettingsService)
	wsController.SetTerminalService(manager, core.SettingsService.Terminal)
	return manager
}
