package updater

import (
	"context"
	"encoding/xml"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

func extractMacApp(ctx context.Context, archive, tempDir, version string) (string, error) {
	extracted := filepath.Join(tempDir, "extracted")
	if err := exec.CommandContext(ctx, "/usr/bin/ditto", "-xk", archive, extracted).Run(); err != nil {
		return "", fmt.Errorf("extract app with ditto: %w", err)
	}
	app := filepath.Join(extracted, "SlimeBot.app")
	contents := filepath.Join(app, "Contents")
	plist := filepath.Join(contents, "Info.plist")
	for _, dir := range []string{app, contents} {
		if info, err := os.Lstat(dir); err != nil || !info.IsDir() {
			return "", fmt.Errorf("invalid app directory %q", dir)
		}
	}
	if info, err := os.Lstat(plist); err != nil || !info.Mode().IsRegular() {
		return "", errors.New("expected a regular Contents/Info.plist")
	}
	data, err := os.ReadFile(plist)
	if err != nil {
		return "", err
	}
	if err := verifyInfoPlist(data, version); err != nil {
		return "", err
	}
	return app, nil
}

func verifyInfoPlist(data []byte, version string) error {
	// Only read top-level key/value pairs. Nested dictionaries may contain
	// identifiers and version strings for other components.
	var plist struct {
		XMLName xml.Name `xml:"plist"`
		Dict    struct {
			Items []struct {
				XMLName xml.Name
				Value   string `xml:",chardata"`
			} `xml:",any"`
		} `xml:"dict"`
	}
	if err := xml.Unmarshal(data, &plist); err != nil {
		return fmt.Errorf("invalid Info.plist: %w", err)
	}
	want := map[string]string{
		"CFBundleIdentifier":         "com.natsuzora.slimebot.desktop",
		"CFBundleShortVersionString": strings.TrimPrefix(strings.TrimSpace(version), "v"),
	}
	seen := make(map[string]bool, len(want))
	items := plist.Dict.Items
	for i := 0; i < len(items); i += 2 {
		if items[i].XMLName.Local != "key" || i+1 >= len(items) {
			return errors.New("invalid Info.plist dictionary")
		}
		key, value := items[i].Value, items[i+1]
		if expected, ok := want[key]; ok {
			if seen[key] || value.XMLName.Local != "string" || value.Value != expected {
				return fmt.Errorf("unexpected Info.plist %s", key)
			}
			seen[key] = true
		}
	}
	if len(seen) != len(want) {
		return errors.New("Info.plist is missing the app identifier or version")
	}
	return nil
}

func installMacApp(ctx context.Context, staged, app string) error {
	// Keep both renames on the destination volume. Never recursively remove
	// the staging directory: it may contain the only backup after a failed rollback.
	dir, err := os.MkdirTemp(filepath.Dir(app), ".SlimeBot-update-*")
	if err != nil {
		return err
	}
	defer os.Remove(dir)
	incoming := filepath.Join(dir, "incoming.app")
	defer os.RemoveAll(incoming)
	backup := filepath.Join(dir, "previous.app")
	if err := exec.CommandContext(ctx, "/usr/bin/ditto", staged, incoming).Run(); err != nil {
		return fmt.Errorf("copy staged app: %w", err)
	}
	if err := swapMacApp(app, incoming, backup); err != nil {
		return err
	}
	_ = exec.CommandContext(ctx, "/usr/bin/xattr", "-dr", "com.apple.quarantine", app).Run()
	return os.RemoveAll(backup)
}

func swapMacApp(app, incoming, backup string) error {
	if err := os.Rename(app, backup); err != nil {
		return fmt.Errorf("back up app: %w", err)
	}
	if err := os.Rename(incoming, app); err != nil {
		if restoreErr := os.Rename(backup, app); restoreErr != nil {
			return fmt.Errorf("restore app manually from %q: %w", backup, errors.Join(err, restoreErr))
		}
		return fmt.Errorf("replace app (original restored): %w", err)
	}
	return nil
}
