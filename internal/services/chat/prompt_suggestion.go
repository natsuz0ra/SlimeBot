package chat

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"sync"
	"time"

	"slimebot/internal/logging"
	contextsvc "slimebot/internal/services/context"
	llmsvc "slimebot/internal/services/llm"
)

const (
	promptSuggestionMaxUserRunes      = 600
	promptSuggestionMaxAssistantRunes = 1200
	promptSuggestionMaxOutputRunes    = 100
	promptSuggestionTimeout           = 15 * time.Second
)

var promptSuggestionSystemPrompt = `You predict the single most likely, useful next message the user would type in this conversation.

Return ONLY a JSON object: {"suggestion":"..."}

Rules:
- Write from the user's perspective, as a direct follow-up prompt they would send next.
- Match the user's language and tone (concise, natural, conversational).
- Keep it short: one concise sentence, ideally under 35 Chinese characters or 12 English words (never over 100 characters).
- Ground it in what the assistant just completed, found, or offered (e.g. run tests, commit changes, inspect a detail, refine a UI behavior).
- No surrounding quotes, no markdown, no numbering, no line breaks, and no prefixes like "Next:" or "You can ask:".
- If there is no clear or helpful follow-up, return {"suggestion":""}.`

type promptSuggestionState struct {
	gen    uint64
	cancel context.CancelFunc
}

type promptSuggestionGenerator struct {
	factory *llmsvc.Factory

	mu       sync.Mutex
	sessions map[string]*promptSuggestionState
}

func newPromptSuggestionGenerator(factory *llmsvc.Factory) *promptSuggestionGenerator {
	return &promptSuggestionGenerator{
		factory:  factory,
		sessions: make(map[string]*promptSuggestionState),
	}
}

func (g *promptSuggestionGenerator) begin(sessionID string, baseCtx context.Context) (uint64, context.Context, context.CancelFunc) {
	g.mu.Lock()
	defer g.mu.Unlock()

	if len(g.sessions) > 2048 {
		for id, st := range g.sessions {
			if st.cancel == nil {
				delete(g.sessions, id)
			}
			if len(g.sessions) <= 1024 {
				break
			}
		}
	}

	st := g.sessions[sessionID]
	if st == nil {
		st = &promptSuggestionState{}
		g.sessions[sessionID] = st
	}
	if st.cancel != nil {
		st.cancel()
	}
	st.gen++
	gen := st.gen
	ctx, cancel := context.WithTimeout(baseCtx, promptSuggestionTimeout)
	st.cancel = cancel
	return gen, ctx, cancel
}

func (g *promptSuggestionGenerator) cancel(sessionID string) {
	if g == nil || strings.TrimSpace(sessionID) == "" {
		return
	}
	g.mu.Lock()
	defer g.mu.Unlock()

	st := g.sessions[sessionID]
	if st == nil {
		st = &promptSuggestionState{}
		g.sessions[sessionID] = st
	}
	if st.cancel != nil {
		st.cancel()
		st.cancel = nil
	}
	st.gen++
}

func (g *promptSuggestionGenerator) isCurrent(sessionID string, gen uint64) bool {
	g.mu.Lock()
	defer g.mu.Unlock()
	st := g.sessions[sessionID]
	return st != nil && st.gen == gen
}

func (g *promptSuggestionGenerator) finish(sessionID string, gen uint64) {
	g.mu.Lock()
	defer g.mu.Unlock()
	if st := g.sessions[sessionID]; st != nil && st.gen == gen {
		st.cancel = nil
	}
}

func (g *promptSuggestionGenerator) generate(ctx context.Context, modelConfig llmsvc.ModelRuntimeConfig, userMsg, assistantMsg string) (string, error) {
	if g == nil || g.factory == nil {
		return "", fmt.Errorf("prompt suggestion provider factory unavailable")
	}

	cleanUser := truncateForTitleContext(strings.TrimSpace(userMsg), promptSuggestionMaxUserRunes)
	cleanAssistant := truncateForTitleContext(strings.TrimSpace(StripContentMarkers(assistantMsg)), promptSuggestionMaxAssistantRunes)
	if cleanUser == "" || cleanAssistant == "" {
		return "", nil
	}

	protectedUser, err := g.factory.ProtectText(ctx, modelConfig, cleanUser)
	if err != nil {
		return "", err
	}
	protectedAssistant, err := g.factory.ProtectText(ctx, modelConfig, cleanAssistant)
	if err != nil {
		return "", err
	}

	messages := []llmsvc.ChatMessage{
		{Role: "system", Content: promptSuggestionSystemPrompt},
		{Role: "user", Content: buildPromptSuggestionUserPrompt(protectedUser, protectedAssistant)},
	}

	provider, err := g.factory.ResolveProvider(modelConfig.Provider)
	if err != nil {
		return "", err
	}

	var buf strings.Builder
	cfg := modelConfig
	cfg.ThinkingLevel = llmsvc.ThinkingLevelOff
	cfg.MaxOutputTokens = 160
	cfg.Purpose = "prompt_suggestion"
	budget, budgetErr := contextsvc.RequestBudget(cfg)
	if budgetErr != nil {
		return "", budgetErr
	}
	if contextsvc.Estimate(messages, nil) > budget.HardInput {
		return "", fmt.Errorf("prompt suggestion input exceeds context budget")
	}

	_, err = provider.StreamChatWithTools(ctx, cfg, messages, nil, llmsvc.StreamCallbacks{
		OnChunk: func(chunk string) error {
			buf.WriteString(chunk)
			return nil
		},
	})
	if err != nil {
		return "", err
	}

	return parsePromptSuggestionFromJSON(buf.String()), nil
}

func (s *ChatService) cancelPromptSuggestion(sessionID string) {
	if s == nil || s.promptSuggestionGen == nil {
		return
	}
	s.promptSuggestionGen.cancel(sessionID)
}

func (s *ChatService) maybeGeneratePromptSuggestionAsync(
	turnCtx context.Context,
	sessionID string,
	modelConfig llmsvc.ModelRuntimeConfig,
	userContent string,
	assistantContent string,
	onSuggestion func(sessionID, suggestion string),
) {
	if s == nil || s.promptSuggestionGen == nil || onSuggestion == nil {
		return
	}
	if strings.TrimSpace(sessionID) == "" || strings.TrimSpace(modelConfig.Provider) == "" {
		return
	}
	if strings.TrimSpace(userContent) == "" || strings.TrimSpace(StripContentMarkers(assistantContent)) == "" {
		return
	}

	var delivered <-chan struct{}
	if turnCtx != nil {
		delivered, _ = turnCtx.Value(deliveryKey{}).(<-chan struct{})
	}
	gen := s.promptSuggestionGen
	baseCtx := llmsvc.WithPrivacyScope(context.Background(), sessionID, "", "prompt_suggestion")
	generation, ctx, cancel := gen.begin(sessionID, baseCtx)

	go func() {
		defer cancel()
		defer gen.finish(sessionID, generation)

		suggestion, err := gen.generate(ctx, modelConfig, userContent, assistantContent)
		if err != nil {
			if ctx.Err() == nil {
				logging.Info("prompt_suggestion_failed", "session", sessionID, "error", err.Error())
			}
			return
		}
		if suggestion == "" || ctx.Err() != nil {
			return
		}
		if delivered != nil {
			select {
			case <-delivered:
			case <-ctx.Done():
				return
			}
		}
		if ctx.Err() != nil || !gen.isCurrent(sessionID, generation) {
			return
		}
		onSuggestion(sessionID, suggestion)
	}()
}

func buildPromptSuggestionUserPrompt(userMsg, assistantMsg string) string {
	var b strings.Builder
	b.WriteString("Latest user message:\n")
	b.WriteString(userMsg)
	b.WriteString("\n\nLatest assistant reply:\n")
	b.WriteString(assistantMsg)
	return b.String()
}

func parsePromptSuggestionFromJSON(raw string) string {
	text := strings.TrimSpace(raw)
	if text == "" {
		return ""
	}
	start := strings.Index(text, "{")
	if start >= 0 {
		end := strings.LastIndex(text, "}")
		if end <= start {
			return ""
		}
		var result struct {
			Suggestion string `json:"suggestion"`
		}
		if err := json.Unmarshal([]byte(text[start:end+1]), &result); err != nil {
			return ""
		}
		return cleanGeneratedPromptSuggestion(result.Suggestion)
	}
	return cleanGeneratedPromptSuggestion(text)
}

func cleanGeneratedPromptSuggestion(raw string) string {
	s := strings.TrimSpace(raw)
	s = strings.Trim(s, "\"'“”`")
	s = strings.ReplaceAll(s, "\r", " ")
	s = strings.ReplaceAll(s, "\n", " ")
	s = strings.ReplaceAll(s, "\t", " ")
	s = strings.Join(strings.Fields(s), " ")
	s = strings.TrimSpace(strings.Trim(s, "\"'“”`"))
	if s == "" {
		return ""
	}
	if len([]rune(s)) > promptSuggestionMaxOutputRunes {
		return ""
	}
	return s
}
