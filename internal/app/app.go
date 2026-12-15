package app

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"os"
	"strings"
	"sync"
	"time"

	"slimebot/internal/apperrors"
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
	sbruntime "slimebot/internal/runtime"
	"slimebot/internal/server/controller"
	"slimebot/internal/server/router"
	"slimebot/internal/server/ws"
	schedulesvc "slimebot/internal/services/schedule"
	"slimebot/internal/services/terminal"
	buildversion "slimebot/internal/version"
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
	desktopToken    string
	daemon          bool
	host            *localHost
	statePID        int
	startCancelMu   sync.Mutex
	startCancel     context.CancelFunc
}

// NewDesktop starts the desktop application with a local bearer token.
func NewDesktop(cfg config.Config, desktopToken string) (*App, error) {
	return newDesktop(cfg, desktopToken, nil)
}

func newDesktop(cfg config.Config, desktopToken string, browser *browserBridge) (*App, error) {
	if desktopToken == "" {
		return nil, errors.New("desktop token is required")
	}
	return newApp(cfg, "desktop", desktopToken, browser, nil)
}

// NewHeadless builds an in-process CLI server.
func NewHeadless(cfg config.Config) (*App, error) {
	return newApp(cfg, "cli", "", nil, nil)
}

// NewDaemon builds a persistent shared host with messaging platforms and scheduling.
func NewDaemon(cfg config.Config) (*App, error) {
	return newSharedApp(cfg, "daemon", 0)
}

func newApp(cfg config.Config, mode, desktopToken string, browser *browserBridge, host *localHost) (*App, error) {
	daemon := mode == "daemon"
	address := "127.0.0.1:0"
	if daemon {
		mode = "daemon"
		if configured := strings.TrimSpace(cfg.DaemonListenAddr); configured != "" {
			address = configured
		}
	}
	assets, err := web.DesktopAssets()
	if mode == "desktop" && err != nil {
		return nil, err
	}
	core, err := newCore(cfg, mode)
	if err != nil {
		return nil, err
	}
	ok := false
	defer func() {
		if !ok {
			core.Close(context.Background())
		}
	}()

	var cliToken string
	if mode != "desktop" {
		cliToken = auth.GenerateCLIToken()
	}

	httpController := wireHTTPController(core)
	platformManager, err := wirePlatformManager(core)
	if err != nil {
		return nil, err
	}
	httpController.SetPlatformManager(platformManager)
	core.ChatService.SetPlatformDeliveryTargetLister(platformManager)
	if browser != nil {
		core.ChatService.SetBrowserService(browser)
		httpController.SetBrowserSessionDiscard(browser.discard)
	}
	routerConfig := router.RouterConfig{
		CLIToken: cliToken, DesktopToken: desktopToken, Headless: mode == "cli" || daemon,
		Daemon: daemon,
	}
	if host != nil {
		httpController.SetDaemonDBPath(cfg.DBPath)
		host.core = core
		host.cliToken = cliToken
		host.desktopToken = desktopToken
		core.ChatService.SetBrowserService(&host.browser)
		httpController.SetBrowserSessionDiscard(host.browser.discard)
		routerConfig.Host = host
		routerConfig.DesktopFiles = &host.browser
	}
	wsController := ws.NewController(core.ChatService, core.PlanService)
	engine := router.New(httpController, wsController, assets, routerConfig)
	if host != nil {
		engine = host.trackRequests(engine)
	}
	terminals := wireTerminal(httpController, wsController, core)

	app := &App{
		terminalManager: terminals,
		httpServer: &http.Server{
			Addr:              address,
			Handler:           engine,
			ReadHeaderTimeout: 10 * time.Second,
			ReadTimeout:       30 * time.Second,
			IdleTimeout:       120 * time.Second,
		},
		core:         core,
		cliToken:     cliToken,
		desktopToken: desktopToken,
		daemon:       daemon,
		host:         host,
	}
	if mode != "cli" {
		app.platformManager = platformManager
		app.scheduleRunner = schedulesvc.NewScheduler(core.ScheduleService, 30*time.Second)
		core.ScheduleService.SetRunner(scheduleChatRunner{core: core, deliverer: platformManager})
	}
	core.WarmupInBackground(context.Background())

	rc := buildRunContext(mode == "cli")
	core.ChatService.SetRunContext(rc)
	configureSkillSources(core, rc.IsCLI, rc.WorkingDir)

	ok = true
	return app, nil
}

// CLIToken returns the local CLI auth token.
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

// Start starts the HTTP server without blocking; use Addr() for the listen address after return.
func (a *App) Start(ctx context.Context) error {
	ln, err := net.Listen("tcp", a.httpServer.Addr)
	if err != nil {
		return err
	}
	var localListener net.Listener
	localAddress := ln.Addr().String()
	if a.daemon {
		localAddress, localListener, err = daemonLoopback(ln)
		if err != nil {
			_ = ln.Close()
			return err
		}
	}
	a.listener = ln
	ctx, cancel := context.WithCancel(ctx)
	a.setStartCancel(cancel)
	if a.host != nil {
		a.httpServer.BaseContext = func(net.Listener) context.Context { return ctx }
	}
	a.startPlatforms(ctx)
	if a.scheduleRunner != nil {
		a.scheduleRunner.Start(ctx)
	}

	go a.serve(ln)
	if localListener != nil {
		go a.serve(localListener)
	}

	go func() {
		<-ctx.Done()
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = a.httpServer.Shutdown(shutdownCtx)
	}()

	if a.host != nil {
		state := sbruntime.DaemonState{
			PID: os.Getpid(), Address: localAddress, Token: a.cliToken,
			DesktopToken: a.desktopToken, Managed: !a.daemon,
			Version: buildversion.Info().Version, DBPath: a.core.Config.DBPath, StartedAt: time.Now().UTC(),
		}
		writeState := sbruntime.WriteHostState
		if a.daemon {
			writeState = sbruntime.WriteDaemonState
		}
		if err := writeState(state); err != nil {
			return fmt.Errorf("write local host state: %w", err)
		}
		a.statePID = state.PID
		logging.Info("local_host_ready", "managed", state.Managed, "pid", state.PID, "listen_address", a.Addr(), "local_address", localAddress)
		go a.host.watch(ctx, cancel, func() bool {
			return a.core.ChatService.HasActiveWork() || a.core.ScheduleService.HasActiveWork()
		})
	}
	return nil
}

func (a *App) serve(listener net.Listener) {
	if err := a.httpServer.Serve(listener); err != nil && !errors.Is(err, http.ErrServerClosed) {
		logging.Error("http_server_error", "err", err)
	}
}

func daemonLoopback(listener net.Listener) (string, net.Listener, error) {
	address := listener.Addr().(*net.TCPAddr)
	if address.IP.IsLoopback() {
		return address.String(), nil, nil
	}
	if address.IP.IsUnspecified() {
		loopback := net.IPv6loopback
		if address.IP.To4() != nil {
			loopback = net.IPv4(127, 0, 0, 1)
		}
		return (&net.TCPAddr{IP: loopback, Port: address.Port}).String(), nil, nil
	}
	// A listener bound to a specific external interface can't accept local CLI
	// requests on loopback. Keep a separate loopback socket for that case.
	local, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		return "", nil, fmt.Errorf("listen for local daemon clients: %w", err)
	}
	return local.Addr().String(), local, nil
}

// Close shuts down resources owned by the app.
func (a *App) Close(ctx context.Context) {
	if a.host != nil {
		a.host.stopAccepting()
	}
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
	if a.host != nil {
		select {
		case <-a.host.drained:
		case <-shutdownCtx.Done():
		}
		a.host.browser.unregister("")
	}
	if a.statePID != 0 {
		removeState := sbruntime.RemoveHostStateIfPID
		if a.daemon {
			removeState = sbruntime.RemoveDaemonStateIfPID
		}
		if err := removeState(a.statePID); err != nil {
			logging.Warn("local_host_state_cleanup_failed", "err", err)
		}
	}
	a.cleanup(ctx)
}

func (a *App) setStartCancel(cancel context.CancelFunc) {
	a.startCancelMu.Lock()
	defer a.startCancelMu.Unlock()
	a.startCancel = cancel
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

func (core *Core) platformLanguage(ctx context.Context) string {
	if core == nil || core.Repo == nil {
		return "en-US"
	}
	lang, err := core.Repo.GetSetting(ctx, constants.SettingLanguage)
	if err != nil || strings.TrimSpace(lang) == "" {
		return "zh-CN"
	}
	return strings.TrimSpace(lang)
}

func wirePlatformManager(core *Core) (*platforms.Manager, error) {
	dispatcher := platforms.NewSessionDispatcher(core.ChatService, platforms.NewApprovalBroker(), core.Repo, core.LLMConfigService, core.SkillRuntime)
	dispatcher.SetLanguageReader(core.platformLanguage)
	if core.UsageService != nil {
		dispatcher.SetUsageReader(core.UsageService)
	}
	if core.PlatformService != nil {
		dispatcher.SetHomeChannelHandler(func(ctx context.Context, platform, configID string, update *string) (string, error) {
			if update != nil {
				return *update, core.PlatformService.SetHomeChannel(ctx, configID, platform, *update)
			}
			config, err := core.PlatformService.Get(ctx, configID)
			if err != nil {
				return "", err
			}
			if config.Platform != platform || !config.IsEnabled {
				return "", apperrors.ErrNotFound
			}
			policy, err := platforms.ParseAccessPolicy(config.AuthConfigJSON)
			return policy.HomeChannel, err
		})
	}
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

func wireHTTPController(core *Core) *controller.HTTPController {
	httpController := controller.NewHTTPController(
		core.SessionService,
		core.SettingsService,
		core.LLMConfigService,
		core.MCPConfigService,
		core.PlatformService,
		core.PlanService,
		core.SkillPackage,
		core.SkillRuntime,
		core.ChatUpload,
	)
	httpController.SetChatContextUsageService(core.ChatService)
	httpController.SetSessionSyncPublisher(core.ChatService.PublishSessionSync)
	httpController.SetFileCheckpointService(core.ChatService)
	httpController.SetHTMLRenderStore(core.HTMLRenders)
	httpController.SetSessionWorkbenchService(core.SessionService)
	httpController.SetACPServices(core.ACPConfigService, core.ACPClient, core.ChatService.ResetACPSession)
	httpController.SetCooperativeService(core.ChatService.CooperativeService())
	httpController.SetAgentsInstructionsService(core.AgentsService)
	httpController.SetUpdateService(core.UpdateService)
	httpController.SetMemoryService(core.MemoryService)
	httpController.SetScheduleService(core.ScheduleService)
	httpController.SetTaskCenterService(core)
	httpController.SetBackgroundTaskService(core.ChatService)
	httpController.SetTurnLearningCleanup(core.ChatService.ForgetTurnLearning)
	httpController.SetUsageService(core.UsageService)
	httpController.SetPrivacyService(core.PrivacyService)
	httpController.SetComputerService(core.ComputerService)
	httpController.SetVoiceService(core.VoiceService)
	return httpController
}

func wireTerminal(httpController *controller.HTTPController, wsController *ws.Controller, core *Core) *terminal.Manager {
	manager := terminal.NewManager()
	httpController.SetTerminalService(manager, core.SettingsService)
	wsController.SetTerminalService(manager, core.SettingsService.Terminal)
	return manager
}
