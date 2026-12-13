package chat

import (
	"path/filepath"
	"testing"
	"unsafe"

	"slimebot/internal/tools"

	"golang.org/x/sys/windows"
)

func TestSecretFilesInheritOwnerOnlyWindowsACL(t *testing.T) {
	t.Setenv("SLIMEBOT_HOME", t.TempDir())
	var store secretFileStore
	t.Cleanup(func() { _ = store.cleanup() })
	files, err := store.save(tools.SecretRequest{}, tools.SecretPayload{tools.SecretValueField: []byte("test-only")})
	if err != nil {
		t.Fatal(err)
	}
	user, err := windows.GetCurrentProcessToken().GetTokenUser()
	if err != nil {
		t.Fatal(err)
	}
	file := files[tools.SecretValueField]
	for _, path := range []string{filepath.Dir(file), file} {
		descriptor, err := windows.GetNamedSecurityInfo(path, windows.SE_FILE_OBJECT, windows.DACL_SECURITY_INFORMATION)
		if err != nil {
			t.Fatal(err)
		}
		acl, _, err := descriptor.DACL()
		if err != nil || acl == nil || acl.AceCount != 1 {
			t.Fatalf("expected a single private-access entry for %s: %v", path, err)
		}
		var entry *windows.ACCESS_ALLOWED_ACE
		if err := windows.GetAce(acl, 0, &entry); err != nil {
			t.Fatal(err)
		}
		sid := (*windows.SID)(unsafe.Pointer(&entry.SidStart))
		if entry.Header.AceType != windows.ACCESS_ALLOWED_ACE_TYPE || !sid.Equals(user.User.Sid) {
			t.Fatal("the file or directory is accessible to a different principal")
		}
	}
}
