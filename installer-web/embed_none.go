//go:build !webui

// Package installerweb holds the web client of the installer, built into
// dist by `npm run build`.
package installerweb

import "io/fs"

// Files returns nil: the web client is built in only with the webui build
// tag, after `npm run build`.
func Files() fs.FS {
	return nil
}
