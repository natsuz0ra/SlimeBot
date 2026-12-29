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
