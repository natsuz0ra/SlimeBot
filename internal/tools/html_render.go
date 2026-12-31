package tools

import (
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"math"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/google/uuid"
)

const (
	htmlRenderDir            = "html_renders"
	htmlRenderMaxBytes       = 512 * 1024
	htmlRenderMaxImageBytes  = 4 * 1024 * 1024
	htmlRenderMaxStoredBytes = 6 * 1024 * 1024
	htmlRenderTitleMax       = 200
	htmlRenderHeight         = 360
	htmlRenderMinHeight      = 80
	htmlRenderMaxHeight      = 2000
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
	if !info.Mode().IsRegular() || info.Size() > htmlRenderMaxStoredBytes {
		return nil, os.ErrNotExist
	}
	data, err := io.ReadAll(io.LimitReader(file, htmlRenderMaxStoredBytes+1))
	if len(data) > htmlRenderMaxStoredBytes {
		return nil, os.ErrNotExist
	}
	return data, err
}

func (s *HTMLRenderStore) CopySessionRenders(ctx context.Context, sourceID, forkID string, renderIDs []string) error {
	if s == nil || len(renderIDs) == 0 {
		return nil
	}
	if !validHTMLRenderID(sourceID) || !validHTMLRenderID(forkID) {
		return fmt.Errorf("invalid HTML render session ID")
	}
	if err := os.MkdirAll(filepath.Join(s.storageDir, htmlRenderDir, forkID), 0o700); err != nil {
		return err
	}
	root, err := os.OpenRoot(s.storageDir)
	if err != nil {
		return err
	}
	defer root.Close()
	copied := make(map[string]bool, len(renderIDs))
	for _, renderID := range renderIDs {
		if err := ctx.Err(); err != nil {
			return err
		}
		renderID = strings.TrimSpace(renderID)
		if !validHTMLRenderID(renderID) || copied[renderID] {
			continue
		}
		copied[renderID] = true
		data, err := s.Read(sourceID, renderID)
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil {
			return err
		}
		targetPath := filepath.Join(htmlRenderDir, forkID, renderID+".html")
		tempPath := targetPath + ".tmp"
		file, err := root.OpenFile(tempPath, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600)
		if err != nil {
			return err
		}
		_, writeErr := file.Write(data)
		closeErr := file.Close()
		if writeErr != nil {
			_ = root.Remove(tempPath)
			return writeErr
		}
		if closeErr != nil {
			_ = root.Remove(tempPath)
			return closeErr
		}
		if err := root.Rename(tempPath, targetPath); err != nil {
			_ = root.Remove(tempPath)
			return err
		}
	}
	return nil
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
	return "Show a self-contained HTML visual directly on the SlimeBot Desktop chat canvas."
}

func (htmlRenderTool) Commands() []Command {
	const guidance = "HTML document or fragment, 1–524288 bytes. Inline styles and scripts only. No external resources. " +
		"Keep html, body and the outer wrapper transparent, without an outer card, border, banner title or extra side padding. " +
		"Use injected theme variables such as --background, --foreground, --muted-foreground, --card, --border and --primary. " +
		"Let content determine height. Never use 100vh or height: 100% on html or body."
	return []Command{{Name: "render", Description: "Render a sandboxed, frameless visual inline in chat.", Params: []CommandParam{
		{Name: "title", Required: true, Description: "Short accessible name for the visual, loading and error messages, and expanded dialog (up to 200 characters).", Schema: map[string]any{"type": "string", "maxLength": htmlRenderTitleMax}},
		{Name: "html", Required: true, Description: guidance, Schema: map[string]any{"type": "string"}},
		{Name: "height", Description: "Initial CSS pixel height. Default 360, clamped to 80–2000.", Schema: map[string]any{"type": "number", "default": htmlRenderHeight}},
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
	preparedHTML, err := prepareHTMLRenderImages(html)
	if err != nil {
		return &ExecuteResult{Error: err.Error()}, nil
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
	renderID, err := runtime.HTMLRenders.save(ctx, runtime.SessionID, preparedHTML)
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

var htmlImgTagRe = regexp.MustCompile(`(?is)<img\b[^>]*>`)
var htmlSrcAttrRe = regexp.MustCompile(`(?is)(\bsrc\s*=\s*)(?:"([^"]*)"|'([^']*)')`)

var htmlRenderImageMIMEs = map[string]string{
	".png":  "image/png",
	".jpg":  "image/jpeg",
	".jpeg": "image/jpeg",
	".webp": "image/webp",
	".gif":  "image/gif",
	".bmp":  "image/bmp",
	".avif": "image/avif",
	".svg":  "image/svg+xml",
}

func prepareHTMLRenderImages(html string) (string, error) {
	var firstErr error
	result := htmlImgTagRe.ReplaceAllStringFunc(html, func(tag string) string {
		if firstErr != nil {
			return tag
		}
		return htmlSrcAttrRe.ReplaceAllStringFunc(tag, func(attr string) string {
			if firstErr != nil {
				return attr
			}
			matches := htmlSrcAttrRe.FindStringSubmatch(attr)
			if len(matches) < 4 {
				return attr
			}
			prefix := matches[1]
			quote := `"`
			rawSrc := matches[2]
			if rawSrc == "" && strings.HasPrefix(strings.TrimSpace(attr[len(prefix):]), "'") {
				quote = "'"
				rawSrc = matches[3]
			}
			trimmed := strings.TrimSpace(rawSrc)
			if trimmed == "" {
				return attr
			}
			lower := strings.ToLower(trimmed)
			if strings.HasPrefix(lower, "data:") || strings.HasPrefix(lower, "blob:") {
				return attr
			}
			if strings.HasPrefix(lower, "http://") || strings.HasPrefix(lower, "https://") || strings.HasPrefix(lower, "//") {
				firstErr = fmt.Errorf("html_render runs in an offline sandbox and cannot load external image URL %q; download the image locally first and reference its local file path or embed a data: URI", trimmed)
				return attr
			}
			localPath, ok := resolveLocalImagePath(trimmed)
			if !ok {
				return attr
			}
			dataURI, err := inlineLocalImageAsDataURI(localPath)
			if err != nil {
				firstErr = err
				return attr
			}
			return prefix + quote + dataURI + quote
		})
	})
	if firstErr != nil {
		return "", firstErr
	}
	if len(result) > htmlRenderMaxStoredBytes {
		return "", fmt.Errorf("HTML render with inlined images exceeds the %d MB storage limit", htmlRenderMaxStoredBytes/(1024*1024))
	}
	return result, nil
}

func resolveLocalImagePath(raw string) (string, bool) {
	lower := strings.ToLower(raw)
	if strings.HasPrefix(lower, "file://") {
		parsed, err := url.Parse(raw)
		if err != nil {
			return "", false
		}
		p := parsed.Path
		if unescaped, err := url.PathUnescape(p); err == nil {
			p = unescaped
		}
		if parsed.Host != "" && !strings.EqualFold(parsed.Host, "localhost") {
			p = "//" + parsed.Host + p
		}
		// Strip leading slash before Windows drive letter (e.g. /C:/foo.jpg -> C:/foo.jpg).
		if len(p) >= 3 && p[0] == '/' && ((p[1] >= 'A' && p[1] <= 'Z') || (p[1] >= 'a' && p[1] <= 'z')) && p[2] == ':' {
			p = p[1:]
		}
		return filepath.Clean(p), true
	}
	if filepath.IsAbs(raw) || (len(raw) >= 3 && ((raw[0] >= 'A' && raw[0] <= 'Z') || (raw[0] >= 'a' && raw[0] <= 'z')) && raw[1] == ':' && (raw[2] == '/' || raw[2] == '\\')) {
		return filepath.Clean(raw), true
	}
	return "", false
}

func inlineLocalImageAsDataURI(path string) (string, error) {
	ext := strings.ToLower(filepath.Ext(path))
	if _, ok := htmlRenderImageMIMEs[ext]; !ok {
		return "", fmt.Errorf("html_render cannot inline unsupported local image type %q (%s)", ext, filepath.Base(path))
	}
	info, err := os.Stat(path)
	if err != nil {
		return "", fmt.Errorf("html_render could not read local image %q: %w", path, err)
	}
	if !info.Mode().IsRegular() {
		return "", fmt.Errorf("html_render local image %q is not a regular file", path)
	}
	if info.Size() <= 0 || info.Size() > htmlRenderMaxImageBytes {
		return "", fmt.Errorf("html_render local image %q must be between 1 byte and %d MB", filepath.Base(path), htmlRenderMaxImageBytes/(1024*1024))
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return "", fmt.Errorf("html_render could not read local image %q: %w", path, err)
	}
	detectedMIME, valid := detectValidImageMIME(data, ext)
	if !valid {
		return "", fmt.Errorf("html_render local image %q does not contain valid image data", filepath.Base(path))
	}
	return "data:" + detectedMIME + ";base64," + base64.StdEncoding.EncodeToString(data), nil
}

// detectValidImageMIME validates real file bytes rather than trusting the filename extension,
// preventing non-image files (e.g., renamed text/secrets) from being inlined into HTML renders.
func detectValidImageMIME(data []byte, ext string) (string, bool) {
	if len(data) == 0 {
		return "", false
	}
	if ext == ".svg" {
		head := strings.TrimSpace(string(data[:min(len(data), 4096)]))
		// Strip optional UTF-8 BOM, XML declaration, comments, or DOCTYPE before <svg.
		head = strings.TrimPrefix(head, "\xef\xbb\xbf")
		for {
			head = strings.TrimSpace(head)
			switch {
			case strings.HasPrefix(head, "<?"):
				if end := strings.Index(head, "?>"); end >= 0 {
					head = head[end+2:]
					continue
				}
				return "", false
			case strings.HasPrefix(head, "<!--"):
				if end := strings.Index(head, "-->"); end >= 0 {
					head = head[end+3:]
					continue
				}
				return "", false
			case len(head) >= 9 && strings.EqualFold(head[:9], "<!doctype"):
				if end := strings.IndexByte(head, '>'); end >= 0 {
					head = head[end+1:]
					continue
				}
				return "", false
			}
			break
		}
		if strings.HasPrefix(head, "<svg") && (len(head) == 4 || head[4] == ' ' || head[4] == '\t' || head[4] == '\r' || head[4] == '\n' || head[4] == '>' || head[4] == '/') {
			return "image/svg+xml", true
		}
		return "", false
	}
	if len(data) >= 12 && string(data[4:8]) == "ftyp" {
		brand := string(data[8:12])
		if brand == "avif" || brand == "avis" || brand == "mif1" {
			return "image/avif", true
		}
	}
	detected := http.DetectContentType(data)
	if strings.HasPrefix(detected, "image/") {
		return detected, true
	}
	return "", false
}
