package usage

import (
	"context"
	"errors"
	"slimebot/internal/domain"
	"slimebot/internal/services/llm"
	"testing"
)

type memoryStore struct {
	records []domain.UsageRecord
}

func (s *memoryStore) RecordUsage(_ context.Context, record *domain.UsageRecord) error {
	s.records = append(s.records, *record)
	return nil
}
func (s *memoryStore) SummarizeUsage(context.Context, domain.UsageQuery) ([]domain.UsageSummary, error) {
	return nil, nil
}

type provider struct {
	calls  int
	config llm.ModelRuntimeConfig
	result *llm.StreamResult
	err    error
}

func (p *provider) StreamChatWithTools(_ context.Context, config llm.ModelRuntimeConfig, _ []llm.ChatMessage, _ []llm.ToolDef, _ llm.StreamCallbacks) (*llm.StreamResult, error) {
	p.calls++
	p.config = config
	return p.result, p.err
}

func TestObserverRecordsSuccessfulNonZeroUsageAndSnapshot(t *testing.T) {
	store := &memoryStore{}
	provider := &provider{result: &llm.StreamResult{TokenUsage: &llm.TokenUsage{InputTokens: 100, OutputTokens: 12, CacheCreationInputTokens: 7, CacheReadInputTokens: 40, TotalTokens: 152}}}
	service := NewService(store)
	ctx := WithScope(context.Background(), Scope{RootSessionID: "root", SessionID: "child", RequestID: "turn", WorkingDirectory: "/work/project"})
	ctx = llm.WithRequestObserver(ctx, service.ObserveRequest)
	_, err := llm.NewFactory(provider).GetProvider(llm.ProviderAnthropic).StreamChatWithTools(ctx, llm.ModelRuntimeConfig{Provider: llm.ProviderAnthropic, ConfigID: "model-config", Model: "claude", ContextSize: 10000, MaxOutputTokens: 1000, Purpose: "chat"}, nil, nil, llm.StreamCallbacks{})
	if err != nil || len(store.records) != 1 {
		t.Fatalf("records = %+v %v", store.records, err)
	}
	record := store.records[0]
	if record.RootSessionID != "root" || record.SessionID != "child" || record.WorkingDirectory != "/work/project" || record.ModelConfigID != "model-config" || record.TotalTokens != 152 || record.CacheReadInputTokens != 40 || record.Purpose != "chat" {
		t.Fatalf("snapshot = %+v", record)
	}
}

func TestObserverSkipsFailuresAndZeroUsage(t *testing.T) {
	store := &memoryStore{}
	provider := &provider{result: &llm.StreamResult{TokenUsage: &llm.TokenUsage{OutputTokens: 1}}, err: errors.New("failed")}
	ctx := llm.WithRequestObserver(WithScope(context.Background(), Scope{RootSessionID: "root"}), NewService(store).ObserveRequest)
	_, _ = llm.NewFactory(provider).GetProvider(llm.ProviderOpenAI).StreamChatWithTools(ctx, llm.ModelRuntimeConfig{Purpose: "compaction"}, nil, nil, llm.StreamCallbacks{})
	provider.err = nil
	provider.result.TokenUsage = &llm.TokenUsage{}
	_, _ = llm.NewFactory(provider).GetProvider(llm.ProviderOpenAI).StreamChatWithTools(ctx, llm.ModelRuntimeConfig{Purpose: "chat"}, nil, nil, llm.StreamCallbacks{})
	if len(store.records) != 0 {
		t.Fatalf("unexpected records: %+v", store.records)
	}
}

func TestTitleUsageIsRecorded(t *testing.T) {
	store := &memoryStore{records: []domain.UsageRecord{{RootSessionID: "root", OutputTokens: 10}}}
	provider := &provider{result: &llm.StreamResult{TokenUsage: &llm.TokenUsage{InputTokens: 5, OutputTokens: 2}}}
	ctx := WithScope(context.Background(), Scope{RootSessionID: "root"})
	ctx = llm.WithRequestObserver(ctx, NewService(store).ObserveRequest)
	_, err := llm.NewFactory(provider).GetProvider(llm.ProviderOpenAI).StreamChatWithTools(ctx, llm.ModelRuntimeConfig{Purpose: "title"}, nil, nil, llm.StreamCallbacks{})
	if err != nil || provider.calls != 1 || len(store.records) != 2 || store.records[1].TotalTokens != 7 {
		t.Fatalf("title accounting: calls=%d records=%+v err=%v", provider.calls, store.records, err)
	}
}

func TestScopeFallsBackToPrivacySession(t *testing.T) {
	store := &memoryStore{}
	provider := &provider{result: &llm.StreamResult{TokenUsage: &llm.TokenUsage{OutputTokens: 1}}}
	ctx := llm.WithPrivacyScope(context.Background(), "privacy-root", "", "title")
	ctx = llm.WithRequestObserver(ctx, NewService(store).ObserveRequest)
	_, err := llm.NewFactory(provider).GetProvider(llm.ProviderOpenAI).StreamChatWithTools(ctx, llm.ModelRuntimeConfig{Purpose: "title"}, nil, nil, llm.StreamCallbacks{})
	if err != nil || len(store.records) != 1 || store.records[0].RootSessionID != "privacy-root" {
		t.Fatalf("fallback: %+v %v", store.records, err)
	}
}
