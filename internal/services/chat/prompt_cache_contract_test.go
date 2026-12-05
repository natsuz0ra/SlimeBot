package chat

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"slimebot/internal/constants"
	"slimebot/internal/domain"
	"slimebot/internal/services/anthropic"
	llm "slimebot/internal/services/llm"
	"slimebot/internal/services/memory"
	"slimebot/internal/services/openai"
	"slimebot/internal/services/privacy"
	"slimebot/internal/services/skill"
)

type cacheContractRequest struct {
	System         json.RawMessage   `json:"system"`
	Tools          json.RawMessage   `json:"tools"`
	Messages       []json.RawMessage `json:"messages"`
	PromptCacheKey string            `json:"prompt_cache_key"`
}

type cacheContractTransport struct{ upstream *url.URL }

func (c cacheContractTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	forward := req.Clone(req.Context())
	forward.URL.Scheme, forward.URL.Host = c.upstream.Scheme, c.upstream.Host
	return http.DefaultTransport.RoundTrip(forward)
}

func TestPromptCacheWirePrefixContract(t *testing.T) {
	for _, route := range []struct{ name, provider, endpoint, model string }{
		{"anthropic", llm.ProviderAnthropic, "https://api.anthropic.com/v1", "claude-sonnet-4-6"},
		{"openai", llm.ProviderOpenAI, "https://api.openai.com/v1", "gpt-4o-mini"},
		{"openrouter", llm.ProviderOpenAI, "https://openrouter.ai/api/v1", "anthropic/claude-sonnet-4"},
	} {
		t.Run(route.name, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
			defer cancel()
			var mu sync.Mutex
			var requests []cacheContractRequest
			ready, release := make(chan struct{}), make(chan struct{})
			var once sync.Once
			unblock := func() { once.Do(func() { close(release) }) }
			const private = "cache-fixture-private-value"
			toolArgs := `{ "z": 2, "a": 1 }`
			if route.name == "openai" {
				toolArgs = `{ "z": "cache-fixture-private-value", "a": 1 }`
			}
			canonicalArgs := domain.CanonicalToolArguments(toolArgs)
			forbiddenFile := filepath.Join(t.TempDir(), "plan-must-not-write.txt")
			args, _ := json.Marshal(map[string]string{"path": forbiddenFile, "content": "unexpected write"})
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				var request cacheContractRequest
				if err := json.NewDecoder(r.Body).Decode(&request); err != nil {
					t.Error(err)
					http.Error(w, "bad request", http.StatusBadRequest)
					return
				}
				mu.Lock()
				requests = append(requests, request)
				call := len(requests)
				mu.Unlock()
				var tool llm.ToolCallInfo
				switch call {
				case 1, 2:
					tool = llm.ToolCallInfo{ID: fmt.Sprint("todo-", call), Name: "todo__list", Arguments: toolArgs}
				case 3:
					close(ready)
					select {
					case <-release:
					case <-r.Context().Done():
						return
					}
				case 6:
					tool = llm.ToolCallInfo{ID: "plan-write", Name: "file_write__write", Arguments: string(args)}
				}
				writeCacheContractResponse(w, route.provider, tool)
			}))
			defer server.Close()
			defer unblock()
			upstream, err := url.Parse(server.URL)
			if err != nil {
				t.Fatal(err)
			}
			repo := newTestRepo(t)
			httpClient := &http.Client{Transport: cacheContractTransport{upstream}}
			var compatible llm.Provider = &openai.OpenAIClient{Client: httpClient}
			firstInput := "first request"
			if route.name == "openai" {
				protection := privacy.NewService(repo, t.TempDir())
				t.Cleanup(protection.Close)
				config := privacy.DefaultConfig()
				config.Enabled = true
				config.Words = []string{private}
				if err := protection.Update(ctx, config); err != nil {
					t.Fatal(err)
				}
				compatible = protection.Wrap(compatible)
				firstInput += " " + private
			}
			factory := llm.NewFactory(compatible)
			factory.Register(llm.ProviderAnthropic, &anthropic.AnthropicClient{Client: httpClient})
			session, err := repo.CreateSession(ctx, "prompt cache contract")
			if err != nil {
				t.Fatal(err)
			}
			model, err := repo.CreateLLMConfig(ctx, domain.LLMConfig{Name: route.name, Provider: route.provider,
				BaseURL: route.endpoint, APIKey: "synthetic", Model: route.model, ContextSize: 100000})
			if err != nil {
				t.Fatal(err)
			}
			skillDir := t.TempDir()
			writeChatToolSkill(t, skillDir, "alpha", "Initial cache skill", "Initial skill instructions")
			skills := skill.NewSkillRuntimeServiceWithOptions(skill.NewFileSystemSkillStore(skillDir), skillDir, skill.SkillRuntimeOptions{IncludeBuiltin: true})
			mem := memory.NewService(memory.NewStore(t.TempDir()), memory.NewStaticSettings(memory.DefaultConfig()))
			if _, err := mem.Add(ctx, memory.TargetMemory, "Use the baseline cache fixture."); err != nil {
				t.Fatal(err)
			}
			newService := func() *ChatService {
				return NewChatServiceWithDeps(ChatServiceDeps{Store: repo, ContextStore: repo, ProviderFactory: factory, SkillRuntime: skills, Memory: mem})
			}
			service := newService()
			run := func(service *ChatService, ctx context.Context, id, content string, plan bool) error {
				_, err := service.HandleChatStream(ctx, session.ID, id, content, "", model.ID, nil, "off", plan, "", "", AgentCallbacks{})
				return err
			}
			done := make(chan error, 1)
			go func(first *ChatService) {
				done <- run(first, ctx, "first", firstInput, false)
			}(service)
			select {
			case err := <-done:
				t.Fatalf("turn finished before steering: %v", err)
			case <-ctx.Done():
				t.Fatal(ctx.Err())
			case <-ready:
			}
			if _, err := service.Steer(ctx, session.ID, "first", "steering", "apply the new guidance"); err != nil {
				t.Fatal(err)
			}
			unblock()
			if err := <-done; err != nil {
				t.Fatal(err)
			}
			before, err := repo.GetContextSnapshot(ctx, session.ID)
			if err != nil || before.Head.FrozenPrefixJSON == "" {
				t.Fatalf("prefix persistence failed: %v", err)
			}
			if _, err := mem.Add(ctx, memory.TargetMemory, "Preference: pink-moon-cache-memory."); err != nil {
				t.Fatal(err)
			}
			if err := run(service, ctx, "memory", "new memory turn", false); err != nil {
				t.Fatal(err)
			}
			writeChatToolSkill(t, skillDir, "beta", "Newly enabled cache skill", "New instructions")
			service = newService()
			messaging := constants.WithClientSurface(ctx, constants.ClientSurfaceMessaging)
			if err := run(service, messaging, "plan", "enter plan mode", true); err != nil {
				t.Fatal(err)
			}
			if _, err := os.Stat(forbiddenFile); !os.IsNotExist(err) {
				t.Fatalf("plan mode admitted a write: %v", err)
			}
			if err := run(service, messaging, "exit", "exit plan mode", false); err != nil {
				t.Fatal(err)
			}
			if err := run(service, messaging, "next", "next ordinary turn", false); err != nil {
				t.Fatal(err)
			}

			mu.Lock()
			got := append([]cacheContractRequest(nil), requests...)
			mu.Unlock()
			if len(got) != 9 {
				t.Fatalf("requests = %d, want 9", len(got))
			}
			var previous []json.RawMessage
			for i, request := range got {
				if !bytes.Equal(request.System, got[0].System) || !bytes.Equal(request.Tools, got[0].Tools) ||
					request.PromptCacheKey != got[0].PromptCacheKey {
					t.Fatalf("system, tools, or cache key changed in request %d", i+1)
				}
				if route.name == "openai" && (!strings.HasPrefix(request.PromptCacheKey, "pck_") || len(request.PromptCacheKey) != 28) {
					t.Fatalf("invalid OpenAI cache key %q", request.PromptCacheKey)
				}
				stable := stripRollingCacheMarkers(t, request.Messages, route.provider != llm.ProviderAnthropic)
				if len(stable) < len(previous) {
					t.Fatalf("request %d shrank", i+1)
				}
				for j := range previous {
					if !bytes.Equal(stable[j], previous[j]) {
						t.Fatalf("request %d changed message %d\nold %s\nnew %s", i+1, j, previous[j], stable[j])
					}
				}
				previous = stable
			}
			finalHistory, _ := json.Marshal(previous)
			finalWire := string(finalHistory)
			if route.name == "openai" && (strings.Contains(finalWire, private) || !strings.Contains(finalWire, "{{SB_")) {
				t.Error("privacy masking did not survive on the replayed wire prefix")
			}
			for _, want := range []string{"apply the new guidance", "pink-moon-cache-memory", "Newly enabled cache skill",
				"messaging platform", "Plan mode is active", "Plan mode has ended", "This tool is blocked in plan mode"} {
				if !strings.Contains(finalWire, want) {
					t.Errorf("wire history missing %q", want)
				}
			}
			head, err := repo.GetContextSnapshot(ctx, session.ID)
			if err != nil || head.Head.FrozenPrefixJSON != before.Head.FrozenPrefixJSON ||
				head.Head.PinnedToolsJSON != before.Head.PinnedToolsJSON {
				t.Fatalf("frozen prefix or pinned tools changed: %v", err)
			}
			deltas, canonicalCalls := 0, 0
			for _, entry := range head.Entries {
				message, err := entry.Message()
				if err != nil {
					t.Fatal(err)
				}
				if strings.Contains(message.Content, "<runtime_delta>") {
					deltas++
				}
				for _, call := range message.ToolCalls {
					if call.Name == "todo__list" && call.Arguments == canonicalArgs {
						canonicalCalls++
					}
				}
			}
			if deltas != 3 || canonicalCalls != 2 {
				t.Fatalf("durable deltas=%d canonical tool calls=%d", deltas, canonicalCalls)
			}
			ui, err := repo.ListAllSessionMessages(ctx, session.ID, -1)
			if err != nil {
				t.Fatal(err)
			}
			for _, m := range ui {
				if m.Role == "user" && strings.Contains(m.Content, "<runtime_delta>") {
					t.Fatalf("host delta leaked into UI message: %q", m.Content)
				}
			}
		})
	}
}

func stripRollingCacheMarkers(t *testing.T, messages []json.RawMessage, openAIWire bool) []json.RawMessage {
	t.Helper()
	out := make([]json.RawMessage, 0, len(messages))
	for _, raw := range messages {
		var m map[string]json.RawMessage
		if err := json.Unmarshal(raw, &m); err != nil {
			t.Fatal(err)
		}
		var parts []map[string]json.RawMessage
		if json.Unmarshal(m["content"], &parts) == nil && len(parts) > 0 {
			for _, part := range parts {
				delete(part, "cache_control")
			}
			if openAIWire && len(parts) == 1 && len(parts[0]) == 2 && string(parts[0]["type"]) == `"text"` {
				m["content"] = parts[0]["text"]
			} else {
				m["content"], _ = json.Marshal(parts)
			}
		}
		encoded, err := json.Marshal(m)
		if err != nil {
			t.Fatal(err)
		}
		out = append(out, encoded)
	}
	return out
}

func writeCacheContractResponse(w http.ResponseWriter, provider string, tool llm.ToolCallInfo) {
	w.Header().Set("Content-Type", "text/event-stream")
	if tool.Name == "" {
		if provider == llm.ProviderAnthropic {
			writeAnthropicCooperativeResponse(w, false)
		} else {
			writeOpenAICooperativeResponse(w, false)
		}
		return
	}
	if provider == llm.ProviderAnthropic {
		fmt.Fprint(w, "event: message_start\ndata: {\"type\":\"message_start\",\"message\":{\"usage\":{\"input_tokens\":100,\"cache_creation_input_tokens\":29}}}\n\n")
		fmt.Fprint(w, "event: content_block_start\ndata: {\"type\":\"content_block_start\",\"index\":0,\"content_block\":{\"type\":\"thinking\",\"thinking\":\"Check the facts\",\"signature\":\"cache-contract-signature\"}}\n\n")
		fmt.Fprintf(w, "event: content_block_start\ndata: {\"type\":\"content_block_start\",\"index\":1,\"content_block\":{\"type\":\"tool_use\",\"id\":%q,\"name\":%q,\"input\":%s}}\n\n", tool.ID, tool.Name, tool.Arguments)
		fmt.Fprint(w, "event: message_delta\ndata: {\"type\":\"message_delta\",\"delta\":{\"stop_reason\":\"tool_use\"},\"usage\":{\"output_tokens\":12}}\n\nevent: message_stop\ndata: {\"type\":\"message_stop\"}\n\n")
		return
	}
	fmt.Fprintf(w, "data: {\"id\":\"test\",\"model\":\"test\",\"choices\":[{\"index\":0,\"delta\":{\"tool_calls\":[{\"index\":0,\"id\":%q,\"type\":\"function\",\"function\":{\"name\":%q,\"arguments\":%q}}]},\"finish_reason\":\"tool_calls\"}]}\n\n", tool.ID, tool.Name, tool.Arguments)
	fmt.Fprint(w, "data: {\"choices\":[],\"usage\":{\"prompt_tokens\":100,\"completion_tokens\":12,\"total_tokens\":112,\"cache_read_input_tokens\":29}}\n\ndata: [DONE]\n\n")
}
