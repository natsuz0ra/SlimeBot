package app

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"path/filepath"
	"syscall"

	acpagent "slimebot/internal/acp/agent"
	"slimebot/internal/config"
	"slimebot/internal/constants"
	"slimebot/internal/logging"
	"slimebot/internal/runtime"
)

func RunACP(args []string, input io.Reader, protocolOutput io.Writer) error {
	flags := flag.NewFlagSet("slimebot acp", flag.ContinueOnError)
	flags.SetOutput(os.Stderr)
	model := flags.String("model", "", "SlimeBot model ID or name")
	approval := flags.String("approval-mode", constants.ApprovalModeStandard, "standard, auto_review, or auto")
	if err := flags.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return nil
		}
		return err
	}
	if flags.NArg() != 0 || !acpagent.ValidApprovalMode(*approval) {
		return fmt.Errorf("usage: slimebot acp [--model <id-or-name>] [--approval-mode <standard|auto_review|auto>]")
	}
	_, cleanupLogs, _ := logging.Init(logging.Options{Mode: logging.ModeServer, ConsoleWriter: os.Stderr})
	defer cleanupLogs()
	if err := runtime.EnsureAndLoadEnv(); err != nil {
		return err
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	cfg, err := config.LoadValidated()
	if err != nil {
		return err
	}
	dbPath, err := filepath.Abs(cfg.DBPath)
	if err != nil {
		return fmt.Errorf("resolve ACP database path: %w", err)
	}
	cwd, err := os.Getwd()
	if err != nil {
		return fmt.Errorf("resolve ACP working directory: %w", err)
	}
	state, release, err := runtime.ConnectLocalHost(ctx, dbPath)
	if err != nil {
		return err
	}
	defer release()
	conn, err := dialACPWebSocket(ctx, state, cwd, *model, *approval)
	if err != nil {
		return err
	}
	return relayACPClient(ctx, conn, input, protocolOutput)
}
