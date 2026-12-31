package configstore

import (
	"errors"
	"os"
	"path/filepath"
	"slimebot/internal/apperrors"
	"testing"
)

func TestStagedConfigEdit(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.json")
	writeConfig(t, path, `{"version":1}`)
	err := EditFile(t.Context(), path, func(temp string) error { return os.WriteFile(temp, []byte(`{"version":2}`), 0600) })
	if !errors.Is(err, apperrors.ErrInvalidInput) {
		t.Fatal(err)
	}
	raw, _ := os.ReadFile(path)
	if string(raw) != `{"version":1}` {
		t.Fatalf("original changed: %s", raw)
	}
	err = EditFile(t.Context(), path, func(temp string) error {
		writeConfig(t, path, `{"thinkingLevel":"high"}`)
		return os.WriteFile(temp, []byte(`{"thinkingLevel":"off"}`), 0600)
	})
	if !errors.Is(err, apperrors.ErrConflict) {
		t.Fatal(err)
	}
	raw, _ = os.ReadFile(path)
	if string(raw) != `{"thinkingLevel":"high"}` {
		t.Fatal(string(raw))
	}
	writeConfig(t, path, "broken")
	checkErr(t, EditFile(t.Context(), path, func(temp string) error { return os.WriteFile(temp, []byte(`{"version":1}`), 0600) }))
	raw, _ = os.ReadFile(path)
	checkErr(t, Validate(raw))
}
