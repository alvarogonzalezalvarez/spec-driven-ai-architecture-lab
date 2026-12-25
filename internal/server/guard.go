package server

import (
	"io"
	"net/http"

	"github.com/alvarogonzalezalvarez/spec-driven-ai-architecture-lab/internal/gen/proto/giftlist/health/v1/healthv1connect"
)

const contentSecurityPolicy = "default-src 'self'; object-src 'none'; base-uri 'none'; " +
	"frame-ancestors 'none'; form-action 'self'"

// securityHeaders sets the headers of spec 02 ("HTTP surface") on every
// response. It is the outermost handler, so that refusals carry them too.
func securityHeaders(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Referrer-Policy", "same-origin")
		w.Header().Set("Content-Security-Policy", contentSecurityPolicy)
		next.ServeHTTP(w, r)
	})
}

// guardCrossOrigin refuses state-changing requests from other origins (spec 02,
// request guard). http.CrossOriginProtection lets through a request with
// neither Origin nor Sec-Fetch-Site; those are refused too, except
// HealthService.Check, which has no effects and which `app healthcheck` calls
// without them.
func guardCrossOrigin(next http.Handler) http.Handler {
	protection := http.NewCrossOriginProtection()
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.Method {
		case http.MethodGet, http.MethodHead, http.MethodOptions:
		default:
			headerless := r.Header.Get("Origin") == "" && r.Header.Get("Sec-Fetch-Site") == ""
			if headerless && r.URL.Path != healthv1connect.HealthServiceCheckProcedure ||
				protection.Check(r) != nil {
				forbidden(w)
				return
			}
		}
		next.ServeHTTP(w, r)
	})
}

// forbidden does not use http.Error, which can drop the cache headers already
// set.
func forbidden(w http.ResponseWriter) {
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	w.WriteHeader(http.StatusForbidden)
	_, _ = io.WriteString(w, "403 forbidden\n")
}
