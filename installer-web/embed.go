//go:build webui

// Package installerweb holds the web client of the installer, built into
// dist by `npm run build`.
package installerweb

import (
	"embed"
	"io/fs"
)

//go:embed all:dist
var dist embed.FS

// Files returns the files of the web client.
func Files() fs.FS {
	files, err := fs.Sub(dist, "dist")
	if err != nil {
		panic(err)
	}
	return files
}
