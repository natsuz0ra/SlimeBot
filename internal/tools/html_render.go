package tools

import (
	"context"
	"fmt"
	"io"
	"math"
	"os"
	"path/filepath"
	"strings"

	"github.com/google/uuid"
)

const (
	htmlRenderDir       = "html_renders"
	htmlRenderMaxBytes  = 512 * 1024
	htmlRenderTitleMax  = 200
	htmlRenderHeight    = 360
	htmlRenderMinHeight = 80
	htmlRenderMaxHeight = 2000
)

// HTMLRenderStore keeps render artifacts alongside the application's database.
type HTMLRenderStore struct {
	storageDir string
}

func NewHTMLRenderStore(storageDir string) *HTMLRenderStore {
	return &HTMLRenderStore{storageDir: storageDir}
}

func validHTMLRenderID(id string) bool {
	parsed, err := uuid.Parse(id)
	return err == nil && parsed.String() == id
}

func (s *HTMLRenderStore) save(ctx context.Context, sessionID, html string) (string, error) {
	if !validHTMLRenderID(sessionID) {
		return "", fmt.Errorf("invalid HTML render session ID")
	}
	if err := ctx.Err(); err != nil {
		return "", err
	}
	root, err := os.OpenRoot(s.storageDir)
	if err != nil {
		return "", err
	}
	defer root.Close()

	dir := filepath.Join(htmlRenderDir, sessionID)
	if err := root.MkdirAll(dir, 0700); err != nil {
		return "", err
	}
	renderID := uuid.NewString()
	path := filepath.Join(dir, renderID+".html")
	tempPath := path + ".tmp"
	file, err := root.OpenFile(tempPath, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		return "", err
	}
	defer root.Remove(tempPath)
	_, writeErr := file.WriteString(html)
	closeErr := file.Close()
	if writeErr != nil {
		return "", writeErr
	}
	if closeErr != nil {
		return "", closeErr
	}
	if err := root.Rename(tempPath, path); err != nil {
		return "", err
	}
	return renderID, nil
}

func (s *HTMLRenderStore) Read(sessionID, renderID string) ([]byte, error) {
	if !validHTMLRenderID(sessionID) || !validHTMLRenderID(renderID) {
		return nil, os.ErrNotExist
	}
	root, err := os.OpenRoot(s.storageDir)
	if err != nil {
		return nil, err
	}
	defer root.Close()
	file, err := root.Open(filepath.Join(htmlRenderDir, sessionID, renderID+".html"))
	if err != nil {
		return nil, err
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() || info.Size() > htmlRenderMaxBytes {
		return nil, os.ErrNotExist
	}
	data, err := io.ReadAll(io.LimitReader(file, htmlRenderMaxBytes+1))
	if len(data) > htmlRenderMaxBytes {
		return nil, os.ErrNotExist
	}
	return data, err
}

func (s *HTMLRenderStore) PurgeSession(sessionID string) error {
	if !validHTMLRenderID(sessionID) {
		return nil
	}
	root, err := os.OpenRoot(s.storageDir)
	if err != nil {
		return err
	}
	defer root.Close()
	return root.RemoveAll(filepath.Join(htmlRenderDir, sessionID))
}

type htmlRenderTool struct{}

func init() { Register(htmlRenderTool{}) }

func (htmlRenderTool) Name() string { return "html_render" }

func (htmlRenderTool) Description() string {
	return "Show a self-contained HTML visual inline in the SlimeBot Desktop conversation."
}

func (htmlRenderTool) Commands() []Command {
	return []Command{{Name: "render", Description: "Render an interactive visual in a sandboxed frame.", Params: []CommandParam{
		{Name: "title", Required: true, Description: "Short display title, up to 200 characters.", Schema: map[string]any{"type": "string", "maxLength": htmlRenderTitleMax}},
		{Name: "html", Required: true, Description: "Self-contained HTML document or fragment, 1 to 524288 bytes. Use inline style and scripts. External resources are unavailable.", Schema: map[string]any{"type": "string"}},
		{Name: "height", Description: "Initial height in CSS pixels. Defaults to 360 and is clamped to 80–2000.", Schema: map[string]any{"type": "number", "default": htmlRenderHeight}},
	}}}
}

func (htmlRenderTool) Execute(ctx context.Context, command string, params map[string]any) (*ExecuteResult, error) {
	if command != "render" {
		return &ExecuteResult{Error: "Unsupported HTML render command."}, nil
	}
	title, _ := params["title"].(string)
	title = strings.TrimSpace(title)
	if title == "" {
		return &ExecuteResult{Error: "An HTML render title is required."}, nil
	}
	if chars := []rune(title); len(chars) > htmlRenderTitleMax {
		title = strings.TrimSpace(string(chars[:htmlRenderTitleMax]))
	}
	html, _ := params["html"].(string)
	if len(html) == 0 || len(html) > htmlRenderMaxBytes {
		return &ExecuteResult{Error: "HTML must contain between 1 and 524288 bytes."}, nil
	}
	height := htmlRenderHeight
	if value, ok := params["height"]; ok {
		switch n := value.(type) {
		case int:
			height = max(htmlRenderMinHeight, min(htmlRenderMaxHeight, n))
		case float64:
			if math.IsNaN(n) || math.IsInf(n, 0) {
				return &ExecuteResult{Error: "HTML render height must be a finite number."}, nil
			}
			height = int(math.Round(max(htmlRenderMinHeight, min(htmlRenderMaxHeight, n))))
		default:
			return &ExecuteResult{Error: "HTML render height must be a number."}, nil
		}
	}
	runtime := turnToolRuntimeFromContext(ctx)
	if runtime.HTMLRenders == nil || !validHTMLRenderID(runtime.SessionID) {
		return &ExecuteResult{Error: "HTML rendering requires a saved conversation."}, nil
	}
	renderID, err := runtime.HTMLRenders.save(ctx, runtime.SessionID, html)
	if err != nil {
		return nil, fmt.Errorf("save HTML render: %w", err)
	}
	return &ExecuteResult{
		Output: fmt.Sprintf("Rendered HTML visual %q inline in the chat.", title),
		Metadata: map[string]any{"htmlRender": map[string]any{
			"id": renderID, "sessionId": runtime.SessionID, "title": title, "height": height,
		}},
	}, nil
}
