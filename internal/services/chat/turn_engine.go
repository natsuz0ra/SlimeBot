package chat

import (
	"context"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"slimebot/internal/constants"
	"slimebot/internal/domain"
	"slimebot/internal/logging"
	sandboxpolicy "slimebot/internal/sandbox"
	contextsvc "slimebot/internal/services/context"
	llmsvc "slimebot/internal/services/llm"
	usagesvc "slimebot/internal/services/usage"
	"slimebot/internal/tools"
)

type turnEngineCapabilities struct {
	localContext   bool
	skillLearning  bool
	memoryReview   bool
	idleCompaction bool
}

type turnEngine interface {
	capabilities() turnEngineCapabilities
	prepare(ctx context.Context, s *ChatService, state *chatTurnState, req ChatTurnRequest) error
	run(ctx context.Context, s *ChatService, turn *chatTurn, approvalMode string, callbacks AgentCallbacks) (*chatTurnResult, error)
	emptyAnswer() string
}

func (s *ChatService) resolveTurnEngine(session *domain.Session, modelID string) (turnEngine, error) {
	agentID, err := s.acpRoute(session, modelID)
	if err != nil {
		return nil, err
	}
	if agentID != "" {
		return externalACPTurnEngine{agentID: agentID}, nil
	}
	return localTurnEngine{}, nil
}

type localTurnEngine struct{}

func (localTurnEngine) capabilities() turnEngineCapabilities {
	return turnEngineCapabilities{localContext: true, skillLearning: true, memoryReview: true, idleCompaction: true}
}

func (localTurnEngine) emptyAnswer() string { return "The model returned no content." }

func (localTurnEngine) prepare(ctx context.Context, s *ChatService, state *chatTurnState, req ChatTurnRequest) error {
	model, err := s.ResolveModelRuntimeConfig(ctx, req.ModelID)
	if err != nil {
		return err
	}
	model.ThinkingLevel = req.ThinkingLevel
	if err := s.unbindACPForLocalTurn(ctx, state.session); err != nil {
		return err
	}

	var user *domain.Message
	if req.EditMessageID != "" {
		user, err = s.store.UpdateUserMessageAndPruneAfter(ctx, req.SessionID, req.EditMessageID, req.Content)
		if err != nil {
			return err
		}
		state.modelUser = historyToChatMessages([]domain.Message{*user}, nil)[0]
		_, body := domain.ParseReplyReference(user.Content)
		state.userContent = strings.TrimSpace(body)
		state.userMessage = user
	} else {
		state.attachments, err = s.resolveTurnAttachments(req.SessionID, req.AttachmentIDs)
		if err != nil {
			return err
		}
		ref, body := domain.ParseReplyReference(req.Content)
		state.userContent = body
		state.modelUser = llmsvc.ChatMessage{Role: "user"}
		if len(state.attachments) > 0 {
			parts, fallback := buildUserMessageContentParts(state.userContent, state.attachments, !model.VisionDisabled)
			state.modelUser.ContentParts = parts
			if len(parts) == 0 || len(fallback) > 0 {
				state.userContent = buildUserPromptWithAttachments(state.userContent, state.attachments)
			}
		}
		state.modelUser.Content = appendReplyContext(state.userContent, ref)
		if ref != nil && len(state.modelUser.ContentParts) > 0 {
			state.modelUser.ContentParts = replaceUserTextContentPart(state.modelUser.ContentParts, state.modelUser.Content)
		}
		user, err = s.persistUserMessage(ctx, req.SessionID, req.Content, req.DisplayContent, req.ReceivedAt, state.attachments)
		if err != nil {
			return err
		}
		state.userMessage = user
		// Retain the bytes under their content hash so history and live viewers can show previews.
		if err := s.uploads.Commit(state.attachments); err != nil {
			logging.Warn("attachment_retain_failed", "session", req.SessionID, "err", err)
		}
	}

	// Context and enabled MCP configuration can be loaded independently.
	var history contextBuildResult
	var mcps []domain.MCPConfig
	var contextErr, mcpErr error
	var prepareWG sync.WaitGroup
	prepareWG.Add(2)
	go func() {
		defer prepareWG.Done()
		history, contextErr = s.buildContextMessagesDetailed(ctx, req.SessionID, model)
	}()
	go func() {
		defer prepareWG.Done()
		if req.SandboxModeOverride != sandboxpolicy.ModeReadOnly {
			mcps, mcpErr = s.store.ListEnabledMCPConfigs(ctx)
		}
	}()
	prepareWG.Wait()
	if contextErr != nil {
		return contextErr
	}
	if mcpErr != nil {
		return mcpErr
	}

	if req.EditMessageID == "" {
		if len(state.modelUser.ContentParts) > 0 {
			overrideLatestUserTurnWithParts(history.messages, state.modelUser.Content, state.modelUser.ContentParts)
		} else if len(state.attachments) > 0 || strings.TrimSpace(req.DisplayContent) != "" {
			overrideLatestUserTurn(history.messages, state.modelUser.Content)
		}
	}
	state.userMessageID = user.ID
	state.modelConfig = model
	state.contextMessages = history.messages
	state.prefixOptions = history.prefixOptions
	state.prefixOptions.UserMessageID = user.ID
	state.prefixOptions.PlanMode = req.PlanMode
	state.prefixOptions.PlanGuidance = planModeGuidance
	state.contextUsage = history.usage
	state.contextCompacted = history.compactedNow
	state.enabledMCPConfigs = mcps
	return nil
}

func (localTurnEngine) run(ctx context.Context, s *ChatService, turn *chatTurn, approvalMode string, agentCallbacks AgentCallbacks) (*chatTurnResult, error) {
	req, state := turn.request, turn.state
	sessionID, requestID := req.SessionID, req.RequestID
	planMode, subagentModelID := req.PlanMode, req.SubagentModelID
	callbacks := turn.events
	ctx = s.withSessionCLIWorkspace(ctx, state.session)
	usageTracker := newContextUsageTracker(state.contextUsage, callbacks.OnContextUsage)
	requestTeamRuntime := newTeamRuntime(s.teamService, sessionID, requestID)
	activatedSkills := s.getSessionActivatedSkills(sessionID)
	previouslyActivated := make(map[string]struct{}, len(activatedSkills))
	for id := range activatedSkills {
		previouslyActivated[id] = struct{}{}
	}
	sandboxPolicy, err := s.resolveSandboxMode(ctx, req.SandboxModeOverride, state.session.WorkingDirectory)
	if err != nil {
		return nil, err
	}
	if constants.ClientSurfaceFromContext(ctx) != constants.ClientSurfaceCLI {
		ctx = sandboxpolicy.WithWorkingDirectory(ctx, state.session.WorkingDirectory)
	}
	ctx = usagesvc.WithScope(ctx, usagesvc.Scope{RootSessionID: sessionID, SessionID: sessionID, RequestID: requestID, WorkingDirectory: state.session.WorkingDirectory})

	finishCheckpoint, err := s.beginFileCheckpoint(ctx, state, requestID, sandboxPolicy)
	if err != nil {
		return nil, err
	}
	defer finishCheckpoint()

	ctx = tools.WithBackgroundObserver(ctx, s.backgroundObserver(ctx, state, subagentModelID, approvalMode, planMode))
	var cooperative *cooperativeLoop
	var allowed map[string]struct{}
	if req.SandboxModeOverride == sandboxpolicy.ModeReadOnly {
		// Prevent delegated work or external tools from bypassing a read-only run.
		allowed = map[string]struct{}{"file_read__read": {}, "grep__search": {}, "glob__find": {}, "context_read": {}}
	}
	if s.cooperative != nil && allowed == nil {
		var rootErr error
		beginRoot := s.cooperative.Runtime.BeginRoot
		if hasTurnDelivery(ctx) {
			beginRoot = s.cooperative.Runtime.BeginChatRoot
		}
		ctx, rootErr = beginRoot(ctx, sessionID, requestID)
		if rootErr != nil {
			return nil, rootErr
		}
		childModel := state.modelConfig
		if subagentModelID != "" {
			childModel, rootErr = s.ResolveModelRuntimeConfig(ctx, subagentModelID)
			if rootErr != nil {
				return nil, rootErr
			}
		}
		caller := subagentCaller(sessionID, requestID, approvalMode, planMode)
		caller.ThinkingLevel = state.modelConfig.ThinkingLevel
		if s.settingsStore != nil {
			if value, e := s.settingsStore.GetSetting(ctx, "SUBAGENT_MAX_DEPTH"); e == nil && value != "" {
				if n, e := strconv.Atoi(value); e == nil && n >= 0 && n <= 4 {
					caller.MaxDepth = n
				}
			}
		}
		cooperative = &cooperativeLoop{service: s.cooperative, caller: caller, model: childModel, workspace: state.session.WorkingDirectory, plan: planMode}
	}
	contextRun := state.contextRun
	if contextRun == nil {
		// Background continuations prepare their context inside the engine.
		contextRun, err = s.beginContextRun(ctx, sessionID, requestID, state)
		if err != nil {
			return nil, err
		}
		defer contextRun.Close()
	}
	if state.contextRequestID != "" {
		runtimeState, err := s.contextRuntimeState(ctx, sessionID)
		if err != nil {
			return nil, err
		}
		contextRun.SetRuntimeState(runtimeState)
	}
	contextRun.OnStatus = func(phase string) error {
		usage := state.contextUsage
		usage.State = phase
		if callbacks.OnContextUsage != nil {
			return callbacks.OnContextUsage(usage)
		}
		return nil
	}
	if cooperative != nil {
		agentCallbacks = s.cooperativeApprovals(ctx, cooperative.caller, requestID, agentCallbacks)
	}
	// History rows only keep attachment metadata; re-attach the newest retained images on the wire copy.
	var replayAttachments map[string][]domain.MessageAttachment
	if !state.modelConfig.VisionDisabled {
		replayAttachments = s.loadReplayAttachments(ctx, sessionID)
	}
	agentStart := time.Now()
	var planCompleted bool
	var latestUsage llmsvc.TokenUsage
	var generation time.Duration
	var outputTokens int
	usageComplete := true
	var allowRules []domain.ApprovalAllowRule
	if rawRules, rulesErr := s.store.GetSetting(ctx, constants.SettingApprovalAllowRules); rulesErr == nil {
		allowRules = parseApprovalAllowRules(rawRules)
	}
	answer, err := s.agent.RunAgentLoop(ctx, state.modelConfig, sessionID, state.contextMessages, state.enabledMCPConfigs, activatedSkills, agentCallbacks, AgentLoopOptions{
		allowBrowser:   state.session.Kind == domain.SessionKindChat && len(state.backgroundInput) == 0,
		PlatformOrigin: turn.request.PlatformOrigin,
		Cooperative:    cooperative,
		steering:       func() *turnInbox { v, _ := ctx.Value(turnInboxKey{}).(*turnInbox); return v }(),
		onBackgroundWake: func(wake backgroundWake) bool {
			return s.backgrounds().consumeWakeInTurn(sessionID, wake)
		},
		AllowedToolFunctions: allowed,
		ApprovalMode:         approvalMode,
		ApprovalAllowRules:   allowRules,
		PlanMode:             planMode,
		PlanComplete:         &planCompleted,
		SubagentModelID:      subagentModelID,
		LatestUsage:          &latestUsage,
		onGeneration: func(duration time.Duration, usage *llmsvc.TokenUsage) {
			generation += duration
			if usage != nil && usage.OutputTokens > 0 {
				outputTokens += usage.OutputTokens
			} else if duration > 0 {
				usageComplete = false
			}
		},
		OnProviderUsage: func(usage llmsvc.TokenUsage) error {
			return usageTracker.setUsedTokens(usage.InputContextTokens(state.modelConfig.Provider))
		},
		ContextRun: contextRun,
		PrepareWireMessages: func(messages []llmsvc.ChatMessage) []llmsvc.ChatMessage {
			return replayRetainedImages(messages, replayAttachments, sessionID, s.uploads.ReadPersisted, replayRecentImageCount)
		},
		OnPrepared: func(p contextsvc.Prepared) error {
			if p.CompactedAt == "" {
				p.CompactedAt = state.contextUsage.CompactedAt
			}
			usage := buildContextUsage(sessionID, state.modelConfig, p.Messages, nil, nil, state.contextUsage.IsCompacted || p.Compacted, p.CompactedAt)
			usage.CompactedUntilSeq = state.contextUsage.CompactedUntilSeq
			usage.InputBudget = p.Budget.HardInput
			usage.OutputReserve = p.Budget.Output
			usage.CompactionBeforeTokens = state.contextUsage.CompactionBeforeTokens
			usage.CompactionAfterTokens = state.contextUsage.CompactionAfterTokens
			usage.CompactionReason = state.contextUsage.CompactionReason
			if p.Compacted {
				untilSeq, err := s.store.ActiveContextCompactedUntilSeq(ctx, sessionID)
				if err != nil {
					return err
				}
				usage.CompactedUntilSeq = untilSeq
				usage.CompactionBeforeTokens = p.CompactionBeforeTokens
				usage.CompactionAfterTokens = p.CompactionAfterTokens
				usage.CompactionReason = p.Reason
			}
			usage.UsedTokens = p.InputTokens
			toolTokens := p.InputTokens - contextsvc.Estimate(p.Messages, nil)
			if toolTokens > 0 {
				usage.Layers = upsertContextLayerUsage(usage.Layers, "tools", toolTokens)
			}
			usage = normalizeContextUsagePercentages(usage)
			state.contextUsage = usage
			usageTracker.mu.Lock()
			usageTracker.usage = usage
			usageTracker.mu.Unlock()
			if callbacks.OnContextUsage != nil {
				if err := callbacks.OnContextUsage(usage); err != nil {
					return err
				}
			}
			if p.Compacted && callbacks.OnContextCompacted != nil {
				return callbacks.OnContextCompacted(usage)
			}
			return nil
		},
		SandboxPolicy: sandboxPolicy,
		teamRuntime:   requestTeamRuntime,
	})
	logging.Span("agent_loop", agentStart)
	state.activatedSkillIDs = state.activatedSkillIDs[:0]
	for id := range activatedSkills {
		if _, existed := previouslyActivated[id]; !existed {
			state.activatedSkillIDs = append(state.activatedSkillIDs, id)
		}
	}
	sort.Strings(state.activatedSkillIDs)
	s.mergeSessionActivatedSkills(sessionID, activatedSkills)
	var metrics *TurnMetrics
	if generation > 0 || outputTokens > 0 {
		metrics = &TurnMetrics{GenerationMs: generation.Milliseconds()}
		if usageComplete && outputTokens > 0 {
			metrics.OutputTokens = outputTokens
			if metrics.GenerationMs > 0 {
				metrics.TokensPerSecond = float64(outputTokens) / generation.Seconds()
			}
		}
	}
	return &chatTurnResult{
		metrics: metrics,
		answer:  answer, planCompleted: planCompleted,
		tokenUsage: nonZeroTokenUsage(latestUsage), teamRuntime: requestTeamRuntime,
	}, err
}
