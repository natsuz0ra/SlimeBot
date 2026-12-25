package config

import (
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"slimebot/internal/services/llm"
)

func TestProviderPresetRequestTargets(t *testing.T) {
	for _, preset := range ListProviderPresets().Presets {
		check := func(region string, endpoints map[string]string) {
			for protocol, endpoint := range endpoints {
				if endpoint == "" { // User supplies the resource URL for these presets.
					continue
				}
				t.Run(strings.Join([]string{preset.ID, region, protocol}, "/"), func(t *testing.T) {
					name, err := llm.ParseProviderName(protocol)
					parsed, parseErr := url.Parse(endpoint)
					if err != nil || parseErr != nil || parsed.Hostname() == "" || parsed.Scheme != "https" && preset.Kind != "local" {
						t.Fatalf("invalid endpoint %q for %q", endpoint, protocol)
					}
					cfg := llm.ModelRuntimeConfig{Provider: name, PresetID: preset.ID, RegionID: region, BaseURL: endpoint, APIKey: "test-key"}
					target := llm.ResolveInferenceEndpoint(t.Context(), cfg)
					if got, want := target.Headers["X-Opencode-Session"] != "", preset.ID == "opencode-go" || preset.ID == "opencode-zen"; got != want {
						t.Fatalf("OpenCode routing header present: %v, want %v", got, want)
					}
					switch name {
					case llm.ProviderAnthropic:
						wantKey := "test-key"
						switch preset.ID {
						case "minimax", "minimax-cn", "commandcode", "nous", "longcat", "teleai", "aiand":
							wantKey = ""
							if target.Headers["Authorization"] != "Bearer test-key" {
								t.Fatalf("Anthropic bearer authorization = %v", target.Headers)
							}
						}
						if target.Headers["X-Api-Key"] != wantKey || target.Headers["Anthropic-Version"] == "" {
							t.Fatalf("Anthropic headers = %v", target.Headers)
						}
					case llm.ProviderGemini:
						if target.Headers["X-Goog-Api-Key"] != "test-key" {
							t.Fatalf("Gemini headers = %v", target.Headers)
						}
					default:
						if target.Headers["Authorization"] != "Bearer test-key" && target.Headers["Api-Key"] != "test-key" {
							t.Fatalf("compatible headers = %v", target.Headers)
						}
					}
				})
			}
		}
		check("default", preset.Endpoints)
		for _, region := range preset.Regions {
			check(region.ID, region.Endpoints)
		}
	}
}

func TestOpenCodeZenPresetAllowsAnonymousInference(t *testing.T) {
	zen := providerPreset("opencode-zen")
	if !ProviderPresetAllowsNoAPIKey(zen.ID) || ProviderPresetAllowsNoAPIKey("opencode-go") {
		t.Fatal("expected Zen to allow keyless access and Go to require a key")
	}
	for protocol, endpoint := range zen.Endpoints {
		for _, key := range []string{"", llm.NoAPIKey} {
			cfg := llm.ModelRuntimeConfig{Provider: protocol, PresetID: zen.ID, BaseURL: endpoint, APIKey: key}
			if got := llm.ResolveInferenceEndpoint(t.Context(), cfg).Headers["Authorization"]; got != "Bearer public" {
				t.Errorf("%s with key %q: Authorization = %q", protocol, key, got)
			}
		}
	}
}

func TestProviderPresetsAndBundledIcons(t *testing.T) {
	catalog := ListProviderPresets()
	counts := map[string]int{}
	ids := map[string]bool{}
	icons := map[string]bool{}
	checkLink := func(link string) {
		t.Helper()
		if strings.Contains(strings.ToLower(link), "magpie") {
			t.Errorf("reference-project link: %s", link)
		}
	}
	for _, preset := range catalog.Presets {
		counts[preset.Kind]++
		if ids[preset.ID] {
			t.Errorf("duplicate preset %q", preset.ID)
		}
		ids[preset.ID] = true
		icons[preset.Icon] = true
		if _, ok := preset.Endpoints[preset.Protocol]; !ok {
			t.Errorf("preset %s has no default protocol endpoint", preset.ID)
		}
		checkLink(preset.Website)
		checkLink(preset.KeysURL)
		for _, region := range preset.Regions {
			if _, ok := region.Endpoints[preset.Protocol]; !ok {
				t.Errorf("preset %s region %s has no default protocol endpoint", preset.ID, region.ID)
			}
			checkLink(region.Website)
			checkLink(region.KeysURL)
		}
	}
	for kind, want := range map[string]int{"vendor": 39, "relay": 24, "local": 8} {
		if counts[kind] != want {
			t.Errorf("%s count = %d, want %d", kind, counts[kind], want)
		}
	}
	for _, icon := range catalog.MoreIcons {
		icons[icon] = true
	}
	for icon := range icons {
		ext := ".svg"
		switch icon {
		case "aigocode", "gpustack", "mlx-serve":
			ext = ".png"
		}
		path := filepath.Join("..", "..", "..", "frontend", "public", "provider-icons", icon+ext)
		info, err := os.Stat(path)
		if err != nil || info.Size() == 0 {
			t.Errorf("missing or empty provider icon %q: %v", path, err)
		}
	}
}
