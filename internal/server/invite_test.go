package server_test

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/alvarogonzalezalvarez/spec-driven-ai-architecture-lab/internal/server"
)

// stubInvites accepts one token and fails for another.
type stubInvites struct{}

func (stubInvites) Cookie(_ context.Context, token string) (*http.Cookie, error) {
	switch token {
	case "good":
		return &http.Cookie{Name: "__Host-invite", Value: "sealed", Path: "/",
			Secure: true, HttpOnly: true, SameSite: http.SameSiteLaxMode}, nil
	case "down":
		return nil, errors.New("database down")
	}
	return nil, nil
}

// page is what a GET returned.
type page struct {
	status int
	header http.Header
	body   string
}

// getPage does not follow redirects.
func getPage(t *testing.T, url string) page {
	t.Helper()
	client := &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, url, nil)
	if err != nil {
		t.Fatal(err)
	}
	res, err := client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = res.Body.Close() }()
	body, err := io.ReadAll(res.Body)
	if err != nil {
		t.Fatal(err)
	}
	return page{res.StatusCode, res.Header, string(body)}
}

func TestServer_02AC13_TheInvitePageDoesNotDependOnTheToken(t *testing.T) {
	ts := httptest.NewServer(server.NewHandler(server.Deps{
		Health: okService(), Static: spaFS(), Invites: stubInvites{},
	}))
	defer ts.Close()
	spa := getPage(t, ts.URL+"/").body

	for path, tc := range map[string]struct {
		status int
		cookie bool
	}{
		"/invite/good":       {http.StatusOK, true},
		"/invite/bad":        {http.StatusOK, false},
		"/invite/":           {http.StatusOK, false},
		"/invite/good/":      {http.StatusOK, false},
		"/invite/good/more":  {http.StatusOK, false},
		"/invite/index.html": {http.StatusOK, false},
		// Encoded: routed here, though the decoded path cleans to another one.
		"/invite/good%2F..%2F..%2Fassets": {http.StatusOK, false},
		"/%69nvite/good%2F..%2F..":        {http.StatusOK, false},
		"/invite/down":                    {http.StatusServiceUnavailable, false},
	} {
		res := getPage(t, ts.URL+path)
		if res.status != tc.status || res.body != spa {
			t.Errorf("%s: status %d, body %q; want %d and the SPA page", path, res.status, res.body, tc.status)
		}
		for header, want := range map[string]string{
			"Referrer-Policy":         "strict-origin",
			"Cache-Control":           "private, no-store",
			"Content-Security-Policy": csp,
			"Content-Type":            "text/html; charset=utf-8",
		} {
			if got := res.header.Get(header); got != want {
				t.Errorf("%s: %s = %q, want %q", path, header, got, want)
			}
		}
		if got := res.header.Get("Set-Cookie") != ""; got != tc.cookie {
			t.Errorf("%s: cookie set = %v, want %v", path, got, tc.cookie)
		}
	}
}

// ServeMux redirects a path that is not clean, with the token in Location.
func TestServer_02AC13_TheRedirectOfAnUncleanLinkCarriesTheHeaders(t *testing.T) {
	ts := httptest.NewServer(server.NewHandler(server.Deps{
		Health: okService(), Static: spaFS(), Invites: stubInvites{},
	}))
	defer ts.Close()

	for _, path := range []string{"/invite//good", "/invite/good//", "/invite/good/.", "//invite/good", "/invite//good%2F..%2F.."} {
		res := getPage(t, ts.URL+path)
		if res.status < 300 || res.status > 399 {
			t.Errorf("%s: status %d, want a redirect", path, res.status)
		}
		if got := res.header.Get("Referrer-Policy"); got != "strict-origin" {
			t.Errorf("%s: Referrer-Policy = %q", path, got)
		}
		if got := res.header.Get("Cache-Control"); got != "private, no-store" {
			t.Errorf("%s: Cache-Control = %q", path, got)
		}
		if res.header.Get("Set-Cookie") != "" {
			t.Errorf("%s: a cookie was set", path)
		}
	}
}
