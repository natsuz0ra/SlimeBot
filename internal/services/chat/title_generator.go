package chat

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"sync"
	"time"

	"slimebot/internal/domain"
	"slimebot/internal/logging"

	contextsvc "slimebot/internal/services/context"
	llmsvc "slimebot/internal/services/llm"
)

const (
	titleMaxUserRunes   = 500
	titleMaxOutputRunes = 20
	titleTimeout        = 30 * time.Second
)

var initialSessionNames = map[string]struct{}{
	"":            {},
	"New Chat":    {},
	"New Session": {},
	"新会话":         {},
	"未命名会话":       {},
}

var titleSystemPrompt = `You are a concise title generator. Given the user's opening message, generate a short title that summarizes the conversation topic.

Return ONLY a JSON object: {"title":"..."}

Rules:
- Keep the title under 20 characters (or similarly concise in non-Latin scripts)
- Match the user's language
- Prefer "action + object" format (e.g., "优化登录流程", "Fix mobile layout")
- No quotes inside the title, no line breaks, no extra tags
- Be specific, not vague

Good: {"title": "优化登录页面布局"}
Good: {"title": "Fix mobile layout bug"}
Good: {"title": "实现文件上传功能"}
Bad (too vague): {"title": "聊天"}
Bad (too long): {"title": "调查并修复移动端登录按钮无法响应点击的问题"}`

// sessionTitleUpdater abstracts session title persistence.
type sessionTitleUpdater interface {
	UpdateSessionTitle(ctx context.Context, id, name string) (bool, error)
}

// titleGenerator makes standalone LLM calls to generate session titles.
type titleGenerator struct {
	factory *llmsvc.Factory
	store   sessionTitleUpdater

	mu        sync.Mutex
	attempted map[string]titleAttemptStatus // session IDs with in-flight or completed title generation
}

type titleAttemptStatus int

const (
	titleAttemptInFlight titleAttemptStatus = iota + 1
	titleAttemptCompleted
)

// newTitleGenerator creates a title generator with the given dependencies.
func newTitleGenerator(factory *llmsvc.Factory, store sessionTitleUpdater) *titleGenerator {
	return &titleGenerator{
		factory:   factory,
		store:     store,
		attempted: make(map[string]titleAttemptStatus),
	}
}

// generate makes one LLM call to produce a session title.
func (g *titleGenerator) generate(ctx context.Context, modelConfig llmsvc.ModelRuntimeConfig, userMsg string) (string, error) {
	protected, err := g.factory.ProtectText(ctx, modelConfig, userMsg)
	if err != nil {
		return "", err
	}
	userMsg = truncateForTitleContext(protected, titleMaxUserRunes)
	messages := []llmsvc.ChatMessage{
		{Role: "system", Content: titleSystemPrompt},
		{Role: "user", Content: buildTitleUserPrompt(userMsg)},
	}

	provider, err := g.factory.ResolveProvider(modelConfig.Provider)
	if err != nil {
		return "", err
	}

	// Collect full response via accumulator pattern (same as agent loop).
	var buf strings.Builder
	cfg := modelConfig
	cfg.ThinkingLevel = "" // no thinking for title generation
	cfg.MaxOutputTokens = 256
	cfg.Purpose = "title"
	budget, budgetErr := contextsvc.RequestBudget(cfg)
	if budgetErr != nil {
		return "", budgetErr
	}
	if contextsvc.Estimate(messages, nil) > budget.HardInput {
		return "", fmt.Errorf("标题生成输入超过预算")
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

	return parseTitleFromJSON(buf.String()), nil
}

// markAttempted records that title generation completed for this session.
func (g *titleGenerator) markAttempted(sessionID string) {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.attempted[sessionID] = titleAttemptCompleted
	if len(g.attempted) > 4096 {
		// Completed attempts are backed by the title lock and first-turn check.
		i := 0
		for id, status := range g.attempted {
			if status != titleAttemptCompleted || id == sessionID {
				continue
			}
			delete(g.attempted, id)
			i++
			if i >= 2048 {
				break
			}
		}
	}
}

// beginAttempt marks title generation as in-flight. It returns false if another
// attempt is already running or a title has already been completed.
func (g *titleGenerator) beginAttempt(sessionID string) bool {
	g.mu.Lock()
	defer g.mu.Unlock()
	if _, ok := g.attempted[sessionID]; ok {
		return false
	}
	g.attempted[sessionID] = titleAttemptInFlight
	return true
}

func isFirstTitleTurn(messages []llmsvc.ChatMessage) bool {
	seenUser := false
	for _, message := range messages {
		switch message.Role {
		case "user":
			if seenUser {
				return false
			}
			seenUser = true
		case "assistant", "tool":
			return false
		}
	}
	return true
}

// maybeGenerateTitleAsync runs in the background from the first-turn caller.
func (s *ChatService) maybeGenerateTitleAsync(
	session *domain.Session,
	modelConfig llmsvc.ModelRuntimeConfig,
	userContent string,
	titlePrefix string,
	onTitleGenerated func(sessionID, title string),
) {
	if session.IsTitleLocked {
		logging.Info("title_generation_skipped", "session", session.ID, "reason", "title_locked")
		return
	}
	if s.titleGen == nil {
		logging.Info("title_generation_skipped", "session", session.ID, "reason", "generator_unavailable")
		return
	}
	if !isInitialSessionName(session.Name) {
		logging.Info("title_generation_skipped", "session", session.ID, "reason", "non_initial_name", "name", session.Name)
		return
	}

	gen := s.titleGen
	sid := session.ID
	if !gen.beginAttempt(sid) {
		logging.Info("title_generation_skipped", "session", sid, "reason", "already_attempted")
		return
	}

	defer gen.markAttempted(sid)

	var title string
	if strings.TrimSpace(userContent) != "" {
		ctx, cancel := context.WithTimeout(llmsvc.WithPrivacyScope(context.Background(), sid, "", "title"), titleTimeout)
		generated, err := gen.generate(ctx, modelConfig, userContent)
		cancel()
		if err != nil {
			logging.Info("title_generation_failed", "session", sid, "error", err.Error())
		}
		title = generated
	}
	if title == "" {
		// Keep user text out of the title when generation or privacy processing fails.
		title = session.Name
	} else {
		title = applyTitlePrefix(titlePrefix, title)
	}

	// A generation timeout must not prevent the title from being locked.
	ctx, cancel := context.WithTimeout(context.Background(), titleTimeout)
	defer cancel()
	updated, err := gen.store.UpdateSessionTitle(ctx, sid, title)
	if err != nil {
		logging.Info("title_persist_failed", "session", sid, "error", err.Error())
		return
	}
	logging.Info("title_generation_persisted", "session", sid, "updated", updated)
	if updated && title != session.Name && onTitleGenerated != nil {
		onTitleGenerated(sid, title)
	}
}

func applyTitlePrefix(prefix, title string) string {
	prefix = strings.TrimSpace(prefix)
	title = strings.TrimSpace(title)
	if prefix == "" || title == "" || strings.HasPrefix(title, prefix) {
		return title
	}
	return prefix + title
}

// isInitialSessionName returns true if the name looks like a default/untitled session.
// Matches all known i18n defaults used by the frontend and backend.
func isInitialSessionName(name string) bool {
	normalized := strings.TrimSpace(name)
	_, ok := initialSessionNames[normalized]
	return ok
}

// buildTitleUserPrompt constructs the user prompt for title generation.
func buildTitleUserPrompt(userMsg string) string {
	var b strings.Builder
	b.WriteString("User: ")
	b.WriteString(userMsg)
	return b.String()
}

// parseTitleFromJSON extracts the "title" field from a JSON response.
// Returns empty string if parsing fails.
func parseTitleFromJSON(raw string) string {
	text := strings.TrimSpace(raw)

	// Try to find JSON object in the response.
	start := strings.Index(text, "{")
	if start < 0 {
		return cleanGeneratedTitle(text)
	}
	end := strings.LastIndex(text, "}")
	if end <= start {
		return cleanGeneratedTitle(text)
	}

	jsonStr := text[start : end+1]
	var result struct {
		Title string `json:"title"`
	}
	if err := json.Unmarshal([]byte(jsonStr), &result); err != nil {
		return cleanGeneratedTitle(text)
	}

	return cleanGeneratedTitle(result.Title)
}

// cleanGeneratedTitle sanitizes a raw title: strip whitespace/quotes, truncate.
func cleanGeneratedTitle(raw string) string {
	title := strings.TrimSpace(raw)
	title = strings.Trim(title, "\"'“”")
	title = strings.ReplaceAll(title, "\r", "")
	title = strings.ReplaceAll(title, "\n", "")
	title = truncateRunes(title, titleMaxOutputRunes)
	return strings.TrimSpace(title)
}

// truncateForTitleContext truncates input to maxRunes from the end (recent context wins).
func truncateForTitleContext(input string, maxRunes int) string {
	runes := []rune(input)
	if len(runes) <= maxRunes {
		return input
	}
	return string(runes[len(runes)-maxRunes:])
}

func truncateRunes(input string, maxRunes int) string {
	if maxRunes <= 0 {
		return ""
	}
	runes := []rune(input)
	if len(runes) <= maxRunes {
		return input
	}
	return string(runes[:maxRunes])
}
