package server

import (
	"io/fs"
	"net/http"
	"path"
	"strings"
)

const (
	indexFile    = "index.html"
	assetsPrefix = "/assets"
)

// spaHandler serves the built SPA from static (spec 01, AC-15):
//   - a regular file that exists is served as is;
//   - under /assets, anything else is a 404: a stale bundle that asks for a
//     missing chunk must not get index.html where it expects JavaScript, and
//     the directory itself is neither listed nor redirected;
//   - any other path is a client-side route and gets index.html;
//   - without an index.html (the !spa stub) everything is a 404.
func spaHandler(static fs.FS) http.Handler {
	files := http.FileServerFS(static)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		clean := path.Clean("/" + r.URL.Path)
		name := strings.TrimPrefix(clean, "/")

		if name != "" {
			if info, err := fs.Stat(static, name); err == nil && !info.IsDir() {
				files.ServeHTTP(w, r)
				return
			}
		}
		if clean == assetsPrefix || strings.HasPrefix(clean, assetsPrefix+"/") {
			http.NotFound(w, r)
			return
		}
		if info, err := fs.Stat(static, indexFile); err != nil || info.IsDir() {
			http.NotFound(w, r)
			return
		}
		http.ServeFileFS(w, r, static, indexFile)
	})
}
