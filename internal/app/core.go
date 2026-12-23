package app

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"time"

	acpclient "slimebot/internal/acp/client"
	"slimebot/internal/config"
	"slimebot/internal/configstore"
	"slimebot/internal/logging"
	"slimebot/internal/mcp"
	"slimebot/internal/platforms"
	"slimebot/internal/repositories"
	sbruntime "slimebot/internal/runtime"
	agentruntime "slimebot/internal/runtime/agent"
	"slimebot/internal/runtime/workspace"
	agentssvc "slimebot/internal/services/agents"
	antsvc "slimebot/internal/services/anthropic"
	chatsvc "slimebot/internal/services/chat"
	computersvc "slimebot/internal/services/computer"
	configsvc "slimebot/internal/services/config"
	geminisvc "slimebot/internal/services/gemini"
	llmsvc "slimebot/internal/services/llm"
	memorysvc "slimebot/internal/services/memory"
	oaisvc "slimebot/internal/services/openai"
	plansvc "slimebot/internal/services/plan"
	privacysvc "slimebot/internal/services/privacy"
	schedulesvc "slimebot/internal/services/schedule"
	sessionsvc "slimebot/internal/services/session"
	settingssvc "slimebot/internal/services/settings"
	skillsvc "slimebot/internal/services/skill"
	teamsvc "slimebot/internal/services/team"
	usagesvc "slimebot/internal/services/usage"
	voicesvc "slimebot/internal/services/voice"
	"slimebot/internal/tools"
	"slimebot/internal/updater"
	buildversion "slimebot/internal/version"
)

// Core holds shared dependencies for server and CLI entrypoints.
type Core struct {
	runtimeOwner *agentruntime.Owner
	Config       config.Config
	Repo         *repositories.Repository

	ChatService      *chatsvc.ChatService
	MemoryService    *memorysvc.Service
	ScheduleService  *schedulesvc.Service
	SessionService   *sessionsvc.SessionService
	SettingsService  *settingssvc.SettingsService
	AgentsService    *agentssvc.Service
	LLMConfigService *configsvc.LLMConfigService
	MCPConfigService *configsvc.MCPConfigService
	ACPConfigService *configsvc.ACPConfigService
	ACPClient        *acpclient.Manager
	PlatformService  *configsvc.MessagePlatformConfigService
	SkillStore       *skillsvc.FileSystemSkillStore
	SkillPackage     *skillsvc.SkillPackageService
	SkillRuntime     *skillsvc.SkillRuntimeService
	SkillLearning    *skillsvc.LearningService
	ChatUpload       *chatsvc.ChatUploadService
	HTMLRenders      *tools.HTMLRenderStore
	MCPManager       *mcp.Manager
	PlanService      *plansvc.PlanService
	UpdateService    *updater.Service
	TeamService      *teamsvc.Service
	PrivacyService   *privacysvc.Service
	ComputerService  *computersvc.Service
	UsageService     *usagesvc.Service
	VoiceService     *voicesvc.Service

	warmupOnce    sync.Once
	warmupDone    chan struct{}
	warmupStarted atomic.Bool
}

// NewCore wires services shared by the server and headless entry points.
func NewCore(cfg config.Config) (*Core, error) {
	return newCore(cfg, "cli")
}

func newCore(cfg config.Config, ownerMode string) (*Core, error) {
	if err := os.MkdirAll(filepath.Dir(cfg.DBPath), os.ModePerm); err != nil {
		return nil, err
	}
	if err := os.MkdirAll(cfg.SkillsRoot, os.ModePerm); err != nil {
		return nil, err
	}
	if err := os.MkdirAll(cfg.ChatUploadRoot, os.ModePerm); err != nil {
		return nil, err
	}
	owner, err := agentruntime.AcquireOwnerWithInfo(cfg.DBPath+".runtime.lock", ownerMode)
	if err != nil {
		return nil, err
	}
	owned := false
	defer func() {
		if !owned {
			_ = owner.Close()
		}
	}()
	db, err := repositories.NewSQLite(cfg.DBPath)
	if err != nil {
		return nil, err
	}
	if cfg.ConfigPath == "" {
		cfg.ConfigPath = filepath.Join(filepath.Dir(cfg.DBPath), "config.json")
	}
	cfgStore, err := configstore.Open(cfg.ConfigPath, db)
	repo := repositories.NewWithConfigStore(db, cfgStore)
	defer func() {
		if !owned {
			_ = repo.Close()
		}
	}()
	if err != nil {
		return nil, err
	}
	if err := repo.RecoverAgentRuntime(context.Background()); err != nil {
		return nil, err
	}
	teamService := teamsvc.NewService(repo, teamsvc.Options{})
	if err := teamService.RecoverInterrupted(context.Background()); err != nil {
		return nil, err
	}
	openaiClient := oaisvc.NewOpenAIClient()
	anthropicClient := antsvc.NewAnthropicClient()
	privacyService := privacysvc.NewService(repo, filepath.Join(filepath.Dir(cfg.DBPath), "privacy"))
	// Keep the deployment key out of environments inherited by tools and MCP servers.
	if err := os.Unsetenv("SLIMEBOT_PRIVACY_MAPPING_KEY"); err != nil {
		return nil, fmt.Errorf("clear privacy mapping key from tool environment: %w", err)
	}
	providerFactory := llmsvc.NewFactory(privacyService.Wrap(openaiClient))
	providerFactory.Register(llmsvc.ProviderAnthropic, privacyService.Wrap(anthropicClient))
	providerFactory.Register(llmsvc.ProviderGemini, privacyService.Wrap(geminisvc.NewGeminiClient()))
	providerFactory.SetTextProtector(privacyService.ProtectText)
	mcpManager := mcp.NewManager()
	settingsService := settingssvc.NewSettingsService(repo)
	agentsService := agentssvc.NewService(sbruntime.GlobalAgentsPath())
	sessionService := sessionsvc.NewSessionService(repo)
	llmConfigService := configsvc.NewLLMConfigService(repo, cfg.DefaultContextSize)
	mcpConfigService := configsvc.NewMCPConfigServiceWithTools(repo, mcpManager)
	platformService := configsvc.NewMessagePlatformConfigService(repo)

	skillStore := skillsvc.NewFileSystemSkillStore(cfg.SkillsRoot)
	skillPackage := skillsvc.NewSkillPackageService(skillStore, cfg.SkillsRoot)
	skillRuntime := skillsvc.NewSkillRuntimeServiceWithOptions(skillStore, cfg.SkillsRoot, skillsvc.SkillRuntimeOptions{
		StateDir:       cfg.SkillsRoot,
		Sources:        skillsvc.DefaultGlobalSkillSources(),
		IncludeBuiltin: true,
	})

	chatUpload := chatsvc.NewChatUploadService(cfg.ChatUploadRoot)
	if err := chatUpload.SweepOrphanSessions(func(sessionID string) bool {
		_, err := repo.GetSessionByID(context.Background(), sessionID)
		return err == nil
	}); err != nil {
		logging.Warn("attachment_orphan_sweep_failed", "err", err)
	}
	memoryService := memorysvc.NewServiceFromSettings(repo)
	scheduleService := schedulesvc.NewService(repo, nil, schedulesvc.Options{
		KnownPlatform: platforms.IsKnownPlatform, PlatformSessionLookup: repo.GetPlatformSessionBySessionID,
	})
	skillLearning := skillsvc.NewLearningService(providerFactory, skillRuntime)
	usageService := usagesvc.NewService(repo)
	planService, err := plansvc.NewPlanService()
	if err != nil {
		return nil, err
	}
	acpManager := acpclient.NewManager(repo)
	computerService := computersvc.NewService()
	htmlRenders := tools.NewHTMLRenderStore(filepath.Dir(cfg.DBPath))
	chatService := chatsvc.NewChatServiceWithDeps(chatsvc.ChatServiceDeps{
		Store:                repo,
		SettingsStore:        repo,
		ContextStore:         repo,
		AgentStore:           repo,
		ProviderFactory:      providerFactory,
		MCPManager:           mcpManager,
		SkillRuntime:         skillRuntime,
		SkillLearning:        skillLearning,
		Memory:               memoryService,
		SessionSearch:        repo,
		Computer:             computerService,
		Schedule:             scheduleService,
		Usage:                usageService,
		TeamService:          teamService,
		PlanService:          planService,
		FileCheckpoints:      workspace.NewCheckpoints(filepath.Join(filepath.Dir(cfg.DBPath), "file-checkpoints")),
		HTMLRenders:          htmlRenders,
		Uploads:              chatUpload,
		AgentsInstructions:   agentsService,
		ACPClient:            acpManager,
		ContextHistoryRounds: cfg.ContextHistoryRounds,
	})
	if err := chatService.SweepOrphanedSecretFiles(); err != nil {
		logging.Warn("secret_expiry_sweep_failed")
	}
	if err := chatService.RecoverBackgroundTasks(context.Background()); err != nil {
		return nil, fmt.Errorf("recover background tasks: %w", err)
	}
	if err := chatService.RecoverCooperativeWorkspaces(context.Background()); err != nil {
		logging.Warn("agent_workspace_recovery", "err", err)
	}

	info := buildversion.Info()
	updateService := updater.NewService(updater.ServiceOptions{CurrentVersion: info.Version})

	privacyService.StartMappingCleanup(context.Background())
	owned = true
	return &Core{
		Config:           cfg,
		Repo:             repo,
		runtimeOwner:     owner,
		ChatService:      chatService,
		MemoryService:    memoryService,
		ScheduleService:  scheduleService,
		SessionService:   sessionService,
		SettingsService:  settingsService,
		AgentsService:    agentsService,
		LLMConfigService: llmConfigService,
		MCPConfigService: mcpConfigService,
		ACPConfigService: configsvc.NewACPConfigService(repo),
		ACPClient:        acpManager,
		PlatformService:  platformService,
		SkillStore:       skillStore,
		SkillPackage:     skillPackage,
		SkillRuntime:     skillRuntime,
		SkillLearning:    skillLearning,
		ChatUpload:       chatUpload,
		HTMLRenders:      htmlRenders,
		MCPManager:       mcpManager,
		PlanService:      planService,
		UpdateService:    updateService,
		TeamService:      teamService,
		PrivacyService:   privacyService,
		ComputerService:  computerService,
		UsageService:     usageService,
		VoiceService:     newVoiceService(cfgStore, chatService, providerFactory),
		warmupDone:       make(chan struct{}),
	}, nil
}

// WarmupInBackground starts lightweight background warmup work.
func (c *Core) WarmupInBackground(ctx context.Context) {
	c.warmupStarted.Store(true)
	c.warmupOnce.Do(func() {
		go func() {
			defer close(c.warmupDone)

			logging.Info("warmup_complete")
		}()
	})
}

// Close releases background resources held by Core.
func (c *Core) Close(ctx context.Context) {
	if c.warmupStarted.Load() {
		waitCtx, cancel := context.WithTimeout(ctx, 2*time.Second)
		defer cancel()
		select {
		case <-c.warmupDone:
		case <-waitCtx.Done():
			logging.Warn("async_warmup_wait_timeout", "err", waitCtx.Err())
		}
	}

	if c.ChatService != nil {
		c.ChatService.CancelActiveTurns()
		c.ChatService.CloseBackground(ctx)
		if err := c.ChatService.CloseCooperative(ctx); err != nil {
			logging.Warn("agent_runtime_close", "err", err)
		}
		if err := c.ChatService.CleanupSecrets(); err != nil {
			logging.Warn("secret_cleanup_failed")
		}
	}
	if c.MCPManager != nil {
		c.MCPManager.CloseAll()
	}
	if c.ACPClient != nil {
		shutdown, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
		c.ACPClient.Close(shutdown)
		cancel()
	}
	if c.PrivacyService != nil {
		c.PrivacyService.Close()
	}
	if c.ComputerService != nil {
		c.ComputerService.Close()
	}
	if c.Repo != nil {
		if err := c.Repo.Close(); err != nil {
			logging.Warn("db_close", "err", err)
		}
	}
	_ = c.runtimeOwner.Close()
}

// buildRunContext builds ChatService RunContext for CLI vs server.
func buildRunContext(isCLI bool) chatsvc.RunContext {
	cwd := ""
	if isCLI {
		cwd, _ = os.Getwd()
	}
	return chatsvc.RunContext{
		ConfigHomeDir:        sbruntime.SlimeBotHomeDir(),
		ConfigDirDescription: sbruntime.DescribeConfigHome(),
		WorkingDir:           cwd,
		IsCLI:                isCLI,
	}
}

func configureSkillSources(core *Core, isCLI bool, workingDir string) {
	if core == nil || core.SkillRuntime == nil {
		return
	}
	sources := skillsvc.DefaultGlobalSkillSources()
	if isCLI {
		sources = append(sources, skillsvc.ProjectSkillSources(workingDir)...)
	}
	core.SkillRuntime.SetSources(sources)
}
