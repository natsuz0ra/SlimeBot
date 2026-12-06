package app

import (
	"bytes"
	"context"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net"
	"net/http"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"

	"slimebot/internal/tools"
)

type browserStartup struct {
	Port  int    `json:"port"`
	Token string `json:"token"`
}

type browserBridge struct {
	endpoint string
	token    string
	client   *http.Client
}

// browserBridgeSlot lets the Desktop process attach independently of the host.
type browserBridgeSlot struct {
	mu       sync.RWMutex
	bridge   *browserBridge
	renderer *os.Root
	owner    string
}

func (s *browserBridgeSlot) current() *browserBridge {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.bridge
}

func (s *browserBridgeSlot) Available() bool {
	return s.current() != nil
}

func (s *browserBridgeSlot) replace(bridge *browserBridge, renderer *os.Root, owner string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.closeRenderer()
	s.bridge, s.renderer, s.owner = bridge, renderer, owner
}

func (s *browserBridgeSlot) registeredTo(owner string) bool {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.bridge != nil && s.owner == owner
}

func (s *browserBridgeSlot) unregister(owner string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if owner == "" || owner == s.owner {
		s.closeRenderer()
		s.bridge, s.renderer, s.owner = nil, nil, ""
	}
}

func (s *browserBridgeSlot) closeRenderer() {
	if s.renderer != nil {
		_ = s.renderer.Close()
	}
}

func (s *browserBridgeSlot) Open(name string) (fs.File, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	if s.renderer == nil {
		return nil, fs.ErrNotExist
	}
	return s.renderer.FS().Open(name)
}

func (s *browserBridgeSlot) BrowserAction(ctx context.Context, id, command string, params map[string]any) (*tools.ExecuteResult, error) {
	if bridge := s.current(); bridge != nil {
		return bridge.BrowserAction(ctx, id, command, params)
	}
	return &tools.ExecuteResult{Error: "The desktop browser host disconnected."}, nil
}

func (s *browserBridgeSlot) discard(id string) error {
	if bridge := s.current(); bridge != nil {
		return bridge.discard(id)
	}
	return nil
}

func newBrowserBridge(config browserStartup) (*browserBridge, error) {
	token, err := hex.DecodeString(config.Token)
	if err != nil || len(token) != 32 || config.Port < 1 || config.Port > 65535 {
		return nil, errors.New("invalid desktop browser startup configuration")
	}
	return &browserBridge{
		endpoint: "http://" + net.JoinHostPort("127.0.0.1", strconv.Itoa(config.Port)) + "/automation",
		token:    config.Token,
		client: &http.Client{
			Timeout:       23 * time.Second,
			Transport:     &http.Transport{DisableKeepAlives: true},
			CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
		},
	}, nil
}

func (b *browserBridge) BrowserAction(ctx context.Context, id, command string, params map[string]any) (*tools.ExecuteResult, error) {
	if params == nil {
		params = map[string]any{}
	}
	body, err := json.Marshal(struct {
		SessionID string         `json:"sessionId"`
		Command   string         `json:"command"`
		Params    map[string]any `json:"params"`
	}{id, command, params})
	if err != nil || len(body) > 64<<10 {
		return &tools.ExecuteResult{Error: "Invalid browser parameters."}, nil
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, b.endpoint, bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", "Bearer "+b.token)
	req.Header.Set("Content-Type", "application/json")
	res, err := b.client.Do(req)
	if err != nil {
		return browserBridgeFailure(err)
	}
	defer res.Body.Close()
	const limit = 3 << 20
	raw, err := io.ReadAll(io.LimitReader(res.Body, limit+1))
	if err != nil {
		return browserBridgeFailure(err)
	}
	var result struct {
		Output   json.RawMessage `json:"output"`
		Error    string          `json:"error"`
		ImageURL string          `json:"imageUrl"`
	}
	if len(raw) > limit || json.Unmarshal(raw, &result) != nil || (result.Error == "" && (res.StatusCode != http.StatusOK || len(result.Output) == 0)) {
		return &tools.ExecuteResult{Error: "The desktop browser returned an invalid response."}, nil
	}
	if result.Error != "" {
		return &tools.ExecuteResult{Error: result.Error}, nil
	}
	if result.ImageURL != "" && (!strings.HasPrefix(result.ImageURL, "data:image/jpeg;base64,") || len(result.ImageURL) > 2<<20) {
		return &tools.ExecuteResult{Error: "The desktop browser returned an invalid screenshot."}, nil
	}
	return &tools.ExecuteResult{Output: string(result.Output), ImageURL: result.ImageURL}, nil
}

func browserBridgeFailure(err error) (*tools.ExecuteResult, error) {
	if errors.Is(err, context.Canceled) {
		return nil, context.Canceled
	}
	var networkError net.Error
	if errors.Is(err, context.DeadlineExceeded) || (errors.As(err, &networkError) && networkError.Timeout()) {
		return &tools.ExecuteResult{Error: "The desktop browser timed out."}, nil
	}
	return &tools.ExecuteResult{Error: "The desktop browser host disconnected."}, nil
}

func (b *browserBridge) discard(id string) error {
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	result, err := b.BrowserAction(ctx, id, "discard", nil)
	if err == nil && result.Error != "" {
		return fmt.Errorf("%s", result.Error)
	}
	return err
}
