package app

import (
	"context"
	"fmt"
	"os"
	"os/signal"
	"syscall"
	"time"

	"slimebot/internal/config"
	"slimebot/internal/runtime"
)

// RunCLIHeadless starts the in-process CLI server. The caller must close it.
func RunCLIHeadless() (*App, error) {
	cfg, err := config.LoadValidated()
	if err != nil {
		return nil, err
	}
	instance, err := NewHeadless(cfg)
	if err != nil {
		return nil, err
	}
	ctx := context.Background()
	if err := instance.Start(ctx); err != nil {
		instance.Close(ctx)
		return nil, fmt.Errorf("start headless server: %w", err)
	}
	return instance, nil
}

// RunDaemon loads the runtime configuration and runs the daemon until ctx is canceled.
func RunDaemon(ctx context.Context) error {
	if err := runtime.EnsureAndLoadEnv(); err != nil {
		return err
	}
	cfg, err := config.LoadValidated()
	if err != nil {
		return err
	}
	instance, err := NewDaemon(cfg)
	if err != nil {
		return err
	}
	defer func() {
		shutdown, cancel := context.WithTimeout(context.WithoutCancel(ctx), 12*time.Second)
		defer cancel()
		instance.Close(shutdown)
	}()
	if err := instance.Start(ctx); err != nil {
		return fmt.Errorf("start daemon: %w", err)
	}
	<-ctx.Done()
	return nil
}

// RunDaemonFromEnv handles process shutdown signals for a foreground daemon.
func RunDaemonFromEnv() error {
	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer cancel()
	return RunDaemon(ctx)
}

func RunLocalHostFromEnv() error {
	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer cancel()
	return RunLocalHost(ctx)
}
