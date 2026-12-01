package app

import (
	"context"
	"fmt"
	"slimebot/internal/config"
)

// RunCLIHeadless starts the headless HTTP server and returns the App (caller must close).
// The returned App is already listening.
func RunCLIHeadless() (*App, error) {
	cfg, err := config.LoadValidated()
	if err != nil {
		return nil, err
	}

	app, err := NewHeadless(cfg)
	if err != nil {
		return nil, err
	}

	// Keep headless server context alive for the whole CLI process lifetime.
	// Cancellation is delegated to App.Close() by storing this cancel func in App.
	appCtx, cancel := context.WithCancel(context.Background())
	app.setStartCancel(cancel)

	if err := app.Start(appCtx); err != nil {
		cancel()
		return nil, fmt.Errorf("failed to start headless server: %w", err)
	}

	return app, nil
}
