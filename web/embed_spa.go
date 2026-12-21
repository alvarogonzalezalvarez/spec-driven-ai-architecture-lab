//go:build spa

// Package web exposes the built SPA to the server.
//
// With the `spa` build tag, web/dist (the Vite output) is embedded in the
// binary. `mise run build` runs the Vite build first and passes this tag; the
// image build will too (spec 01, Image). web/dist is gitignored and must exist
// for any build, test or lint run that sets the tag (`mise run build:web`
// creates it); without the tag, embed_stub.go compiles instead.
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
