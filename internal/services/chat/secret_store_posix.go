//go:build !windows

package chat

import "os"

func makePrivateSecretDir(base string) (string, error) {
	return os.MkdirTemp(base, secretDirPrefix)
}
