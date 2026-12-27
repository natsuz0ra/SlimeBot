package chat

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"slimebot/internal/apperrors"
	"slimebot/internal/constants"
	"slimebot/internal/domain"
	"slimebot/internal/logging"
	"slimebot/internal/mcp"
	sandboxpolicy "slimebot/internal/sandbox"
	contextsvc "slimebot/internal/services/context"
	llmsvc "slimebot/internal/services/llm"
	"slimebot/internal/tools"
	prompts "slimebot/prompts"
)

// RunContext holds deployment/runtime info for the Runtime Environment section of the system prompt.
// Built once at startup and treated as immutable.
type RunContext struct {
	// ConfigHomeDir is the absolute path to ~/.slimebot.
	ConfigHomeDir string
	// ConfigDirDescription is a human-readable listing of the config dir (computed at startup).
	ConfigDirDescription string
	// WorkingDir is the CLI cwd; empty in server mode.
	WorkingDir string
	// IsCLI is true when running the CLI headless backend.
	IsCLI bool
}

type contextCompressionResult struct {
	messages       []llmsvc.ChatMessage
	compacted      bool
	compactedNow   bool
	compactedAt    string
	meterTools     []llmsvc.ToolDef
	meterConfig    *llmsvc.ModelRuntimeConfig
	lastCheckpoint *domain.ContextCheckpoint
	lastAttempt    *domain.ContextCheckpoint
	cooldownUntil  *time.Time
}

type contextBuildResult struct {
	messages      []llmsvc.ChatMessage
	prefixOptions contextsvc.PrefixOptions
	usage         ContextUsage
	compactedNow  bool
}

// BuildContextMessages builds the full message list for the model.
func (s *ChatService) BuildContextMessages(ctx context.Context, sessionID string, modelConfig llmsvc.ModelRuntimeConfig) ([]llmsvc.ChatMessage, error) {
	result, err := s.buildContextMessagesDetailed(ctx, sessionID, modelConfig)
	if err != nil {
		return nil, err
	}
	return result.messages, nil
}

func (s *ChatService) BuildContextUsage(ctx context.Context, sessionID string, modelConfig llmsvc.ModelRuntimeConfig) (ContextUsage, error) {
	result, err := s.buildContextMessagesDetailed(ctx, sessionID, modelConfig)
	if err != nil {
		return ContextUsage{}, err
	}
	return result.usage, nil
}

func (s *ChatService) GetContextUsage(ctx context.Context, sessionID string, modelID string) (ContextUsage, error) {
	usage, _, err := s.GetContextUsageDetailed(ctx, sessionID, modelID)
	return usage, err
}

func (s *ChatService) GetContextUsageDetailed(ctx context.Context, sessionID string, modelID string) (ContextUsage, bool, error) {
	llmConfig, err := s.ResolveLLMConfig(ctx, modelID)
	if err != nil {
		return ContextUsage{}, false, err
	}
	result, err := s.buildContextMessagesDetailed(ctx, sessionID, runtimeConfigFromLLMConfig(llmConfig))
	if err != nil {
		return ContextUsage{}, false, err
	}
	return result.usage, result.compactedNow, nil
}

// A negative limit explicitly reads all history; never silently omit the newest input.
const contextCompressionMaxMessages = -1

// buildContextMessages loads context prefix and history in parallel, then orders stable prefix -> dynamic tail -> optional compact summary -> history.
func (s *ChatService) buildContextMessages(ctx context.Context, sessionID string, modelConfig llmsvc.ModelRuntimeConfig) ([]llmsvc.ChatMessage, error) {
	result, err := s.buildContextMessagesDetailed(ctx, sessionID, modelConfig)
	if err != nil {
		return nil, err
	}
	return result.messages, nil
}

func (s *ChatService) buildContextMessagesDetailed(ctx context.Context, sessionID string, modelConfig llmsvc.ModelRuntimeConfig) (contextBuildResult, error) {
	if llmsvc.PrivacyScopeFromContext(ctx).SessionID == "" {
		ctx = llmsvc.WithPrivacyScope(ctx, sessionID, "", "context")
	}
	buildStart := time.Now()
	parallelStart := time.Now()
	var (
		snapshot    domain.ContextSnapshot
		history     []domain.Message
		toolRecords []domain.ToolCallRecord
		loadErr     error
		histErr     error
		toolErr     error
	)
	var wg sync.WaitGroup
	wg.Add(2)
	go func() {
		defer wg.Done()
		if store, ok := s.store.(contextsvc.Store); ok {
			snapshot, loadErr = store.GetContextSnapshot(ctx, sessionID)
		}
	}()
	go func() {
		defer wg.Done()
		var err error
		history, err = s.store.ListAllSessionMessages(ctx, sessionID, contextCompressionMaxMessages)
		histErr = err
	}()
	wg.Wait()
	logging.Span("context_parallel_system_history", parallelStart)
	if loadErr != nil {
		return contextBuildResult{}, loadErr
	}
	if histErr != nil {
		return contextBuildResult{}, histErr
	}
	assistantIDs := assistantMessageIDs(history)
	if len(assistantIDs) > 0 {
		toolRecords, toolErr = s.store.ListSessionToolCallRecordsByAssistantMessageIDs(ctx, sessionID, assistantIDs)
		if toolErr != nil {
			return contextBuildResult{}, toolErr
		}
	}

	msgs, prefixOptions, err := s.sessionContextPrefix(ctx, sessionID, snapshot.Head)
	if err != nil {
		return contextBuildResult{}, err
	}

	runtimeState, err := s.contextRuntimeState(ctx, sessionID)
	if err != nil {
		return contextBuildResult{}, err
	}
	compression, err := s.applyContextCompression(snapshot, modelConfig, history, toolRecords, runtimeState)
	if err != nil {
		return contextBuildResult{}, err
	}
	msgs = append(msgs, compression.messages...)
	mode := "full_history"
	if compression.compacted {
		mode = "compact_summary_plus_recent"
	}
	meterConfig := modelConfig
	meterTools := compression.meterTools
	if compression.meterConfig != nil {
		meterConfig = *compression.meterConfig
	} else if s.agent != nil {
		// Built-in definitions can be read without connecting to MCP or invoking a model.
		meterTools, _, _, err = s.agent.buildRuntimeToolDefs(ctx, nil, 0, false)
		if err != nil {
			return contextBuildResult{}, err
		}
		meterTools = append(meterTools, contextReadToolDef())
	}
	usage := buildContextUsage(sessionID, meterConfig, msgs, history, toolRecords, compression.compacted, compression.compactedAt, meterTools)
	usage.CompactedUntilSeq = snapshot.CompactedUntilSeq
	usage.UsedTokens = contextsvc.Estimate(msgs, meterTools)
	cp := compression.lastCheckpoint
	if compression.lastAttempt != nil {
		cp = compression.lastAttempt
	}
	if cp != nil {
		usage.CompactionBeforeTokens = cp.BeforeTokens
		usage.CompactionAfterTokens = cp.AfterTokens
		usage.CompactionReason = cp.Reason
		usage.CompactionDurationMs = max(0, cp.UpdatedAt.Sub(cp.CreatedAt).Milliseconds())
		if cp.Status == "failed" || cp.Status == "interrupted" {
			usage.CompactionFailure = cp.Failure
		}
	}
	if compression.cooldownUntil != nil && time.Now().Before(*compression.cooldownUntil) {
		usage.State = "cooldown"
	}
	usage = normalizeContextUsagePercentages(usage)
	logging.Info(
		"chat_context_ready",
		"session", sessionID,
		"history_messages", len(history),
		"history_rounds", s.contextHistoryRounds,
		"mode", mode,
		"cost_ms", time.Since(buildStart).Milliseconds(),
	)
	logging.Span("context_build_total", buildStart)
	return contextBuildResult{messages: msgs, prefixOptions: prefixOptions, usage: usage, compactedNow: compression.compactedNow}, nil
}

func (s *ChatService) buildStableContextPrefix(ctx context.Context) ([]llmsvc.ChatMessage, error) {
	systemPrompt, err := s.loadStableSystemPrompt(ctx)
	if err != nil {
		return nil, err
	}
	return []llmsvc.ChatMessage{{Role: "system", Content: systemPrompt, ContextLayer: "system"}}, nil
}

func (s *ChatService) buildDynamicContextTail(ctx context.Context, sessionID string) ([]llmsvc.ChatMessage, error) {
	ctx, workingDirectory, err := s.contextWorkspace(ctx, sessionID)
	if err != nil {
		return nil, err
	}
	catalog, memory, err := s.liveContextCatalogAndMemory(ctx)
	if err != nil {
		return nil, err
	}
	return s.buildContextTail(ctx, workingDirectory, catalog, memory)
}

func (s *ChatService) contextWorkspace(ctx context.Context, sessionID string) (context.Context, string, error) {
	workingDirectory := s.runContext.WorkingDir
	if !s.runContext.IsCLI && sessionID != "" {
		workingDirectory = ""
		session, err := s.store.GetSessionByID(ctx, sessionID)
		if err != nil && !errors.Is(err, apperrors.ErrNotFound) {
			return ctx, "", err
		}
		if session != nil {
			ctx = s.withSessionCLIWorkspace(ctx, session)
			workingDirectory = session.WorkingDirectory
		}
		if workingDirectory == "" && constants.ClientSurfaceFromContext(ctx) == constants.ClientSurfaceCLI {
			workingDirectory = sandboxpolicy.WorkingDirectoryFromContext(ctx)
		}
	}
	return ctx, workingDirectory, nil
}

func (s *ChatService) sessionContextPrefix(ctx context.Context, sessionID string, head domain.ContextHead) ([]llmsvc.ChatMessage, contextsvc.PrefixOptions, error) {
	ctx, directory, err := s.contextWorkspace(ctx, sessionID)
	if err != nil {
		return nil, contextsvc.PrefixOptions{}, err
	}
	catalog, memory, err := s.liveContextCatalogAndMemory(ctx)
	if err != nil {
		return nil, contextsvc.PrefixOptions{}, err
	}
	surface := constants.ClientSurfaceFromContext(ctx)
	platform := constants.MessagingPlatformFromContext(ctx)
	policy := constants.ReplyPolicyFromContext(ctx)
	build := func(ctx context.Context, prefix []llmsvc.ChatMessage, catalog, memory string) ([]llmsvc.ChatMessage, error) {
		tail, err := s.buildContextTail(ctx, directory, catalog, memory)
		if err != nil {
			return nil, err
		}
		return append(prefix, tail...), nil
	}
	options := contextsvc.PrefixOptions{
		WorkingDirectory: directory, Surface: surface, Style: responseStyleHint(ctx), Memory: memory, Skills: catalog,
		Rebuild: func(rebuildCtx context.Context) ([]llmsvc.ChatMessage, error) {
			rebuildCtx = constants.WithClientSurface(rebuildCtx, surface)
			rebuildCtx = constants.WithMessagingPlatform(rebuildCtx, platform)
			rebuildCtx = constants.WithReplyPolicy(rebuildCtx, policy)
			rebuildCtx, _, err := s.contextWorkspace(rebuildCtx, sessionID)
			if err != nil {
				return nil, err
			}
			catalog, memory, err := s.liveContextCatalogAndMemory(rebuildCtx)
			if err != nil {
				return nil, err
			}
			prefix, err := s.buildStableContextPrefix(rebuildCtx)
			if err != nil {
				return nil, err
			}
			return build(rebuildCtx, prefix, catalog, memory)
		},
	}
	stable, err := s.buildStableContextPrefix(ctx)
	if err != nil {
		return nil, contextsvc.PrefixOptions{}, err
	}
	if frozen, ok := contextsvc.FrozenPrefix(head, directory, stable[0].Content); ok {
		options.LoadedFrozen = true
		return frozen, options, nil
	}
	prefix, err := build(ctx, stable, catalog, memory)
	return prefix, options, err
}

func (s *ChatService) buildContextTail(ctx context.Context, workingDirectory, catalog, memory string) ([]llmsvc.ChatMessage, error) {
	messages := make([]llmsvc.ChatMessage, 0, 4)
	if workingDirectory != "" && s.agents != nil {
		content, err := s.agents.ReadProject(ctx, workingDirectory)
		if err != nil {
			return nil, err
		}
		if strings.TrimSpace(content) != "" {
			projectPrompt := "# AGENTS.md instructions for " + workingDirectory + "\n\n<INSTRUCTIONS>\n" + strings.TrimSpace(content) + "\n</INSTRUCTIONS>"
			messages = append(messages, llmsvc.ChatMessage{Role: "system", Content: projectPrompt, ContextLayer: "project"})
		}
	}
	if catalog != "" {
		messages = append(messages, llmsvc.ChatMessage{Role: "system", Content: catalog, ContextLayer: "skill_catalog"})
	}
	if memory != "" {
		messages = append(messages, llmsvc.ChatMessage{Role: "system", Content: memory, ContextLayer: "memory"})
	}
	runtimePrompt := strings.Join(nonEmptyStrings(s.buildRuntimeEnvironmentPrompt(workingDirectory), responseStyleHint(ctx)), "\n\n")
	messages = append(messages, llmsvc.ChatMessage{Role: "system", Content: runtimePrompt, ContextLayer: "runtime"})
	return messages, nil
}

func (s *ChatService) liveContextCatalogAndMemory(ctx context.Context) (catalog, memory string, err error) {
	if runtime := s.skillRuntime.ForCLIWorkspace(ctx); runtime != nil {
		catalog, _, err = runtime.BuildLiveCatalogPrompt()
		if err != nil {
			return "", "", err
		}
	}
	if s.memory != nil {
		memory, err = s.memory.FormatForSystemPrompt(ctx)
		if err != nil {
			return "", "", err
		}
	}
	return strings.TrimSpace(catalog), strings.TrimSpace(memory), nil
}

func responseStyleHint(ctx context.Context) string {
	switch constants.ClientSurfaceFromContext(ctx) {
	case constants.ClientSurfaceMessaging:
		hint := "You are replying on a messaging platform. Keep paragraphs short and easy to scan on a phone.\nUse tight bullet points in place of wide Markdown tables or deeply nested headings. Omit filler.\nThe user cannot see live tool calls here."
		const directReply = " For simple single-step tasks, reply directly."
		platform := constants.MessagingPlatformFromContext(ctx)
		if platform == "qqbot" {
			hint += directReply + "\nQQ Bot usually delivers plain text. Use simple lists and write any essential URLs explicitly. For slow or multi-step tasks, give at most one short progress update. Include all essential results in the final answer."
			policy := constants.ReplyPolicyFromContext(ctx)
			if policy.PassiveLimit == 0 {
				return hint
			}
			hint += fmt.Sprintf("\nSlimeBot budgets %d passive replies per incoming message in this chat, valid for 60 minutes. Progress, approvals and answer fragments share this budget. SlimeBot handles splitting and counting automatically. Do not split the answer yourself. Scheduled deliveries to QQ direct and group chats use native push independently of this budget and the continuation setting. They need no recent incoming message but remain subject to QQ permissions and rate limits.", policy.PassiveLimit)
			if policy.ProactiveContinuation {
				return hint + " Proactive continuation is enabled. Give a complete final answer. If the passive reply expires or the budget runs out, SlimeBot can proactively send only the remaining final answer to this chat, subject to QQ permissions and rate limits."
			}
			return hint + " Proactive continuation is disabled. Lead with the conclusion and keep the final answer concise because excess text may be truncated."
		}
		hint += " For multi-step or slow tool-using tasks, write brief one-line progress updates before the first major tool phase and between major phases. Say what you are checking, what you found, or what comes next." + directReply
		switch platform {
		case "weixin", "wecom_callback", "bluebubbles", "line", "signal", "email", "yuanbao", "sms", "irc", "homeassistant":
			return hint + "\nThis destination displays plain text. Use line breaks and simple lists, and write any essential URLs explicitly."
		case "slack":
			return hint + "\nUse standard Markdown for emphasis, code and links. SlimeBot converts it to Slack mrkdwn."
		case "whatsapp", "whatsapp_cloud":
			return hint + "\nUse standard Markdown for short inline emphasis and code. SlimeBot converts it for WhatsApp. Keep links simple."
		case "google_chat":
			return hint + "\nUse standard Markdown for emphasis, code and links. SlimeBot converts it for Google Chat."
		case "telegram", "matrix", "feishu", "discord", "mattermost", "dingtalk", "wecom", "teams", "ntfy", "simplex":
			return hint + "\nUse standard Markdown for emphasis, short code blocks and links."
		default:
			return hint
		}
	case constants.ClientSurfaceScheduled:
		return "You are running a scheduled task. Write concise, push-ready output without a conversational preamble.\nFollow any explicit instruction to suppress delivery."
	default:
		return "Use concise Markdown. Use clear file paths and code blocks when relevant."
	}
}

func nonEmptyStrings(values ...string) []string {
	result := make([]string, 0, len(values))
	for _, value := range values {
		if trimmed := strings.TrimSpace(value); trimmed != "" {
			result = append(result, trimmed)
		}
	}
	return result
}

// Projection is read-only. Actual compaction happens after all runtime input and tool definitions are known.
func (s *ChatService) applyContextCompression(snapshot domain.ContextSnapshot, modelConfig llmsvc.ModelRuntimeConfig, history []domain.Message, toolRecords []domain.ToolCallRecord, runtime contextsvc.RuntimeState) (contextCompressionResult, error) {
	fallback := historyToChatMessages(history, toolRecords)
	if len(snapshot.Entries) == 0 {
		return contextCompressionResult{messages: fallback}, nil
	}
	if s.contexts != nil && !s.contexts.Enabled() {
		snapshot.Checkpoints = nil
	}
	known := map[string]bool{}
	for _, e := range snapshot.Entries {
		if e.SourceMessageID != "" {
			known[e.SourceMessageID] = true
		}
	}
	// New UI messages are merged into a temporary projection; this performs no migration or writes.
	id := int64(-1)
	for _, m := range history {
		if known[m.ID] {
			continue
		}
		for _, cm := range historyToChatMessages([]domain.Message{m}, toolRecordsForHistory([]domain.Message{m}, toolRecords)) {
			b, err := json.Marshal(cm)
			if err != nil {
				return contextCompressionResult{}, err
			}
			kind := cm.Role
			if m.Role == "user" {
				kind = "direct_user"
			} else if cm.Role == "user" {
				kind = "tool_artifact"
			}
			snapshot.Entries = append(snapshot.Entries, domain.ContextEntry{ID: id, MessageSeq: m.Seq, Payload: string(b), SourceKind: kind})
			id--
		}
	}
	messages, compacted, at, err := contextsvc.SnapshotViewWithState(snapshot, nil, runtime)
	if err != nil {
		return contextCompressionResult{}, err
	}
	result := contextCompressionResult{messages: messages, compacted: compacted, compactedAt: at, lastAttempt: snapshot.LastAttempt, cooldownUntil: snapshot.Head.CompactionCooldownUntil}
	for _, cp := range snapshot.Checkpoints {
		if result.lastCheckpoint == nil || cp.UpdatedAt.After(result.lastCheckpoint.UpdatedAt) {
			latest := cp
			result.lastCheckpoint = &latest
		}
	}
	if snapshot.Head.LastConfigID == modelConfig.ConfigID && snapshot.Head.LastModel == modelConfig.Model && snapshot.Head.LastWindow == modelConfig.ContextSize && snapshot.Head.LastToolsJSON != "" {
		if json.Unmarshal([]byte(snapshot.Head.LastToolsJSON), &result.meterTools) == nil {
			cfg := modelConfig
			cfg.SetOutputLimit(snapshot.Head.LastOutputReserve)
			result.meterConfig = &cfg
		}
	}
	return result, nil
}

func buildContextUsage(sessionID string, modelConfig llmsvc.ModelRuntimeConfig, messages []llmsvc.ChatMessage, history []domain.Message, toolRecords []domain.ToolCallRecord, compacted bool, compactedAt string, toolDefs ...[]llmsvc.ToolDef) ContextUsage {
	total := modelConfig.ContextSize
	if total <= 0 {
		total = constants.DefaultContextSize
	}
	used := estimateChatMessagesTokens(messages)
	usedPercent := 0
	if total > 0 {
		usedPercent = int(float64(used)*100/float64(total) + 0.5)
	}
	if usedPercent < 0 {
		usedPercent = 0
	}
	if usedPercent > 100 {
		usedPercent = 100
	}
	budget, _ := contextsvc.RequestBudget(modelConfig)
	var tools []llmsvc.ToolDef
	if len(toolDefs) > 0 {
		tools = toolDefs[0]
	}
	return ContextUsage{
		InputBudget: budget.HardInput, OutputReserve: budget.Output, Source: "estimated",
		SessionID:        sessionID,
		ModelConfigID:    strings.TrimSpace(modelConfig.ConfigID),
		UsedTokens:       used,
		TotalTokens:      total,
		UsedPercent:      usedPercent,
		AvailablePercent: 100 - usedPercent,
		IsCompacted:      compacted,
		CompactedAt:      compactedAt,
		Layers:           buildContextLayerUsage(messages, tools),
	}
}

func buildContextLayerUsage(messages []llmsvc.ChatMessage, tools []llmsvc.ToolDef) []ContextLayerUsage {
	order := []string{"system", "project", "tools", "skill_catalog", "memory", "runtime", "compaction", "recent_conversation", "current_turn", "runtime_state"}
	counts := make(map[string]int, len(order))
	latestUser := -1
	for i, message := range messages {
		if message.Role == "user" && !strings.HasPrefix(message.Content, "[Historical context checkpoint:") && message.ContextLayer != "runtime_state" {
			latestUser = i
		}
	}
	for i, message := range messages {
		layer := message.ContextLayer
		if layer == "" {
			switch {
			case strings.HasPrefix(message.Content, "[Historical context checkpoint:"):
				layer = "compaction"
			case i >= latestUser && latestUser >= 0:
				layer = "current_turn"
			default:
				layer = "recent_conversation"
			}
		}
		counts[layer] += contextsvc.Estimate([]llmsvc.ChatMessage{message}, nil) - 3
	}
	if len(tools) > 0 {
		counts["tools"] = contextsvc.Estimate(nil, tools) - 3
	}
	// Account for the fixed protocol overhead instead of hiding it from the total.
	accounted := 0
	for _, tokens := range counts {
		accounted += tokens
	}
	if overhead := contextsvc.Estimate(messages, tools) - accounted; overhead > 0 {
		counts["recent_conversation"] += overhead
	}
	layers := make([]ContextLayerUsage, 0, len(order))
	for _, layer := range order {
		if counts[layer] > 0 {
			layers = append(layers, ContextLayerUsage{Layer: layer, Tokens: counts[layer]})
		}
	}
	return layers
}

func upsertContextLayerUsage(layers []ContextLayerUsage, layer string, tokens int) []ContextLayerUsage {
	for i := range layers {
		if layers[i].Layer == layer {
			layers[i].Tokens = tokens
			return layers
		}
	}
	result := append([]ContextLayerUsage{}, layers...)
	for i, item := range result {
		if item.Layer == "recent_conversation" || item.Layer == "current_turn" || item.Layer == "runtime_state" {
			result = append(result[:i], append([]ContextLayerUsage{{Layer: layer, Tokens: tokens}}, result[i:]...)...)
			return result
		}
	}
	return append(result, ContextLayerUsage{Layer: layer, Tokens: tokens})
}

func nonZeroTokenUsage(usage llmsvc.TokenUsage) *llmsvc.TokenUsage {
	if usage.IsZero() {
		return nil
	}
	return &usage
}

func historyToChatMessages(history []domain.Message, toolRecords []domain.ToolCallRecord) []llmsvc.ChatMessage {
	recordsByAssistantID := topLevelToolRecordsByAssistantID(toolRecords)
	msgs := make([]llmsvc.ChatMessage, 0, len(history)+len(toolRecords))
	for _, item := range history {
		messageContent := item.Content
		if item.Role == "user" {
			ref, body := domain.ParseReplyReference(messageContent)
			if len(item.Attachments) > 0 {
				body = buildHistoryMessageWithAttachments(body, item.Attachments)
			}
			messageContent = appendReplyContext(body, ref)
		}
		if item.Role == "assistant" {
			messageContent = StripContentMarkers(messageContent)
			if records := recordsByAssistantID[item.ID]; len(records) > 0 {
				assistantToolMsg, toolMsgs, ok := buildHistoricalToolReplay(records)
				if ok {
					msgs = append(msgs, assistantToolMsg)
					msgs = append(msgs, toolMsgs...)
					if strings.TrimSpace(messageContent) != "" {
						msgs = append(msgs, llmsvc.ChatMessage{Role: item.Role, Content: messageContent})
					}
					continue
				}
			}
		}
		msgs = append(msgs, llmsvc.ChatMessage{Role: item.Role, Content: messageContent})
	}
	return msgs
}

func assistantMessageIDs(history []domain.Message) []string {
	ids := make([]string, 0, len(history))
	for _, item := range history {
		if item.Role == "assistant" && strings.TrimSpace(item.ID) != "" {
			ids = append(ids, strings.TrimSpace(item.ID))
		}
	}
	return ids
}

func toolRecordsForHistory(history []domain.Message, records []domain.ToolCallRecord) []domain.ToolCallRecord {
	if len(history) == 0 || len(records) == 0 {
		return nil
	}
	ids := make(map[string]struct{}, len(history))
	for _, item := range history {
		if item.Role == "assistant" && strings.TrimSpace(item.ID) != "" {
			ids[strings.TrimSpace(item.ID)] = struct{}{}
		}
	}
	filtered := make([]domain.ToolCallRecord, 0, len(records))
	for _, record := range records {
		if record.AssistantMessageID == nil {
			continue
		}
		if _, ok := ids[strings.TrimSpace(*record.AssistantMessageID)]; ok {
			filtered = append(filtered, record)
		}
	}
	return filtered
}

func topLevelToolRecordsByAssistantID(records []domain.ToolCallRecord) map[string][]domain.ToolCallRecord {
	byAssistantID := make(map[string][]domain.ToolCallRecord)
	for _, record := range records {
		if record.AssistantMessageID == nil || strings.TrimSpace(*record.AssistantMessageID) == "" {
			continue
		}
		if strings.TrimSpace(record.ParentToolCallID) != "" {
			continue
		}
		if strings.TrimSpace(record.ToolCallID) == "" {
			continue
		}
		key := strings.TrimSpace(*record.AssistantMessageID)
		byAssistantID[key] = append(byAssistantID[key], record)
	}
	return byAssistantID
}

func buildHistoricalToolReplay(records []domain.ToolCallRecord) (llmsvc.ChatMessage, []llmsvc.ChatMessage, bool) {
	calls := make([]llmsvc.ToolCallInfo, 0, len(records))
	toolMsgs := make([]llmsvc.ChatMessage, 0, len(records))
	for _, record := range records {
		funcName := historicalToolFunctionName(record)
		if strings.TrimSpace(funcName) == "" {
			continue
		}
		calls = append(calls, llmsvc.ToolCallInfo{
			ID:        strings.TrimSpace(record.ToolCallID),
			Name:      funcName,
			Arguments: historicalToolArguments(record.ParamsJSON),
		})
		toolMsgs = append(toolMsgs, llmsvc.ChatMessage{
			Role:       "tool",
			ToolCallID: strings.TrimSpace(record.ToolCallID),
			Content:    historicalToolResultContent(record),
		})
	}
	if len(calls) == 0 {
		return llmsvc.ChatMessage{}, nil, false
	}
	return llmsvc.ChatMessage{Role: "assistant", ToolCalls: calls}, toolMsgs, true
}

func historicalToolFunctionName(record domain.ToolCallRecord) string {
	if record.ToolName == "web_search" {
		var activity struct {
			Native bool `json:"native"`
		}
		if json.Unmarshal([]byte(record.ParamsJSON), &activity) == nil && activity.Native {
			return ""
		}
	}
	modelFuncName := strings.TrimSpace(record.ModelFuncName)
	if modelFuncName != "" {
		return modelFuncName
	}
	toolName := strings.TrimSpace(record.ToolName)
	command := strings.TrimSpace(record.Command)
	if tools.IsHistoricalStableName(toolName) {
		return toolName
	}
	switch toolName {
	case "":
		return ""
	default:
		if command == "" {
			return ""
		}
		if strings.Contains(toolName, "__") {
			return toolName
		}
		if isLikelyMCPToolRecord(toolName) {
			return mcp.BuildFuncName(toolName, command)
		}
		return tools.ModelFunctionName(toolName, command)
	}
}

func isLikelyMCPToolRecord(toolName string) bool {
	switch toolName {
	case "file_read", "file_edit", "file_write", "web_search", "exec", "http_request", constants.AskQuestionsTool, constants.RequestSecretTool:
		return false
	default:
		return true
	}
}

func historicalToolArguments(raw string) string {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" || !json.Valid([]byte(trimmed)) {
		return "{}"
	}
	return trimmed
}

func historicalToolResultContent(record domain.ToolCallRecord) string {
	output := record.Output
	errText := strings.TrimSpace(record.Error)
	if errText == "" && record.Status == constants.ToolCallStatusRejected {
		errText = "Execution was rejected by the user."
	}
	if errText == "" {
		return fmt.Sprintf("Execution result:\n%s", output)
	}
	return fmt.Sprintf("Execution result:\n%s\nError: %s", output, errText)
}

func estimateChatMessagesTokens(msgs []llmsvc.ChatMessage) int { return contextsvc.Estimate(msgs, nil) }
func estimateTextTokens(text string) int                       { return contextsvc.EstimateText(text) }

// loadSystemPrompt reads and caches the embedded system prompt.
func (s *ChatService) loadSystemPrompt() (string, error) {
	if cached := strings.TrimSpace(s.getSystemPromptCached()); cached != "" {
		return cached, nil
	}
	prompt := strings.TrimSpace(prompts.SystemPrompt())
	if prompt == "" {
		return "", fmt.Errorf("embedded system prompt is empty")
	}
	s.setSystemPromptCached(prompt)
	return prompt, nil
}

// loadStableSystemPrompt caches only stable identity and global instructions.
// Project files, skill catalogs, memory and runtime data live in later layers so
// their changes do not invalidate the provider's stable prefix cache.
func (s *ChatService) loadStableSystemPrompt(ctx context.Context) (string, error) {
	basePrompt, err := s.loadSystemPrompt()
	if err != nil {
		return "", err
	}
	agentsPrompt, err := s.buildAgentsInstructionsPrompt(ctx)
	if err != nil {
		return "", err
	}
	if cachedPrompt, cachedCatalog, cachedAgents := s.getStableSystemPromptCached(); strings.TrimSpace(cachedPrompt) != "" && cachedCatalog == "" && cachedAgents == agentsPrompt {
		return cachedPrompt, nil
	}
	stable := basePrompt
	if agentsPrompt != "" {
		stable = stable + "\n\n" + agentsPrompt
	}
	s.setStableSystemPromptCached(stable, "", agentsPrompt)
	return stable, nil
}

func (s *ChatService) buildAgentsInstructionsPrompt(ctx context.Context) (string, error) {
	if s.agents == nil {
		return "", nil
	}

	global, err := s.agents.ReadGlobal(ctx)
	if err != nil {
		return "", err
	}
	globalContent := strings.TrimSpace(global.Content)
	if globalContent == "" {
		return "", nil
	}

	return "# Global Custom Instructions\n\n<USER_INSTRUCTIONS>\n" + globalContent + "\n</USER_INSTRUCTIONS>", nil
}

func (s *ChatService) buildRuntimeEnvironmentPrompt(workingDirectory ...string) string {
	envInfo := CollectEnvInfo()
	body := strings.TrimSpace(envInfo.FormatForPrompt())
	if body == "" {
		return ""
	}

	var b strings.Builder
	b.WriteString("## Runtime Environment\n")
	b.WriteString(body)

	rc := s.runContext
	if rc.ConfigHomeDir != "" {
		b.WriteString("- Config directory: ")
		b.WriteString(rc.ConfigHomeDir)
		b.WriteString("\n")
		if rc.ConfigDirDescription != "" {
			b.WriteString("  Contents:\n")
			for _, line := range strings.Split(rc.ConfigDirDescription, "\n") {
				if strings.TrimSpace(line) != "" {
					b.WriteString("    ")
					b.WriteString(line)
					b.WriteString("\n")
				}
			}
		}
	}

	var effectiveWorkingDir string
	if rc.IsCLI && rc.WorkingDir != "" {
		effectiveWorkingDir = rc.WorkingDir
	} else if len(workingDirectory) > 0 {
		effectiveWorkingDir = workingDirectory[0]
	}
	if effectiveWorkingDir != "" {
		b.WriteString("- Current working directory: ")
		b.WriteString(effectiveWorkingDir)
		b.WriteString("\n")
	} else if rc.ConfigHomeDir != "" {
		b.WriteString("- Default temp directory (no working directory set): ")
		b.WriteString(filepath.Join(rc.ConfigHomeDir, "temp"))
		b.WriteString("\n")
	}

	return b.String()
}
