package servicecontrol

import (
	"bytes"
	"fmt"
	"os"
	"os/exec"
	"os/user"
	"path/filepath"
	"strings"
	"syscall"
	"text/template"

	kservice "github.com/kardianos/service"
	"golang.org/x/sys/windows"
)

// A logon task runs with the user's own access to their configuration and
// database. A Windows SCM service would require a separate logon credential.
type windowsService struct {
	name string
	sid  string
	cfg  *kservice.Config
}

func newServiceBackend(cfg *kservice.Config) (serviceBackend, error) {
	current, err := user.Current()
	if err != nil {
		return nil, err
	}
	return &windowsService{name: cfg.Name + "-" + current.Uid, sid: current.Uid, cfg: cfg}, nil
}

func (s *windowsService) Install() error {
	var xml bytes.Buffer
	args := make([]string, 0, len(s.cfg.Arguments))
	for _, arg := range s.cfg.Arguments {
		args = append(args, syscall.EscapeArg(arg))
	}
	data := struct {
		SID, Name, Description, Command, Arguments, Directory string
	}{
		SID: s.sid, Name: s.cfg.DisplayName, Description: s.cfg.Description, Command: s.cfg.Executable,
		Arguments: strings.Join(args, " "), Directory: s.cfg.WorkingDirectory,
	}
	if err := taskDefinition.Execute(&xml, data); err != nil {
		return err
	}
	file, err := os.CreateTemp("", "slimebot-task-*.xml")
	if err != nil {
		return err
	}
	defer os.Remove(file.Name())
	_, writeErr := xml.WriteTo(file)
	closeErr := file.Close()
	if writeErr != nil {
		return writeErr
	}
	if closeErr != nil {
		return closeErr
	}
	return s.task("/create", "/xml", file.Name())
}

func (s *windowsService) Start() error { return s.task("/run") }

func (s *windowsService) Stop() error { return s.task("/end") }

func (s *windowsService) Restart() error {
	status, err := s.Status()
	if err != nil {
		return err
	}
	if status == "running" || status == "queued" {
		if err := s.Stop(); err != nil {
			return err
		}
	}
	return s.Start()
}

func (s *windowsService) Uninstall() error {
	_ = s.Stop()
	return s.task("/delete", "/f")
}

func (s *windowsService) Status() (string, error) {
	// ScheduledTasks returns the invariant state name rather than the
	// localized labels shown by schtasks /query.
	script := fmt.Sprintf(`$task = Get-ScheduledTask -TaskPath '\' -TaskName '%s' -ErrorAction SilentlyContinue; if ($task) { $task.State.ToString() }`, s.name)
	out, err := runWindowsCommand(filepath.Join("WindowsPowerShell", "v1.0", "powershell.exe"), "-NoProfile", "-NonInteractive", "-Command", script)
	if err != nil {
		return "", err
	}
	switch status := strings.ToLower(strings.TrimSpace(out)); status {
	case "":
		return "", kservice.ErrNotInstalled
	case "ready":
		return "stopped", nil
	default:
		return status, nil
	}
}

func (s *windowsService) task(action string, options ...string) error {
	_, err := runWindowsCommand("schtasks.exe", append([]string{action, "/tn", s.name}, options...)...)
	return err
}

func runWindowsCommand(name string, args ...string) (string, error) {
	systemDir, err := windows.GetSystemDirectory()
	if err != nil {
		return "", err
	}
	cmd := exec.Command(filepath.Join(systemDir, name), args...)
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CreationFlags: windows.CREATE_NO_WINDOW}
	out, err := cmd.CombinedOutput()
	if err != nil {
		return "", fmt.Errorf("%s: %w: %s", name, err, strings.TrimSpace(string(out)))
	}
	return string(out), nil
}

var taskDefinition = template.Must(template.New("windows-service").Parse(`<?xml version="1.0" encoding="UTF-8"?>
<Task version="1.2" xmlns="http://schemas.microsoft.com/windows/2004/02/mit/task">
  <RegistrationInfo><Author>{{.Name | html}}</Author><Description>{{.Description | html}}</Description></RegistrationInfo>
  <Triggers><LogonTrigger><UserId>{{.SID | html}}</UserId></LogonTrigger></Triggers>
  <Principals><Principal id="SlimeBot"><UserId>{{.SID | html}}</UserId><LogonType>InteractiveToken</LogonType><RunLevel>LeastPrivilege</RunLevel></Principal></Principals>
  <Settings>
    <MultipleInstancesPolicy>IgnoreNew</MultipleInstancesPolicy>
    <DisallowStartIfOnBatteries>false</DisallowStartIfOnBatteries>
    <StopIfGoingOnBatteries>false</StopIfGoingOnBatteries>
    <ExecutionTimeLimit>PT0S</ExecutionTimeLimit>
  </Settings>
  <Actions Context="SlimeBot">
    <Exec><Command>{{.Command | html}}</Command><Arguments>{{.Arguments | html}}</Arguments><WorkingDirectory>{{.Directory | html}}</WorkingDirectory></Exec>
  </Actions>
</Task>
`))
