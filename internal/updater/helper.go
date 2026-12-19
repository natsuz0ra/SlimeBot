package updater

import (
	"archive/tar"
	"archive/zip"
	"compress/gzip"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	sbruntime "slimebot/internal/runtime"
)

type downloadProgress struct {
	DownloadedBytes int64
	TotalBytes      int64
	ProgressPercent int
}

const downloadCompleteDisplayDelay = 700 * time.Millisecond

func RunHelper(ctx context.Context, opts HelperOptions) error {
	statusPath := strings.TrimSpace(opts.StatusPath)
	if statusPath == "" {
		statusPath = DefaultStatusPath()
	}
	store := NewStatusStore(statusPath)
	current := strings.TrimSpace(opts.Current)
	target := strings.TrimSpace(opts.TargetVersion)
	service := NewService(ServiceOptions{
		CurrentVersion: current,
		Repo:           opts.Repo,
		StatusPath:     statusPath,
		GitHubToken:    opts.GitHubToken,
		ExecutablePath: opts.ExecutablePath,
	})
	install := service.install
	writeStatus := func(phase Phase, message string, errText string, progress ...downloadProgress) {
		var p downloadProgress
		if len(progress) > 0 {
			p = progress[0]
		}
		_ = store.Write(context.Background(), JobStatus{
			InstallKind:     install.Kind,
			InstallPath:     install.AppPath,
			Phase:           phase,
			Current:         current,
			Target:          target,
			Message:         message,
			Error:           errText,
			ManualHint:      ManualUpdateHint(target),
			DownloadedBytes: p.DownloadedBytes,
			TotalBytes:      p.TotalBytes,
			ProgressPercent: p.ProgressPercent,
			UpdatedAt:       time.Now().UTC(),
		})
	}
	fail := func(message string, err error) error {
		errText := ""
		if err != nil {
			errText = err.Error()
		}
		writeStatus(PhaseFailed, message, errText)
		if err == nil {
			return errors.New(message)
		}
		return err
	}

	if target == "" {
		return fail("Target version is required", nil)
	}
	if install.RelocateRequired {
		return fail(install.Reason, nil)
	}
	if install.Kind == InstallKindCLI {
		waitForParentExit(opts.ParentPID, 12*time.Second)
	}

	writeStatus(PhaseChecking, "Checking release assets", "")
	release, err := service.fetchReleaseByTag(ctx, target)
	if err != nil {
		return fail("Failed to check target release", err)
	}
	assetName := service.assetName(target)
	if strings.ContainsAny(assetName, "/\\") {
		return fail("Invalid release asset name", nil)
	}
	asset, ok := FindAsset(release, assetName)
	if !ok {
		return fail(fmt.Sprintf("Release asset %q was not found", assetName), nil)
	}

	tmpDir, err := os.MkdirTemp("", "slimebot-update-*")
	if err != nil {
		return fail("Failed to create temporary update directory", err)
	}
	defer os.RemoveAll(tmpDir)

	writeStatus(PhaseDownloading, "Downloading update package", "")
	archivePath := filepath.Join(tmpDir, asset.Name)
	lastWrite := time.Time{}
	lastProgress := downloadProgress{}
	// Desktop archives may take substantially longer than a release metadata request.
	downloadClient := *service.httpClient
	downloadClient.Timeout = 30 * time.Minute
	if err := downloadToFile(ctx, &downloadClient, asset.DownloadURL, archivePath, func(progress downloadProgress) {
		lastProgress = progress
		now := time.Now()
		if now.Sub(lastWrite) < 200*time.Millisecond && progress.ProgressPercent < 100 {
			return
		}
		lastWrite = now
		writeStatus(PhaseDownloading, "Downloading update package", "", progress)
	}); err != nil {
		return fail("Failed to download update package", err)
	}
	if lastProgress.ProgressPercent == 100 {
		writeStatus(PhaseDownloading, "Downloading update package", "", lastProgress)
		time.Sleep(downloadCompleteDisplayDelay)
	}

	writeStatus(PhaseInstalling, "Installing update package", "")
	stopped := false
	stopService := func() { stopped = runServiceAction("stop") == nil }
	var installErr error
	var reopenMacApp bool
	switch {
	case install.Kind == InstallKindDesktop && runtime.GOOS == "darwin":
		staged, err := extractMacApp(ctx, archivePath, tmpDir, target)
		if err != nil {
			return fail("Failed to prepare the macOS app", err)
		}
		reopenMacApp, installErr = installMacApp(ctx, staged, install.AppPath, stopService)
	case install.Kind == InstallKindDesktop && runtime.GOOS == "windows" && runtime.GOARCH == "amd64":
		stopService()
		installErr = installWindowsApp(ctx, archivePath, install.AppPath, opts.ParentPID)
	default:
		packageDir, err := extractArchive(archivePath, tmpDir)
		if err != nil {
			return fail("Failed to extract update package", err)
		}
		stopService()
		installErr = runInstallScript(ctx, packageDir)
	}
	var restartErr error
	if stopped || install.Kind == InstallKindCLI && installErr == nil {
		writeStatus(PhaseRestarting, "Restarting SlimeBot service", "")
		restartErr = runServiceAction("start")
	}
	var reopenErr error
	if reopenMacApp {
		writeStatus(PhaseRestarting, "Reopening SlimeBot", "")
		reopenErr = openMacApp(ctx, install.AppPath)
	}
	if installErr != nil {
		return fail("Failed to install update package", errors.Join(installErr, restartErr, reopenErr))
	}
	if reopenErr != nil {
		return fail("Update installed. Reopen SlimeBot manually.", errors.Join(reopenErr, restartErr))
	}
	if restartErr != nil {
		writeStatus(PhaseSucceeded, "Update installed. Restart SlimeBot manually if the service is not running.", "")
		return nil
	}
	writeStatus(PhaseSucceeded, "Update installed successfully", "")
	return nil
}

func waitForParentExit(pid int, timeout time.Duration) {
	if pid <= 0 {
		return
	}
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		if !sbruntime.IsPIDAlive(pid) {
			return
		}
		time.Sleep(200 * time.Millisecond)
	}
}

func copyHelperExecutable(path string) (string, error) {
	src, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer src.Close()
	dst, err := os.CreateTemp("", "slimebot-update-helper-*.exe")
	if err != nil {
		return "", err
	}
	_, err = io.Copy(dst, src)
	if err = errors.Join(err, dst.Close()); err != nil {
		_ = os.Remove(dst.Name())
		return "", err
	}
	return dst.Name(), nil
}

func downloadToFile(ctx context.Context, client *http.Client, url string, path string, onProgress func(downloadProgress)) error {
	if strings.TrimSpace(url) == "" {
		return fmt.Errorf("download url is empty")
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return err
	}
	resp, err := client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return fmt.Errorf("download failed: HTTP %d", resp.StatusCode)
	}
	out, err := os.Create(path)
	if err != nil {
		return err
	}
	defer out.Close()
	total := resp.ContentLength
	if total < 0 {
		total = 0
	}
	var downloaded int64
	buf := make([]byte, 32*1024)
	for {
		n, readErr := resp.Body.Read(buf)
		if n > 0 {
			written, writeErr := out.Write(buf[:n])
			downloaded += int64(written)
			if onProgress != nil {
				onProgress(buildDownloadProgress(downloaded, total))
			}
			if writeErr != nil {
				return writeErr
			}
			if written != n {
				return io.ErrShortWrite
			}
		}
		if readErr == io.EOF {
			break
		}
		if readErr != nil {
			return readErr
		}
	}
	if onProgress != nil {
		onProgress(buildDownloadProgress(downloaded, total))
	}
	return nil
}

func buildDownloadProgress(downloaded int64, total int64) downloadProgress {
	percent := 0
	if total > 0 {
		percent = int(downloaded * 100 / total)
		if percent > 100 {
			percent = 100
		}
	}
	return downloadProgress{DownloadedBytes: downloaded, TotalBytes: total, ProgressPercent: percent}
}

func extractArchive(archivePath, destDir string) (string, error) {
	if strings.HasSuffix(archivePath, ".zip") {
		return extractZip(archivePath, destDir)
	}
	if strings.HasSuffix(archivePath, ".tar.gz") {
		return extractTarGz(archivePath, destDir)
	}
	return "", fmt.Errorf("unsupported archive format: %s", archivePath)
}

func extractZip(archivePath, destDir string) (string, error) {
	reader, err := zip.OpenReader(archivePath)
	if err != nil {
		return "", err
	}
	defer reader.Close()
	var top string
	for _, file := range reader.File {
		target, err := safeJoin(destDir, file.Name)
		if err != nil {
			return "", err
		}
		top = topDir(top, file.Name)
		if file.FileInfo().IsDir() {
			if err := os.MkdirAll(target, file.Mode()); err != nil {
				return "", err
			}
			continue
		}
		if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
			return "", err
		}
		src, err := file.Open()
		if err != nil {
			return "", err
		}
		if err := writeExtractedFile(target, src, file.Mode()); err != nil {
			_ = src.Close()
			return "", err
		}
		_ = src.Close()
	}
	return filepath.Join(destDir, top), nil
}

func extractTarGz(archivePath, destDir string) (string, error) {
	file, err := os.Open(archivePath)
	if err != nil {
		return "", err
	}
	defer file.Close()
	gz, err := gzip.NewReader(file)
	if err != nil {
		return "", err
	}
	defer gz.Close()
	reader := tar.NewReader(gz)
	var top string
	for {
		header, err := reader.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			return "", err
		}
		target, err := safeJoin(destDir, header.Name)
		if err != nil {
			return "", err
		}
		top = topDir(top, header.Name)
		switch header.Typeflag {
		case tar.TypeDir:
			if err := os.MkdirAll(target, os.FileMode(header.Mode)); err != nil {
				return "", err
			}
		case tar.TypeReg:
			if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
				return "", err
			}
			if err := writeExtractedFile(target, reader, os.FileMode(header.Mode)); err != nil {
				return "", err
			}
		}
	}
	return filepath.Join(destDir, top), nil
}

func safeJoin(base, name string) (string, error) {
	target := filepath.Join(base, name)
	cleanBase, err := filepath.Abs(base)
	if err != nil {
		return "", err
	}
	cleanTarget, err := filepath.Abs(target)
	if err != nil {
		return "", err
	}
	if cleanTarget != cleanBase && !strings.HasPrefix(cleanTarget, cleanBase+string(os.PathSeparator)) {
		return "", fmt.Errorf("archive entry escapes destination: %s", name)
	}
	return cleanTarget, nil
}

func topDir(current, name string) string {
	clean := filepath.Clean(name)
	if clean == "." || strings.HasPrefix(clean, "..") {
		return current
	}
	part := strings.Split(clean, string(os.PathSeparator))[0]
	if strings.HasPrefix(part, "._") || part == "__MACOSX" {
		return current
	}
	if current == "" {
		return part
	}
	if current == part {
		return current
	}
	return current
}

func writeExtractedFile(target string, src io.Reader, mode os.FileMode) error {
	out, err := os.OpenFile(target, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, mode)
	if err != nil {
		return err
	}
	defer out.Close()
	_, err = io.Copy(out, src)
	return err
}

func runInstallScript(ctx context.Context, packageDir string) error {
	if runtime.GOOS == "windows" {
		script := filepath.Join(packageDir, "install.ps1")
		cmd := exec.CommandContext(ctx, "powershell.exe", "-NoProfile", "-ExecutionPolicy", "Bypass", "-File", script)
		sbruntime.HideConsoleWindow(cmd)
		cmd.Stdout = os.Stdout
		cmd.Stderr = os.Stderr
		return cmd.Run()
	}
	script := filepath.Join(packageDir, "install.sh")
	cmd := exec.CommandContext(ctx, "sh", script)
	cmd.Stdout = os.Stdout
	cmd.Stderr = os.Stderr
	return cmd.Run()
}

func runServiceAction(action string) error {
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	cmd := exec.Command(exe, "service", action)
	sbruntime.HideConsoleWindow(cmd)
	cmd.Stdout = io.Discard
	cmd.Stderr = io.Discard
	return cmd.Run()
}
