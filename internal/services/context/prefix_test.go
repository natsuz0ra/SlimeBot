package contextsvc

import (
	"context"
	"reflect"
	"testing"

	"slimebot/internal/domain"
	llm "slimebot/internal/services/llm"
)

func TestCheckpointRefreshesFrozenPrefixAndCacheClockTogether(t *testing.T) {
	provider := &summaryProvider{}
	factory := llm.NewFactory(provider)
	factory.Register(llm.ProviderAnthropic, provider)
	_, repo, service, legacy := newProtocolRun(t, factory, longHistory())
	ctx := t.Context()
	legacy.Close()
	latest, err := repo.AddMessageWithInput(ctx, domain.AddMessageInput{SessionID: legacy.scope, Role: "user", Content: "use the current facts"})
	if err != nil {
		t.Fatal(err)
	}
	prefix := []llm.ChatMessage{{Role: "system", Content: "base", ContextLayer: "system"}, {Role: "system", Content: "original memory", ContextLayer: "memory"}}
	refreshed := []llm.ChatMessage{{Role: "system", Content: "new instructions", ContextLayer: "system"}, {Role: "system", Content: "latest memory", ContextLayer: "memory"}}
	rebuilds := 0
	options := PrefixOptions{WorkingDirectory: "project", Memory: "original memory", UserMessageID: latest.ID}
	run, err := service.Begin(ctx, legacy.scope, "first", prefix, reloadSeeds(t, repo, legacy.scope), options)
	if err != nil {
		t.Fatal(err)
	}
	cfg := config()
	cfg.Provider = llm.ProviderAnthropic
	cfg.ContextSize = 65536
	first, err := run.Prepare(ctx, cfg, nil, false)
	if err != nil || first.Compacted {
		t.Fatalf("initial prepare: compacted=%v err=%v", first.Compacted, err)
	}
	run.RecordPromptUsage(ctx, &llm.StreamResult{PromptCacheTTL: "1h", TokenUsage: &llm.TokenUsage{
		InputTokens: 12000, CacheReadInputTokens: 1000,
	}}, cfg, first.Messages, nil)
	run.Close()

	manual := PrefixOptions{WorkingDirectory: "project", Rebuild: func(_ context.Context) ([]llm.ChatMessage, error) {
		rebuilds++
		return refreshed, nil
	}}
	run, err = service.Begin(ctx, legacy.scope, "compact", prefix, reloadSeeds(t, repo, legacy.scope), manual)
	if err != nil {
		t.Fatal(err)
	}
	defer run.Close()
	prepared, err := run.PrepareWithReason(ctx, cfg, nil, true, "manual")
	if err != nil || !prepared.Compacted || rebuilds != 1 || !reflect.DeepEqual(prepared.Messages[:2], refreshed) {
		t.Fatalf("checkpoint refresh: compacted=%v rebuilds=%d err=%v", prepared.Compacted, rebuilds, err)
	}
	head, err := repo.GetContextHead(ctx, legacy.scope)
	frozen, ok := FrozenPrefix(head, "project", refreshed[0].Content)
	if err != nil || !ok || !reflect.DeepEqual(frozen, refreshed) || head.CacheStateJSON != "" || head.ProjectionRevision != 1 {
		t.Fatalf("checkpoint did not atomically refresh prefix and clock: %+v %v", head, err)
	}
	if scope := run.PromptCacheScope(cfg, llm.PromptCacheScope{IsInteractive: true}); scope.TTL != "5m" {
		t.Fatalf("post-checkpoint TTL = %q", scope.TTL)
	}
}
