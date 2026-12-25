package server_test

import (
	"bytes"
	"compress/gzip"
	"context"
	"errors"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"connectrpc.com/connect"

	"github.com/alvarogonzalezalvarez/spec-driven-ai-architecture-lab/internal/auth"
	authv1 "github.com/alvarogonzalezalvarez/spec-driven-ai-architecture-lab/internal/gen/proto/giftlist/auth/v1"
	"github.com/alvarogonzalezalvarez/spec-driven-ai-architecture-lab/internal/gen/proto/giftlist/auth/v1/authv1connect"
	"github.com/alvarogonzalezalvarez/spec-driven-ai-architecture-lab/internal/server"
)

const (
	signOut = authv1connect.AuthServiceSignOutProcedure
	check   = "/giftlist.health.v1.HealthService/Check"
	csp     = "default-src 'self'; object-src 'none'; base-uri 'none'; frame-ancestors 'none'; form-action 'self'"
)

// countingAuth records the calls that reach the handler.
type countingAuth struct {
	authv1connect.UnimplementedAuthServiceHandler
	signOuts int
}

func (c *countingAuth) SignOut(
	context.Context, *connect.Request[authv1.SignOutRequest],
) (*connect.Response[authv1.SignOutResponse], error) {
	c.signOuts++
	return connect.NewResponse(&authv1.SignOutResponse{}), nil
}

type stubSessions struct{ err error }

func (s stubSessions) Authenticate(context.Context, string) (auth.Viewer, error) {
	return auth.Viewer{Role: "member"}, s.err
}

// post sends a Connect JSON call with the given headers.
func post(t *testing.T, url string, headers map[string]string) reply {
	t.Helper()
	req, err := http.NewRequestWithContext(t.Context(), http.MethodPost, url, strings.NewReader("{}"))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Content-Type", "application/json")
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = res.Body.Close() }()
	return reply{StatusCode: res.StatusCode, Header: res.Header}
}

func wantHeaders(t *testing.T, name string, h http.Header) {
	t.Helper()
	if got := h.Get("Content-Security-Policy"); got != csp {
		t.Errorf("%s: CSP = %q", name, got)
	}
	if got := h.Get("Referrer-Policy"); got != "same-origin" {
		t.Errorf("%s: Referrer-Policy = %q", name, got)
	}
}

func wantConnectHeaders(t *testing.T, name string, h http.Header) {
	t.Helper()
	wantHeaders(t, name, h)
	if h.Get("Cache-Control") != "private, no-store" || !contains(h.Values("Vary"), "Cookie") {
		t.Errorf("%s: Cache-Control = %q, Vary = %v", name, h.Get("Cache-Control"), h.Values("Vary"))
	}
}

func TestServer_02AC07_CrossOriginAndHeaderlessMutationsAreRefused(t *testing.T) {
	handler := &countingAuth{}
	ts := httptest.NewServer(server.NewHandler(server.Deps{
		Health: okService(), Auth: handler, Sessions: stubSessions{}, Logger: quiet, Static: spaFS(),
	}))
	defer ts.Close()
	cookie := auth.SessionCookie + "=token"

	refused := map[string]map[string]string{
		"neither header":         {},
		"other Origin":           {"Origin": "https://evil.example"},
		"null Origin":            {"Origin": "null"},
		"cross-site":             {"Sec-Fetch-Site": "cross-site"},
		"same-site":              {"Sec-Fetch-Site": "same-site"},
		"cross-site, own Origin": {"Sec-Fetch-Site": "cross-site", "Origin": ts.URL},
	}
	for name, headers := range refused {
		headers["Cookie"] = cookie
		res := post(t, ts.URL+signOut, headers)
		if res.StatusCode != http.StatusForbidden {
			t.Errorf("%s: status %d, want 403", name, res.StatusCode)
		}
		wantConnectHeaders(t, name, res.Header)
	}
	if handler.signOuts != 0 {
		t.Errorf("%d refused requests reached the handler", handler.signOuts)
	}

	allowed := map[string]map[string]string{
		"own Origin":  {"Origin": ts.URL},
		"same-origin": {"Sec-Fetch-Site": "same-origin"},
	}
	for name, headers := range allowed {
		headers["Cookie"] = cookie
		res := post(t, ts.URL+signOut, headers)
		if res.StatusCode != http.StatusOK {
			t.Errorf("%s: status %d, want 200", name, res.StatusCode)
		}
		wantConnectHeaders(t, name, res.Header)
	}
	if handler.signOuts != len(allowed) {
		t.Errorf("handler calls = %d, want %d", handler.signOuts, len(allowed))
	}

	if res := post(t, ts.URL+check, nil); res.StatusCode != http.StatusOK {
		t.Errorf("Check without headers: status %d, want 200", res.StatusCode)
	}
	// The exemption is for header-less callers only, and for that path only.
	for name, res := range map[string]reply{
		"cross-origin Check": post(t, ts.URL+check, map[string]string{"Origin": "https://evil.example"}),
		"uncleaned Check":    post(t, ts.URL+"/"+check, nil),
	} {
		if res.StatusCode != http.StatusForbidden {
			t.Errorf("%s: status %d, want 403", name, res.StatusCode)
		}
	}
}

func TestServer_02AC08_ASessionMethodNeedsAValidSession(t *testing.T) {
	secret := errors.New("failed to connect to host=db.internal user=giftlist_app")
	for name, tc := range map[string]struct {
		sessions auth.Authenticator
		cookie   string
		status   int
	}{
		"no cookie":            {stubSessions{}, "", http.StatusUnauthorized},
		"no session":           {stubSessions{err: auth.ErrNoSession}, "s3cr3t-token", http.StatusUnauthorized},
		"unreachable database": {stubSessions{err: secret}, "s3cr3t-token", http.StatusServiceUnavailable},
		"no session store":     {nil, "s3cr3t-token", http.StatusServiceUnavailable},
	} {
		var logs bytes.Buffer
		handler := &countingAuth{}
		ts := httptest.NewServer(server.NewHandler(server.Deps{
			Health: okService(), Auth: handler, Sessions: tc.sessions,
			Logger: slog.New(slog.NewJSONHandler(&logs, nil)), Static: spaFS(),
		}))
		headers := map[string]string{"Origin": ts.URL}
		if tc.cookie != "" {
			headers["Cookie"] = auth.SessionCookie + "=" + tc.cookie
		}
		res := post(t, ts.URL+signOut, headers)
		ts.Close()

		if res.StatusCode != tc.status || handler.signOuts != 0 {
			t.Errorf("%s: status %d and %d handler calls, want %d and none", name, res.StatusCode, handler.signOuts, tc.status)
		}
		wantConnectHeaders(t, name, res.Header)
		for _, forbidden := range []string{"s3cr3t", "db.internal", "giftlist_app"} {
			if strings.Contains(logs.String(), forbidden) {
				t.Errorf("%s: log holds %q: %s", name, forbidden, logs.String())
			}
		}
	}
}

func TestServer_02AC11_HTMLCarriesTheSecurityHeaders(t *testing.T) {
	ts := httptest.NewServer(newSPAHandler(spaFS()))
	defer ts.Close()

	for _, path := range []string{"/", "/some/route", "/assets/missing.js"} {
		res := do(t, http.MethodGet, ts.URL+path, "", "")
		wantHeaders(t, path, res.Header)
	}
}

func TestServer_02AC11_UnknownConnectPathsCarryTheHeaders(t *testing.T) {
	ts := httptest.NewServer(newSPAHandler(spaFS()))
	defer ts.Close()

	res := post(t, ts.URL+"/giftlist.other.v1.Thing/Do", map[string]string{"Origin": ts.URL})
	if res.StatusCode != http.StatusNotFound {
		t.Errorf("status %d, want 404", res.StatusCode)
	}
	wantConnectHeaders(t, "unknown path", res.Header)
}

// An anonymous caller cannot make the server hold a large message, whether it
// arrives as it is or compressed.
func TestServer_02AC07_OversizedRequestsAreRefused(t *testing.T) {
	handler := &countingAuth{}
	ts := httptest.NewServer(server.NewHandler(server.Deps{
		Health: okService(), Auth: handler, Sessions: stubSessions{}, Logger: quiet, Static: spaFS(),
	}))
	defer ts.Close()

	large := `{"padding":"` + strings.Repeat("a", 100<<10) + `"}`
	var compressed bytes.Buffer
	zw := gzip.NewWriter(&compressed)
	_, _ = zw.Write([]byte(large))
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}

	for name, tc := range map[string]struct{ body, encoding string }{
		"plain":      {large, ""},
		"compressed": {compressed.String(), "gzip"},
	} {
		for _, procedure := range []string{signOut, check} {
			req, err := http.NewRequestWithContext(t.Context(), http.MethodPost, ts.URL+procedure, strings.NewReader(tc.body))
			if err != nil {
				t.Fatal(err)
			}
			req.Header.Set("Content-Type", "application/json")
			req.Header.Set("Origin", ts.URL)
			if tc.encoding != "" {
				req.Header.Set("Content-Encoding", tc.encoding)
			}
			res, err := http.DefaultClient.Do(req)
			if err != nil {
				t.Fatal(err)
			}
			_ = res.Body.Close()
			// Connect maps ResourceExhausted to 429.
			if res.StatusCode != http.StatusTooManyRequests {
				t.Errorf("%s %s: status %d, want 429", name, procedure, res.StatusCode)
			}
		}
	}
	if handler.signOuts != 0 {
		t.Errorf("%d oversized requests reached the handler", handler.signOuts)
	}
}

// deadlineSessions records how long the request guard lets a lookup take.
type deadlineSessions struct{ left time.Duration }

func (s *deadlineSessions) Authenticate(ctx context.Context, _ string) (auth.Viewer, error) {
	if deadline, ok := ctx.Deadline(); ok {
		s.left = time.Until(deadline)
	}
	return auth.Viewer{}, context.DeadlineExceeded
}

func TestServer_02AC02_ASessionLookupHasADeadline(t *testing.T) {
	sessions := &deadlineSessions{}
	ts := httptest.NewServer(server.NewHandler(server.Deps{
		Health: okService(), Auth: &countingAuth{}, Sessions: sessions, Logger: quiet, Static: spaFS(),
	}))
	defer ts.Close()

	res := post(t, ts.URL+signOut, map[string]string{"Origin": ts.URL, "Cookie": auth.SessionCookie + "=token"})

	if sessions.left <= 0 || sessions.left > 5*time.Second {
		t.Errorf("the lookup had %v left, want a deadline of at most 5 s", sessions.left)
	}
	if res.StatusCode != http.StatusServiceUnavailable {
		t.Errorf("status %d, want 503", res.StatusCode)
	}
}
