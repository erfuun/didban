// Package web embeds the built UI. The dist directory is filled by the web
// build; only its .gitkeep is tracked, so a Go build before the UI exists
// embeds no index.html and the hub answers "UI not built".
package web

import (
	"embed"
	"io/fs"
)

//go:embed all:dist
var dist embed.FS

// Dist returns the built UI rooted at dist.
func Dist() fs.FS {
	sub, err := fs.Sub(dist, "dist")
	if err != nil {
		panic(err) // "dist" is a constant valid path, so this cannot happen
	}
	return sub
}
