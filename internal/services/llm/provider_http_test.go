package llm

import (
	"errors"
	"strings"
	"testing"
)

func TestOpenCodeRoutingHeaders(t *testing.T) {
	ctx := WithPrivacyScope(t.Context(), "conversation-a", "turn-one", "chat")
	later := WithPrivacyScope(t.Context(), "conversation-a", "turn-two", "title")
	child := WithPrivacyScope(t.Context(), "conversation-b", "turn-one", "agent")
	var session string
	for protocol, route := range map[string]string{
		ProviderOpenAI: "inference/go/openai/v1", ProviderAnthropic: "inference/go/anthropic", ProviderGemini: "inference/go/google/v1beta",
		ProviderDeepSeek: "zen/go/v1",
	} {
		cfg := ModelRuntimeConfig{Provider: protocol, BaseURL: "https://opencode.ai/" + route, APIKey: "example"}
		target := ResolveInferenceEndpoint(ctx, cfg)
		id := target.Headers[openCodeSessionHeader]
		if session == "" {
			session = id
		}
		if !strings.HasPrefix(id, "ses_") || id != session || !strings.HasPrefix(target.Headers["User-Agent"], "SlimeBot/") {
			t.Fatalf("%s: %v", protocol, target.Headers)
		}
		if ResolveInferenceEndpoint(later, cfg).Headers[openCodeSessionHeader] != session || ResolveInferenceEndpoint(child, cfg).Headers[openCodeSessionHeader] == session {
			t.Fatalf("%s: incorrect conversation affinity", protocol)
		}
		if ResolveInferenceEndpoint(t.Context(), cfg).Headers[openCodeSessionHeader] == ResolveInferenceEndpoint(t.Context(), cfg).Headers[openCodeSessionHeader] {
			t.Fatalf("%s: unrelated stateless calls reused a session", protocol)
		}
	}
}

func TestOpenCodeHeadersRespectEndpointAndOverrides(t *testing.T) {
	for _, base := range []string{"https://opencode.ai.example.test/inference/go/openai/v1", "https://opencode.ai/docs/zen", "http://opencode.ai/zen/v1", "https://api.openai.com/v1"} {
		target := ResolveInferenceEndpoint(t.Context(), ModelRuntimeConfig{Provider: ProviderOpenAI, BaseURL: base})
		if target.Headers[openCodeSessionHeader] != "" || target.Headers["User-Agent"] != "" {
			t.Errorf("unrelated endpoint %s got headers %v", base, target.Headers)
		}
	}
	cfg := ModelRuntimeConfig{BaseURL: "https://opencode.ai/zen/v1", APIKey: "example", Headers: map[string]string{
		"x-opencode-session": "explicit", "user-agent": "Example/1", "authorization": "Bearer override",
	}}
	target := ResolveInferenceEndpoint(t.Context(), cfg)
	if len(target.Headers) != 3 || target.Headers[openCodeSessionHeader] != "explicit" || target.Headers["User-Agent"] != "Example/1" || target.Headers["Authorization"] != "Bearer override" {
		t.Fatalf("custom headers = %v", target.Headers)
	}
	rejection := errors.New(`400 {"type":"MissingSessionID"}`)
	if err := target.ClassifyError(rejection); !errors.Is(err, rejection) || !strings.Contains(err.Error(), "forwards x-opencode-session") {
		t.Fatalf("classified error = %v", err)
	}
}
