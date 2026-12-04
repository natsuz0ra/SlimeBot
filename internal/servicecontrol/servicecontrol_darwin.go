//go:build darwin

package servicecontrol

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"os/user"
	"path/filepath"
	"strings"
	"text/template"

	kservice "github.com/kardianos/service"
)

const (
	darwinServiceLabel      = "com.natsuzora.slimebot"
	darwinLegacyLabel       = serviceName
	darwinLaunchAgentSubdir = "Library/LaunchAgents"
	darwinDefaultPath       = "/usr/local/bin:/opt/homebrew/bin:/usr/bin:/bin:/usr/sbin:/sbin"
)

type commandRunner func(string, ...string) (string, error)

type darwinLaunchAgentOptions struct {
	Executable string
	HomeDir    string
	UserName   string
	UID        string
	Arguments  []string
	RunCommand commandRunner
}

type darwinLaunchAgentService struct {
	executable string
	homeDir    string
	userName   string
	uid        string
	arguments  []string
	runCommand commandRunner
}

func newServiceBackend(cfg *kservice.Config) (serviceBackend, error) {
	opts, err := defaultDarwinLaunchAgentOptions(cfg)
	if err != nil {
		return nil, err
	}
	return newDarwinLaunchAgentService(opts), nil
}

func defaultDarwinLaunchAgentOptions(cfg *kservice.Config) (darwinLaunchAgentOptions, error) {
	current, err := user.Current()
	if err != nil {
		return darwinLaunchAgentOptions{}, fmt.Errorf("read current user failed: %w", err)
	}

	homeDir := strings.TrimSpace(current.HomeDir)
	if homeDir == "" {
		homeDir, err = os.UserHomeDir()
		if err != nil || strings.TrimSpace(homeDir) == "" {
			return darwinLaunchAgentOptions{}, errors.New("user home directory not found")
		}
	}

	executable := strings.TrimSpace(cfg.Executable)
	if executable == "" {
		executable, _ = os.Executable()
	}

	return darwinLaunchAgentOptions{
		Executable: executable,
		HomeDir:    homeDir,
		UserName:   current.Username,
		UID:        current.Uid,
		Arguments:  cfg.Arguments,
		RunCommand: runCommand,
	}, nil
}

func newDarwinLaunchAgentService(opts darwinLaunchAgentOptions) *darwinLaunchAgentService {
	run := opts.RunCommand
	if run == nil {
		run = runCommand
	}
	if len(opts.Arguments) == 0 {
		opts.Arguments = []string{"service", "run"}
	}
	return &darwinLaunchAgentService{
		executable: opts.Executable,
		homeDir:    opts.HomeDir,
		userName:   opts.UserName,
		uid:        opts.UID,
		arguments:  opts.Arguments,
		runCommand: run,
	}
}

func (s *darwinLaunchAgentService) Install() error {
	if err := s.rejectRoot("install"); err != nil {
		return err
	}
	if strings.TrimSpace(s.executable) == "" {
		return errors.New("service executable is not configured")
	}
	if err := os.MkdirAll(filepath.Dir(s.plistPath()), 0o700); err != nil {
		return fmt.Errorf("create LaunchAgents dir failed: %w", err)
	}
	if err := os.MkdirAll(s.logDir(), 0o700); err != nil {
		return fmt.Errorf("create service log dir failed: %w", err)
	}
	if _, err := os.Stat(s.plistPath()); err == nil {
		return fmt.Errorf("service already installed: %s", s.plistPath())
	} else if !os.IsNotExist(err) {
		return fmt.Errorf("stat service plist failed: %w", err)
	}

	content, err := s.plistContent()
	if err != nil {
		return err
	}
	if err := os.WriteFile(s.plistPath(), []byte(content), 0o644); err != nil {
		return fmt.Errorf("write service plist failed: %w", err)
	}
	if err := s.validateInstalledPlist(); err != nil {
		_ = os.Remove(s.plistPath())
		return err
	}
	return nil
}

func (s *darwinLaunchAgentService) Start() error {
	if err := s.rejectRoot("start"); err != nil {
		return err
	}
	if err := s.legacyLoadedError(); err != nil {
		return err
	}
	if _, err := os.Stat(s.plistPath()); err != nil {
		if os.IsNotExist(err) {
			return fmt.Errorf("service is not installed: %s", s.plistPath())
		}
		return fmt.Errorf("stat service plist failed: %w", err)
	}
	out, err := s.runCommand("launchctl", "print", s.serviceTarget())
	if err != nil {
		if _, err := s.runCommand("launchctl", "bootstrap", s.domain(), s.plistPath()); err != nil {
			return fmt.Errorf("launchctl bootstrap failed for %s: %w\n%s", s.plistPath(), err, s.diagnosticSummary())
		}
	} else if launchAgentRunning(out) {
		return nil
	}
	if _, err := s.runCommand("launchctl", "kickstart", "-k", s.serviceTarget()); err != nil {
		return fmt.Errorf("launchctl kickstart failed for %s: %w\n%s", s.serviceTarget(), err, s.diagnosticSummary())
	}
	return nil
}

func (s *darwinLaunchAgentService) Stop() error {
	if err := s.rejectRoot("stop"); err != nil {
		return err
	}
	if _, err := s.runCommand("launchctl", "bootout", s.serviceTarget()); err != nil {
		return fmt.Errorf("launchctl bootout failed for %s: %w", s.serviceTarget(), err)
	}
	return nil
}

func (s *darwinLaunchAgentService) Restart() error {
	state, err := s.Status()
	if err != nil {
		return err
	}
	if state == "running" {
		if err := s.Stop(); err != nil {
			return err
		}
	}
	return s.Start()
}

func (s *darwinLaunchAgentService) Status() (string, error) {
	if err := s.rejectRoot("status"); err != nil {
		return "", err
	}
	if err := s.legacyLoadedError(); err != nil {
		return "", err
	}
	out, err := s.runCommand("launchctl", "print", s.serviceTarget())
	if err != nil {
		if _, statErr := os.Stat(s.plistPath()); statErr == nil {
			return "stopped", nil
		}
		return "", fmt.Errorf("%s: %w", s.plistPath(), kservice.ErrNotInstalled)
	}
	if launchAgentRunning(out) {
		return "running", nil
	}
	return "stopped", nil
}

func launchAgentRunning(output string) bool {
	return strings.Contains(output, "state = running") || strings.Contains(output, "pid =") || strings.Contains(output, "PID =")
}

func (s *darwinLaunchAgentService) Uninstall() error {
	if err := s.rejectRoot("uninstall"); err != nil {
		return err
	}
	_ = s.Stop()
	if err := os.Remove(s.plistPath()); err != nil {
		if os.IsNotExist(err) {
			return fmt.Errorf("service is not installed: %s", s.plistPath())
		}
		return fmt.Errorf("remove service plist failed: %w", err)
	}
	return nil
}

func (s *darwinLaunchAgentService) plistPath() string {
	return filepath.Join(s.homeDir, darwinLaunchAgentSubdir, darwinServiceLabel+".plist")
}

func (s *darwinLaunchAgentService) logDir() string {
	return filepath.Join(s.homeDir, ".slimebot", "log")
}

func (s *darwinLaunchAgentService) domain() string {
	return "gui/" + s.uid
}

func (s *darwinLaunchAgentService) serviceTarget() string {
	return s.domain() + "/" + darwinServiceLabel
}

func (s *darwinLaunchAgentService) legacyTarget() string {
	return s.domain() + "/" + darwinLegacyLabel
}

func (s *darwinLaunchAgentService) plistContent() (string, error) {
	data := struct {
		Label             string
		Executable        string
		Arguments         []string
		HomeDir           string
		UserName          string
		Path              string
		WorkingDirectory  string
		StandardOutPath   string
		StandardErrorPath string
	}{
		Label:             darwinServiceLabel,
		Executable:        s.executable,
		Arguments:         s.arguments,
		HomeDir:           s.homeDir,
		UserName:          s.userName,
		Path:              darwinDefaultPath,
		WorkingDirectory:  s.homeDir,
		StandardOutPath:   filepath.Join(s.logDir(), "service.out.log"),
		StandardErrorPath: filepath.Join(s.logDir(), "service.err.log"),
	}

	var b bytes.Buffer
	if err := launchAgentTemplate.Execute(&b, data); err != nil {
		return "", fmt.Errorf("render service plist failed: %w", err)
	}
	return b.String(), nil
}

func (s *darwinLaunchAgentService) legacyLoadedError() error {
	out, err := s.runCommand("launchctl", "print", s.legacyTarget())
	if err != nil {
		return nil
	}
	return fmt.Errorf("旧版 slimebot 服务仍在 launchd 中，可能会阻止新版用户服务启动。\n检测输出：%s\n请先清理旧服务：\n  launchctl bootout %s\n如果旧服务来自系统级 LaunchDaemon，请运行：\n  sudo launchctl bootout system /Library/LaunchDaemons/slimebot.plist\n然后重新执行：slimebot service start", strings.TrimSpace(out), s.legacyTarget())
}

func (s *darwinLaunchAgentService) rejectRoot(action string) error {
	if strings.TrimSpace(s.uid) != "0" && strings.TrimSpace(s.userName) != "root" {
		return nil
	}
	return fmt.Errorf("检测到正在以 root/sudo 运行 SlimeBot 用户服务命令。macOS LaunchAgent 必须安装到当前登录用户的 gui 会话中，请不要使用 sudo，改用：slimebot service %s", action)
}

func (s *darwinLaunchAgentService) validateInstalledPlist() error {
	if out, err := s.runCommand("plutil", "-lint", s.plistPath()); err != nil {
		return fmt.Errorf("validate service plist failed for %s: plutil -lint failed: %w\n%s", s.plistPath(), err, strings.TrimSpace(out))
	}

	info, err := os.Stat(s.executable)
	if err != nil {
		return fmt.Errorf("validate service plist failed for %s: executable %s is not accessible: %w", s.plistPath(), s.executable, err)
	}
	if info.IsDir() {
		return fmt.Errorf("validate service plist failed for %s: executable %s is a directory", s.plistPath(), s.executable)
	}
	if info.Mode()&0o111 == 0 {
		return fmt.Errorf("validate service plist failed for %s: executable %s is not executable", s.plistPath(), s.executable)
	}

	logInfo, err := os.Stat(s.logDir())
	if err != nil {
		return fmt.Errorf("validate service plist failed for %s: log directory %s is not accessible: %w", s.plistPath(), s.logDir(), err)
	}
	if !logInfo.IsDir() {
		return fmt.Errorf("validate service plist failed for %s: log path %s is not a directory", s.plistPath(), s.logDir())
	}
	return nil
}

func (s *darwinLaunchAgentService) diagnosticSummary() string {
	plutilSummary := "not run"
	if out, err := s.runCommand("plutil", "-lint", s.plistPath()); err != nil {
		plutilSummary = strings.TrimSpace(fmt.Sprintf("%v\n%s", err, strings.TrimSpace(out)))
	} else {
		plutilSummary = strings.TrimSpace(out)
	}
	if plutilSummary == "" {
		plutilSummary = "no output"
	}

	return fmt.Sprintf("macOS 服务诊断：\n  domain: %s\n  target: %s\n  plist: %s\n  executable: %s\n  stdout log: %s\n  stderr log: %s\n  plutil -lint: %s",
		s.domain(),
		s.serviceTarget(),
		s.plistPath(),
		s.executable,
		filepath.Join(s.logDir(), "service.out.log"),
		filepath.Join(s.logDir(), "service.err.log"),
		plutilSummary,
	)
}

func runCommand(name string, args ...string) (string, error) {
	cmd := exec.Command(name, args...)
	out, err := cmd.CombinedOutput()
	if err != nil {
		return string(out), fmt.Errorf("%s %s failed: %w\n%s", name, strings.Join(args, " "), err, strings.TrimSpace(string(out)))
	}
	return string(out), nil
}

var launchAgentTemplate = template.Must(template.New("launch-agent").Parse(`<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0">
<dict>
	<key>Disabled</key>
	<false/>
	<key>EnvironmentVariables</key>
	<dict>
		<key>HOME</key>
		<string>{{.HomeDir | html}}</string>
		<key>USER</key>
		<string>{{.UserName | html}}</string>
		<key>PATH</key>
		<string>{{.Path | html}}</string>
	</dict>
	<key>KeepAlive</key>
	<true/>
	<key>Label</key>
	<string>{{.Label | html}}</string>
	<key>ProgramArguments</key>
	<array>
		<string>{{.Executable | html}}</string>
{{- range .Arguments}}
		<string>{{. | html}}</string>
{{- end}}
	</array>
	<key>RunAtLoad</key>
	<true/>
	<key>StandardErrorPath</key>
	<string>{{.StandardErrorPath | html}}</string>
	<key>StandardOutPath</key>
	<string>{{.StandardOutPath | html}}</string>
	<key>WorkingDirectory</key>
	<string>{{.WorkingDirectory | html}}</string>
</dict>
</plist>
`))
