package chat

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"slimebot/internal/constants"
	llmsvc "slimebot/internal/services/llm"
	"slimebot/internal/tools"
)

func TestSecretStoreOptionalFields(t *testing.T) {
	t.Setenv("SLIMEBOT_HOME", t.TempDir())
	store := &secretFileStore{}
	t.Cleanup(func() { _ = store.cleanup() })
	spec, err := tools.ParseSecretRequest(map[string]any{
		"label": "Login", "reason": "Connect",
		"fields": `[{"name":"user","label":"User","sensitive":false},{"name":"pin","label":"PIN","required":false}]`,
	})
	if err != nil {
		t.Fatal(err)
	}
	for _, payload := range []tools.SecretPayload{
		{"user": []byte("test")},
		{"user": []byte("test"), "pin": {}},
	} {
		files, err := store.save(spec, payload)
		if err != nil || len(files) != 1 || files["user"] == "" || len(payload) != 0 {
			t.Fatal("optional field was not omitted", err)
		}
	}
	for _, payload := range []tools.SecretPayload{
		{"pin": []byte("123")},
		{"user": []byte("test"), "extra": {}},
		{"user": []byte("test"), "pin": make([]byte, tools.MaxSecretBytes+1)},
	} {
		if _, err := store.save(spec, payload); err == nil || len(payload) != 0 {
			t.Fatal("invalid submission accepted or not cleared")
		}
	}
}

func TestSecretStoreFilesAndExpiry(t *testing.T) {
	home := t.TempDir()
	t.Setenv("SLIMEBOT_HOME", home)
	store := &secretFileStore{ttl: time.Second}
	t.Cleanup(func() { _ = store.cleanup() })
	username, password := []byte(" signed-in-user "), []byte("test-password")
	payload := tools.SecretPayload{"username": username, "password": password}
	spec := tools.SecretRequest{Fields: []tools.SecretField{{Name: "username"}, {Name: "password"}}}
	files, err := store.save(spec, payload)
	if err != nil || len(files) != 2 || len(payload) != 0 || len(strings.Trim(string(password), "\x00")) != 0 {
		t.Fatal("files were not created and the payload wiped")
	}
	for field, want := range map[string]string{"username": " signed-in-user ", "password": "test-password"} {
		path := files[field]
		if !filepath.IsAbs(path) || !strings.HasPrefix(path, filepath.Join(home, "runtime", "secrets")+string(os.PathSeparator)) {
			t.Fatalf("unexpected file location: %s", path)
		}
		body, err := os.ReadFile(path)
		if err != nil || string(body) != want {
			t.Fatal("stored data differs from submitted data")
		}
		if runtime.GOOS != "windows" {
			for name, mode := range map[string]os.FileMode{path: 0o600, filepath.Dir(path): 0o700} {
				info, err := os.Stat(name)
				if err != nil || info.Mode().Perm() != mode {
					t.Fatalf("wrong permissions for %s: %v", name, err)
				}
			}
		}
	}
	deadline := time.Now().Add(4 * time.Second)
	for time.Now().Before(deadline) {
		if _, err := os.Stat(filepath.Dir(files["password"])); errors.Is(err, os.ErrNotExist) {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal("secret directory still exists after TTL")
}

func TestRunTurnSecretSubmissionKeepsPlaintextOutOfContextAndRecords(t *testing.T) {
	t.Setenv("SLIMEBOT_HOME", t.TempDir())
	const secret = "test-only secret α key"
	const toolID = "request-credentials"
	repo := newTestRepo(t)
	req := turnTestRequest(t, repo)
	req.ApprovalModeOverride = constants.ApprovalModeAutoReview
	var calls int
	var path string
	provider := modelRetryProvider(func(messages []llmsvc.ChatMessage, cb llmsvc.StreamCallbacks) (*llmsvc.StreamResult, error) {
		calls++
		if calls == 1 {
			return &llmsvc.StreamResult{Type: llmsvc.StreamResultToolCalls, ToolCalls: []llmsvc.ToolCallInfo{{
				ID: toolID, Name: constants.RequestSecretTool, Arguments: `{"label":"API Key","reason":"To authenticate the requested command"}`,
			}}}, nil
		}
		raw, _ := json.Marshal(messages)
		if strings.Contains(string(raw), secret) {
			t.Fatal("plaintext reached model context")
		}
		for _, message := range messages {
			if message.Role == "tool" && message.ToolCallID == toolID {
				var result secretRequestResult
				if err := json.Unmarshal([]byte(message.Content), &result); err != nil || result.Status != "saved" {
					t.Fatalf("invalid model-facing result: %v", err)
				}
				path = result.File
			}
		}
		return &llmsvc.StreamResult{Type: llmsvc.StreamResultText}, cb.OnChunk("Continuing.")
	})
	service := NewChatService(repo, nil, llmsvc.NewFactory(provider), nil, nil)
	t.Cleanup(func() { _ = service.CleanupSecrets() })
	value := []byte(secret)
	payload := tools.SecretPayload{tools.SecretValueField: value}
	var event ToolCallResult
	var approvalRequests int
	_, err := service.RunTurn(t.Context(), req, AgentCallbacks{
		OnToolCallStart: func(request ApprovalRequest) error {
			approvalRequests++
			if !request.RequiresApproval || request.ReviewStatus != "" {
				t.Fatal("secret request did not require direct user interaction")
			}
			return nil
		},
		WaitApproval: func(_ context.Context, id string) (*ApprovalResponse, error) {
			return &ApprovalResponse{ToolCallID: id, Approved: true, Secrets: payload}, nil
		},
		OnToolCallResult: func(result ToolCallResult) error {
			event = result
			return nil
		},
	})
	if err != nil || calls != 2 || approvalRequests != 1 {
		t.Fatalf("secret request failed: calls %d, approvals %d, %v", calls, approvalRequests, err)
	}
	if data, err := os.ReadFile(path); err != nil || string(data) != secret || len(payload) != 0 || len(strings.Trim(string(value), "\x00")) != 0 {
		t.Fatal("incorrect file contents or input was not wiped")
	}
	assistant := recordedAssistant(t, repo, req)
	records, err := repo.ListSessionToolCallRecordsByAssistantMessageIDs(t.Context(), req.SessionID, []string{assistant.ID})
	if err != nil || len(records) != 1 || records[0].Output != event.Output || event.Status != constants.ToolCallStatusCompleted {
		t.Fatalf("missing safe tool result: %v", err)
	}
	out, _ := json.Marshal([]any{event, records, assistant})
	if strings.Contains(string(out), secret) || strings.Contains(string(out), filepath.Base(path)) {
		t.Fatal("secret or file path escaped through tool events or persisted chat history")
	}
	if err := service.CleanupSecrets(); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(path); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("file survived shutdown cleanup")
	}
}

func TestSecretRequestDeclinedTimedOutAndCancelled(t *testing.T) {
	for _, tc := range []struct {
		status string
		resp   *ApprovalResponse
		err    error
	}{
		{"declined", &ApprovalResponse{ToolCallID: "secret"}, nil},
		{"timed_out", nil, context.DeadlineExceeded},
		{"cancelled", nil, context.Canceled},
	} {
		t.Run(tc.status, func(t *testing.T) {
			batch := &toolCallBatch{ToolDispatcher: &ToolDispatcher{callbacks: AgentCallbacks{
				OnToolCallStart: func(ApprovalRequest) error { return nil },
				WaitApproval:    func(context.Context, string) (*ApprovalResponse, error) { return tc.resp, tc.err },
				OnToolCallResult: func(result ToolCallResult) error {
					if result.Status != constants.ToolCallStatusRejected || result.Output == "" || result.Error != "" {
						t.Fatal("the timeline did not receive a safe terminal status")
					}
					return nil
				},
			}}}
			resolved, err := resolveToolInvocation(llmsvc.ToolCallInfo{Name: constants.RequestSecretTool}, nil, constants.ApprovalModeAuto)
			if err != nil || !resolved.requiresApproval {
				t.Fatal("secret tool approval must remain interactive in auto mode")
			}
			result, err := batch.handleRequestSecret(t.Context(), toolInvocation{
				call: llmsvc.ToolCallInfo{ID: "secret"}, resolvedToolInvocation: resolved,
				params: map[string]any{"label": "Token", "reason": "Authenticate"},
			})
			var metadata secretRequestResult
			if err != nil || json.Unmarshal([]byte(result.content), &metadata) != nil || metadata.Status != tc.status ||
				metadata.File != "" || len(metadata.Files) != 0 || !strings.Contains(metadata.Note, "Do not ask for it in plain chat") {
				t.Fatalf("incorrect terminal result: %v", err)
			}
		})
	}
}
