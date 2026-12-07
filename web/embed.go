// Package web holds the SPA. Its built output, web/dist, is embedded into
// the binary; `npm run build` writes it, and the committed .gitkeep keeps the
// embed compiling on a checkout where it has not run.
package web

import (
	"embed"
	"io/fs"
)

//go:embed all:dist
var dist embed.FS

// Dist is the built SPA, rooted at web/dist.
func Dist() fs.FS {
	sub, err := fs.Sub(dist, "dist")
	if err != nil {
		panic(err) // "dist" is a valid path, so fs.Sub cannot fail
	}
	return sub
}
