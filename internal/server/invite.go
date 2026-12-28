package server

import (
	"context"
	"io/fs"
	"net/http"
	"path"
	"strings"
)

// invitePattern covers everything under /invite/, so that a link with something
// appended to it gets the invite page too.
const invitePattern = "GET /invite/{token...}"

// inviteHeaders sets the headers of the invite page on every response for a
// path under /invite/. The path is matched once cleaned: ServeMux answers
// "/invite//x" and "/invite/x/." with a redirect whose Location carries the
// token, before any handler runs.
func inviteHeaders(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		clean := path.Clean(r.URL.Path)
		if clean == "/invite" || strings.HasPrefix(clean, "/invite/") {
			// The URL carries the token: Referer must never repeat it.
			w.Header().Set("Referrer-Policy", "strict-origin")
			w.Header().Set("Cache-Control", "private, no-store")
		}
		next.ServeHTTP(w, r)
	})
}

// Inviter turns an invitation token into the cookie that remembers it: nil for
// a token that is not that of a pending invitation.
type Inviter interface {
	Cookie(ctx context.Context, token string) (*http.Cookie, error)
}

// inviteHandler serves the SPA's index.html for an invitation link (spec 02,
// "HTTP surface"). Status and body do not depend on the token; only a valid one
// gets the cookie. It is written by hand: http.ServeFileFS redirects a path
// that ends in /index.html.
func inviteHandler(static fs.FS, invites Inviter) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		page, err := fs.ReadFile(static, indexFile)
		if err != nil {
			w.Header().Set("Content-Type", "text/plain; charset=utf-8")
			w.WriteHeader(http.StatusNotFound)
			_, _ = w.Write([]byte("404 page not found\n"))
			return
		}
		status := http.StatusOK
		switch cookie, err := invites.Cookie(r.Context(), r.PathValue("token")); {
		case err != nil:
			status = http.StatusServiceUnavailable
		case cookie != nil:
			http.SetCookie(w, cookie)
		}
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.WriteHeader(status)
		_, _ = w.Write(page)
	})
}
