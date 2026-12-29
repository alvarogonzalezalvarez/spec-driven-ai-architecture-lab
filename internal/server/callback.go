package server

import (
	"context"
	"net/http"
	"net/url"
	"path"

	"github.com/alvarogonzalezalvarez/spec-driven-ai-architecture-lab/internal/auth"
)

// GoogleCallbacker finishes a Google flow: where to send the browser and the
// cookies to set.
type GoogleCallbacker interface {
	GoogleCallback(ctx context.Context, h http.Header, query url.Values) (string, []*http.Cookie)
}

const callbackPattern = "GET " + auth.GoogleCallbackPath

// callbackHandler answers 303 whatever happens (spec 02, "HTTP surface").
func callbackHandler(google GoogleCallbacker) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// ServeMux also sends HEAD here, which must not spend the code.
		if r.Method != http.MethodGet {
			w.Header().Set("Allow", http.MethodGet)
			w.WriteHeader(http.StatusMethodNotAllowed)
			return
		}
		location, cookies := google.GoogleCallback(r.Context(), r.Header, r.URL.Query())
		for _, c := range cookies {
			http.SetCookie(w, c)
		}
		// Set by hand: http.Redirect would rewrite the path.
		w.Header().Set("Location", location)
		w.WriteHeader(http.StatusSeeOther)
	})
}

// callbackHeaders marks the callback as uncacheable, the redirects that
// ServeMux writes for an uncleaned path included: their Location carries the
// code.
func callbackHeaders(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if path.Clean(r.URL.EscapedPath()) == auth.GoogleCallbackPath || path.Clean(r.URL.Path) == auth.GoogleCallbackPath {
			w.Header().Set("Cache-Control", "private, no-store")
		}
		next.ServeHTTP(w, r)
	})
}
