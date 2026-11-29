package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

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
	for kind, want := range map[string]int{"vendor": 36, "relay": 21, "local": 5} {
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
