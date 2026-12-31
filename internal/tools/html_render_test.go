package tools

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/google/uuid"
)

func TestHTMLRenderRegistry(t *testing.T) {
	tool, ok := Get("html_render")
	if !ok || tool.Commands()[0].Name != "render" {
		t.Fatal("html_render is missing its registered render command")
	}
	def := findSpecialToolDef(BuildRegistryToolDefs(), "html_render")
	if def == nil || !IsPlanModeAllowedFunction("html_render") || IsApprovalSensitiveTool("html_render") {
		t.Fatal("html_render should be a stable tool available in plan mode without approval")
	}
	if containsToolDefName(BuildRegistryToolDefs(), "html_render__render") {
		t.Fatal("html_render must use its stable function name")
	}
}

func TestHTMLRenderInlineGuidance(t *testing.T) {
	def := findSpecialToolDef(BuildRegistryToolDefs(), "html_render")
	if def == nil {
		t.Fatal("missing html_render definition")
	}
	required, _ := def.Parameters["required"].([]string)
	if !slices.Contains(required, "title") || !slices.Contains(required, "html") {
		t.Fatalf("expected title and html to be required, got %v", required)
	}
	properties, _ := def.Parameters["properties"].(map[string]any)
	html, _ := properties["html"].(map[string]any)
	guidance, _ := html["description"].(string)
	for _, term := range []string{"transparent", "outer wrapper", "banner title", "side padding", "--foreground", "--muted-foreground", "--card", "--border", "--primary", "100vh", "height: 100%"} {
		if !strings.Contains(guidance, term) {
			t.Errorf("missing inline HTML guidance for %q", term)
		}
	}
}

func TestHTMLRenderPersistsRawHTML(t *testing.T) {
	storage := t.TempDir()
	sessionID := uuid.NewString()
	store := NewHTMLRenderStore(storage)
	ctx := WithTurnToolRuntime(t.Context(), TurnToolRuntime{SessionID: sessionID, HTMLRenders: store})
	html := "<!doctype html><title>图</title><script>document.title += '表'</script>"
	res, err := (htmlRenderTool{}).Execute(ctx, "render", map[string]any{"title": "  图表  ", "html": html})
	if err != nil || res.Error != "" {
		t.Fatalf("render = %#v, %v", res, err)
	}
	meta := res.Metadata.(map[string]any)["htmlRender"].(map[string]any)
	id, _ := meta["id"].(string)
	if !validHTMLRenderID(id) || meta["sessionId"] != sessionID || meta["title"] != "图表" || meta["height"] != 360 ||
		!strings.Contains(res.Output, "图表") {
		t.Fatalf("unexpected result: %#v", res)
	}
	saved, err := os.ReadFile(filepath.Join(storage, "html_renders", sessionID, id+".html"))
	if err != nil || string(saved) != html {
		t.Fatalf("persisted HTML = %q, %v", saved, err)
	}
	saved, err = NewHTMLRenderStore(storage).Read(sessionID, id)
	if err != nil || string(saved) != html {
		t.Fatalf("reopened store = %q, %v", saved, err)
	}
	if _, err := store.Read(uuid.NewString(), id); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("cross-session lookup = %v", err)
	}
	if err := store.PurgeSession(sessionID); err != nil {
		t.Fatal(err)
	}
	if _, err := store.Read(sessionID, id); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("purged render lookup = %v", err)
	}
}

func TestHTMLRenderValidatesSizeAndClampsHeight(t *testing.T) {
	ctx := WithTurnToolRuntime(t.Context(), TurnToolRuntime{
		SessionID: uuid.NewString(), HTMLRenders: NewHTMLRenderStore(t.TempDir()),
	})
	for _, tt := range []struct {
		name, title, html string
		height            float64
		wantHeight        int
	}{
		{"empty title", " ", "<p>Chart</p>", 360, 0},
		{"missing HTML", "Chart", "", 360, 0},
		{"byte limit", "Chart", strings.Repeat("图", htmlRenderMaxBytes/3+1), 360, 0},
		{"exact limit and minimum", "Chart", strings.Repeat("a", htmlRenderMaxBytes), -20, 80},
		{"maximum", strings.Repeat("图", 201), "<p>Chart</p>", 4000, 2000},
		{"rounding", "Chart", "<p>Chart</p>", 401.6, 402},
	} {
		t.Run(tt.name, func(t *testing.T) {
			res, err := (htmlRenderTool{}).Execute(ctx, "render", map[string]any{
				"title": tt.title, "html": tt.html, "height": tt.height,
			})
			if err != nil {
				t.Fatal(err)
			}
			if tt.wantHeight == 0 {
				if res.Error == "" || res.Metadata != nil {
					t.Fatalf("invalid render accepted: %#v", res)
				}
				return
			}
			if res.Error != "" {
				t.Fatal(res.Error)
			}
			meta := res.Metadata.(map[string]any)["htmlRender"].(map[string]any)
			if height := meta["height"]; height != tt.wantHeight {
				t.Fatalf("height = %v, want %d", height, tt.wantHeight)
			}
			if len([]rune(meta["title"].(string))) > htmlRenderTitleMax {
				t.Fatalf("title exceeds limit: %q", meta["title"])
			}
		})
	}
}

func TestHTMLRenderRejectsTraversal(t *testing.T) {
	storage := t.TempDir()
	store := NewHTMLRenderStore(storage)
	id := uuid.NewString()
	for _, value := range []string{"", "..", "../" + id, "..\\" + id, id + "/..", id + ":other", "%2e%2e", "{" + id + "}"} {
		if _, err := store.save(t.Context(), value, "<p>hello</p>"); err == nil {
			t.Errorf("accepted session ID %q", value)
		}
		for _, ids := range [][2]string{{value, id}, {id, value}} {
			if _, err := store.Read(ids[0], ids[1]); !errors.Is(err, os.ErrNotExist) {
				t.Errorf("unexpected lookup result for %q: %v", ids, err)
			}
		}
	}
	if _, err := os.Stat(filepath.Join(storage, htmlRenderDir)); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("invalid session wrote to storage: %v", err)
	}
}

func TestHTMLRenderInlinesLocalImagesAndRejectsBlockedURLs(t *testing.T) {
	storage := t.TempDir()
	sessionID := uuid.NewString()
	store := NewHTMLRenderStore(storage)
	ctx := WithTurnToolRuntime(t.Context(), TurnToolRuntime{SessionID: sessionID, HTMLRenders: store})

	// Minimal valid 1x1 PNG bytes.
	pngBytes := []byte{
		0x89, 0x50, 0x4e, 0x47, 0x0d, 0x0a, 0x1a, 0x0a,
		0x00, 0x00, 0x00, 0x0d, 0x49, 0x48, 0x44, 0x52,
		0x00, 0x00, 0x00, 0x01, 0x00, 0x00, 0x00, 0x01,
		0x08, 0x06, 0x00, 0x00, 0x00, 0x1f, 0x15, 0xc4, 0x89,
		0x00, 0x00, 0x00, 0x0a, 0x49, 0x44, 0x41, 0x54,
		0x78, 0x9c, 0x63, 0x00, 0x01, 0x00, 0x00, 0x05, 0x00, 0x01,
		0x0d, 0x0a, 0x2d, 0xb4, 0x00, 0x00, 0x00, 0x00,
		0x49, 0x45, 0x4e, 0x44, 0xae, 0x42, 0x60, 0x82,
	}
	imgPath := filepath.Join(t.TempDir(), "sample preview.png")
	if err := os.WriteFile(imgPath, pngBytes, 0o600); err != nil {
		t.Fatal(err)
	}
	fileURL := "file:///" + strings.ReplaceAll(filepath.ToSlash(imgPath), " ", "%20")
	fileURL = strings.Replace(fileURL, "file:////", "file:///", 1)

	res, err := (htmlRenderTool{}).Execute(ctx, "render", map[string]any{
		"title": "Inline image",
		"html":  `<div><img src="` + fileURL + `" alt="sample"></div>`,
	})
	if err != nil || res.Error != "" {
		t.Fatalf("inline render = %#v, %v", res, err)
	}
	meta := res.Metadata.(map[string]any)["htmlRender"].(map[string]any)
	saved, err := store.Read(sessionID, meta["id"].(string))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(saved), "data:image/png;base64,") {
		t.Fatalf("expected inlined data URI, got %q", string(saved))
	}

	// Reject external http(s) URLs.
	extRes, err := (htmlRenderTool{}).Execute(ctx, "render", map[string]any{
		"title": "External image",
		"html":  `<img src="https://example.com/a.png">`,
	})
	if err != nil || extRes.Error == "" || extRes.Metadata != nil {
		t.Fatalf("expected external image rejection, got %#v, %v", extRes, err)
	}

	// Reject missing local files.
	missingRes, err := (htmlRenderTool{}).Execute(ctx, "render", map[string]any{
		"title": "Missing image",
		"html":  `<img src="` + filepath.Join(t.TempDir(), "missing.png") + `">`,
	})
	if err != nil || missingRes.Error == "" || missingRes.Metadata != nil {
		t.Fatalf("expected missing image rejection, got %#v, %v", missingRes, err)
	}

	// Reject non-image files disguised with an image extension.
	fakePath := filepath.Join(t.TempDir(), "secret.png")
	if err := os.WriteFile(fakePath, []byte("API_KEY=super-secret"), 0o600); err != nil {
		t.Fatal(err)
	}
	fakeRes, err := (htmlRenderTool{}).Execute(ctx, "render", map[string]any{
		"title": "Disguised file",
		"html":  `<img src="` + fakePath + `">`,
	})
	if err != nil || fakeRes.Error == "" || fakeRes.Metadata != nil {
		t.Fatalf("expected disguised non-image file rejection, got %#v, %v", fakeRes, err)
	}
}
