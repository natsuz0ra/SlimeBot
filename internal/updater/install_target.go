package updater

import (
	"os"
	"path"
	"path/filepath"
	"strings"
)

type InstallKind string

const (
	InstallKindCLI     InstallKind = "cli"
	InstallKindDesktop InstallKind = "desktop"
)

type InstallTarget struct {
	Kind             InstallKind
	AppPath          string
	RelocateRequired bool
	Reason           string
}

func DetectInstallTarget(executablePath, goos string) InstallTarget {
	if resolved, err := filepath.EvalSymlinks(executablePath); err == nil {
		executablePath = resolved
	}
	switch goos {
	case "darwin":
		bundle, ok := strings.CutSuffix(path.Clean(filepath.ToSlash(executablePath)), "/Contents/Resources/bin/slimebot")
		if ok && strings.HasSuffix(bundle, ".app") {
			target := InstallTarget{Kind: InstallKindDesktop, AppPath: bundle}
			if strings.HasPrefix(bundle, "/Volumes/") || strings.Contains(bundle, "/AppTranslocation/") {
				target.RelocateRequired = true
				target.Reason = "Move SlimeBot.app to Applications and launch it there before updating."
			}
			return target
		}
	case "windows":
		bin := filepath.Dir(executablePath)
		resources := filepath.Dir(bin)
		root := filepath.Dir(resources)
		if strings.EqualFold(filepath.Base(executablePath), "slimebot.exe") &&
			strings.EqualFold(filepath.Base(bin), "bin") && strings.EqualFold(filepath.Base(resources), "resources") {
			if info, err := os.Stat(filepath.Join(root, "SlimeBot.exe")); err == nil && info.Mode().IsRegular() {
				return InstallTarget{Kind: InstallKindDesktop, AppPath: root}
			}
		}
	}
	return InstallTarget{Kind: InstallKindCLI}
}
