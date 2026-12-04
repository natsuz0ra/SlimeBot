package cliapp

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"runtime"
	"strings"

	"slimebot/internal/app"
	"slimebot/internal/config"
	"slimebot/internal/logging"
	sbruntime "slimebot/internal/runtime"
	buildversion "slimebot/internal/version"
)

type ExitError struct {
	Code int
}

func (e ExitError) Error() string {
	return fmt.Sprintf("cli exited with status %d", e.Code)
}

func Run() error {
	cfg, err := config.LoadValidated()
	if err != nil {
		return err
	}
	dbPath, err := filepath.Abs(cfg.DBPath)
	if err != nil {
		return fmt.Errorf("resolve CLI database path: %w", err)
	}
	cwd, err := os.Getwd()
	if err != nil {
		return fmt.Errorf("resolve CLI working directory: %w", err)
	}

	state, attached := attachDaemon(dbPath)
	var address, cliToken string
	if attached {
		address, cliToken = state.Address, state.Token
		logging.Info("cli_daemon_attached", "pid", state.PID, "address", address)
	} else {
		slimeApp, err := app.RunCLIHeadless()
		if err != nil {
			return fmt.Errorf("cli headless start failed: %w", err)
		}
		defer func() {
			shutdownCtx, cancel := signal.NotifyContext(context.Background(), os.Interrupt)
			defer cancel()
			slimeApp.Close(shutdownCtx)
		}()
		address, cliToken = slimeApp.Addr(), slimeApp.CLIToken()
		logging.Info("cli_headless_ready", "address", address)
	}
	apiURL := "http://" + address

	cliEntry := FindCLIEntry()
	if cliEntry == "" {
		return fmt.Errorf("cli/cli.cjs not found. Run 'npm run build:cli' first")
	}

	nodeBin, useElectronAsNode := FindNodeRuntime()
	cmd := exec.Command(nodeBin, cliEntry,
		"--api-url", apiURL,
		"--cli-token", cliToken,
	)
	cmd.Stdin = os.Stdin
	cmd.Stdout = os.Stdout
	cmd.Stderr = os.Stderr
	attachedFlag := "0"
	if attached {
		attachedFlag = "1"
	}
	env := append(os.Environ(),
		"SLIMEBOT_API_URL="+apiURL,
		"SLIMEBOT_CLI_TOKEN="+cliToken,
		"SLIMEBOT_VERSION="+buildversion.Info().Version,
		"SLIMEBOT_CLI_CWD="+cwd,
		"SLIMEBOT_DAEMON_ATTACHED="+attachedFlag,
	)
	if useElectronAsNode {
		env = append(env, "ELECTRON_RUN_AS_NODE=1")
	}
	cmd.Env = env

	if err := cmd.Run(); err != nil {
		if exitErr, ok := err.(*exec.ExitError); ok {
			return ExitError{Code: exitErr.ExitCode()}
		}
		return fmt.Errorf("cli process failed: %w", err)
	}
	return nil
}

func attachDaemon(dbPath string) (sbruntime.DaemonState, bool) {
	state, err := sbruntime.ReadDaemonState()
	if err != nil {
		return sbruntime.DaemonState{}, false
	}
	matchesDB := state.DBPath == dbPath || runtime.GOOS == "windows" && strings.EqualFold(state.DBPath, dbPath)
	if matchesDB {
		if _, err := sbruntime.ProbeDaemon(context.Background(), state); err == nil {
			return state, true
		}
	}
	if !sbruntime.IsPIDAlive(state.PID) {
		_ = sbruntime.RemoveDaemonStateIfPID(state.PID)
	}
	return sbruntime.DaemonState{}, false
}

func resolvedExecutablePath() string {
	exe, err := os.Executable()
	if err != nil {
		return ""
	}
	if resolved, err := filepath.EvalSymlinks(exe); err == nil {
		return resolved
	}
	return exe
}

func FindCLIEntry() string {
	exe := resolvedExecutablePath()
	if exe == "" {
		return ""
	}
	base := filepath.Dir(exe)

	candidates := []string{
		filepath.Join(base, "cli", "cli.cjs"),
		filepath.Join(base, "..", "cli", "cli.cjs"),
	}

	wd, _ := os.Getwd()
	candidates = append(candidates,
		filepath.Join(wd, "cli", "cli.cjs"),
	)

	for _, p := range candidates {
		if _, err := os.Stat(p); err == nil {
			return p
		}
	}
	return ""
}

func findBundledElectronBinary(exePath, goos string) string {
	if exePath == "" {
		return ""
	}
	base := filepath.Dir(exePath)
	var candidate string
	switch goos {
	case "windows":
		candidate = filepath.Join(base, "..", "..", "SlimeBot.exe")
	case "darwin":
		candidate = filepath.Join(base, "..", "..", "MacOS", "SlimeBot")
	default:
		return ""
	}
	if info, err := os.Stat(candidate); err == nil && !info.IsDir() {
		return candidate
	}
	return ""
}

func FindNodeRuntime() (string, bool) {
	if nodePath := os.Getenv("NODE_PATH"); nodePath != "" {
		return nodePath, false
	}

	name := "node"
	if runtime.GOOS == "windows" {
		name = "node.exe"
	}

	if p, err := exec.LookPath(name); err == nil {
		return p, false
	}

	if runtime.GOOS == "windows" {
		paths := []string{
			`C:\Program Files\nodejs\node.exe`,
			`C:\Program Files (x86)\nodejs\node.exe`,
		}
		if nvmHome := os.Getenv("NVM_HOME"); nvmHome != "" {
			paths = append([]string{filepath.Join(nvmHome, "node.exe")}, paths...)
		}
		for _, p := range paths {
			if _, err := os.Stat(p); err == nil {
				return p, false
			}
		}
	}

	if electronBin := findBundledElectronBinary(resolvedExecutablePath(), runtime.GOOS); electronBin != "" {
		return electronBin, true
	}

	return name, false
}
