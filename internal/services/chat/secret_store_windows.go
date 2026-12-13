package chat

import (
	"path/filepath"
	"unsafe"

	"github.com/google/uuid"
	"golang.org/x/sys/windows"
)

func makePrivateSecretDir(base string) (string, error) {
	user, err := windows.GetCurrentProcessToken().GetTokenUser()
	if err != nil {
		return "", err
	}
	// A protected DACL grants the process user access, inherited by files.
	descriptor, err := windows.SecurityDescriptorFromString("D:P(A;OICI;FA;;;" + user.User.Sid.String() + ")")
	if err != nil {
		return "", err
	}
	dir := filepath.Join(base, secretDirPrefix+uuid.NewString())
	path, err := windows.UTF16PtrFromString(dir)
	if err != nil {
		return "", err
	}
	attrs := windows.SecurityAttributes{
		Length: uint32(unsafe.Sizeof(windows.SecurityAttributes{})), SecurityDescriptor: descriptor,
	}
	if err := windows.CreateDirectory(path, &attrs); err != nil {
		return "", err
	}
	return dir, nil
}
