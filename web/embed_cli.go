//go:build slimebot_cli

package web

import (
	"errors"
	"io/fs"
)

func DesktopAssets() (fs.FS, error) {
	return nil, errors.New("install SlimeBot Desktop to run the desktop host")
}
