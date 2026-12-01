//go:build !slimebot_cli

package web

import (
	"embed"
	"io/fs"
)

//go:embed all:dist
var distFS embed.FS

func DesktopAssets() (fs.FS, error) {
	return fs.Sub(distFS, "dist")
}
