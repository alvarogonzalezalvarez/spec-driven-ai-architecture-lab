package server_test

import (
	"context"
	"net/http"
	"net/http/httptest"
	"net/url"
	"testing"

	"github.com/alvarogonzalezalvarez/spec-driven-ai-architecture-lab/internal/server"
)

// stubGoogle records the callbacks that reach it.
type stubGoogle struct{ codes []string }

func (s *stubGoogle) GoogleCallback(_ context.Context, _ http.Header, q url.Values) (string, []*http.Cookie) {
	s.codes = append(s.codes, q.Get("code"))
	return "/a/../b?x=1", []*http.Cookie{{Name: "__Host-oidc", Path: "/", MaxAge: -1, Secure: true, HttpOnly: true, SameSite: http.SameSiteLaxMode}}
}

func TestServer_02AC35_TheCallbackRedirectsWithoutCaching(t *testing.T) {
	google := &stubGoogle{}
	ts := httptest.NewServer(server.NewHandler(server.Deps{Health: okService(), Static: spaFS(), Google: google}))
	defer ts.Close()

	res := getPage(t, ts.URL+"/auth/google/callback?code=abc&state=s")
	if res.status != http.StatusSeeOther || res.header.Get("Location") != "/a/../b?x=1" {
		t.Errorf("callback = %d to %q", res.status, res.header.Get("Location"))
	}
	if res.header.Get("Cache-Control") != "private, no-store" || res.header.Get("Referrer-Policy") != "same-origin" ||
		res.header.Get("Content-Security-Policy") != csp || res.header.Get("Set-Cookie") == "" {
		t.Errorf("headers = %v", res.header)
	}
	head := do(t, http.MethodHead, ts.URL+"/auth/google/callback?code=head", "", "")
	if head.StatusCode != http.StatusMethodNotAllowed || head.Header.Get("Cache-Control") != "private, no-store" {
		t.Errorf("HEAD = %d, %v", head.StatusCode, head.Header)
	}
	// ServeMux redirects to the clean path, with the code in Location.
	for _, path := range []string{
		"//auth/google/callback?code=x", "/auth/./google/callback?code=x",
		// Cleaned as sent, then decoded: neither form of the request says so.
		"/x%2fy/../%61uth/google/callback?code=x",
		"/x%2fy/../q%2f..%2f%61uth/google/callback?code=x",
	} {
		unclean := getPage(t, ts.URL+path)
		if unclean.status != http.StatusTemporaryRedirect || unclean.header.Get("Cache-Control") != "private, no-store" {
			t.Errorf("%s = %d, %v", path, unclean.status, unclean.header)
		}
	}
	if len(google.codes) != 1 || google.codes[0] != "abc" {
		t.Errorf("callbacks that ran = %q, want only the GET", google.codes)
	}
}

// The invitation's token is in the Location of the same kind of redirect.
func TestServer_02AC13_TheRedirectToAnEncodedInvitePathIsNotCached(t *testing.T) {
	ts := httptest.NewServer(server.NewHandler(server.Deps{Health: okService(), Static: spaFS(), Invites: stubInvites{}}))
	defer ts.Close()

	res := getPage(t, ts.URL+"/x%2fy/../%69nvite/good")
	if res.status != http.StatusTemporaryRedirect || res.header.Get("Cache-Control") != "private, no-store" ||
		res.header.Get("Referrer-Policy") != "strict-origin" {
		t.Errorf("%d, %v", res.status, res.header)
	}
}
