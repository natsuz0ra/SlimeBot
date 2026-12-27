package contextsvc

import (
	"encoding/json"
	"strings"
	"testing"

	"slimebot/internal/domain"
	llm "slimebot/internal/services/llm"
)

func TestMillionTokenPromptStaysBelowPressureAfterPrefixAndToolsChange(t *testing.T) {
	ctx := t.Context()
	cfg := config()
	cfg.Provider, cfg.Model, cfg.ContextSize = llm.ProviderDeepSeek, "deepseek-flash", 1_048_576
	provider := &summaryProvider{}
	shortHistory := []llm.ChatMessage{
		{Role: "user", Content: "first question"},
		{Role: "assistant", Content: "first answer"},
		{Role: "user", Content: "second question"},
		{Role: "assistant", Content: "second answer"},
		{Role: "user", Content: "third question"},
		{Role: "assistant", Content: "third answer"},
		{Role: "user", Content: "continue"},
	}
	_, repo, service, run := newProtocolRun(t, llm.NewFactory(provider), shortHistory)
	if err := repo.SaveContextCalibration(ctx, &domain.ContextCalibration{
		Provider: cfg.Provider, Model: cfg.Model, Ratio: 1.897, Samples: 730,
	}); err != nil {
		t.Fatal(err)
	}
	tools := []llm.ToolDef{{Name: "read", Description: strings.Repeat("read the file ", 2780)}}
	small, err := run.Prepare(ctx, cfg, tools, false)
	if err != nil {
		t.Fatal(err)
	}
	if oldRatio := 26398.0 / float64(small.InputTokens); oldRatio < 1.9 || oldRatio > 2.1 {
		t.Fatalf("fixture no longer models the fixed tool overhead: %.3f", oldRatio)
	}
	run.RecordPromptUsage(ctx, &llm.StreamResult{TokenUsage: &llm.TokenUsage{InputTokens: 26398}}, cfg, small.Messages, tools)
	if run.calibration != 1 || run.calibrationSample != 0 {
		t.Fatalf("small request affected calibration: ratio=%v samples=%d", run.calibration, run.calibrationSample)
	}
	// The next long request also exercises the estimate with no usable anchor.
	if err := run.Append(ctx, llm.ChatMessage{Role: "assistant", Content: strings.Repeat("abc def ghi ", 101600)}); err != nil {
		t.Fatal(err)
	}
	withSmallAnchor, err := run.Prepare(ctx, cfg, tools, false)
	if err != nil || withSmallAnchor.Compacted || withSmallAnchor.InputTokens >= cfg.ContextSize/2 {
		t.Fatalf("short prompt usage inflated long history: input=%d err=%v", withSmallAnchor.InputTokens, err)
	}
	run.cacheClock.Anchor = nil
	long, err := run.Prepare(ctx, cfg, tools, false)
	if err != nil || long.Compacted || long.InputTokens >= cfg.ContextSize/2 || provider.calls != 0 {
		t.Fatalf("long prompt compacted without an anchor: input=%d calls=%d err=%v", long.InputTokens, provider.calls, err)
	}
	if long.Budget.Pressure != 786432 || float64(long.InputTokens)*1.897 < float64(long.Budget.Pressure) {
		t.Fatalf("fixture no longer crosses pressure with the legacy ratio: input=%d pressure=%d", long.InputTokens, long.Budget.Pressure)
	}
	run.RecordPromptUsage(ctx, &llm.StreamResult{TokenUsage: &llm.TokenUsage{InputTokens: 355323}}, cfg, long.Messages, tools)
	if run.calibration >= 1 || run.calibrationSample != 1 {
		t.Fatalf("large observation did not replace the legacy ratio: ratio=%v samples=%d", run.calibration, run.calibrationSample)
	}
	run.Close()

	newUser, err := repo.AddMessageWithInput(ctx, domain.AddMessageInput{SessionID: run.scope, Role: "user", Content: "next turn"})
	if err != nil {
		t.Fatal(err)
	}
	newPrefix := []llm.ChatMessage{{Role: "system", ContextLayer: "system", Content: "Updated instructions for the next turn."}}
	reload, err := service.Begin(ctx, run.scope, "next", newPrefix, reloadSeeds(t, repo, run.scope), PrefixOptions{UserMessageID: newUser.ID})
	if err != nil {
		t.Fatal(err)
	}
	defer reload.Close()
	newTools := append(append([]llm.ToolDef(nil), tools...), llm.ToolDef{Name: "list", Description: "List files."})
	next, err := reload.Prepare(ctx, cfg, newTools, false)
	if err != nil {
		t.Fatal(err)
	}
	anchor := reload.cacheClock.Anchor
	if anchor == nil || anchor.InputTokens != 355323 || anchor.FixedTokens == 0 {
		t.Fatalf("prefix refresh lost the measured anchor: %+v", anchor)
	}
	system, history, runtime := splitPrompt(next.Messages)
	fixed := reload.fixedPromptTokens(system, runtime, newTools)
	suffix, _ := estimateMessages(history[anchor.HistoryLen:], cfg.Provider)
	want := 355323 + fixed - anchor.FixedTokens + reload.scaleHistory(suffix)
	if next.Compacted || provider.calls != 0 || next.InputTokens != want || next.InputTokens >= cfg.ContextSize/2 {
		t.Fatalf("changed prompt: input=%d want=%d compacted=%v calls=%d", next.InputTokens, want, next.Compacted, provider.calls)
	}
}

func TestLegacyAnchorSurvivesToolChangeButRejectsHistoryAndRouteChanges(t *testing.T) {
	cfg := config()
	user := llm.ChatMessage{Role: "user", Content: "original history"}
	run := Ephemeral(nil, []llm.ChatMessage{user})
	run.routeHash, run.provider = RouteHash(cfg), cfg.Provider
	legacy, err := json.Marshal(map[string]any{
		"RouteHash": run.routeHash, "HistoryHash": messageHash([]llm.ChatMessage{user}), "HistoryLen": 1,
		"SystemHash": messageHash(nil), "ToolsHash": toolHash(nil), "LastAnchorPromptTokens": 355323, "LastAnchorEntryID": 1,
	})
	if err != nil {
		t.Fatal(err)
	}
	run.cacheClock = readCacheClock(string(legacy))
	tools := []llm.ToolDef{{Name: "read", Description: "Read files."}}
	messages := []llm.ChatMessage{user}
	if got, want := run.measurePressure(messages, tools, 0), 355323+estimateTools(tools); got != want {
		t.Fatalf("legacy anchor with changed tools = %d, want %d", got, want)
	}
	messages[0].Content = "edited history"
	if got, want := run.measurePressure(messages, tools, 0), run.measure(messages, tools, 0); got != want {
		t.Fatalf("edited history reused the anchor: %d, want %d", got, want)
	}
	messages[0] = user
	run.snapshot.Head.ProjectionRevision++
	if got, want := run.measurePressure(messages, tools, 0), run.measure(messages, tools, 0); got != want {
		t.Fatalf("changed projection reused the anchor: %d, want %d", got, want)
	}
	run.snapshot.Head.ProjectionRevision--
	cfg.BaseURL = "https://another.example"
	run.routeHash = RouteHash(cfg)
	if got, want := run.measurePressure(messages, tools, 0), run.measure(messages, tools, 0); got != want {
		t.Fatalf("changed route reused the anchor: %d, want %d", got, want)
	}
}

func TestPromptUsageKeepsValidAnchorAndSkipsInvalidCalibrationSamples(t *testing.T) {
	ctx := t.Context()
	cfg := config()
	cfg.ContextSize = 65536
	run := Ephemeral(nil, []llm.ChatMessage{{Role: "user", Content: strings.Repeat("abc ", 8500)}})
	p, err := run.Prepare(ctx, cfg, nil, false)
	if err != nil {
		t.Fatal(err)
	}
	usage := &llm.StreamResult{TokenUsage: &llm.TokenUsage{InputTokens: 10000}}
	run.RecordPromptUsage(ctx, usage, cfg, p.Messages, nil)
	anchor, samples := run.cacheClock.Anchor, run.calibrationSample
	if anchor == nil || samples != 1 {
		t.Fatalf("measured request was not recorded: anchor=%+v samples=%d", anchor, samples)
	}
	tools := []llm.ToolDef{{Name: "read"}}
	run.RecordPromptUsage(ctx, &llm.StreamResult{TokenUsage: &llm.TokenUsage{OutputTokens: 10}}, cfg, p.Messages, tools)
	run.emergencyPruned = true
	run.RecordPromptUsage(ctx, usage, cfg, p.Messages, tools)
	run.emergencyPruned = false
	other := cfg
	other.BaseURL = "https://another.example"
	run.RecordPromptUsage(ctx, usage, other, p.Messages, tools)
	if run.cacheClock.Anchor != anchor || run.calibrationSample != samples {
		t.Fatalf("invalid sample replaced prior measurements: anchor=%+v samples=%d", run.cacheClock.Anchor, run.calibrationSample)
	}
}

func TestMillionTokenPromptCompactsAtMeasuredPressureOrOverflow(t *testing.T) {
	for _, force := range []bool{false, true} {
		reason := "pressure"
		actual := 786432
		if force {
			reason = "overflow"
			actual = 355323
		}
		t.Run(reason, func(t *testing.T) {
			ctx := t.Context()
			cfg := config()
			cfg.ContextSize = 1_048_576
			provider := &summaryProvider{}
			history := []llm.ChatMessage{
				{Role: "user", Content: strings.Repeat("abc ", 158000)},
				{Role: "assistant", Content: strings.Repeat("def ", 158000)},
				{Role: "user", Content: "latest input"},
			}
			run := Ephemeral(llm.NewFactory(provider), history)
			initial, err := run.Prepare(ctx, cfg, nil, false)
			if err != nil || initial.Compacted {
				t.Fatalf("initial prompt compacted: %v", err)
			}
			if !force {
				below := actual - 1
				run.RecordPromptUsage(ctx, &llm.StreamResult{TokenUsage: &llm.TokenUsage{InputTokens: below}}, cfg, initial.Messages, nil)
				p, err := run.Prepare(ctx, cfg, nil, false)
				if err != nil || p.Compacted || p.BeforeTokens != below {
					t.Fatalf("prompt below pressure: input=%d compacted=%v err=%v", p.BeforeTokens, p.Compacted, err)
				}
			}
			run.RecordPromptUsage(ctx, &llm.StreamResult{TokenUsage: &llm.TokenUsage{InputTokens: actual}}, cfg, initial.Messages, nil)
			p, err := run.Prepare(ctx, cfg, nil, force)
			if err != nil || !p.Compacted || p.BeforeTokens != actual || p.Reason != reason || p.InputTokens > p.Budget.HardInput || provider.calls == 0 {
				t.Fatalf("compaction failed: input=%d before=%d reason=%s compacted=%v calls=%d err=%v",
					p.InputTokens, p.BeforeTokens, p.Reason, p.Compacted, provider.calls, err)
			}
		})
	}
}

func TestHardInputStillRejectsOversizedUnmeasuredInputWithLowRatio(t *testing.T) {
	cfg := config()
	run := Ephemeral(nil, []llm.ChatMessage{{Role: "user", Content: strings.Repeat("abc ", 6200)}})
	run.calibration = minCalibrationRatio
	p, err := run.Prepare(t.Context(), cfg, nil, false)
	if err == nil || p.InputTokens <= p.Budget.HardInput {
		t.Fatalf("oversized input passed hard limit: input=%d hard=%d err=%v", p.InputTokens, p.Budget.HardInput, err)
	}

	run = Ephemeral(nil, []llm.ChatMessage{{Role: "user", Content: "initial input"}})
	first, err := run.Prepare(t.Context(), cfg, nil, false)
	if err != nil {
		t.Fatal(err)
	}
	run.RecordPromptUsage(t.Context(), &llm.StreamResult{TokenUsage: &llm.TokenUsage{InputTokens: 100}}, cfg, first.Messages, nil)
	run.calibration = minCalibrationRatio
	if err := run.Append(t.Context(), llm.ChatMessage{Role: "user", Content: strings.Repeat("abc ", 6200)}); err != nil {
		t.Fatal(err)
	}
	p, err = run.Prepare(t.Context(), cfg, nil, false)
	if err == nil || p.BeforeTokens <= p.Budget.HardInput {
		t.Fatalf("oversized suffix passed hard limit: input=%d hard=%d err=%v", p.BeforeTokens, p.Budget.HardInput, err)
	}
}

func TestOverflowCanRecoverByPruningWhenCompactionIsDisabled(t *testing.T) {
	cfg := config()
	history := []llm.ChatMessage{
		{Role: "user", Content: "Inspect the execution output."},
		{Role: "assistant", ToolCalls: []llm.ToolCallInfo{{ID: "call", Name: "exec"}}},
		{Role: "tool", ToolCallID: "call", Content: strings.Repeat("execution output ", 2000)},
	}
	run := Ephemeral(nil, history)
	run.service.disabled = true
	p, err := run.Prepare(t.Context(), cfg, nil, true)
	if err != nil || !p.EmergencyPruned || p.Compacted || p.Reason != "overflow" ||
		p.BeforeTokens <= p.Budget.HardInput || p.InputTokens > p.Budget.HardInput {
		t.Fatalf("overflow pruning failed: before=%d input=%d pruned=%v reason=%s err=%v",
			p.BeforeTokens, p.InputTokens, p.EmergencyPruned, p.Reason, err)
	}
	if len(p.Messages) != len(history) || p.Messages[0].Content != history[0].Content || p.Messages[2].ToolCallID != "call" {
		t.Fatal("pruning did not preserve the user input and tool pairing")
	}
	run.RecordPromptUsage(t.Context(), &llm.StreamResult{TokenUsage: &llm.TokenUsage{InputTokens: p.InputTokens}}, cfg, p.Messages, nil)
	if run.cacheClock.Anchor != nil || run.calibrationSample != 0 {
		t.Fatal("temporarily pruned request updated the usage anchor or calibration")
	}
}

func TestEstimateCountsReasoningReplayedByEachProtocol(t *testing.T) {
	if got := EstimateText("这是常见中文"); got != 8 {
		t.Fatalf("estimated Han tokens = %d, want 8", got)
	}
	message := llm.ChatMessage{Role: "assistant", Content: "answer"}
	baseline, _ := estimateMessages([]llm.ChatMessage{message}, llm.ProviderGemini)
	message.ReasoningContent = "reasoning"
	message.ThinkingBlocks = []llm.ThinkingBlockInfo{{Thinking: "thought", Signature: "signature"}}
	openAI, _ := estimateMessages([]llm.ChatMessage{message}, llm.ProviderOpenAI)
	deepSeek, _ := estimateMessages([]llm.ChatMessage{message}, llm.ProviderDeepSeek)
	anthropic, _ := estimateMessages([]llm.ChatMessage{message}, llm.ProviderAnthropic)
	gemini, _ := estimateMessages([]llm.ChatMessage{message}, llm.ProviderGemini)
	if gemini != baseline || openAI != baseline+EstimateText(message.ReasoningContent) || deepSeek != openAI ||
		anthropic != baseline+EstimateText("thought")+EstimateText("signature") {
		t.Fatalf("reasoning cost: base=%d gemini=%d openai=%d deepseek=%d anthropic=%d",
			baseline, gemini, openAI, deepSeek, anthropic)
	}
}
