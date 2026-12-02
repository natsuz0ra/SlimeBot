package chat

import (
	"context"
	"strings"
	"sync"
	"testing"
	"time"

	llmsvc "slimebot/internal/services/llm"
)

type fakePromptSuggestionProvider struct {
	mu           sync.Mutex
	response     string
	err          error
	block        <-chan struct{}
	started      chan struct{}
	lastConfig   llmsvc.ModelRuntimeConfig
	lastMessages []llmsvc.ChatMessage
}

func (f *fakePromptSuggestionProvider) StreamChatWithTools(
	ctx context.Context,
	config llmsvc.ModelRuntimeConfig,
	messages []llmsvc.ChatMessage,
	_ []llmsvc.ToolDef,
	callbacks llmsvc.StreamCallbacks,
) (*llmsvc.StreamResult, error) {
	f.mu.Lock()
	f.lastConfig = config
	f.lastMessages = append([]llmsvc.ChatMessage(nil), messages...)
	started := f.started
	block := f.block
	response := f.response
	err := f.err
	f.mu.Unlock()

	if started != nil {
		select {
		case <-started:
		default:
			close(started)
		}
	}
	if block != nil {
		select {
		case <-block:
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
	if err != nil {
		return nil, err
	}
	if callbacks.OnChunk != nil && response != "" {
		if cbErr := callbacks.OnChunk(response); cbErr != nil {
			return nil, cbErr
		}
	}
	return &llmsvc.StreamResult{}, nil
}

func TestParsePromptSuggestionFromJSON(t *testing.T) {
	tests := []struct {
		name string
		raw  string
		want string
	}{
		{name: "valid json", raw: `{"suggestion":"那把这轮改动按功能分批提交吧，别拆太细"}`, want: "那把这轮改动按功能分批提交吧，别拆太细"},
		{name: "fenced json", raw: "```json\n{\"suggestion\": \"Run the full test suite\"}\n```", want: "Run the full test suite"},
		{name: "empty json suggestion", raw: `{"suggestion": ""}`, want: ""},
		{name: "malformed json returns empty", raw: `{"suggestion": `, want: ""},
		{name: "strips quotes and newlines", raw: "{\"suggestion\":\"  \\\"Check\\nmobile   layout\\\"  \"}", want: "Check mobile layout"},
		{name: "drops overly long suggestion", raw: `{"suggestion":"` + strings.Repeat("a", promptSuggestionMaxOutputRunes+1) + `"}`, want: ""},
		{name: "plain text fallback", raw: "Run go test ./...", want: "Run go test ./..."},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := parsePromptSuggestionFromJSON(tc.raw); got != tc.want {
				t.Fatalf("parsePromptSuggestionFromJSON(%q) = %q, want %q", tc.raw, got, tc.want)
			}
		})
	}
}

func TestMaybeGeneratePromptSuggestionStripsMarkersAndSetsPurpose(t *testing.T) {
	provider := &fakePromptSuggestionProvider{
		response: `{"suggestion":"帮我跑一下前端和后端测试"}`,
	}
	svc := &ChatService{promptSuggestionGen: newPromptSuggestionGenerator(llmsvc.NewFactory(provider))}
	gotCh := make(chan string, 1)
	svc.maybeGeneratePromptSuggestionAsync(
		context.Background(),
		"session",
		llmsvc.ModelRuntimeConfig{Provider: llmsvc.ProviderOpenAI, Model: "gpt-test", ThinkingLevel: llmsvc.ThinkingLevelHigh},
		"帮我改一下标题栏",
		"\n<!-- THINKING:t1 -->\n\n<!-- TOOL_CALL:call-1 -->\n已完成顶部标题栏修改。",
		func(_ string, suggestion string) { gotCh <- suggestion },
	)
	select {
	case got := <-gotCh:
		if got != "帮我跑一下前端和后端测试" {
			t.Fatalf("got %q, want %q", got, "帮我跑一下前端和后端测试")
		}
	case <-time.After(time.Second):
		t.Fatal("timed out waiting for prompt suggestion")
	}
	if provider.lastConfig.Purpose != "prompt_suggestion" {
		t.Fatalf("purpose = %q, want prompt_suggestion", provider.lastConfig.Purpose)
	}
	if provider.lastConfig.ThinkingLevel != llmsvc.ThinkingLevelOff {
		t.Fatalf("thinking level = %q, want off", provider.lastConfig.ThinkingLevel)
	}
	if len(provider.lastMessages) != 2 {
		t.Fatalf("expected 2 messages, got %d", len(provider.lastMessages))
	}
	if strings.Contains(provider.lastMessages[1].Content, "TOOL_CALL") || strings.Contains(provider.lastMessages[1].Content, "THINKING") {
		t.Fatalf("expected markers stripped from prompt, got %q", provider.lastMessages[1].Content)
	}
}

func TestMaybeGeneratePromptSuggestionSkipsEmptyContentBeforeBegin(t *testing.T) {
	provider := &fakePromptSuggestionProvider{}
	gen := newPromptSuggestionGenerator(llmsvc.NewFactory(provider))
	svc := &ChatService{promptSuggestionGen: gen}
	cfg := llmsvc.ModelRuntimeConfig{Provider: llmsvc.ProviderOpenAI, Model: "gpt-test"}
	svc.maybeGeneratePromptSuggestionAsync(t.Context(), "empty-user", cfg, " \n", "answer", func(string, string) {})
	svc.maybeGeneratePromptSuggestionAsync(t.Context(), "empty-reply", cfg, "prompt", "\n<!-- TOOL_CALL:call-1 -->\n", func(string, string) {})
	if gen.isCurrent("empty-user", 1) || gen.isCurrent("empty-reply", 1) {
		t.Fatal("started a generation for empty content")
	}
}

func TestMaybeGeneratePromptSuggestionWaitsForDeliveryAndCancelsStale(t *testing.T) {
	t.Run("waits until turn delivery before emitting", func(t *testing.T) {
		provider := &fakePromptSuggestionProvider{
			response: `{"suggestion":"继续补充单元测试"}`,
		}
		svc := &ChatService{promptSuggestionGen: newPromptSuggestionGenerator(llmsvc.NewFactory(provider))}
		delivered := make(chan struct{})
		gotCh := make(chan string, 1)

		svc.maybeGeneratePromptSuggestionAsync(
			WithTurnDelivery(context.Background(), delivered),
			"session-1",
			llmsvc.ModelRuntimeConfig{Provider: llmsvc.ProviderOpenAI, Model: "gpt-test"},
			"实现功能",
			"已经完成实现。",
			func(_ string, suggestion string) {
				gotCh <- suggestion
			},
		)

		select {
		case got := <-gotCh:
			t.Fatalf("suggestion emitted before turn delivery: %q", got)
		case <-time.After(40 * time.Millisecond):
		}

		close(delivered)
		select {
		case got := <-gotCh:
			if got != "继续补充单元测试" {
				t.Fatalf("got %q, want %q", got, "继续补充单元测试")
			}
		case <-time.After(time.Second):
			t.Fatal("timed out waiting for prompt suggestion")
		}
	})

	t.Run("cancels in-flight suggestion when next turn starts", func(t *testing.T) {
		started := make(chan struct{})
		release := make(chan struct{})
		provider := &fakePromptSuggestionProvider{
			response: `{"suggestion":"stale suggestion"}`,
			started:  started,
			block:    release,
		}
		svc := &ChatService{promptSuggestionGen: newPromptSuggestionGenerator(llmsvc.NewFactory(provider))}
		gotCh := make(chan string, 1)

		svc.maybeGeneratePromptSuggestionAsync(
			context.Background(),
			"session-2",
			llmsvc.ModelRuntimeConfig{Provider: llmsvc.ProviderOpenAI, Model: "gpt-test"},
			"first turn",
			"first answer",
			func(_ string, suggestion string) {
				gotCh <- suggestion
			},
		)

		<-started
		svc.cancelPromptSuggestion("session-2")
		close(release)

		select {
		case got := <-gotCh:
			t.Fatalf("canceled suggestion should not emit, got %q", got)
		case <-time.After(60 * time.Millisecond):
		}
	})
}
