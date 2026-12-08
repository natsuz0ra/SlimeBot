package chat

import (
	"context"
	"fmt"
	"time"
)

func (a *AgentService) waitForModelRetry(ctx context.Context, notify func(ModelRetryEvent) error, event ModelRetryEvent, delay time.Duration) error {
	if notify != nil {
		if err := notify(event); err != nil {
			return fmt.Errorf("OnModelRetry callback failed: %w", err)
		}
	}
	if a.modelRetryWait != nil {
		return a.modelRetryWait(ctx, delay)
	}
	timer := time.NewTimer(delay)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return nil
	}
}
