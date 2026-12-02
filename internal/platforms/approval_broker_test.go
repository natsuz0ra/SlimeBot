package platforms

import (
	"context"
	"errors"
	"testing"
	"time"
)

func TestApprovalBrokerScopeAndEarlyCallback(t *testing.T) {
	b := NewApprovalBroker()
	approve, _, err := b.RegisterForPlatform("slack", "same", "chat", time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	_, reject, err := b.Register("same", "chat", time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := b.ResolveByCallback("chat", approve); err == nil {
		t.Fatal("cross-platform callback succeeded")
	}
	if _, err := b.ResolveByPlatformCallback("slack", "other", approve); err == nil {
		t.Fatal("cross-chat callback succeeded")
	}
	if approved, err := b.ResolveByPlatformCallback("slack", "chat", approve); err != nil || !approved {
		t.Fatalf("approval = %v, %v", approved, err)
	}
	if _, err := b.ResolveByPlatformCallback("slack", "chat", approve); err == nil {
		t.Fatal("callback replay succeeded")
	}
	if approved, err := b.ResolveByCallback("chat", reject); err != nil || approved {
		t.Fatalf("rejection = %v, %v", approved, err)
	}
	ctx := t.Context()
	if result, err := b.WaitForPlatform(ctx, "slack", "same"); err != nil || !result.Approved || result.ToolCallID != "same" {
		t.Fatalf("slack response = %+v, %v", result, err)
	}
	if result, err := b.Wait(ctx, "same"); err != nil || result.Approved {
		t.Fatalf("telegram response = %+v, %v", result, err)
	}
}

func TestApprovalBrokerLatestAndExpiry(t *testing.T) {
	b := NewApprovalBroker()
	now := time.Now()
	b.now = func() time.Time { return now }
	b.RegisterForPlatform("irc", "old", "room", time.Minute)
	b.RegisterForPlatform("irc", "latest", "room", time.Minute)
	b.RegisterForPlatform("irc", "other-chat", "other", time.Second)
	b.RegisterForPlatform("sms", "other-platform", "room", time.Second)
	if approved, err := b.ResolveLatestForChat("irc", "room", false); err != nil || approved {
		t.Fatalf("latest rejection = %v, %v", approved, err)
	}
	if result, err := b.WaitForPlatform(t.Context(), "irc", "latest"); err != nil || result.Approved {
		t.Fatalf("latest response = %+v, %v", result, err)
	}
	if approved, err := b.ResolveLatestForChat("irc", "room", true); err != nil || !approved {
		t.Fatalf("old approval = %v, %v", approved, err)
	}
	if result, err := b.WaitForPlatform(t.Context(), "irc", "old"); err != nil || !result.Approved {
		t.Fatalf("old response = %+v, %v", result, err)
	}
	now = now.Add(time.Second)
	for _, tc := range [][2]string{{"irc", "room"}, {"irc", "other"}, {"sms", "room"}} {
		if _, err := b.ResolveLatestForChat(tc[0], tc[1], true); !errors.Is(err, ErrNoPendingApproval) {
			t.Fatalf("expected no pending approval for %v: %v", tc, err)
		}
	}
}

func TestApprovalBrokerCancelAndExpireWait(t *testing.T) {
	b := NewApprovalBroker()
	if _, _, err := b.Register("soon", "chat", time.Millisecond); err != nil {
		t.Fatal(err)
	}
	if _, err := b.Wait(t.Context(), "soon"); !errors.Is(err, errApprovalExpired) {
		t.Fatalf("expired wait = %v", err)
	}
	token, _, err := b.Register("canceled", "chat", time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := b.Wait(ctx, "canceled"); !errors.Is(err, context.Canceled) {
		t.Fatalf("canceled wait = %v", err)
	}
	if _, err := b.ResolveByCallback("chat", token); err == nil {
		t.Fatal("canceled approval is still pending")
	}
}
