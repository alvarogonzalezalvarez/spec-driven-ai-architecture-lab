package server_test

import (
	"context"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"connectrpc.com/connect"

	healthv1 "github.com/alvarogonzalezalvarez/spec-driven-ai-architecture-lab/internal/gen/proto/giftlist/health/v1"
	"github.com/alvarogonzalezalvarez/spec-driven-ai-architecture-lab/internal/gen/proto/giftlist/health/v1/healthv1connect"
	"github.com/alvarogonzalezalvarez/spec-driven-ai-architecture-lab/internal/health"
	"github.com/alvarogonzalezalvarez/spec-driven-ai-architecture-lab/internal/server"
	"github.com/alvarogonzalezalvarez/spec-driven-ai-architecture-lab/web"
)

var quiet = slog.New(slog.NewTextHandler(io.Discard, nil))

func okService() *health.Service {
	return health.NewService(health.PingerFunc(func(context.Context) error { return nil }), quiet)
}

func newHandler(h healthv1connect.HealthServiceHandler) http.Handler {
	return server.NewHandler(server.Deps{Health: h, Static: web.Dist()})
}

// noRedirect reports a redirect as the response instead of following it, so the
// tests see the headers of the redirect itself.
var noRedirect = &http.Client{
	CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
}

// reply is what the tests inspect of a response; the body is already closed.
type reply struct {
	StatusCode int
	Header     http.Header
}

func do(t *testing.T, method, url, contentType, body string) reply {
	t.Helper()
	req, err := http.NewRequestWithContext(t.Context(), method, url, strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	if contentType != "" {
		req.Header.Set("Content-Type", contentType)
	}
	res, err := noRedirect.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = res.Body.Close() }()
	return reply{StatusCode: res.StatusCode, Header: res.Header}
}

func TestServer_AC05_CheckOverConnectJSON(t *testing.T) {
	ts := httptest.NewServer(newHandler(okService()))
	defer ts.Close()

	client := healthv1connect.NewHealthServiceClient(ts.Client(), ts.URL, connect.WithProtoJSON())
	res, err := client.Check(t.Context(), connect.NewRequest(&healthv1.CheckRequest{}))
	if err != nil {
		t.Fatal(err)
	}
	if res.Msg.GetStatus() != healthv1.ServingStatus_SERVING_STATUS_SERVING ||
		res.Msg.GetDatabase() != healthv1.ServingStatus_SERVING_STATUS_SERVING {
		t.Fatalf("got %v, want SERVING for status and database", res.Msg)
	}
}

func TestServer_AC09_ConnectResponsesAreNotCacheable(t *testing.T) {
	ts := httptest.NewServer(newHandler(okService()))
	defer ts.Close()
	const check = "/giftlist.health.v1.HealthService/Check"

	cases := map[string]reply{
		"success":           do(t, http.MethodPost, ts.URL+check, "application/json", "{}"),
		"wrong method":      do(t, http.MethodGet, ts.URL+check, "", ""),
		"wrong media type":  do(t, http.MethodPost, ts.URL+check, "text/plain", "{}"),
		"unknown procedure": do(t, http.MethodPost, ts.URL+"/giftlist.health.v1.HealthService/Nope", "application/json", "{}"),
		"unknown service":   do(t, http.MethodPost, ts.URL+"/giftlist.other.v1.Thing/Do", "application/json", "{}"),
		"HEAD":              do(t, http.MethodHead, ts.URL+check, "", ""),
		"OPTIONS":           do(t, http.MethodOptions, ts.URL+check, "", ""),
		// ServeMux cleans these paths and answers with a redirect to the clean one
		// (observed on Go 1.27.5: a 307, for POST and for GET).
		"redirect from //":    do(t, http.MethodPost, ts.URL+"/"+check, "application/json", "{}"),
		"redirect from /./":   do(t, http.MethodPost, ts.URL+"/."+check, "application/json", "{}"),
		"redirect from /x/..": do(t, http.MethodPost, ts.URL+"/x/.."+check, "application/json", "{}"),
		// The GET case matters most for caches, even though it is a 307 here and not
		// a 301, which caches may keep by default.
		"redirect from // (GET)": do(t, http.MethodGet, ts.URL+"/"+check, "", ""),
	}
	for name, res := range cases {
		t.Run(name, func(t *testing.T) {
			t.Logf("%s: status %d, Location %q", name, res.StatusCode, res.Header.Get("Location"))
			if got := res.Header.Get("Cache-Control"); got != "private, no-store" {
				t.Errorf("Cache-Control = %q (status %d), want %q", got, res.StatusCode, "private, no-store")
			}
			if got := res.Header.Values("Vary"); !contains(got, "Cookie") {
				t.Errorf("Vary = %v (status %d), want it to include Cookie", got, res.StatusCode)
			}
		})
	}
	if cases["success"].StatusCode != http.StatusOK {
		t.Errorf("success status = %d, want 200", cases["success"].StatusCode)
	}
}

func TestServer_SPAIsEmptyInSliceA(t *testing.T) {
	ts := httptest.NewServer(newHandler(okService()))
	defer ts.Close()

	for _, path := range []string{"/", "/some/route", "/assets/app.js"} {
		if res := do(t, http.MethodGet, ts.URL+path, "", ""); res.StatusCode != http.StatusNotFound {
			t.Errorf("GET %s = %d, want 404 until the SPA exists (slice B)", path, res.StatusCode)
		}
	}
}

// slowHealth blocks inside Check until released, so a request is provably
// in flight when shutdown starts.
type slowHealth struct {
	healthv1connect.UnimplementedHealthServiceHandler
	started chan struct{}
	release chan struct{}
	once    sync.Once
}

func (s *slowHealth) Check(context.Context, *connect.Request[healthv1.CheckRequest]) (*connect.Response[healthv1.CheckResponse], error) {
	s.once.Do(func() { close(s.started) })
	<-s.release
	return connect.NewResponse(&healthv1.CheckResponse{
		Status:   healthv1.ServingStatus_SERVING_STATUS_SERVING,
		Database: healthv1.ServingStatus_SERVING_STATUS_SERVING,
	}), nil
}

func TestServer_AC10_ShutdownDrainsInFlightRequests(t *testing.T) {
	slow := &slowHealth{started: make(chan struct{}), release: make(chan struct{})}
	ln, err := (&net.ListenConfig{}).Listen(t.Context(), "tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}

	ctx, stop := context.WithCancel(context.Background()) // stands in for SIGTERM
	defer stop()
	served := make(chan error, 1)
	go func() { served <- server.Serve(ctx, ln, newHandler(slow), quiet) }()

	client := healthv1connect.NewHealthServiceClient(http.DefaultClient, "http://"+ln.Addr().String(), connect.WithProtoJSON())
	type result struct {
		res *connect.Response[healthv1.CheckResponse]
		err error
	}
	inFlight := make(chan result, 1)
	go func() {
		res, err := client.Check(context.Background(), connect.NewRequest(&healthv1.CheckRequest{}))
		inFlight <- result{res, err}
	}()

	<-slow.started // the request is now inside the handler
	begin := time.Now()
	stop()
	time.AfterFunc(200*time.Millisecond, func() { close(slow.release) }) // the handler finishes after shutdown began

	got := <-inFlight
	if got.err != nil {
		t.Fatalf("in-flight request failed during shutdown: %v", got.err)
	}
	if got.res.Msg.GetStatus() != healthv1.ServingStatus_SERVING_STATUS_SERVING {
		t.Fatalf("in-flight response = %v, want SERVING", got.res.Msg)
	}
	// AC-09 on the shutdown path: the response that completes after shutdown
	// began is as uncacheable as any other.
	if cc := got.res.Header().Get("Cache-Control"); cc != "private, no-store" {
		t.Errorf("in-flight response Cache-Control = %q, want %q", cc, "private, no-store")
	}
	if vary := got.res.Header().Values("Vary"); !strings.Contains(strings.Join(vary, ","), "Cookie") {
		t.Errorf("in-flight response Vary = %q, want it to include Cookie", vary)
	}
	if err := <-served; err != nil {
		t.Fatalf("Serve() = %v, want nil after a clean shutdown", err)
	}
	if elapsed := time.Since(begin); elapsed >= server.ShutdownTimeout {
		t.Fatalf("shutdown took %v, want less than %v", elapsed, server.ShutdownTimeout)
	}
}

func TestServer_AC10_ShutdownTimeoutClosesRemainingConnections(t *testing.T) {
	stuck := &slowHealth{started: make(chan struct{}), release: make(chan struct{})}
	t.Cleanup(func() { close(stuck.release) })
	ln, err := (&net.ListenConfig{}).Listen(t.Context(), "tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}

	ctx, stop := context.WithCancel(context.Background())
	defer stop()
	served := make(chan error, 1)
	go func() {
		served <- server.ServeWithShutdownTimeout(ctx, ln, newHandler(stuck), quiet, 200*time.Millisecond)
	}()

	client := healthv1connect.NewHealthServiceClient(http.DefaultClient, "http://"+ln.Addr().String(), connect.WithProtoJSON())
	inFlight := make(chan error, 1)
	go func() {
		_, err := client.Check(context.Background(), connect.NewRequest(&healthv1.CheckRequest{}))
		inFlight <- err
	}()

	<-stuck.started // the handler never returns on its own
	stop()

	select {
	case err := <-served:
		if err == nil || !strings.Contains(err.Error(), "shutdown") {
			t.Fatalf("Serve() = %v, want a shutdown error after the drain timeout", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("Serve() did not return after the drain timeout")
	}

	// Serve gave up on the drain: the connection must not stay open behind it.
	select {
	case err := <-inFlight:
		if err == nil {
			t.Fatal("the stuck request succeeded, want its connection to be closed")
		}
	case <-time.After(2 * time.Second):
		t.Fatal("the connection is still open after Serve returned: srv.Close() was not called")
	}
}

func contains(values []string, want string) bool {
	for _, v := range values {
		if strings.EqualFold(v, want) {
			return true
		}
	}
	return false
}
