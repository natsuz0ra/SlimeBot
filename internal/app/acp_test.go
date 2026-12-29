package app

import (
	"bufio"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/gorilla/websocket"
	"go.uber.org/zap"
)

func TestRunACPAttachesToRunningLocalHostConcurrently(t *testing.T) {
	cfg := sharedTestConfig(t)
	t.Setenv("DB_PATH", cfg.DBPath)
	t.Setenv("SKILLS_ROOT", cfg.SkillsRoot)
	t.Setenv("CHAT_UPLOAD_ROOT", cfg.ChatUploadRoot)

	hostApp, err := newSharedApp(cfg, "host", time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	startSharedTestApp(t, hostApp)

	runSession := func(t *testing.T, cwd string) string {
		t.Helper()
		inR, inW := io.Pipe()
		outR, outW := io.Pipe()
		done := make(chan error, 1)
		go func() {
			err := RunACP([]string{"--approval-mode", "auto"}, inR, outW)
			_ = outW.Close()
			done <- err
		}()

		scanner := bufio.NewScanner(outR)
		scanner.Buffer(make([]byte, 0, 64<<10), 4<<20)

		send := func(payload map[string]any) map[string]any {
			raw, err := json.Marshal(payload)
			if err != nil {
				t.Fatal(err)
			}
			if _, err := inW.Write(append(raw, '\n')); err != nil {
				t.Fatalf("write ACP request: %v", err)
			}
			if !scanner.Scan() {
				t.Fatalf("expected ACP response, scanner err=%v", scanner.Err())
			}
			var resp map[string]any
			if err := json.Unmarshal(scanner.Bytes(), &resp); err != nil {
				t.Fatalf("unmarshal ACP response %q: %v", scanner.Text(), err)
			}
			if errObj, hasErr := resp["error"]; hasErr {
				t.Fatalf("ACP error response: %v", errObj)
			}
			return resp
		}

		initResp := send(map[string]any{
			"jsonrpc": "2.0",
			"id":      1,
			"method":  "initialize",
			"params":  map[string]any{"protocolVersion": 1},
		})
		result, _ := initResp["result"].(map[string]any)
		agentInfo, _ := result["agentInfo"].(map[string]any)
		if agentInfo["name"] != "slimebot" {
			t.Fatalf("unexpected agentInfo: %v", agentInfo)
		}

		newResp := send(map[string]any{
			"jsonrpc": "2.0",
			"id":      2,
			"method":  "session/new",
			"params":  map[string]any{"cwd": cwd, "mcpServers": []any{}},
		})
		sessionResult, _ := newResp["result"].(map[string]any)
		sessionID, _ := sessionResult["sessionId"].(string)
		if strings.TrimSpace(sessionID) == "" {
			t.Fatalf("expected non-empty sessionId, got %v", newResp)
		}

		_ = inW.Close()
		select {
		case err := <-done:
			if err != nil {
				t.Fatalf("RunACP returned error on clean EOF: %v", err)
			}
		case <-time.After(10 * time.Second):
			t.Fatal("timed out waiting for RunACP to exit after stdin EOF")
		}
		return sessionID
	}

	hostLogger := zap.L()
	var wg sync.WaitGroup
	ids := make([]string, 2)
	dirs := []string{t.TempDir(), t.TempDir()}
	for i := range ids {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			ids[idx] = runSession(t, dirs[idx])
		}(i)
	}
	wg.Wait()
	if zap.L() != hostLogger {
		t.Fatal("an ACP session replaced the host logger")
	}

	if ids[0] == "" || ids[1] == "" || ids[0] == ids[1] {
		t.Fatalf("expected two distinct ACP session IDs, got %v", ids)
	}
	for _, id := range ids {
		session, err := hostApp.core.SessionService.Get(context.Background(), id)
		if err != nil {
			t.Fatalf("ACP session %s not persisted in shared host DB: %v", id, err)
		}
		if session.Kind != "acp_draft" {
			t.Fatalf("expected unprompted ACP session %s to stay acp_draft, got %q", id, session.Kind)
		}
	}
	listed, err := hostApp.core.SessionService.List(context.Background(), 50, 0, "")
	if err != nil {
		t.Fatal(err)
	}
	if len(listed.Sessions) != 0 {
		t.Fatalf("unprompted ACP sessions must not pollute chat list: %+v", listed.Sessions)
	}
	if err := hostApp.core.SessionService.PromoteACPDraft(context.Background(), ids[0]); err != nil {
		t.Fatal(err)
	}
	listed, err = hostApp.core.SessionService.List(context.Background(), 50, 0, "")
	if err != nil || len(listed.Sessions) != 1 || listed.Sessions[0].ID != ids[0] {
		t.Fatalf("promoted ACP session missing from chat list: %+v err=%v", listed, err)
	}
}

func TestLocalHostACPSecurityAndValidation(t *testing.T) {
	cfg := sharedTestConfig(t)
	hostApp, err := newSharedApp(cfg, "host", time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	startSharedTestApp(t, hostApp)

	wsBase := "ws://" + hostApp.listener.Addr().String() + "/ws/acp"
	dialer := websocket.Dialer{HandshakeTimeout: 5 * time.Second}

	t.Run("rejects missing token", func(t *testing.T) {
		_, resp, err := dialer.Dial(wsBase, nil)
		if err == nil {
			t.Fatal("expected dial without token to fail")
		}
		if resp == nil || resp.StatusCode != http.StatusUnauthorized {
			t.Fatalf("status = %v, want 401", resp)
		}
	})

	t.Run("rejects desktop bearer token", func(t *testing.T) {
		headers := http.Header{}
		headers.Set("Authorization", "Bearer "+hostApp.desktopToken)
		_, resp, err := dialer.Dial(wsBase, headers)
		if err == nil {
			t.Fatal("expected dial with desktop bearer token to fail")
		}
		if resp == nil || resp.StatusCode != http.StatusUnauthorized {
			t.Fatalf("status = %v, want 401", resp)
		}
	})

	t.Run("rejects cross-origin header", func(t *testing.T) {
		headers := http.Header{}
		headers.Set("X-CLI-Token", hostApp.cliToken)
		headers.Set("Origin", "https://evil.example")
		_, resp, err := dialer.Dial(wsBase, headers)
		if err == nil {
			t.Fatal("expected cross-origin dial to fail")
		}
		if resp == nil || resp.StatusCode != http.StatusForbidden {
			t.Fatalf("status = %v, want 403", resp)
		}
	})

	t.Run("rejects invalid approval mode", func(t *testing.T) {
		headers := http.Header{}
		headers.Set("X-CLI-Token", hostApp.cliToken)
		_, resp, err := dialer.Dial(wsBase+"?approvalMode=bogus", headers)
		if err == nil {
			t.Fatal("expected invalid approvalMode to fail")
		}
		if resp == nil || resp.StatusCode != http.StatusBadRequest {
			t.Fatalf("status = %v, want 400", resp)
		}
	})
}
