package usage

import (
	"context"
	"slimebot/internal/domain"
	"slimebot/internal/services/llm"
	"time"

	"github.com/google/uuid"
)

type Scope struct {
	RootSessionID    string
	SessionID        string
	RequestID        string
	WorkingDirectory string
}

type scopeKey struct{}

func WithScope(ctx context.Context, scope Scope) context.Context {
	return context.WithValue(ctx, scopeKey{}, scope)
}

func ScopeFromContext(ctx context.Context) Scope {
	scope, _ := ctx.Value(scopeKey{}).(Scope)
	return scope
}

type Service struct {
	store domain.UsageStore
}

func NewService(store domain.UsageStore) *Service {
	return &Service{store: store}
}

func (s *Service) Summary(ctx context.Context, query domain.UsageQuery) ([]domain.UsageSummary, error) {
	return s.store.SummarizeUsage(ctx, query)
}

func (s *Service) ObserveRequest(ctx context.Context, model llm.ModelRuntimeConfig, _ []llm.ChatMessage, _ []llm.ToolDef) (func(*llm.StreamResult, error) error, error) {
	scope := ScopeFromContext(ctx)
	if scope.RootSessionID == "" {
		scope.RootSessionID = llm.PrivacyScopeFromContext(ctx).SessionID
	}
	if scope.SessionID == "" {
		scope.SessionID = scope.RootSessionID
	}
	if model.Purpose != "title" {
		resolved, err := llm.ResolveRequestConfig(model)
		if err != nil {
			return nil, err
		}
		model = resolved
	}
	llm.ReplaceRequestConfig(ctx, model)
	return func(result *llm.StreamResult, requestErr error) error {
		if requestErr != nil || result == nil || result.TokenUsage == nil || result.TokenUsage.IsZero() || scope.RootSessionID == "" {
			return nil
		}
		tokens := result.TokenUsage
		total := tokens.TotalTokens
		if total <= 0 {
			total = tokens.InputContextTokens(model.Provider) + tokens.OutputTokens
		}
		record := &domain.UsageRecord{
			ID: uuid.NewString(), RootSessionID: scope.RootSessionID, SessionID: scope.SessionID,
			RequestID: scope.RequestID, Purpose: model.Purpose, Provider: model.Provider,
			ModelConfigID: model.ConfigID, Model: model.Model, WorkingDirectory: scope.WorkingDirectory,
			InputTokens: int64(tokens.InputTokens), OutputTokens: int64(tokens.OutputTokens),
			CacheCreationInputTokens: int64(tokens.CacheCreationInputTokens),
			CacheReadInputTokens:     int64(tokens.CacheReadInputTokens),
			TotalTokens:              int64(total),
			CreatedAt:                time.Now(),
		}
		writeCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
		defer cancel()
		return s.store.RecordUsage(writeCtx, record)
	}, nil
}
