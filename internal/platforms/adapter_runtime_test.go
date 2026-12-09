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
