package controller

import (
	"context"
	"mime/multipart"
	"sync"
	"time"

	acpclient "slimebot/internal/acp/client"
	"slimebot/internal/domain"
	"slimebot/internal/platforms"
	agentssvc "slimebot/internal/services/agents"
	chatsvc "slimebot/internal/services/chat"
	computersvc "slimebot/internal/services/computer"
	configsvc "slimebot/internal/services/config"
	memorysvc "slimebot/internal/services/memory"
	privacysvc "slimebot/internal/services/privacy"
	schedulesvc "slimebot/internal/services/schedule"
	sessionsvc "slimebot/internal/services/session"
	settingssvc "slimebot/internal/services/settings"
	skillsvc "slimebot/internal/services/skill"
	subagentsvc "slimebot/internal/services/subagent"
	"slimebot/internal/services/terminal"
	voicesvc "slimebot/internal/services/voice"
	"slimebot/internal/tools"
	"slimebot/internal/updater"
)

type sessionService interface {
	FindContent(context.Context, string, string) (domain.SessionContentSearch, error)
	Get(ctx context.Context, id string) (*domain.Session, error)
	Search(ctx context.Context, query, scope string, limit, offset int) (sessionsvc.SearchResult, error)
	List(ctx context.Context, limit int, offset int, query string) (sessionsvc.ListResult, error)
	Create(ctx context.Context, name string, workingDirectory ...string) (*domain.Session, error)
	Fork(ctx context.Context, sourceSessionID, upToMessageID, name string) (*domain.Session, error)
	RenameByUser(ctx context.Context, id, name string) error
	Delete(ctx context.Context, id string) error
	RollbackFromUserMessage(ctx context.Context, sessionID, messageID string) (*domain.Message, error)
	GetToolCallOutput(ctx context.Context, sessionID, messageID, toolCallID string) (string, error)
	GetMessageHistory(ctx context.Context, sessionID string, limit int, before *time.Time, beforeSeq *int64, after *time.Time, afterSeq *int64, opts ...sessionsvc.HistoryOptions) (sessionsvc.MessageHistoryPage, error)
	GetHistoryNav(ctx context.Context, sessionID string) ([]sessionsvc.HistoryNavItem, error)
	ListSessionAttachments(ctx context.Context, sessionID string) ([]domain.MessageAttachment, error)
	FindSessionAttachment(ctx context.Context, sessionID, attachmentID string) (*domain.MessageAttachment, error)
	ListSessionHTMLRenderIDs(ctx context.Context, sessionID string) ([]string, error)
}

type settingsService interface {
	Get(ctx context.Context) (*settingssvc.AppSettings, error)
	Update(ctx context.Context, input settingssvc.UpdateSettingsInput) error
	TestProxy(ctx context.Context, raw string) (*settingssvc.ProxyTestResult, error)
}

type memoryService interface {
	Snapshot(ctx context.Context) (memorysvc.Snapshot, error)
	Clear(ctx context.Context, target memorysvc.Target) (memorysvc.TargetState, error)
	RemoveIndex(ctx context.Context, target memorysvc.Target, index int) (memorysvc.TargetState, error)
}

type agentsInstructionsService interface {
	ReadGlobal(ctx context.Context) (agentssvc.File, error)
	UpdateGlobal(ctx context.Context, content string) error
}

type llmConfigService interface {
	List(ctx context.Context) ([]domain.LLMConfig, error)
	Create(ctx context.Context, input configsvc.LLMConfigCreateInput) (*domain.LLMConfig, error)
	Update(ctx context.Context, id string, input configsvc.LLMConfigInput) error
	Delete(ctx context.Context, id string) error
	ListProviders(ctx context.Context) ([]domain.LLMProvider, error)
	CreateProvider(ctx context.Context, input configsvc.LLMProviderInput) (*domain.LLMProvider, error)
	UpdateProvider(ctx context.Context, id string, input configsvc.LLMProviderInput) error
	DeleteProvider(ctx context.Context, id string) error
	DiscoverModels(ctx context.Context, providerID string) ([]configsvc.DiscoveredModel, error)
}

type mcpConfigService interface {
	List(ctx context.Context) ([]configsvc.MCPConfigView, error)
	ValidateConfig(raw string) error
	Create(ctx context.Context, input configsvc.MCPConfigInput) (*domain.MCPConfig, error)
	Update(ctx context.Context, id string, input configsvc.MCPConfigInput) error
	Delete(ctx context.Context, id string) error
	GetTools(ctx context.Context, id string) (*configsvc.MCPToolListResponse, error)
}

type messagePlatformConfigService interface {
	List(ctx context.Context) ([]domain.MessagePlatformConfig, error)
	Get(ctx context.Context, id string) (*domain.MessagePlatformConfig, error)
	Create(ctx context.Context, input configsvc.MessagePlatformConfigInput) (*domain.MessagePlatformConfig, error)
	Update(ctx context.Context, id string, input configsvc.MessagePlatformConfigInput) error
	Delete(ctx context.Context, id string) error
}

type skillPackageService interface {
	InstallFromZip(filename string, data []byte) (*domain.Skill, error)
}

type skillRuntimeService interface {
	ForCLIWorkspace(context.Context) *skillsvc.SkillRuntimeService
	ListSkills() ([]domain.Skill, error)
	DeleteSkillByID(id string) error
	SetSkillEnabled(id string, enabled bool) error
	InvalidateCatalog()
}

type chatUploadService interface {
	SaveFiles(sessionID string, files []*multipart.FileHeader) ([]chatsvc.UploadedAttachment, error)
	PersistedPath(sessionID, contentHash, name string) string
	ReadPersisted(sessionID, contentHash, name string) ([]byte, error)
	CopyRetainedAttachments(ctx context.Context, sourceID, forkID string, attachments []domain.MessageAttachment) error
	PurgeSession(sessionID string) error
	SweepSession(sessionID string, referenced []domain.MessageAttachment) error
}

type chatContextUsageService interface {
	GetContextUsage(ctx context.Context, sessionID string, modelID string) (chatsvc.ContextUsage, error)
	CompactContext(ctx context.Context, sessionID string, modelID string) (chatsvc.ContextCompactionResult, error)
}

type updateService interface {
	Check(ctx context.Context, force bool) (updater.CheckResult, error)
	Status(ctx context.Context) (updater.JobStatus, error)
	Apply(ctx context.Context, req updater.ApplyRequest) (updater.JobStatus, error)
}

// HTTPController wires REST handlers and request/response shaping.
type HTTPController struct {
	acpConfigs       *configsvc.ACPConfigService
	acpClient        *acpclient.Manager
	resetACP         func(context.Context, string) error
	sessionWorkbench sessionWorkbenchService
	terminal         *terminal.Manager
	terminalSettings terminalSettings
	voice            *voicesvc.Service
	skillPackage     skillPackageService
	skillRuntime     skillRuntimeService
	chatUploads      chatUploadService
	htmlRenders      *tools.HTMLRenderStore
	settings         settingsService
	memory           memoryService
	agents           agentsInstructionsService
	sessions         sessionService
	llmConfigs       llmConfigService
	mcpConfigs       mcpConfigService
	platforms        messagePlatformConfigService
	platformManager  *platforms.Manager
	platformConfigMu sync.Mutex
	daemonDBPath     string
	plans            planService
	chatUsage        chatContextUsageService
	schedule         *schedulesvc.Service
	cooperative      *subagentsvc.Service
	update           updateService
	privacy          *privacysvc.Service
	computer         *computersvc.Service
	backgroundTasks  backgroundTaskService
	taskCenter       taskCenterService
	usage            usageService
	checkpoints      fileCheckpointService

	browserSessionDiscard func(string) error
	forgetTurnLearning    func(string)
	publishSessionSync    func(string, string)
}

func (h *HTTPController) SetSessionSyncPublisher(publish func(string, string)) {
	h.publishSessionSync = publish
}

func (h *HTTPController) SetPlatformManager(manager *platforms.Manager) {
	h.platformManager = manager
}

// NewHTTPController constructs the HTTP controller with injected services.
func NewHTTPController(
	sessionsService sessionService,
	settingsService settingsService,
	llmConfigsService llmConfigService,
	mcpConfigsService mcpConfigService,
	platformsService messagePlatformConfigService,
	plansService planService,
	skillPackage skillPackageService,
	skillRuntime skillRuntimeService,
	chatUploads chatUploadService,
) *HTTPController {
	return &HTTPController{
		skillPackage: skillPackage,
		skillRuntime: skillRuntime,
		chatUploads:  chatUploads,
		settings:     settingsService,
		sessions:     sessionsService,
		llmConfigs:   llmConfigsService,
		mcpConfigs:   mcpConfigsService,
		platforms:    platformsService,
		plans:        plansService,
	}
}

func (h *HTTPController) SetChatContextUsageService(service chatContextUsageService) {
	h.chatUsage = service
}

func (h *HTTPController) SetAgentsInstructionsService(service agentsInstructionsService) {
	h.agents = service
}

func (h *HTTPController) SetUpdateService(service updateService) {
	h.update = service
}

func (h *HTTPController) SetMemoryService(service memoryService) {
	h.memory = service
}

func (h *HTTPController) SetScheduleService(service *schedulesvc.Service) { h.schedule = service }
func (h *HTTPController) SetPrivacyService(service *privacysvc.Service) {
	h.privacy = service
}

func (h *HTTPController) SetComputerService(service *computersvc.Service) {
	h.computer = service
}
