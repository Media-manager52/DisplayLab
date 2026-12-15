// SPDX-License-Identifier: AGPL-3.0-only

// Package webui embeds the built web UI. The release build copies web/dist
// into dist/ before compiling; without it the server reports that the UI is
// not built while the API keeps working.
package webui

import (
	"embed"
	"io/fs"
)

//go:embed all:dist
var dist embed.FS

// FS returns the built web UI.
func FS() fs.FS {
	sub, err := fs.Sub(dist, "dist")
	if err != nil {
		panic(err) // the directory is embedded at compile time
	}
	return sub
}
