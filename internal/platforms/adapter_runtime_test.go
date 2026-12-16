package platforms

import (
	"context"
	"errors"
	"testing"
	"time"

	chatsvc "slimebot/internal/services/chat"
)

func TestAdapterRuntimeDispatchUsesLifecycleContext(t *testing.T) {
	turnContext := make(chan context.Context, 1)
	turnCanceled := make(chan error, 1)
	chat := &scriptedPlatformChat{run: func(ctx context.Context, _ chatsvc.AgentCallbacks) (*chatsvc.ChatStreamResult, error) {
		turnContext <- ctx
		<-ctx.Done()
		turnCanceled <- ctx.Err()
		return nil, ctx.Err()
	}}
	deps := AdapterDeps{Dispatcher: NewDispatcher(chat, nil)}
	adapter, err := NewAdapterRuntime("telegram", `{}`, &struct{}{}, deps)
	if err != nil {
		t.Fatal(err)
	}
	if err := adapter.Start(t.Context()); err != nil {
		t.Fatal(err)
	}
	stopCtx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	defer adapter.Stop(stopCtx)

	message := InboundMessage{ChatID: "room", SenderID: "user", Text: "check"}
	sender := AdapterSender{Send: func(_ context.Context, _, text string, _ map[string]string) error {
		t.Errorf("unexpected reply during cancellation: %q", text)
		return nil
	}}
	prepareContext := make(chan context.Context, 1)
	adapter.Dispatch(message, sender, func(ctx context.Context, _ *InboundMessage) error {
		prepareContext <- ctx
		return nil
	})
	select {
	case ctx := <-turnContext:
		for _, dispatchCtx := range []context.Context{<-prepareContext, ctx} {
			if deadline, ok := dispatchCtx.Deadline(); ok {
				t.Errorf("dispatch context has deadline %v", deadline)
			}
		}
	case <-stopCtx.Done():
		t.Fatal("turn did not start")
	}
	if err := adapter.Stop(stopCtx); err != nil {
		t.Fatal(err)
	}
	select {
	case err := <-turnCanceled:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("turn context error = %v, want context.Canceled", err)
		}
	default:
		t.Fatal("adapter stopped before the turn observed cancellation")
	}
}

func TestAdapterRuntimeRoutesMidTurnSteeringWhenTurnSlotsFull(t *testing.T) {
	d, chat, _ := testCommandDispatcher(t)
	adapter, err := NewAdapterRuntime("telegram", `{}`, &struct{}{}, AdapterDeps{ConfigID: "bot", Dispatcher: d})
	if err != nil {
		t.Fatal(err)
	}
	// Shrink turn slots to 1 so an active turn fills all turn slots.
	adapter.turns = make(chan struct{}, 1)
	if err := adapter.Start(t.Context()); err != nil {
		t.Fatal(err)
	}
	stopCtx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	defer adapter.Stop(stopCtx)

	replies := make(chan string, 4)
	sender := AdapterSender{Send: func(_ context.Context, _, text string, _ map[string]string) error {
		replies <- text
		return nil
	}}
	adapter.Dispatch(InboundMessage{ChatID: "room", SenderID: "user", MessageID: "m1", Text: "hold"}, sender, nil)
	first := <-chat.started

	// With turn slots full, a plain text follow-up in the same chat should still steer via control slots.
	adapter.Dispatch(InboundMessage{ChatID: "room", SenderID: "user", MessageID: "m2", Text: "Use JSON output"}, sender, nil)
	select {
	case got := <-chat.steered:
		if got != [2]string{first.SessionID, "Use JSON output"} {
			t.Fatalf("steered = %q", got)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("mid-turn steering was blocked by full turn slots")
	}
	select {
	case reply := <-replies:
		if reply != "Guidance added to the running turn." {
			t.Fatalf("reply = %q", reply)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("missing steering acknowledgement")
	}
}

func TestAdapterRuntimeReturnsActualDispatchError(t *testing.T) {
	chat := &scriptedPlatformChat{run: func(_ context.Context, _ chatsvc.AgentCallbacks) (*chatsvc.ChatStreamResult, error) {
		return nil, errors.New("upstream 429: rate limit exceeded (Bearer secret-token-123456789012345678901234567890)")
	}}
	d := NewDispatcher(chat, nil)
	adapter, err := NewAdapterRuntime("qqbot", `{}`, &struct{}{}, AdapterDeps{Dispatcher: d})
	if err != nil {
		t.Fatal(err)
	}
	if err := adapter.Start(t.Context()); err != nil {
		t.Fatal(err)
	}
	stopCtx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	defer adapter.Stop(stopCtx)

	replies := make(chan string, 1)
	sender := AdapterSender{Send: func(_ context.Context, _, text string, _ map[string]string) error {
		replies <- text
		return nil
	}}
	adapter.Dispatch(InboundMessage{ChatID: "c2c:u1", SenderID: "u1", MessageID: "m1", Text: "hi"}, sender, nil)
	select {
	case reply := <-replies:
		if reply != "Failed to process the message: upstream 429: rate limit exceeded ([redacted])" {
			t.Fatalf("reply = %q", reply)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("missing error notice")
	}

	respErr := &PlatformResponseError{Status: 400, Code: 40054005, BodySnippet: "not allow url"}
	if got := d.FormatDispatchError(t.Context(), respErr); got != "Failed to process the message: HTTP 400, code 40054005: not allow url" {
		t.Fatalf("FormatDispatchError(PlatformResponseError) = %q", got)
	}
}
