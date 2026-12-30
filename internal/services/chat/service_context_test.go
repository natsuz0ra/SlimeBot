package chat

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"slimebot/internal/constants"
	"slimebot/internal/domain"
	sandboxpolicy "slimebot/internal/sandbox"
	agentssvc "slimebot/internal/services/agents"
	contextsvc "slimebot/internal/services/context"
	llmsvc "slimebot/internal/services/llm"
	memorysvc "slimebot/internal/services/memory"
	skillsvc "slimebot/internal/services/skill"
	"slimebot/prompts"
)

type stubAgentsInstructions struct {
	globalContent  string
	projectContent string
	globalCalls    int
}

func TestWebSessionsKeepProjectInstructionsSeparate(t *testing.T) {
	repo := newTestRepo(t)
	ctx := context.Background()
	root := t.TempDir()
	dirs := []string{filepath.Join(root, "one"), filepath.Join(root, "two")}
	for i, dir := range dirs {
		if err := os.Mkdir(dir, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "AGENTS.md"), []byte(fmt.Sprintf("project-%d", i)), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	first, err := repo.CreateSession(ctx, "first", dirs[0])
	if err != nil {
		t.Fatal(err)
	}
	second, err := repo.CreateSession(ctx, "second", dirs[1])
	if err != nil {
		t.Fatal(err)
	}
	svc := NewChatService(repo, nil, nil, nil, nil)
	agents := agentssvc.NewService(filepath.Join(root, "global", "AGENTS.md"))
	if err := agents.UpdateGlobal(ctx, "shared instructions"); err != nil {
		t.Fatal(err)
	}
	svc.SetAgentsInstructions(agents)
	var stablePrompt string
	for i, session := range []*domain.Session{first, second} {
		messages, err := svc.BuildContextMessages(ctx, session.ID, llmsvc.ModelRuntimeConfig{})
		if err != nil {
			t.Fatal(err)
		}
		own := fmt.Sprintf("project-%d", i)
		other := fmt.Sprintf("project-%d", 1-i)
		if len(messages) < 2 || !strings.Contains(messages[1].Content, own) || strings.Contains(messages[1].Content, other) {
			t.Fatalf("project instructions leaked between sessions: %+v", messages)
		}
		if i == 0 {
			stablePrompt = messages[0].Content
		}
		if messages[0].Content != stablePrompt || !strings.Contains(stablePrompt, "<USER_INSTRUCTIONS>\nshared instructions\n</USER_INSTRUCTIONS>") {
			t.Fatalf("session %d did not get the shared stable prompt: %q", i, messages[0].Content)
		}
	}
}

func (s *stubAgentsInstructions) ReadGlobal(_ context.Context) (agentssvc.File, error) {
	s.globalCalls++
	return agentssvc.File{Content: s.globalContent, Path: "/tmp/AGENTS.md"}, nil
}

func (s *stubAgentsInstructions) ReadProject(_ context.Context, _ string) (string, error) {
	return s.projectContent, nil
}

func TestBuildContextMessages_SystemPrefixStableAndNoLocalDateTime(t *testing.T) {
	repo := newTestRepo(t)
	svc := NewChatService(repo, nil, nil, nil, nil)
	ctx := context.Background()

	msgs1, err := svc.BuildContextMessages(ctx, "session-1", llmsvc.ModelRuntimeConfig{})
	if err != nil {
		t.Fatalf("BuildContextMessages first call failed: %v", err)
	}
	if len(msgs1) < 2 {
		t.Fatalf("expected at least 2 messages, got %d", len(msgs1))
	}
	firstSystem1 := msgs1[0]
	if firstSystem1.Role != "system" {
		t.Fatalf("expected first message role system, got %q", firstSystem1.Role)
	}
	if strings.Contains(firstSystem1.Content, "## Runtime Environment") {
		t.Fatalf("first system prompt should not include runtime environment: %q", firstSystem1.Content)
	}
	if strings.Contains(firstSystem1.Content, "Local date:") || strings.Contains(firstSystem1.Content, "Local time:") {
		t.Fatalf("first system prompt should not include local date/time: %q", firstSystem1.Content)
	}

	time.Sleep(1200 * time.Millisecond)

	msgs2, err := svc.BuildContextMessages(ctx, "session-1", llmsvc.ModelRuntimeConfig{})
	if err != nil {
		t.Fatalf("BuildContextMessages second call failed: %v", err)
	}
	if len(msgs2) < 2 {
		t.Fatalf("expected at least 2 messages, got %d", len(msgs2))
	}
	firstSystem2 := msgs2[0]
	if firstSystem1.Content != firstSystem2.Content {
		t.Fatalf("expected stable first system prompt across calls")
	}

	runtimeSystem := msgs1[1]
	if runtimeSystem.Role != "system" {
		t.Fatalf("expected runtime message role system, got %q", runtimeSystem.Role)
	}
	if !strings.Contains(runtimeSystem.Content, "## Runtime Environment") {
		t.Fatalf("expected runtime environment message, got %q", runtimeSystem.Content)
	}
	if strings.Contains(runtimeSystem.Content, "Local date:") || strings.Contains(runtimeSystem.Content, "Local time:") {
		t.Fatalf("runtime message should not include local date/time: %q", runtimeSystem.Content)
	}
}

func TestBuildContextMessages_IncludesConfigDirInCLI(t *testing.T) {
	repo := newTestRepo(t)
	svc := NewChatService(repo, nil, nil, nil, nil)
	svc.SetRunContext(RunContext{
		ConfigHomeDir:        "/home/user/.slimebot",
		ConfigDirDescription: "/home/user/.slimebot/\n  skills/\n  storage/\n",
		WorkingDir:           "/home/user/project",
		IsCLI:                true,
	})
	ctx := context.Background()

	msgs, err := svc.BuildContextMessages(ctx, "session-cli", llmsvc.ModelRuntimeConfig{})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	// Locate the runtime environment message
	found := false
	for _, m := range msgs {
		if m.Role == "system" && strings.Contains(m.Content, "Config directory") {
			found = true
			if !strings.Contains(m.Content, "/home/user/.slimebot") {
				t.Fatal("expected config home dir in runtime prompt")
			}
			if !strings.Contains(m.Content, "skills/") {
				t.Fatal("expected skills/ in directory listing")
			}
			if !strings.Contains(m.Content, "Current working directory: /home/user/project") {
				t.Fatal("expected working dir in CLI mode runtime prompt")
			}
			if strings.Contains(m.Content, "Default temp directory") {
				t.Fatal("runtime prompt should omit the default temp directory when the CLI working directory is set")
			}
		}
	}
	if !found {
		t.Fatal("expected runtime environment message with config directory")
	}
}

func TestBuildContextMessages_ServerMode_NoWorkingDir(t *testing.T) {
	repo := newTestRepo(t)
	svc := NewChatService(repo, nil, nil, nil, nil)
	configHome := filepath.Join(t.TempDir(), ".slimebot")
	svc.SetRunContext(RunContext{ConfigHomeDir: configHome})
	ctx := context.Background()

	msgs, err := svc.BuildContextMessages(ctx, "session-srv", llmsvc.ModelRuntimeConfig{})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	for _, m := range msgs {
		if m.Role == "system" && strings.Contains(m.Content, "Config directory") {
			if strings.Contains(m.Content, "Current working directory") {
				t.Fatal("server mode should not include working directory")
			}
			want := "- Default temp directory (no working directory set): " + filepath.Join(configHome, "temp") + "\n"
			if !strings.Contains(m.Content, want) {
				t.Fatalf("expected runtime prompt to contain %q, got %q", want, m.Content)
			}
			return
		}
	}
	t.Fatal("expected runtime environment message with config directory")
}

func TestDefaultShellFollowsSettingsAcrossTurns(t *testing.T) {
	ctx := context.Background()
	store := sandboxSettingsStore{values: map[string]string{}}
	svc := NewChatService(nil, store, nil, nil, nil)
	for _, path := range []string{"/bin/bash", "/bin/sh"} {
		store.values["terminal_default_shell"] = path
		rt := svc.agent.newTurnToolRuntime(ctx, "test", nil, nil)
		if rt.DefaultShell != path || !strings.Contains(svc.buildRuntimeEnvironmentPrompt(ctx, t.TempDir()), "- Default shell: "+path+"\n") {
			t.Fatalf("expected runtime and prompt to use %q", path)
		}
	}
}

func TestBuildRuntimeEnvironmentPrompt_UsesSessionWorkingDir(t *testing.T) {
	svc := NewChatService(nil, nil, nil, nil, nil)
	svc.SetRunContext(RunContext{ConfigHomeDir: t.TempDir()})
	workingDir := t.TempDir()
	prompt := svc.buildRuntimeEnvironmentPrompt(context.Background(), workingDir)
	if !strings.Contains(prompt, "- Current working directory: "+workingDir+"\n") {
		t.Fatalf("expected session working directory in runtime prompt, got %q", prompt)
	}
	if strings.Contains(prompt, "Default temp directory") {
		t.Fatal("runtime prompt should omit the default temp directory when the session working directory is set")
	}
}

func TestSystemPrompt_DefaultTempDirectoryGuidance(t *testing.T) {
	prompt := prompts.SystemPrompt()
	for _, phrase := range []string{
		"no working directory and the user has not specified a target path",
		"`temp` subdirectory of SlimeBot's data directory",
		"`Default temp directory` path shown in Runtime Environment and create the directory if needed",
	} {
		if !strings.Contains(prompt, phrase) {
			t.Errorf("embedded system prompt is missing temp directory guidance %q", phrase)
		}
	}
}

func TestBuildContextMessages_IncludesMemoryInDynamicTail(t *testing.T) {
	repo := newTestRepo(t)
	memoryService := memorysvc.NewService(memorysvc.NewStore(t.TempDir()), memorysvc.NewStaticSettings(memorysvc.DefaultConfig()))
	if _, err := memoryService.Add(context.Background(), memorysvc.TargetMemory, "当前项目使用 go test ./... 回归。"); err != nil {
		t.Fatalf("Add memory failed: %v", err)
	}
	if _, err := memoryService.Add(context.Background(), memorysvc.TargetUser, "用户偏好中文回复。"); err != nil {
		t.Fatalf("Add user failed: %v", err)
	}
	svc := NewChatService(repo, nil, nil, nil, nil)
	svc.SetMemoryService(memoryService)
	ctx := context.Background()

	msgs, err := svc.BuildContextMessages(ctx, "session-memory", llmsvc.ModelRuntimeConfig{})
	if err != nil {
		t.Fatalf("BuildContextMessages failed: %v", err)
	}
	if len(msgs) < 2 {
		t.Fatalf("expected dynamic tail message, got %#v", msgs)
	}
	if !strings.Contains(msgs[1].Content, "MEMORY (your personal notes)") || !strings.Contains(msgs[1].Content, "USER PROFILE (who the user is)") {
		t.Fatalf("memory should be injected into dynamic tail, got %q", msgs[1].Content)
	}
	if strings.Contains(msgs[0].Content, "go test ./...") {
		t.Fatalf("memory should not be mixed into stable prompt: %q", msgs[0].Content)
	}
}

func TestBuildContextMessages_NoRunContext_OmitsConfigDir(t *testing.T) {
	repo := newTestRepo(t)
	svc := NewChatService(repo, nil, nil, nil, nil)
	// Do not set RunContext (zero value)
	ctx := context.Background()

	msgs, err := svc.BuildContextMessages(ctx, "session-norc", llmsvc.ModelRuntimeConfig{})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	for _, m := range msgs {
		if m.Role == "system" && strings.Contains(m.Content, "## Runtime Environment") {
			if strings.Contains(m.Content, "Config directory") {
				t.Fatal("expected no config directory when RunContext is zero-valued")
			}
			if strings.Contains(m.Content, "Current working directory") {
				t.Fatal("expected no working directory when RunContext is zero-valued")
			}
			if strings.Contains(m.Content, "Default temp directory") {
				t.Fatal("expected no default temp directory when RunContext is zero-valued")
			}
		}
	}
}

func TestBuildContextMessages_IncludesGlobalCustomInstructions(t *testing.T) {
	repo := newTestRepo(t)
	agents := &stubAgentsInstructions{globalContent: "全局规则"}
	svc := NewChatService(repo, nil, nil, nil, nil)
	svc.SetAgentsInstructions(agents)

	msgs, err := svc.BuildContextMessages(context.Background(), "session-agents", llmsvc.ModelRuntimeConfig{})
	if err != nil {
		t.Fatalf("BuildContextMessages failed: %v", err)
	}
	const want = "# Global Custom Instructions\n\n<USER_INSTRUCTIONS>\n全局规则\n</USER_INSTRUCTIONS>"
	if len(msgs) == 0 || msgs[0].Role != "system" || msgs[0].ContextLayer != "system" || !strings.HasSuffix(msgs[0].Content, want) {
		t.Fatalf("expected global custom instructions in stable prompt, got %#v", msgs)
	}
}

func TestBuildContextMessages_EmptyCustomInstructionsAreOmitted(t *testing.T) {
	repo := newTestRepo(t)
	svc := NewChatService(repo, nil, nil, nil, nil)
	svc.SetAgentsInstructions(&stubAgentsInstructions{})

	msgs, err := svc.BuildContextMessages(context.Background(), "session-empty-agents", llmsvc.ModelRuntimeConfig{})
	if err != nil {
		t.Fatalf("BuildContextMessages failed: %v", err)
	}
	if strings.Contains(msgs[0].Content, "# Global Custom Instructions") {
		t.Fatalf("empty custom instructions should be omitted, got %q", msgs[0].Content)
	}
}

func TestBuildContextMessages_CLIIncludesProjectAgentsInstructions(t *testing.T) {
	repo := newTestRepo(t)
	svc := NewChatService(repo, nil, nil, nil, nil)
	svc.SetRunContext(RunContext{IsCLI: true, WorkingDir: "/workspace/project"})
	svc.SetAgentsInstructions(&stubAgentsInstructions{
		globalContent:  "global doc",
		projectContent: "project doc",
	})

	msgs, err := svc.BuildContextMessages(context.Background(), "session-project-agents", llmsvc.ModelRuntimeConfig{})
	if err != nil {
		t.Fatalf("BuildContextMessages failed: %v", err)
	}
	if !strings.Contains(msgs[0].Content, "<USER_INSTRUCTIONS>\nglobal doc\n</USER_INSTRUCTIONS>") || strings.Contains(msgs[0].Content, "# AGENTS.md instructions") {
		t.Fatalf("expected global custom instructions in the stable prompt, got %q", msgs[0].Content)
	}
	const wantProject = "# AGENTS.md instructions for /workspace/project\n\n<INSTRUCTIONS>\nproject doc\n</INSTRUCTIONS>"
	if len(msgs) < 2 || msgs[1].Content != wantProject || msgs[1].ContextLayer != "project" {
		t.Fatalf("project AGENTS content should have its own layer, got %#v", msgs)
	}
}

func TestBuildContextMessages_ServerModeDoesNotReadProjectAgentsInstructions(t *testing.T) {
	repo := newTestRepo(t)
	svc := NewChatService(repo, nil, nil, nil, nil)
	svc.SetRunContext(RunContext{IsCLI: false, WorkingDir: "/workspace/project"})
	svc.SetAgentsInstructions(&stubAgentsInstructions{
		globalContent:  "global doc",
		projectContent: "project doc",
	})

	msgs, err := svc.BuildContextMessages(context.Background(), "session-server-agents", llmsvc.ModelRuntimeConfig{})
	if err != nil {
		t.Fatalf("BuildContextMessages failed: %v", err)
	}
	if strings.Contains(msgs[0].Content, "project doc") {
		t.Fatalf("server mode should not include project AGENTS content, got %q", msgs[0].Content)
	}
}

func TestCustomInstructionsInvalidateFrozenPrefixAndCache(t *testing.T) {
	ctx := t.Context()
	repo := newTestRepo(t)
	dir := t.TempDir()
	session, err := repo.CreateSession(ctx, "custom instructions", dir)
	if err != nil {
		t.Fatal(err)
	}
	agents := &stubAgentsInstructions{projectContent: "project doc"}
	svc := NewChatServiceWithDeps(ChatServiceDeps{Store: repo, ContextStore: repo, AgentsInstructions: agents})
	base := strings.TrimSpace(prompts.SystemPrompt())
	const cachedState = `{"Tier":"5m"}`

	for _, turn := range []struct {
		name, instructions, wantCache string
		reusesPrefix                  bool
	}{
		{name: "initial", instructions: "first doc"},
		{name: "unchanged", instructions: "first doc", wantCache: cachedState, reusesPrefix: true},
		{name: "updated", instructions: "second doc"},
		{name: "cleared", instructions: " \n "},
	} {
		t.Run(turn.name, func(t *testing.T) {
			agents.globalContent = turn.instructions
			user, err := repo.AddMessageWithInput(ctx, domain.AddMessageInput{SessionID: session.ID, Role: "user", Content: turn.name})
			if err != nil {
				t.Fatal(err)
			}
			result, err := svc.buildContextMessagesDetailed(ctx, session.ID, llmsvc.ModelRuntimeConfig{})
			if err != nil {
				t.Fatal(err)
			}
			if result.prefixOptions.LoadedFrozen != turn.reusesPrefix {
				t.Fatalf("frozen prefix reused = %v, want %v", result.prefixOptions.LoadedFrozen, turn.reusesPrefix)
			}
			want := base
			if content := strings.TrimSpace(turn.instructions); content != "" {
				want += "\n\n# Global Custom Instructions\n\n<USER_INSTRUCTIONS>\n" + content + "\n</USER_INSTRUCTIONS>"
			}
			if result.messages[0].Content != want {
				t.Fatalf("unexpected live system prompt: %q", result.messages[0].Content)
			}
			result.prefixOptions.UserMessageID = user.ID
			run, err := svc.beginContextRun(ctx, session.ID, turn.name, &chatTurnState{
				userMessageID: user.ID, modelUser: llmsvc.ChatMessage{Role: "user", Content: turn.name},
				contextMessages: result.messages, prefixOptions: result.prefixOptions,
			})
			if err != nil {
				t.Fatal(err)
			}
			run.Close()
			head, err := repo.GetContextHead(ctx, session.ID)
			if err != nil {
				t.Fatal(err)
			}
			frozen, ok := contextsvc.FrozenPrefix(head, dir, want)
			if !ok || len(frozen) < 2 || frozen[1].ContextLayer != "project" {
				t.Fatalf("expected the current stable prompt and project layer in the frozen prefix: %v", frozen)
			}
			if head.CacheStateJSON != turn.wantCache {
				t.Fatalf("cache state = %q, want %q", head.CacheStateJSON, turn.wantCache)
			}
			if err := repo.SaveContextCacheState(ctx, session.ID, head.HistoryRevision, head.ProjectionRevision, cachedState); err != nil {
				t.Fatal(err)
			}
		})
	}
}

func TestBuildContextMessages_IncludesFullHistoryBelowContextSize(t *testing.T) {
	repo := newTestRepo(t)
	ctx := context.Background()
	session, err := repo.CreateSession(ctx, "history-rounds")
	if err != nil {
		t.Fatalf("CreateSession failed: %v", err)
	}
	for i := 0; i < 80; i++ {
		role := "assistant"
		if i%2 == 0 {
			role = "user"
		}
		if _, err := repo.AddMessageWithInput(ctx, domain.AddMessageInput{
			SessionID: session.ID,
			Role:      role,
			Content:   fmt.Sprintf("m-%d", i),
		}); err != nil {
			t.Fatalf("AddMessageWithInput failed at %d: %v", i, err)
		}
	}

	svc := NewChatService(repo, nil, nil, nil, nil)
	svc.SetContextHistoryRounds(20)
	msgs20, err := svc.BuildContextMessages(ctx, session.ID, llmsvc.ModelRuntimeConfig{})
	if err != nil {
		t.Fatalf("BuildContextMessages failed: %v", err)
	}
	if got := len(msgs20); got != 82 { // system(2) + full history(80)
		t.Fatalf("expected 82 messages below context threshold, got %d", got)
	}
}

func TestBuildContextUsageReportsActualContextBelowThreshold(t *testing.T) {
	repo := newTestRepo(t)
	ctx := context.Background()
	session, err := repo.CreateSession(ctx, "usage")
	if err != nil {
		t.Fatalf("CreateSession failed: %v", err)
	}
	for i := 0; i < 4; i++ {
		role := "assistant"
		if i%2 == 0 {
			role = "user"
		}
		if _, err := repo.AddMessageWithInput(ctx, domain.AddMessageInput{
			SessionID: session.ID,
			Role:      role,
			Content:   fmt.Sprintf("message-%d", i),
		}); err != nil {
			t.Fatalf("AddMessageWithInput failed at %d: %v", i, err)
		}
	}

	svc := NewChatService(repo, nil, nil, nil, nil)
	usage, err := svc.BuildContextUsage(ctx, session.ID, llmsvc.ModelRuntimeConfig{
		ConfigID:    "model-1",
		ContextSize: 128_000,
	})
	if err != nil {
		t.Fatalf("BuildContextUsage failed: %v", err)
	}
	if usage.SessionID != session.ID || usage.ModelConfigID != "model-1" {
		t.Fatalf("unexpected usage identity: %+v", usage)
	}
	if usage.UsedTokens <= 0 || usage.TotalTokens != 128_000 {
		t.Fatalf("unexpected token counts: %+v", usage)
	}
	if usage.UsedPercent <= 0 || usage.AvailablePercent >= 100 {
		t.Fatalf("unexpected percentages: %+v", usage)
	}
	if usage.IsCompacted {
		t.Fatalf("usage below threshold should not be compacted: %+v", usage)
	}
}

func TestBuildContextUsageMeasuresCurrentViewWithoutReusingOldProviderUsage(t *testing.T) {
	repo := newTestRepo(t)
	ctx := context.Background()
	session, err := repo.CreateSession(ctx, "usage-real-baseline")
	if err != nil {
		t.Fatalf("CreateSession failed: %v", err)
	}
	if _, err := repo.AddMessageWithInput(ctx, domain.AddMessageInput{
		SessionID: session.ID,
		Role:      "user",
		Content:   strings.Repeat("older prompt ", 100),
	}); err != nil {
		t.Fatalf("AddMessageWithInput user failed: %v", err)
	}
	if _, err := repo.AddMessageWithInput(ctx, domain.AddMessageInput{
		SessionID: session.ID,
		Role:      "assistant",
		Content:   "assistant answer",
		TokenUsage: &llmsvc.TokenUsage{
			InputTokens:              1000,
			OutputTokens:             120,
			CacheCreationInputTokens: 30,
			CacheReadInputTokens:     20,
		},
	}); err != nil {
		t.Fatalf("AddMessageWithInput assistant failed: %v", err)
	}
	if _, err := repo.AddMessageWithInput(ctx, domain.AddMessageInput{
		SessionID: session.ID,
		Role:      "user",
		Content:   strings.Repeat("next prompt ", 40),
	}); err != nil {
		t.Fatalf("AddMessageWithInput trailing user failed: %v", err)
	}

	svc := NewChatService(repo, nil, nil, nil, nil)
	usage, err := svc.BuildContextUsage(ctx, session.ID, llmsvc.ModelRuntimeConfig{
		ConfigID:    "model-real",
		ContextSize: 10_000,
	})
	if err != nil {
		t.Fatalf("BuildContextUsage failed: %v", err)
	}
	messages, err := svc.BuildContextMessages(ctx, session.ID, llmsvc.ModelRuntimeConfig{ContextSize: 10_000})
	if err != nil {
		t.Fatal(err)
	}
	if usage.Source != "estimated" || usage.UsedTokens <= estimateChatMessagesTokens(messages) {
		t.Fatalf("expected read-only current view estimate, got %+v", usage)
	}

}

func TestEstimateChatMessagesTokensCountsToolCallPayload(t *testing.T) {
	base := estimateChatMessagesTokens([]llmsvc.ChatMessage{{
		Role: "assistant",
	}})
	withToolCall := estimateChatMessagesTokens([]llmsvc.ChatMessage{{
		Role: "assistant",
		ToolCalls: []llmsvc.ToolCallInfo{{
			ID:        "tc-token",
			Name:      "exec__run",
			Arguments: `{"cmd":"` + strings.Repeat("echo token ", 20) + `"}`,
		}},
	}})
	if withToolCall <= base {
		t.Fatalf("expected tool call payload to increase token estimate, base=%d withToolCall=%d", base, withToolCall)
	}
}

func TestBuildContextMessages_ReplaysHistoricalToolCallsForLLMContext(t *testing.T) {
	repo := newTestRepo(t)
	ctx := context.Background()
	session, err := repo.CreateSession(ctx, "tool-history")
	if err != nil {
		t.Fatalf("CreateSession failed: %v", err)
	}
	if _, err := repo.AddMessageWithInput(ctx, domain.AddMessageInput{
		SessionID: session.ID,
		Role:      "user",
		Content:   "请检查当前目录",
	}); err != nil {
		t.Fatalf("AddMessageWithInput user failed: %v", err)
	}
	assistant, err := repo.AddMessageWithInput(ctx, domain.AddMessageInput{
		SessionID: session.ID,
		Role:      "assistant",
		Content:   "<!-- TOOL_CALL:tc-exec -->当前目录是项目根目录。",
	})
	if err != nil {
		t.Fatalf("AddMessageWithInput assistant failed: %v", err)
	}
	if err := repo.UpsertToolCallStart(ctx, domain.ToolCallStartRecordInput{
		SessionID:        session.ID,
		RequestID:        "request-tool-history",
		ToolCallID:       "tc-exec",
		ToolName:         constants.ExecToolName,
		Command:          "run",
		Params:           map[string]any{"cmd": "pwd"},
		Status:           constants.ToolCallStatusExecuting,
		RequiresApproval: true,
		StartedAt:        time.Now(),
	}); err != nil {
		t.Fatalf("UpsertToolCallStart failed: %v", err)
	}
	if err := repo.UpdateToolCallResult(ctx, domain.ToolCallResultRecordInput{
		SessionID:  session.ID,
		RequestID:  "request-tool-history",
		ToolCallID: "tc-exec",
		Status:     constants.ToolCallStatusCompleted,
		Output:     "/Users/natsuzora/Documents/gitCode/SlimeBot",
		FinishedAt: time.Now(),
	}); err != nil {
		t.Fatalf("UpdateToolCallResult failed: %v", err)
	}
	if err := repo.BindToolCallsToAssistantMessage(ctx, session.ID, "request-tool-history", assistant.ID); err != nil {
		t.Fatalf("BindToolCallsToAssistantMessage failed: %v", err)
	}

	svc := NewChatService(repo, nil, nil, nil, nil)
	msgs, err := svc.BuildContextMessages(ctx, session.ID, llmsvc.ModelRuntimeConfig{})
	if err != nil {
		t.Fatalf("BuildContextMessages failed: %v", err)
	}

	history := msgs[2:]
	if len(history) != 4 {
		t.Fatalf("expected user + assistant tool call + tool result + final assistant, got %d: %+v", len(history), history)
	}
	if history[1].Role != "assistant" || len(history[1].ToolCalls) != 1 {
		t.Fatalf("expected assistant tool call message, got %+v", history[1])
	}
	toolCall := history[1].ToolCalls[0]
	if toolCall.ID != "tc-exec" || toolCall.Name != "exec__run" || !strings.Contains(toolCall.Arguments, `"cmd":"pwd"`) {
		t.Fatalf("unexpected reconstructed tool call: %+v", toolCall)
	}
	if history[2].Role != "tool" || history[2].ToolCallID != "tc-exec" || !strings.Contains(history[2].Content, "Execution result:\n/Users/natsuzora") {
		t.Fatalf("unexpected reconstructed tool result: %+v", history[2])
	}
	if history[3].Role != "assistant" || strings.Contains(history[3].Content, "<!-- TOOL_CALL:") || !strings.Contains(history[3].Content, "当前目录") {
		t.Fatalf("expected final assistant answer with markers stripped, got %+v", history[3])
	}
}

func TestBuildContextMessages_ReplaysMCPWithStoredModelFunctionName(t *testing.T) {
	repo := newTestRepo(t)
	ctx := context.Background()
	session, err := repo.CreateSession(ctx, "mcp-tool-history")
	if err != nil {
		t.Fatalf("CreateSession failed: %v", err)
	}
	if _, err := repo.AddMessageWithInput(ctx, domain.AddMessageInput{
		SessionID: session.ID,
		Role:      "user",
		Content:   "查一下仓库",
	}); err != nil {
		t.Fatalf("AddMessageWithInput user failed: %v", err)
	}
	assistant, err := repo.AddMessageWithInput(ctx, domain.AddMessageInput{
		SessionID: session.ID,
		Role:      "assistant",
		Content:   "<!-- TOOL_CALL:tc-mcp -->查到了。",
	})
	if err != nil {
		t.Fatalf("AddMessageWithInput assistant failed: %v", err)
	}
	if err := repo.UpsertToolCallStart(ctx, domain.ToolCallStartRecordInput{
		SessionID:     session.ID,
		RequestID:     "request-mcp-tool-history",
		ToolCallID:    "tc-mcp",
		ToolName:      "github",
		Command:       "search_repositories",
		ModelFuncName: "mcp_config_1__search_repositories",
		Params:        map[string]any{"query": "slimebot"},
		Status:        constants.ToolCallStatusExecuting,
		StartedAt:     time.Now(),
	}); err != nil {
		t.Fatalf("UpsertToolCallStart failed: %v", err)
	}
	if err := repo.UpdateToolCallResult(ctx, domain.ToolCallResultRecordInput{
		SessionID:  session.ID,
		RequestID:  "request-mcp-tool-history",
		ToolCallID: "tc-mcp",
		Status:     constants.ToolCallStatusCompleted,
		Output:     "repo found",
		FinishedAt: time.Now(),
	}); err != nil {
		t.Fatalf("UpdateToolCallResult failed: %v", err)
	}
	if err := repo.BindToolCallsToAssistantMessage(ctx, session.ID, "request-mcp-tool-history", assistant.ID); err != nil {
		t.Fatalf("BindToolCallsToAssistantMessage failed: %v", err)
	}

	svc := NewChatService(repo, nil, nil, nil, nil)
	msgs, err := svc.BuildContextMessages(ctx, session.ID, llmsvc.ModelRuntimeConfig{})
	if err != nil {
		t.Fatalf("BuildContextMessages failed: %v", err)
	}

	history := msgs[2:]
	if len(history) < 3 || history[1].Role != "assistant" || len(history[1].ToolCalls) != 1 {
		t.Fatalf("expected assistant tool call replay, got %+v", history)
	}
	if got := history[1].ToolCalls[0].Name; got != "mcp_config_1__search_repositories" {
		t.Fatalf("replayed tool func name = %q, want stored MCP function name", got)
	}
}

func TestBuildContextMessages_ReplaysMultipleToolCallsInRecordedOrderAndSkipsNested(t *testing.T) {
	repo := newTestRepo(t)
	ctx := context.Background()
	session, err := repo.CreateSession(ctx, "parallel-tool-history")
	if err != nil {
		t.Fatalf("CreateSession failed: %v", err)
	}
	if _, err := repo.AddMessageWithInput(ctx, domain.AddMessageInput{
		SessionID: session.ID,
		Role:      "user",
		Content:   "查资料并委托子任务",
	}); err != nil {
		t.Fatalf("AddMessageWithInput user failed: %v", err)
	}
	assistant, err := repo.AddMessageWithInput(ctx, domain.AddMessageInput{
		SessionID: session.ID,
		Role:      "assistant",
		Content:   "<!-- TOOL_CALL:tc-search --><!-- TOOL_CALL:tc-sub -->处理完成。",
	})
	if err != nil {
		t.Fatalf("AddMessageWithInput assistant failed: %v", err)
	}
	base := time.Now().Add(-1 * time.Minute)
	records := []domain.ToolCallStartRecordInput{
		{
			SessionID: session.ID, RequestID: "request-parallel", ToolCallID: "tc-search",
			ToolName: "web_search", Command: "search", Params: map[string]any{"q": "slimebot"},
			Status: constants.ToolCallStatusExecuting, StartedAt: base,
		},
		{
			SessionID: session.ID, RequestID: "request-parallel", ToolCallID: "tc-sub",
			ToolName: constants.RunSubagentTool, Command: "run", Params: map[string]any{"title": "检查", "task": "inspect"},
			Status: constants.ToolCallStatusExecuting, StartedAt: base.Add(time.Second),
		},
		{
			SessionID: session.ID, RequestID: "request-parallel", ToolCallID: "tc-child",
			ToolName: "file_read", Command: "read", Params: map[string]any{"path": "README.md"},
			Status: constants.ToolCallStatusExecuting, StartedAt: base.Add(2 * time.Second), ParentToolCallID: "tc-sub",
		},
	}
	for _, record := range records {
		if err := repo.UpsertToolCallStart(ctx, record); err != nil {
			t.Fatalf("UpsertToolCallStart(%s) failed: %v", record.ToolCallID, err)
		}
		if err := repo.UpdateToolCallResult(ctx, domain.ToolCallResultRecordInput{
			SessionID: session.ID, RequestID: record.RequestID, ToolCallID: record.ToolCallID,
			Status: constants.ToolCallStatusCompleted, Output: "output-" + record.ToolCallID, FinishedAt: time.Now(),
		}); err != nil {
			t.Fatalf("UpdateToolCallResult(%s) failed: %v", record.ToolCallID, err)
		}
	}
	if err := repo.BindToolCallsToAssistantMessage(ctx, session.ID, "request-parallel", assistant.ID); err != nil {
		t.Fatalf("BindToolCallsToAssistantMessage failed: %v", err)
	}

	svc := NewChatService(repo, nil, nil, nil, nil)
	msgs, err := svc.BuildContextMessages(ctx, session.ID, llmsvc.ModelRuntimeConfig{})
	if err != nil {
		t.Fatalf("BuildContextMessages failed: %v", err)
	}

	history := msgs[2:]
	if len(history) != 5 {
		t.Fatalf("expected user + assistant tool calls + 2 tool results + final assistant, got %d: %+v", len(history), history)
	}
	if got := history[1].ToolCalls; len(got) != 2 {
		t.Fatalf("expected only top-level tool calls, got %+v", got)
	} else if got[0].ID != "tc-search" || got[0].Name != "web_search__search" || got[1].ID != "tc-sub" || got[1].Name != constants.RunSubagentTool {
		t.Fatalf("unexpected tool call ordering or names: %+v", got)
	}
	if history[2].ToolCallID != "tc-search" || history[3].ToolCallID != "tc-sub" {
		t.Fatalf("tool result order should follow tool call order, got %+v / %+v", history[2], history[3])
	}
	joined := joinChatMessageContent(history)
	if strings.Contains(joined, "tc-child") || strings.Contains(joined, "output-tc-child") {
		t.Fatalf("nested subagent tool records should not enter parent context: %s", joined)
	}
}

func TestBuildContextMessages_ReplaysRejectedToolCallsAsToolResults(t *testing.T) {
	repo := newTestRepo(t)
	ctx := context.Background()
	session, err := repo.CreateSession(ctx, "rejected-tool-history")
	if err != nil {
		t.Fatalf("CreateSession failed: %v", err)
	}
	if _, err := repo.AddMessageWithInput(ctx, domain.AddMessageInput{
		SessionID: session.ID,
		Role:      "user",
		Content:   "写文件",
	}); err != nil {
		t.Fatalf("AddMessageWithInput user failed: %v", err)
	}
	assistant, err := repo.AddMessageWithInput(ctx, domain.AddMessageInput{
		SessionID: session.ID,
		Role:      "assistant",
		Content:   "<!-- TOOL_CALL:tc-rejected -->用户拒绝写入，所以我停止。",
	})
	if err != nil {
		t.Fatalf("AddMessageWithInput assistant failed: %v", err)
	}
	if err := repo.UpsertToolCallStart(ctx, domain.ToolCallStartRecordInput{
		SessionID:        session.ID,
		RequestID:        "request-rejected",
		ToolCallID:       "tc-rejected",
		ToolName:         "file_write",
		Command:          "write",
		Params:           map[string]any{"file_path": "a.txt", "content": "x"},
		Status:           constants.ToolCallStatusPending,
		RequiresApproval: true,
		StartedAt:        time.Now(),
	}); err != nil {
		t.Fatalf("UpsertToolCallStart failed: %v", err)
	}
	if err := repo.UpdateToolCallResult(ctx, domain.ToolCallResultRecordInput{
		SessionID:  session.ID,
		RequestID:  "request-rejected",
		ToolCallID: "tc-rejected",
		Status:     constants.ToolCallStatusRejected,
		FinishedAt: time.Now(),
	}); err != nil {
		t.Fatalf("UpdateToolCallResult failed: %v", err)
	}
	if err := repo.BindToolCallsToAssistantMessage(ctx, session.ID, "request-rejected", assistant.ID); err != nil {
		t.Fatalf("BindToolCallsToAssistantMessage failed: %v", err)
	}

	svc := NewChatService(repo, nil, nil, nil, nil)
	msgs, err := svc.BuildContextMessages(ctx, session.ID, llmsvc.ModelRuntimeConfig{})
	if err != nil {
		t.Fatalf("BuildContextMessages failed: %v", err)
	}
	history := msgs[2:]
	if len(history) != 4 {
		t.Fatalf("expected replayed rejected tool trajectory, got %+v", history)
	}
	if history[1].ToolCalls[0].Name != "file_write__write" {
		t.Fatalf("unexpected reconstructed tool call: %+v", history[1].ToolCalls[0])
	}
	if history[2].Role != "tool" || !strings.Contains(history[2].Content, "Execution was rejected by the user.") {
		t.Fatalf("expected rejected tool result content, got %+v", history[2])
	}
}

func joinChatMessageContent(msgs []llmsvc.ChatMessage) string {
	var parts []string
	for _, msg := range msgs {
		parts = append(parts, msg.Content)
	}
	return strings.Join(parts, "\n")
}

func TestResponseStyleUsesOnlyRuntimeLayer(t *testing.T) {
	svc := NewChatService(newTestRepo(t), nil, nil, nil, nil)
	base, err := svc.buildStableContextPrefix(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct{ surface, platform, hint string }{
		{constants.ClientSurfaceWeb, "", "Use concise Markdown"},
		{constants.ClientSurfaceCLI, "", "Use concise Markdown"},
		{constants.ClientSurfaceMessaging, "", "short and easy to scan on a phone"},
		{constants.ClientSurfaceMessaging, "qqbot", "QQ Bot usually delivers plain text"},
		{constants.ClientSurfaceMessaging, "slack", "Slack mrkdwn"},
		{constants.ClientSurfaceMessaging, "matrix", "Use standard Markdown for emphasis"},
		{constants.ClientSurfaceScheduled, "", "push-ready output"},
	} {
		ctx := constants.WithClientSurface(t.Context(), tc.surface)
		ctx = constants.WithMessagingPlatform(ctx, tc.platform)
		msgs, err := svc.BuildContextMessages(ctx, "style-test", llmsvc.ModelRuntimeConfig{})
		if err != nil {
			t.Fatal(err)
		}
		if len(msgs) != 2 || msgs[0].Content != base[0].Content || msgs[1].ContextLayer != "runtime" || !strings.Contains(msgs[1].Content, tc.hint) {
			t.Errorf("surface %q platform %q did not preserve the stable prefix and add its runtime hint", tc.surface, tc.platform)
			continue
		}
		for _, hint := range []string{"cannot see live tool calls", "one-line progress updates", "For simple single-step tasks, reply directly"} {
			want := tc.surface == constants.ClientSurfaceMessaging && (tc.platform != "qqbot" || hint != "one-line progress updates")
			if strings.Contains(msgs[1].Content, hint) != want {
				t.Errorf("surface %q platform %q has incorrect progress guidance for %q", tc.surface, tc.platform, hint)
			}
		}
	}
}

func TestQQReplyPolicyInRuntimeAndRebuiltPrefix(t *testing.T) {
	svc := NewChatService(newTestRepo(t), nil, nil, nil, nil)
	ctx := constants.WithClientSurface(t.Context(), constants.ClientSurfaceMessaging)
	ctx = constants.WithMessagingPlatform(ctx, "qqbot")
	for _, tc := range []struct {
		limit int
		on    bool
		want  string
	}{{4, true, "is enabled"}, {5, false, "is disabled"}, {0, false, ""}} {
		turn := constants.WithReplyPolicy(ctx, constants.ReplyPolicy{PassiveLimit: tc.limit, ProactiveContinuation: tc.on})
		prefix, opts, err := svc.sessionContextPrefix(turn, "qq-style", domain.ContextHead{})
		if err != nil {
			t.Fatal(err)
		}
		rebuilt, err := opts.Rebuild(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		for _, messages := range [][]llmsvc.ChatMessage{prefix, rebuilt} {
			style := messages[1].Content
			if strings.Contains(style, "no recent incoming message") != (tc.limit > 0) ||
				strings.Contains(style, "60 minutes") != (tc.limit > 0) ||
				strings.Contains(style, "passive reply expires") != (tc.limit > 0 && tc.want == "is enabled") {
				t.Fatalf("incorrect QQ expiration or scheduled delivery guidance: %s", style)
			}
			if !strings.Contains(style, "at most one short progress update") || strings.Contains(style, "between major phases") ||
				strings.Contains(style, "Proactive continuation") != (tc.limit > 0) ||
				tc.limit > 0 && (!strings.Contains(style, fmt.Sprintf("%d passive replies", tc.limit)) || !strings.Contains(style, "Proactive continuation "+tc.want)) {
				t.Fatalf("incorrect QQ delivery guidance: %s", style)
			}
		}
	}
}

func TestAttachedCLISkillsAndSandboxUseSessionWorkspace(t *testing.T) {
	ctx := constants.WithClientSurface(t.Context(), constants.ClientSurfaceCLI)
	terminalDir, projectDir := t.TempDir(), t.TempDir()
	for name, root := range map[string]string{"terminal-only": terminalDir, "session-only": projectDir} {
		dir := filepath.Join(root, ".agents", "skills", name)
		if err := os.MkdirAll(dir, 0755); err != nil {
			t.Fatal(err)
		}
		content := "---\nname: " + name + "\ndescription: Test skill\n---\nSteps for " + name + "."
		if err := os.WriteFile(filepath.Join(dir, "SKILL.md"), []byte(content), 0600); err != nil {
			t.Fatal(err)
		}
	}

	repo := newTestRepo(t)
	ctx = sandboxpolicy.WithWorkingDirectory(ctx, terminalDir)
	session, err := repo.CreateSession(ctx, "attached", projectDir)
	if err != nil {
		t.Fatal(err)
	}
	skillsRoot := t.TempDir()
	skills := skillsvc.NewSkillRuntimeService(skillsvc.NewFileSystemSkillStore(skillsRoot), skillsRoot)
	svc := NewChatService(repo, nil, nil, nil, skills)
	tail, err := svc.buildDynamicContextTail(ctx, session.ID)
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, msg := range tail {
		if msg.ContextLayer == "skill_catalog" {
			found = strings.Contains(msg.Content, "session-only") && !strings.Contains(msg.Content, "terminal-only")
		}
	}
	if !found {
		t.Fatalf("session skill missing or terminal skill leaked: %+v", tail)
	}

	turnCtx := svc.withSessionCLIWorkspace(ctx, session)
	policy, err := svc.resolveSandboxPolicy(turnCtx, session.WorkingDirectory)
	if err != nil || policy.CWD() != projectDir {
		t.Fatalf("sandbox policy = %v, err = %v", policy, err)
	}
	toolRuntime := svc.agent.newTurnToolRuntime(turnCtx, session.ID, policy, map[string]struct{}{})
	content, _, err := toolRuntime.SkillRuntime.ActivateSkill("agent:project:session-only", toolRuntime.ActivatedSkills)
	if err != nil || !strings.Contains(content, "Steps for session-only.") {
		t.Fatalf("session skill activation = %q, err = %v", content, err)
	}
}
