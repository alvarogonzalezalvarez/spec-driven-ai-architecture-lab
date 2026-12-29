package server

import (
	"context"
	"io/fs"
	"net/http"
	"net/url"
	"path"
	"slices"
	"strings"
)

// invitePattern covers everything under /invite/, so that a link with something
// appended to it gets the invite page too.
const invitePattern = "GET /invite/{token...}"

// inviteHeaders sets the headers of the invite page on the responses that
// ServeMux writes itself for a path under /invite/: it answers "/invite//x" and
// "/invite/x/." with a redirect whose Location carries the token, before any
// handler runs.
func inviteHeaders(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if slices.ContainsFunc(cleanedPaths(r.URL), underInvite) {
			setInviteHeaders(w.Header())
		}
		next.ServeHTTP(w, r)
	})
}

func underInvite(clean string) bool {
	return clean == "/invite" || strings.HasPrefix(clean, "/invite/")
}

// cleanedPaths are the ways a request's path can name a route once ServeMux has
// cleaned it: as sent, where "%2F" does not split a segment; decoded, where
// "%69nvite" is "invite"; and cleaned as sent and then decoded, which is what
// the target of its redirect reads as.
func cleanedPaths(u *url.URL) []string {
	sent := path.Clean(u.EscapedPath())
	out := []string{sent, path.Clean(u.Path)}
	if decoded, err := url.PathUnescape(sent); err == nil {
		// Cleaned again: a segment can decode to "..".
		out = append(out, decoded, path.Clean(decoded))
	}
	return out
}

// setInviteHeaders: the URL carries the token, so Referer must never repeat it.
func setInviteHeaders(h http.Header) {
	h.Set("Referrer-Policy", "strict-origin")
	h.Set("Cache-Control", "private, no-store")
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
		// Whatever reaches this handler, however its path was written.
		setInviteHeaders(w.Header())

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
