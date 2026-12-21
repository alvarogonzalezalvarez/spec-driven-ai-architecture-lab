//go:build !spa

// Package web exposes the built SPA to the server.
//
// Without the `spa` build tag (`go test ./...`, the first lint pass) the SPA is
// not embedded, so Dist is an empty filesystem and nothing is served at "/".
// `mise run build` passes the tag, and the image build will (spec 01, Image;
// see embed_spa.go). A tracked placeholder inside web/dist is not used: Vite
// empties its output directory on every build (spec 01, section 3).
package web

import "io/fs"

type emptyFS struct{}

func (emptyFS) Open(name string) (fs.File, error) {
	return nil, &fs.PathError{Op: "open", Path: name, Err: fs.ErrNotExist}
}

// Dist returns an empty filesystem: every path is missing.
func Dist() fs.FS { return emptyFS{} }
