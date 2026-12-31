package llm

import (
	"errors"
	"net/http"
	"strings"
	"testing"

	"slimebot/internal/version"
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
		cfg := ModelRuntimeConfig{Provider: protocol, BaseURL: "https://api.opencode.ai/" + route, APIKey: "example"}
		target := ResolveInferenceEndpoint(ctx, cfg)
		id := target.Headers[openCodeSessionHeader]
		if session == "" {
			session = id
		}
		if !strings.HasPrefix(id, "ses_") || id != session || !strings.HasPrefix(target.Headers["User-Agent"], "SlimeBot/") {
			t.Fatalf("%s: %v", protocol, target.Headers)
		}
		for _, name := range []string{"X-Opencode-Session-Id", sessionAffinityHeader, "X-Session-Id"} {
			if target.Headers[name] != session {
				t.Errorf("%s: %s = %q, want %q", protocol, name, target.Headers[name], session)
			}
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
		if target.Headers[openCodeSessionHeader] != "" || target.Headers["User-Agent"] != "SlimeBot/"+version.Info().Version {
			t.Errorf("unrelated endpoint %s got headers %v", base, target.Headers)
		}
	}
	cfg := ModelRuntimeConfig{BaseURL: "https://opencode.ai/zen/v1", APIKey: "example", Headers: map[string]string{
		"x-opencode-session": "explicit", "user-agent": "Example/1", "authorization": "Bearer override", "x-session-affinity": "custom",
	}}
	target := ResolveInferenceEndpoint(t.Context(), cfg)
	if len(target.Headers) != 6 || target.Headers[openCodeSessionHeader] != "explicit" || target.Headers["User-Agent"] != "Example/1" ||
		target.Headers["Authorization"] != "Bearer override" || target.Headers[sessionAffinityHeader] != "custom" ||
		target.Headers["X-Opencode-Session-Id"] != "explicit" || target.Headers["X-Session-Id"] != "explicit" {
		t.Fatalf("custom headers = %v", target.Headers)
	}
	rejection := errors.New(`400 {"type":"MissingSessionID"}`)
	if err := target.ClassifyError(rejection); !errors.Is(err, rejection) || !strings.Contains(err.Error(), "forwards x-opencode-session") {
		t.Fatalf("classified error = %v", err)
	}
}

func TestOpenCodeAnonymousAuthorization(t *testing.T) {
	for _, tt := range []struct {
		preset, base, key, want string
	}{
		{"opencode-zen", "https://opencode.ai/zen/v1", "", "Bearer public"},
		{"", "https://api.opencode.ai/zen", NoAPIKey, "Bearer public"},
		{"", "https://api.opencode.ai/inference/v1", "", "Bearer public"},
		{"opencode-zen", "https://opencode.ai/zen/v1", "user-key", "Bearer user-key"},
		{"opencode-go", "https://opencode.ai/inference/go/openai/v1", NoAPIKey, ""},
		{"", "https://api.kilo.ai/api/openrouter", NoAPIKey, ""},
	} {
		for _, provider := range []string{ProviderOpenAI, ProviderAnthropic, ProviderGemini} {
			cfg := ModelRuntimeConfig{Provider: provider, PresetID: tt.preset, BaseURL: tt.base, APIKey: tt.key}
			target := ResolveProviderEndpoint(cfg)
			want := tt.want
			if tt.key == "user-key" && provider == ProviderGemini {
				want = ""
			}
			if got := target.Headers["Authorization"]; got != want {
				t.Errorf("%s %s: authorization = %q, want %q", provider, tt.base, got, want)
			}
		}
	}
}

func TestAnthropicBearerOnlyProviders(t *testing.T) {
	for _, base := range []string{
		"https://api.minimax.io/anthropic", "https://api.minimaxi.com/anthropic/v1",
		"https://api.commandcode.ai/provider", "https://inference-api.nousresearch.com",
	} {
		cfg := ModelRuntimeConfig{Provider: ProviderAnthropic, BaseURL: base, APIKey: "key"}
		headers := ResolveProviderEndpoint(cfg).Headers
		if headers["Authorization"] != "Bearer key" || headers["X-Api-Key"] != "" {
			t.Errorf("%s: default auth = %v", base, headers)
		}
		cfg.AuthHeader = "x-api-key"
		headers = ResolveProviderEndpoint(cfg).Headers
		if headers["Authorization"] != "" || headers["X-Api-Key"] != "key" {
			t.Errorf("%s: explicit auth = %v", base, headers)
		}
	}
}

func TestInferenceProviderHeaderDefaults(t *testing.T) {
	conversation := WithPrivacyScope(t.Context(), "session-test", "turn", "chat")
	for _, tt := range []struct {
		preset, base string
		defaults     map[string]string
	}{
		{"kimi-code", "https://mirror.example.test/v1", map[string]string{"User-Agent": "claude-code/0.1.0"}},
		{"kimi-code-cn", "https://mirror.example.test/v1", map[string]string{"User-Agent": "claude-code/0.1.0"}},
		{"", "https://api.kimi.com/coding", map[string]string{"User-Agent": "claude-code/0.1.0"}},
		{"", "https://api.kimi.ai/coding/v1", map[string]string{"User-Agent": "claude-code/0.1.0"}},
		{"", "https://api.kimi.ai/v1", nil},
		{"", "https://api.x.ai/v1", map[string]string{"X-Grok-Conv-Id": "session-test"}},
		{"xai", "https://mirror.example.test/v1", map[string]string{"X-Grok-Conv-Id": "session-test"}},
		{"", "https://openrouter.ai/api/v1", map[string]string{"HTTP-Referer": "https://slimebot.dev", "X-Title": "SlimeBot"}},
		{"", "https://ai-gateway.vercel.sh/v1", map[string]string{"HTTP-Referer": "https://slimebot.dev", "X-Title": "SlimeBot"}},
		{"", "https://api.kilo.ai/api/openrouter", map[string]string{"HTTP-Referer": "https://slimebot.dev", "X-Title": "SlimeBot", "X-Session-Affinity": "session-test"}},
		{"", "https://dashscope.aliyuncs.com/compatible-mode/v1", map[string]string{"X-DashScope-CacheControl": "enable"}},
		{"", "https://qianwenaiapi.com/v1", map[string]string{"X-DashScope-CacheControl": "enable"}},
		{"", "https://us.maas.qwencloudapi.com/v1", map[string]string{"X-DashScope-CacheControl": "enable"}},
		{"", "https://api.kilo.ai.example.test/aliyuncs.com", nil},
	} {
		cfg := ModelRuntimeConfig{Provider: ProviderOpenAI, PresetID: tt.preset, BaseURL: tt.base}
		headers := ResolveInferenceEndpoint(conversation, cfg).Headers
		if tt.defaults == nil {
			tt.defaults = map[string]string{}
		}
		if _, ok := tt.defaults["User-Agent"]; !ok {
			tt.defaults["User-Agent"] = "SlimeBot/" + version.Info().Version
		}
		if len(headers) != len(tt.defaults) {
			t.Errorf("%s/%s: unexpected headers %v", tt.preset, tt.base, headers)
		}
		cfg.Headers = make(map[string]string, len(tt.defaults))
		for key, want := range tt.defaults {
			if got := headers[http.CanonicalHeaderKey(key)]; got != want {
				t.Errorf("%s/%s: %s = %q, want %q", tt.preset, tt.base, key, got, want)
			}
			cfg.Headers[strings.ToLower(key)] = ""
		}
		for key, value := range ResolveInferenceEndpoint(conversation, cfg).Headers {
			if value != "" {
				t.Errorf("%s/%s: %s ignored explicit empty header", tt.preset, tt.base, key)
			}
		}
	}
	for _, base := range []string{"https://api.x.ai/v1", "https://api.kilo.ai/api/openrouter"} {
		headers := ResolveInferenceEndpoint(t.Context(), ModelRuntimeConfig{BaseURL: base}).Headers
		if headers["X-Grok-Conv-Id"] != "" || headers[sessionAffinityHeader] != "" {
			t.Errorf("unscoped %s request got affinity: %v", base, headers)
		}
	}
}

func TestInferenceUserAgent(t *testing.T) {
	for _, protocol := range []string{ProviderOpenAI, ProviderAnthropic, ProviderGemini} {
		cfg := ModelRuntimeConfig{Provider: protocol, BaseURL: "https://gateway.example.test"}
		if got := ResolveInferenceEndpoint(t.Context(), cfg).Headers["User-Agent"]; got != "SlimeBot/"+version.Info().Version {
			t.Errorf("%s default agent = %q", protocol, got)
		}
		cfg.Headers = map[string]string{"user-agent": "explicit"}
		if got := ResolveInferenceEndpoint(t.Context(), cfg).Headers["User-Agent"]; got != "explicit" {
			t.Errorf("%s explicit agent = %q", protocol, got)
		}
	}
}
