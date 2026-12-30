// Package server wires the HTTP surface: the Connect routes and the SPA mount.
package server

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"net"
	"net/http"
	"net/netip"
	"path"
	"strings"
	"time"

	"connectrpc.com/connect"

	"github.com/alvarogonzalezalvarez/spec-driven-ai-architecture-lab/internal/auth"
	"github.com/alvarogonzalezalvarez/spec-driven-ai-architecture-lab/internal/gen/proto/giftlist/auth/v1/authv1connect"
	"github.com/alvarogonzalezalvarez/spec-driven-ai-architecture-lab/internal/gen/proto/giftlist/family/v1/familyv1connect"
	"github.com/alvarogonzalezalvarez/spec-driven-ai-architecture-lab/internal/gen/proto/giftlist/health/v1/healthv1connect"
)

const (
	// ShutdownTimeout is how long in-flight requests get to finish after the
	// stop signal (spec 01, AC-10).
	ShutdownTimeout = 10 * time.Second

	readHeaderTimeout = 5 * time.Second
	maxHeaderBytes    = 64 << 10 // 64 KiB; the default is 1 MiB

	// maxRequestBytes bounds a Connect message, after decompression. Connect
	// reads it before the access interceptor runs, so this also bounds what an
	// anonymous caller can make the server hold.
	maxRequestBytes = 64 << 10 // 64 KiB

	// connectPrefix starts every Connect route: the Protobuf packages are
	// giftlist.* (spec 01, HTTP surface).
	connectPrefix = "/giftlist."
)

// Deps are the collaborators of the HTTP handler.
type Deps struct {
	Health healthv1connect.HealthServiceHandler
	// Auth is mounted when set.
	Auth authv1connect.AuthServiceHandler
	// Family is mounted when set.
	Family familyv1connect.FamilyServiceHandler
	// Sessions authenticates every method that is not PUBLIC; without it they
	// are all refused.
	Sessions auth.Authenticator
	// Invites is mounted at /invite/ when set.
	Invites Inviter
	// Google is mounted at the callback path when set.
	Google GoogleCallbacker
	// TrustedProxy holds the peers whose CF-Connecting-IP names the client;
	// the zero value trusts none.
	TrustedProxy netip.Prefix
	// Now is the clock that freshness is judged by; it defaults to time.Now.
	Now func() time.Time
	// Logger defaults to slog.Default().
	Logger *slog.Logger
	// Static is the SPA filesystem mounted at "/", served by spaHandler (files,
	// the index.html fallback for client-side routes, 404 for missing assets).
	// `mise run build` builds the SPA and passes the spa tag, so the binary
	// carries web/dist; a build without the tag passes an empty filesystem and
	// everything is a 404.
	Static fs.FS
}

// NewHandler returns the root handler: Connect routes under /giftlist.* and
// the SPA at "/".
func NewHandler(d Deps) http.Handler {
	logger := d.Logger
	if logger == nil {
		logger = slog.Default()
	}
	now := d.Now
	if now == nil {
		now = time.Now
	}
	// Every Connect handler gets the access interceptor and the size limit.
	options := connect.WithHandlerOptions(
		connect.WithInterceptors(auth.NewInterceptor(d.Sessions, logger, now)),
		connect.WithReadMaxBytes(maxRequestBytes),
	)

	mux := http.NewServeMux()
	route, h := healthv1connect.NewHealthServiceHandler(d.Health, options)
	mux.Handle(route, h)
	if d.Auth != nil {
		route, h = authv1connect.NewAuthServiceHandler(d.Auth, options)
		mux.Handle(route, h)
	}
	if d.Family != nil {
		route, h = familyv1connect.NewFamilyServiceHandler(d.Family, options)
		mux.Handle(route, h)
	}
	if d.Invites != nil {
		mux.Handle(invitePattern, inviteHandler(d.Static, d.Invites))
	}
	if d.Google != nil {
		mux.Handle(callbackPattern, callbackHandler(d.Google))
	}
	mux.Handle(spaPattern, spaHandler(d.Static))
	return securityHeaders(inviteHeaders(callbackHeaders(identifyClient(d.TrustedProxy,
		noStoreConnect(mux, guardCrossOrigin(mux))))))
}

// spaPattern is the catch-all route that serves the SPA.
const spaPattern = "/"

// noStoreConnect marks every response under /giftlist.* as uncacheable and
// varying by cookie (ADR-004, HTTP caching). The headers are set before the
// handler runs, so Connect's own error responses carry them too.
//
// The prefix is matched against the cleaned path, because ServeMux cleans
// "//giftlist.x", "/./giftlist.x" and "/a/../giftlist.x" and answers with a
// redirect: that redirect must carry the headers too.
//
// A /giftlist.* path with no Connect route is a 404 written here: it must not
// fall through to the SPA file server, and http.Error (used by the file
// server) strips Cache-Control from its responses.
//
// mux resolves the route; next, which wraps mux, serves the request.
func noStoreConnect(mux *http.ServeMux, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !strings.HasPrefix(path.Clean(r.URL.Path), connectPrefix) {
			next.ServeHTTP(w, r)
			return
		}
		w.Header().Set("Cache-Control", "private, no-store")
		w.Header().Add("Vary", "Cookie")

		if _, pattern := mux.Handler(r); pattern == spaPattern {
			w.Header().Set("Content-Type", "text/plain; charset=utf-8")
			w.WriteHeader(http.StatusNotFound)
			_, _ = io.WriteString(w, "404 page not found\n")
			return
		}
		next.ServeHTTP(w, r)
	})
}

// Serve serves h on ln until ctx is cancelled, then stops accepting
// connections and drains in-flight requests for up to ShutdownTimeout. It
// returns nil after a clean shutdown.
func Serve(ctx context.Context, ln net.Listener, h http.Handler, logger *slog.Logger) error {
	return ServeWithShutdownTimeout(ctx, ln, h, logger, ShutdownTimeout)
}

// ServeWithShutdownTimeout is Serve with an explicit drain time; tests use it
// to reach the timeout path without waiting for ShutdownTimeout.
func ServeWithShutdownTimeout(ctx context.Context, ln net.Listener, h http.Handler, logger *slog.Logger, timeout time.Duration) error {
	// No server-wide ReadTimeout or WriteTimeout on purpose: they would cut the
	// streams that realtime needs (ADR-004). Set deadlines per request with
	// http.NewResponseController instead. For the same reason Shutdown waits for
	// open streams until its deadline, so a streaming spec will need BaseContext
	// or RegisterOnShutdown to cancel them.
	srv := &http.Server{
		Handler:           h,
		ReadHeaderTimeout: readHeaderTimeout,
		MaxHeaderBytes:    maxHeaderBytes,
	}

	serveErr := make(chan error, 1)
	go func() { serveErr <- srv.Serve(ln) }()

	select {
	case err := <-serveErr:
		return fmt.Errorf("serve: %w", err) // Serve only returns early on failure
	case <-ctx.Done():
	}

	logger.Info("shutting down")
	shutdownCtx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	if err := srv.Shutdown(shutdownCtx); err != nil {
		// The drain gave up: drop what is left now instead of leaving the
		// connections to the process exit.
		_ = srv.Close()
		return fmt.Errorf("shutdown: %w", err)
	}
	if err := <-serveErr; !errors.Is(err, http.ErrServerClosed) {
		return fmt.Errorf("serve: %w", err)
	}
	return nil
}
