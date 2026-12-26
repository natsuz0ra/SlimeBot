package chat

import (
	"bytes"
	"context"
	"strings"
	"sync"
	"time"

	"slimebot/internal/constants"
	"slimebot/internal/domain"
	"slimebot/internal/mcp"
	agentruntime "slimebot/internal/runtime/agent"
	"slimebot/internal/runtime/workspace"
	sandboxpolicy "slimebot/internal/sandbox"
	agentssvc "slimebot/internal/services/agents"
	contextsvc "slimebot/internal/services/context"
	llmsvc "slimebot/internal/services/llm"
	memorysvc "slimebot/internal/services/memory"
	plansvc "slimebot/internal/services/plan"
	schedulesvc "slimebot/internal/services/schedule"
	skillsvc "slimebot/internal/services/skill"
	subagentsvc "slimebot/internal/services/subagent"
	teamsvc "slimebot/internal/services/team"
	usagesvc "slimebot/internal/services/usage"
	"slimebot/internal/tools"
)

type agentsInstructionsReader interface {
	ReadGlobal(ctx context.Context) (agentssvc.File, error)
	ReadProject(ctx context.Context, workingDir string) (string, error)
}

// ChatService orchestrates the chat flow: context, agent, uploads, and per-session skills.
type ChatService struct {
	acp                 acpTurnClient
	backgroundOnce      sync.Once
	background          *backgroundRuntime
	lifetime            context.Context
	stopTurns           context.CancelFunc
	turnInboxes         sync.Map // session ID -> active turn inbox
	store               domain.ChatStore
	settingsStore       domain.SettingsStore
	providerFactory     *llmsvc.Factory
	contexts            *contextsvc.Service
	agent               *AgentService
	memory              *memorysvc.Service
	schedule            *schedulesvc.Service
	skillRuntime        *skillsvc.SkillRuntimeService
	skillLearning       *skillsvc.LearningService
	planService         *plansvc.PlanService
	teamService         *teamsvc.Service
	cooperative         *subagentsvc.Service
	checkpoints         *workspace.CheckpointManager
	uploads             *ChatUploadService
	titleGen            *titleGenerator
	promptSuggestionGen *promptSuggestionGenerator
	turnsMu             sync.Mutex
	turns               map[string]bool
	idleCompactions     map[string]idleCompactionRequest
	idleCompactionRuns  map[string]*idleCompactionRun
	skillsMu            sync.Mutex
	skillsBySess        map[string]map[string]struct{}
	skillTouchedAt      map[string]time.Time
	promptMu            sync.RWMutex
	systemPrompt        string
	stablePrompt        string
	stableCatalog       string
	stableAgents        string

	runContext RunContext
	agents     agentsInstructionsReader

	contextHistoryRounds int

	learningMu         sync.Mutex
	learningSessions   map[string]*learningSession
	learningSlots      chan struct{}
	skillLearningMu    sync.Mutex
	skillLearningTurns map[string]time.Time
}

// withSessionCLIWorkspace scopes attached CLI turns to the saved session workspace.
func (s *ChatService) withSessionCLIWorkspace(ctx context.Context, session *domain.Session) context.Context {
	if !s.runContext.IsCLI && constants.ClientSurfaceFromContext(ctx) == constants.ClientSurfaceCLI {
		return sandboxpolicy.WithWorkingDirectory(ctx, session.WorkingDirectory)
	}
	return ctx
}

// chatStreamAccumulator collects the answer and its plan sections.
type chatStreamAccumulator struct {
	answerBuilder    bytes.Buffer
	narrationBuilder bytes.Buffer // plan mode: text before plan_start
	planBodyBuilder  bytes.Buffer // plan mode: text after plan_start
	planStarted      bool         // plan mode: set true when plan_start tool called
}

// ChatStreamResult is the outcome of one chat stream after persistence.
type ChatStreamResult struct {
	AssistantMessageID string
	Answer             string
	IsInterrupted      bool
	IsStopPlaceholder  bool
	SummaryUpdated     bool
	PushFailed         bool
	PushError          string
	ExecutionError     string // External ACP failure after partial output was saved.
	PlanID             string
	Narration          string // text before the first heading in plan mode
	PlanBody           string // text from the first heading onwards in plan mode
	SkillLearning      *SkillLearningNotice
	Metrics            *TurnMetrics
}

// ChatServiceDeps declares the complete chat composition. Store and
// ProviderFactory are the core dependencies; integrations are optional so
// focused tests and embedding surfaces can select only the capabilities they use.
type ChatServiceDeps struct {
	Store                domain.ChatStore
	SettingsStore        domain.SettingsStore
	ContextStore         contextsvc.Store
	AgentStore           domain.AgentStore
	ProviderFactory      *llmsvc.Factory
	MCPManager           *mcp.Manager
	SkillRuntime         *skillsvc.SkillRuntimeService
	SkillLearning        *skillsvc.LearningService
	Memory               *memorysvc.Service
	SessionSearch        tools.SessionSearchStore
	Computer             tools.ComputerService
	Schedule             *schedulesvc.Service
	Usage                *usagesvc.Service
	TeamService          *teamsvc.Service
	PlanService          *plansvc.PlanService
	FileCheckpoints      *workspace.CheckpointManager
	HTMLRenders          *tools.HTMLRenderStore
	Uploads              *ChatUploadService
	AgentsInstructions   agentsInstructionsReader
	ACPClient            acpTurnClient
	ContextHistoryRounds int
}

// NewChatServiceWithDeps constructs a fully wired ChatService without runtime
// capability detection or order-dependent setters.
func NewChatServiceWithDeps(deps ChatServiceDeps) *ChatService {
	s := &ChatService{
		store:                deps.Store,
		settingsStore:        deps.SettingsStore,
		providerFactory:      deps.ProviderFactory,
		skillRuntime:         deps.SkillRuntime,
		skillLearning:        deps.SkillLearning,
		memory:               deps.Memory,
		schedule:             deps.Schedule,
		teamService:          deps.TeamService,
		planService:          deps.PlanService,
		checkpoints:          deps.FileCheckpoints,
		uploads:              deps.Uploads,
		acp:                  deps.ACPClient,
		agents:               deps.AgentsInstructions,
		titleGen:             newTitleGenerator(deps.ProviderFactory, deps.Store),
		promptSuggestionGen:  newPromptSuggestionGenerator(deps.ProviderFactory),
		skillsBySess:         make(map[string]map[string]struct{}),
		turns:                make(map[string]bool),
		skillTouchedAt:       make(map[string]time.Time),
		learningSessions:     make(map[string]*learningSession),
		learningSlots:        make(chan struct{}, 2),
		contextHistoryRounds: constants.DefaultContextHistoryRounds,
	}
	s.lifetime, s.stopTurns = context.WithCancel(context.Background())
	if deps.ContextStore != nil {
		s.contexts = contextsvc.New(deps.ContextStore, deps.ProviderFactory)
	}
	s.agent = NewAgentService(deps.ProviderFactory, deps.MCPManager, deps.SkillRuntime)
	s.agent.SetSubagentHost(s)
	s.agent.settingsStore = deps.SettingsStore
	s.agent.SetMemoryService(deps.Memory)
	s.agent.sessionSearch = deps.SessionSearch
	s.agent.computer = deps.Computer
	s.agent.htmlRenders = deps.HTMLRenders
	s.agent.SetScheduleService(deps.Schedule)
	if deps.Usage != nil && deps.ProviderFactory != nil {
		deps.ProviderFactory.SetRequestObserver(deps.Usage.ObserveRequest)
	}
	if deps.AgentStore != nil {
		s.cooperative = subagentsvc.New(deps.AgentStore, agentruntime.New(deps.AgentStore, s.runCooperativeTurn))
		s.configureCooperative()
	}
	if deps.ContextHistoryRounds > 0 {
		s.SetContextHistoryRounds(deps.ContextHistoryRounds)
	}
	return s
}

// SetBrowserService wires the desktop-owned browser before the app starts.
func (s *ChatService) SetBrowserService(service tools.BrowserService) {
	s.agent.browser = service
}

// NewChatService is the legacy test-compatible constructor. New production
// composition should use NewChatServiceWithDeps and explicit capability stores.
func NewChatService(store domain.ChatStore, settingsStore domain.SettingsStore, providerFactory *llmsvc.Factory, mcpManager *mcp.Manager, skillRuntime *skillsvc.SkillRuntimeService) *ChatService {
	deps := ChatServiceDeps{
		Store: store, SettingsStore: settingsStore, ProviderFactory: providerFactory,
		MCPManager: mcpManager, SkillRuntime: skillRuntime,
	}
	if contextStore, ok := store.(contextsvc.Store); ok {
		deps.ContextStore = contextStore
	}
	if agentStore, ok := store.(domain.AgentStore); ok {
		deps.AgentStore = agentStore
	}
	return NewChatServiceWithDeps(deps)
}

func (s *ChatService) CleanupSecrets() error {
	return s.agent.secrets.cleanup()
}

func (s *ChatService) SetSkillLearningService(service *skillsvc.LearningService) {
	s.skillLearning = service
}

func (s *ChatService) SetMemoryService(service *memorysvc.Service) {
	s.memory = service
	if s.agent != nil {
		s.agent.SetMemoryService(service)
	}
}

func (s *ChatService) SetScheduleService(service *schedulesvc.Service) {
	s.schedule = service
	if s.agent != nil {
		s.agent.SetScheduleService(service)
	}
}

func (s *ChatService) SetPlatformDeliveryTargetLister(lister domain.PlatformDeliveryTargetLister) {
	s.agent.platformDeliveryTargets = lister
}

// SetContextHistoryRounds sets conversation history size in rounds (one round=user+assistant).
func (s *ChatService) SetContextHistoryRounds(rounds int) {
	if rounds < constants.ContextHistoryRoundMin {
		rounds = constants.ContextHistoryRoundMin
	}
	if rounds > constants.ContextHistoryRoundMax {
		rounds = constants.ContextHistoryRoundMax
	}
	s.contextHistoryRounds = rounds
}

// SetUploadService injects the upload staging service for one-turn consume/cleanup.
func (s *ChatService) SetUploadService(uploads *ChatUploadService) {
	s.uploads = uploads
}

// SetPlanService injects the plan service for plan mode file management.
func (s *ChatService) SetPlanService(ps *plansvc.PlanService) {
	s.planService = ps
}

func (s *ChatService) SetTeamService(service *teamsvc.Service) {
	s.teamService = service
}

// SetRunContext injects deployment/runtime info for the system prompt environment section.
func (s *ChatService) SetRunContext(ctx RunContext) {
	s.runContext = ctx
}

func (s *ChatService) SetAgentsInstructions(service agentsInstructionsReader) {
	s.agents = service
	s.promptMu.Lock()
	s.stablePrompt = ""
	s.stableCatalog = ""
	s.stableAgents = ""
	s.promptMu.Unlock()
}

// getSessionActivatedSkills returns a copy of activated skills for the session.
func (s *ChatService) getSessionActivatedSkills(sessionID string) map[string]struct{} {
	if strings.TrimSpace(sessionID) == "" {
		return map[string]struct{}{}
	}
	s.skillsMu.Lock()
	defer s.skillsMu.Unlock()
	if s.skillsBySess == nil {
		s.skillsBySess = make(map[string]map[string]struct{})
	}
	if s.skillTouchedAt == nil {
		s.skillTouchedAt = make(map[string]time.Time)
	}
	current := s.skillsBySess[sessionID]
	s.skillTouchedAt[sessionID] = time.Now()
	copyMap := make(map[string]struct{}, len(current))
	for name := range current {
		copyMap[name] = struct{}{}
	}
	return copyMap
}

// mergeSessionActivatedSkills merges newly activated skills and evicts LRU sessions if needed.
func (s *ChatService) mergeSessionActivatedSkills(sessionID string, activated map[string]struct{}) {
	if strings.TrimSpace(sessionID) == "" || len(activated) == 0 {
		return
	}
	s.skillsMu.Lock()
	defer s.skillsMu.Unlock()
	if s.skillsBySess == nil {
		s.skillsBySess = make(map[string]map[string]struct{})
	}
	if s.skillTouchedAt == nil {
		s.skillTouchedAt = make(map[string]time.Time)
	}
	existing := s.skillsBySess[sessionID]
	if existing == nil {
		existing = make(map[string]struct{}, len(activated))
		s.skillsBySess[sessionID] = existing
	}
	for name := range activated {
		existing[name] = struct{}{}
	}
	s.skillTouchedAt[sessionID] = time.Now()
	if len(s.skillsBySess) > 1024 {
		s.evictOldSkillsSessionsLocked(256)
	}
}

// evictOldSkillsSessionsLocked evicts least-recently-used skill sessions; caller holds skillsMu.
func (s *ChatService) evictOldSkillsSessionsLocked(maxEvict int) {
	for i := 0; i < maxEvict && len(s.skillTouchedAt) > 0; i++ {
		var oldestSession string
		var oldestTime time.Time
		for sessionID, touchedAt := range s.skillTouchedAt {
			if oldestSession == "" || touchedAt.Before(oldestTime) {
				oldestSession = sessionID
				oldestTime = touchedAt
			}
		}
		if oldestSession == "" {
			return
		}
		delete(s.skillsBySess, oldestSession)
		delete(s.skillTouchedAt, oldestSession)
	}
}

// getSystemPromptCached returns the in-memory system prompt cache.
func (s *ChatService) getSystemPromptCached() string {
	s.promptMu.RLock()
	defer s.promptMu.RUnlock()
	return s.systemPrompt
}

// setSystemPromptCached updates the in-memory system prompt cache.
func (s *ChatService) setSystemPromptCached(prompt string) {
	s.promptMu.Lock()
	defer s.promptMu.Unlock()
	s.systemPrompt = prompt
}

// getStableSystemPromptCached returns the stable system prompt and skill catalog snapshot.
func (s *ChatService) getStableSystemPromptCached() (prompt string, catalog string, agents string) {
	s.promptMu.RLock()
	defer s.promptMu.RUnlock()
	return s.stablePrompt, s.stableCatalog, s.stableAgents
}

// setStableSystemPromptCached updates stable system prompt and catalog snapshot.
func (s *ChatService) setStableSystemPromptCached(prompt string, catalog string, agents string) {
	s.promptMu.Lock()
	defer s.promptMu.Unlock()
	s.stablePrompt = prompt
	s.stableCatalog = catalog
	s.stableAgents = agents
}

func (s *ChatService) acquireTurn(session string) (func(), error) {
	return s.acquireTurnWithContext(context.Background(), session)
}

// acquireTurnWithContext preempts only idle maintenance. Ordinary turns keep
// their existing fail-fast mutual exclusion, while foreground work never has
// to wait for a full idle summarization request.
func (s *ChatService) acquireTurnWithContext(ctx context.Context, session string) (func(), error) {
	for {
		s.turnsMu.Lock()
		if idle := s.idleCompactionRuns[session]; idle != nil {
			idle.cancel()
			done := idle.done
			s.turnsMu.Unlock()
			select {
			case <-done:
				continue
			case <-ctx.Done():
				return nil, ctx.Err()
			}
		}
		if s.turns[session] {
			s.turnsMu.Unlock()
			return nil, ErrTurnBusy
		}
		if s.cooperative != nil {
			if _, _, ok := s.cooperative.Runtime.CurrentRoot(session); ok {
				s.turnsMu.Unlock()
				return nil, ErrTurnBusy
			}
		}
		s.turns[session] = true
		s.turnsMu.Unlock()
		return func() {
			s.turnsMu.Lock()
			delete(s.turns, session)
			s.turnsMu.Unlock()
			s.startIdleCompaction(session)
		}, nil
	}
}
