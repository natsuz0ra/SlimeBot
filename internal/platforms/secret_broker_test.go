package platforms

import (
	"context"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"slimebot/internal/constants"
	chatsvc "slimebot/internal/services/chat"
)

type secretTestChat struct {
	mockPlatformChatService
	fields     string
	received   chan chatsvc.ApprovalResponse
	invocation atomic.Int32
}

func (c *secretTestChat) RunTurn(ctx context.Context, _ chatsvc.ChatTurnRequest, cb chatsvc.AgentCallbacks) (*chatsvc.ChatStreamResult, error) {
	if c.invocation.Add(1) > 1 {
		return nil, nil
	}
	req := chatsvc.ApprovalRequest{
		ToolCallID: "secret", ToolName: constants.RequestSecretTool, Command: "request", RequiresApproval: true,
		Params: map[string]any{"label": "Sign-in credentials", "reason": "Authenticate", "url": "https://example.org/login"},
	}
	if c.fields != "" {
		req.Params["fields"] = c.fields
	}
	if err := cb.OnToolCallStart(req); err != nil {
		return nil, err
	}
	response, err := cb.WaitApproval(ctx, req.ToolCallID)
	if err != nil {
		return nil, err
	}
	c.received <- *response
	if response.SecretDone != nil {
		response.SecretDone <- true
	}
	return nil, cb.OnToolCallResult(chatsvc.ToolCallResult{ToolCallID: req.ToolCallID, ToolName: req.ToolName})
}

type secretTestSender struct {
	mockSender
	output chan string
}

type blockedSecretSender struct {
	secretTestSender
	release <-chan struct{}
}

func (s *blockedSecretSender) SendTextWithContext(ctx context.Context, _ string, text string, _ map[string]string) error {
	select {
	case <-s.release:
		s.output <- text
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

func (*blockedSecretSender) SendApprovalWithContext(context.Context, string, string, string, string, map[string]string) error {
	return nil
}

func TestAdapterSecretReplyBypassesBusyTurnsAndDoesNotBlockReceiveLoop(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
	defer cancel()
	dispatcher := NewDispatcher(nil, nil)
	adapter, err := NewAdapterRuntime("wecom", "{}", &struct{}{}, AdapterDeps{Dispatcher: dispatcher, ConfigID: "bot"})
	if err != nil {
		t.Fatal(err)
	}
	if err := adapter.Start(ctx); err != nil {
		t.Fatal(err)
	}
	defer adapter.Stop(ctx)
	for i := 0; i < cap(adapter.turns); i++ {
		adapter.turns <- struct{}{}
	}
	inbound := InboundMessage{ConfigID: "bot", Platform: "wecom", ChatID: "chat", SenderID: "sender", MessageID: "1", Text: "/cancel"}
	scope := secretScopeFor(inbound)
	entry, err := dispatcher.secrets.register(scope, inbound.SenderID, chatsvc.ApprovalRequest{
		ToolCallID: "id", Params: map[string]any{"label": "Token", "reason": "Authenticate"},
	})
	if err != nil {
		t.Fatal(err)
	}
	defer dispatcher.secrets.remove(scope, entry)
	release := make(chan struct{})
	sender := &blockedSecretSender{secretTestSender: secretTestSender{output: make(chan string, 1)}, release: release}
	returned := make(chan struct{})
	go func() {
		adapter.Dispatch(inbound, sender, nil)
		close(returned)
	}()
	select {
	case <-returned:
		close(release)
	case <-ctx.Done():
		t.Fatal("dispatch waited for the socket acknowledgement")
	}
	response, err := entry.wait(ctx)
	if err != nil || response.Approved {
		t.Fatalf("busy turn did not receive the decline: %v", err)
	}
	select {
	case confirmation := <-sender.output:
		if !strings.Contains(confirmation, "declined") {
			t.Fatal("missing decline confirmation")
		}
	case <-ctx.Done():
		t.Fatal("the confirmation was not sent")
	}
}

func TestSecretDeclineButtonChecksRequestSenderAndThread(t *testing.T) {
	d := NewDispatcher(nil, nil)
	sender := &secretTestSender{output: make(chan string, 1)}
	message := InboundMessage{Platform: "telegram", ChatID: "room", ThreadID: "thread", SenderID: "owner"}
	scope := secretScopeFor(message)
	entry, err := d.secrets.register(scope, message.SenderID, chatsvc.ApprovalRequest{
		ToolCallID: "req", Params: map[string]any{"label": "Token", "reason": "Authenticate"},
	})
	if err != nil {
		t.Fatal(err)
	}
	defer d.secrets.remove(scope, entry)
	if !IsCommandChoice(entry.decline) {
		t.Fatal("decline button cannot use the native command callback")
	}
	other := message
	other.SenderID = "other"
	if used, _ := d.HandleCommandChoice(t.Context(), other, sender, entry.decline); used {
		t.Fatal("a different sender could use the button")
	}
	other = message
	other.ThreadID = "other"
	if used, _ := d.HandleCommandChoice(t.Context(), other, sender, entry.decline); used {
		t.Fatal("the button could be used from a different thread")
	}
	if used, err := d.HandleCommandChoice(t.Context(), message, sender, entry.decline); !used || err != nil {
		t.Fatalf("decline button failed: %v", err)
	}
	if len(entry.response) != 1 {
		t.Fatal("button did not resolve the request")
	}
	if used, _ := d.HandleCommandChoice(t.Context(), message, sender, entry.decline); used {
		t.Fatal("decline button could be replayed")
	}
}

func (s *secretTestSender) SendText(_ string, text string) error {
	s.output <- text
	return nil
}

func TestDispatcherInterceptsSecretReplies(t *testing.T) {
	for _, tc := range []struct {
		name, fields, invalid, input string
		want                         map[string]string
	}{
		{name: "direct", input: " test-only-token ", want: map[string]string{"value": " test-only-token "}},
		{name: "slash secret", input: "/secret test-only-token==", want: map[string]string{"value": "test-only-token=="}},
		{name: "multi-field retry", fields: `[{"name":"username","label":"User"},{"name":"password","label":"Password"}]`,
			invalid: "username=private-user", input: "username=private-user\npassword=test-only key==", want: map[string]string{"username": "private-user", "password": "test-only key=="}},
		{name: "multi-field command", fields: `[{"name":"username","label":"User"},{"name":"password","label":"Password"}]`,
			input: "/secret username=private-user password=test-only-key", want: map[string]string{"username": "private-user", "password": "test-only-key"}},
		{name: "optional field", fields: `[{"name":"username","label":"User"},{"name":"password","label":"Password","required":false}]`,
			input: "/secret username=private-user", want: map[string]string{"username": "private-user"}},
		{name: "deny", input: "/deny"},
		{name: "cancel", input: "/cancel"},
		{name: "reject", input: "/reject"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
			defer cancel()
			chat := &secretTestChat{fields: tc.fields, received: make(chan chatsvc.ApprovalResponse, 1)}
			dispatcher := NewDispatcher(chat, NewApprovalBroker())
			sender := &secretTestSender{output: make(chan string, 8)}
			message := InboundMessage{Platform: "telegram", ConfigID: "bot", ChatID: "chat", ThreadID: "thread", SenderID: "user", Text: "sign in"}
			done := make(chan error, 1)
			go func() { done <- dispatcher.HandleInbound(ctx, message, sender) }()
			select {
			case prompt := <-sender.output:
				if !strings.Contains(prompt, "Sign-in credentials") || !strings.Contains(prompt, "https://example.org/login") || !strings.Contains(prompt, "/cancel") {
					t.Fatalf("incomplete request instructions: %s", prompt)
				}
			case <-ctx.Done():
				t.Fatal("the request did not reach the platform")
			}

			for _, different := range []InboundMessage{
				{Platform: "telegram", ConfigID: "bot", ChatID: "chat", ThreadID: "wrong-thread", SenderID: "user", Text: "ordinary text"},
				{Platform: "telegram", ConfigID: "bot", ChatID: "chat", ThreadID: "thread", SenderID: "different", Text: "ordinary text"},
			} {
				if handled, err := dispatcher.HandleSecretInbound(ctx, different, sender); handled || err != nil {
					t.Fatal("intercepted a different sender or thread")
				}
			}
			if tc.invalid != "" {
				bad := message
				bad.Text, bad.MessageID = tc.invalid, "first-reply"
				if err := dispatcher.HandleInbound(ctx, bad, sender); err != nil {
					t.Fatal(err)
				}
				if notice := <-sender.output; !strings.Contains(notice, "Missing required fields: password") || strings.Contains(notice, tc.invalid) {
					t.Fatal("invalid submission did not receive a safe retry message")
				}
			}
			reply := message
			reply.Text, reply.MessageID = tc.input, "final-reply"
			if err := dispatcher.HandleInboundPrepared(ctx, reply, sender, func(context.Context, *InboundMessage) error {
				t.Error("intercepted secret reached normal attachment preparation")
				return nil
			}); err != nil {
				t.Fatal(err)
			}
			confirmation := <-sender.output
			if tc.want == nil && !strings.Contains(confirmation, "declined") || tc.want != nil && !strings.Contains(confirmation, "stored securely") {
				t.Fatalf("unexpected confirmation: %s", confirmation)
			}
			select {
			case response := <-chat.received:
				defer response.Secrets.Clear()
				if response.Approved != (tc.want != nil) || len(response.Secrets) != len(tc.want) {
					t.Fatal("unexpected response shape")
				}
				for key, want := range tc.want {
					if string(response.Secrets[key]) != want || strings.Contains(confirmation, want) {
						t.Fatal("incorrect submitted value or plaintext in confirmation")
					}
				}
			case <-ctx.Done():
				t.Fatal("secret request did not resolve")
			}
			if err := <-done; err != nil {
				t.Fatal(err)
			}
			if err := dispatcher.HandleInbound(ctx, reply, sender); err != nil || chat.invocation.Load() != 1 {
				t.Fatal("a secret or duplicate secret reached the regular turn and history path")
			}
			reply.Text, reply.MessageID = "/secret extra-test-value", "late-explicit"
			if err := dispatcher.HandleInbound(ctx, reply, sender); err != nil || chat.invocation.Load() != 1 {
				t.Fatal("an out-of-window /secret submission reached the regular turn and history path")
			}
		})
	}
}
