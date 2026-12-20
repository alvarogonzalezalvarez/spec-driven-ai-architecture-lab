//go:build spa

// Package web exposes the built SPA to the server.
//
// With the `spa` build tag, web/dist (the Vite output) is embedded in the
// binary. Slice B builds the SPA first and passes this tag.
package web

import (
	"embed"
	"io/fs"
)

//go:embed all:dist
var dist embed.FS

// Dist returns the embedded SPA, rooted at web/dist.
func Dist() fs.FS {
	sub, err := fs.Sub(dist, "dist")
	if err != nil {
		panic(err) // unreachable: "dist" is a literal that the embed directive guarantees
	}
	return sub
}
