package agent

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestOwnerExcludesConcurrentRecoveryAndReleasesLock(t *testing.T) {
	path := filepath.Join(t.TempDir(), "runtime.lock")
	owner, err := AcquireOwner(path)
	if err != nil {
		t.Fatal(err)
	}
	if other, err := AcquireOwner(path); err == nil {
		other.Close()
		t.Fatal("second owner acquired the database")
	}
	if err := owner.Close(); err != nil {
		t.Fatal(err)
	}
	next, err := AcquireOwner(path)
	if err != nil {
		t.Fatal(err)
	}
	defer next.Close()
}

func TestOwnerConflictReportsModePIDAndAction(t *testing.T) {
	path := filepath.Join(t.TempDir(), "data.db.runtime.lock")
	for _, tc := range []struct{ mode, label, hint string }{
		{"daemon", "SlimeBot daemon", "slimebot service stop"},
		{"desktop", "SlimeBot Desktop", "Quit SlimeBot Desktop"},
		{"cli", "SlimeBot CLI or ACP", "Exit the other session"},
	} {
		t.Run(tc.mode, func(t *testing.T) {
			owner, err := AcquireOwnerWithInfo(path, tc.mode)
			if err != nil {
				t.Fatal(err)
			}
			defer owner.Close()
			raw, err := os.ReadFile(path + ".owner")
			if err != nil {
				t.Fatal(err)
			}
			var info ownerInfo
			if err := json.Unmarshal(raw, &info); err != nil || info.PID != os.Getpid() || info.Mode != tc.mode || info.StartedAt.IsZero() {
				t.Fatalf("owner metadata = %+v, error = %v", info, err)
			}
			if other, err := AcquireOwner(path); err == nil {
				_ = other.Close()
				t.Fatal("second owner acquired the database")
			} else if !strings.Contains(err.Error(), fmt.Sprintf("%s (PID %d)", tc.label, info.PID)) || !strings.Contains(err.Error(), tc.hint) {
				t.Fatalf("conflict = %v", err)
			}
		})
	}
}
