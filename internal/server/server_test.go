package server_test

import (
	"context"
	"io"
	"io/fs"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"testing/fstest"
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
	// Same-origin, or the request guard would answer 403 before the behaviour
	// under test (spec 02, AC-07).
	req.Header.Set("Origin", req.URL.Scheme+"://"+req.URL.Host)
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
	for _, name := range []string{"redirect from //", "redirect from /./", "redirect from /x/..", "redirect from // (GET)"} {
		if got := cases[name].StatusCode; got != http.StatusTemporaryRedirect {
			t.Errorf("%s: status %d, want 307", name, got)
		}
	}
	if got := cases["wrong media type"].StatusCode; got != http.StatusUnsupportedMediaType {
		t.Errorf("wrong media type: status %d, want 415", got)
	}
}

const (
	indexHTML = "<!doctype html><title>spa-index</title>"
	appJS     = "console.log('app')"

	faviconICO = "ico"
)

// spaFS is a minimal built SPA: an index.html and one file under assets/.
func spaFS() fstest.MapFS {
	return fstest.MapFS{
		"index.html":      {Data: []byte(indexHTML)},
		"favicon.ico":     {Data: []byte(faviconICO)},
		"assets/app.js":   {Data: []byte(appJS)},
		"docs/readme.txt": {Data: []byte("docs")},
	}
}

func newSPAHandler(static fs.FS) http.Handler {
	return server.NewHandler(server.Deps{Health: okService(), Static: static})
}

// get returns the status and the body of a GET request.
func get(t *testing.T, url string) (int, string) {
	t.Helper()
	req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, url, nil)
	if err != nil {
		t.Fatal(err)
	}
	res, err := noRedirect.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = res.Body.Close() }()
	body, err := io.ReadAll(res.Body)
	if err != nil {
		t.Fatal(err)
	}
	return res.StatusCode, string(body)
}

func TestServer_AC15_RootAndClientRoutesServeIndex(t *testing.T) {
	ts := httptest.NewServer(newSPAHandler(spaFS()))
	defer ts.Close()

	for _, path := range []string{"/", "/wishlists/42", "/some/deep/client/route"} {
		t.Run(path, func(t *testing.T) {
			status, body := get(t, ts.URL+path)
			if status != http.StatusOK || body != indexHTML {
				t.Errorf("GET %s = %d %q, want 200 with index.html", path, status, body)
			}
		})
	}
}

func TestServer_AC15_AssetsAreServedAndMissingAssetsAre404(t *testing.T) {
	ts := httptest.NewServer(newSPAHandler(spaFS()))
	defer ts.Close()

	if status, body := get(t, ts.URL+"/assets/app.js"); status != http.StatusOK || body != appJS {
		t.Errorf("GET /assets/app.js = %d %q, want 200 with the file", status, body)
	}
	// A missing asset must never fall back to index.html (a stale bundle would
	// otherwise get HTML where it expects JavaScript). The bare directory is
	// not a file either: no listing and no index.html.
	for _, path := range []string{"/assets/missing.js", "/assets/nested/missing.js", "/assets/", "/assets"} {
		t.Run(path, func(t *testing.T) {
			status, body := get(t, ts.URL+path)
			if status != http.StatusNotFound || strings.Contains(body, "spa-index") || strings.Contains(body, "app.js") {
				t.Errorf("GET %s = %d %q, want 404 with no index.html and no listing", path, status, body)
			}
		})
	}
}

func TestServer_AC15_UnknownConnectPathIsNotTheSPA(t *testing.T) {
	ts := httptest.NewServer(newSPAHandler(spaFS()))
	defer ts.Close()

	res := do(t, http.MethodGet, ts.URL+"/giftlist.unknown.v1.Thing/Do", "", "")
	if res.StatusCode != http.StatusNotFound {
		t.Errorf("status = %d, want 404, not the SPA fallback", res.StatusCode)
	}
	if got := res.Header.Get("Cache-Control"); got != "private, no-store" {
		t.Errorf("Cache-Control = %q, want %q (AC-09 still holds)", got, "private, no-store")
	}
	if got := res.Header.Values("Vary"); !contains(got, "Cookie") {
		t.Errorf("Vary = %v, want it to include Cookie (AC-09 still holds)", got)
	}
	if _, body := get(t, ts.URL+"/giftlist.unknown.v1.Thing/Do"); strings.Contains(body, "spa-index") {
		t.Errorf("body = %q, want no index.html", body)
	}
}

func TestServer_AC15_EmptyFilesystemServesNothing(t *testing.T) {
	// No index.html: the same state as the !spa stub, but independent of build
	// tags, so the test also passes with -tags spa (spec 01, test plan).
	ts := httptest.NewServer(newSPAHandler(fstest.MapFS{}))
	defer ts.Close()

	for _, path := range []string{"/", "/some/route", "/assets/app.js"} {
		if status, _ := get(t, ts.URL+path); status != http.StatusNotFound {
			t.Errorf("GET %s = %d, want 404 when there is no index.html", path, status)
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

func TestServer_AC15_OtherFilesAndDirectories(t *testing.T) {
	ts := httptest.NewServer(newSPAHandler(spaFS()))
	defer ts.Close()

	// A file outside /assets that exists is served as is, not replaced by index.html.
	if status, body := get(t, ts.URL+"/favicon.ico"); status != http.StatusOK || body != faviconICO {
		t.Errorf("GET /favicon.ico = %d %q, want 200 with the file", status, body)
	}
	// A directory outside /assets is a client-side route, not a listing.
	for _, path := range []string{"/docs", "/docs/", "/docs/missing.txt"} {
		if status, body := get(t, ts.URL+path); status != http.StatusOK || body != indexHTML {
			t.Errorf("GET %s = %d %q, want 200 with index.html", path, status, body)
		}
	}
}

func TestServer_AC15_IndexHTMLRedirectsToTheRoot(t *testing.T) {
	// Observed behaviour of net/http, pinned here: a request for /index.html
	// is redirected to the directory, never served twice under two URLs.
	ts := httptest.NewServer(newSPAHandler(spaFS()))
	defer ts.Close()

	res := do(t, http.MethodGet, ts.URL+"/index.html", "", "")
	if res.StatusCode != http.StatusMovedPermanently || res.Header.Get("Location") != "./" {
		t.Errorf("GET /index.html = %d Location %q, want 301 to ./", res.StatusCode, res.Header.Get("Location"))
	}
}
