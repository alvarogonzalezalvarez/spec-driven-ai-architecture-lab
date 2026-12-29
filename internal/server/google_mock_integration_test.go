//go:build integration

package server_test

import (
	"encoding/json"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"

	"connectrpc.com/connect"
	"github.com/testcontainers/testcontainers-go"
	"github.com/testcontainers/testcontainers-go/wait"

	"github.com/alvarogonzalezalvarez/spec-driven-ai-architecture-lab/internal/auth"
	authv1 "github.com/alvarogonzalezalvarez/spec-driven-ai-architecture-lab/internal/gen/proto/giftlist/auth/v1"
)

// The real code path of the Google pathway against mock-oauth2-server
// (ADR-003): discovery, keys, PKCE, nonce and the code exchange over HTTP.

// mockImage is 6.1.5 by the digest of its manifest list, as ghcr.io reported it
// on 2026-12-23. ADR-002 version policy: 7.x and 8.x are too recent.
const mockImage = "ghcr.io/navikt/mock-oauth2-server:6.1.5@sha256:d88e445d55c4ff6eed59b02d86adfece47d985233b1616fb712669b98328c8a2"

// startMockIDP returns the issuer of a new provider.
func startMockIDP(t *testing.T) string {
	t.Helper()
	ctr, err := testcontainers.Run(t.Context(), mockImage,
		testcontainers.WithExposedPorts("8080/tcp"),
		testcontainers.WithEnv(map[string]string{"JSON_CONFIG": `{"interactiveLogin": false}`}),
		testcontainers.WithWaitStrategy(wait.ForHTTP("/isalive").WithPort("8080/tcp")),
	)
	testcontainers.CleanupContainer(t, ctr)
	if err != nil {
		t.Fatalf("start %s: %v", mockImage, err)
	}
	endpoint, err := ctr.PortEndpoint(t.Context(), "8080/tcp", "http")
	if err != nil {
		t.Fatal(err)
	}
	return endpoint + "/default"
}

// begin starts a flow and returns the authorization URL.
func (b *browser) begin(t *testing.T, returnTo string) *url.URL {
	t.Helper()
	res, err := send(t.Context(), b, b.f.client.StartGoogleLogin,
		&authv1.StartGoogleLoginRequest{ReturnTo: returnTo})
	if err != nil {
		t.Fatalf("StartGoogleLogin: %v", err)
	}
	u, err := url.Parse(res.Msg.GetAuthorizationUrl())
	if err != nil {
		t.Fatal(err)
	}
	return u
}

// mockConsent submits the provider's login form for a person with these claims
// and returns the query of the redirect back.
func mockConsent(t *testing.T, authURL *url.URL, subject string, claims map[string]any) url.Values {
	t.Helper()
	data, err := json.Marshal(claims)
	if err != nil {
		t.Fatal(err)
	}
	form := url.Values{"username": {subject}, "claims": {string(data)}}
	req, err := http.NewRequestWithContext(t.Context(), http.MethodPost, authURL.String(),
		strings.NewReader(form.Encode()))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	res, err := noRedirect.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = res.Body.Close() }()
	back, err := url.Parse(res.Header.Get("Location"))
	if err != nil || back.Path != auth.GoogleCallbackPath {
		t.Fatalf("authorize: status %d, location %q, %v", res.StatusCode, res.Header.Get("Location"), err)
	}
	return back.Query()
}

func set(u *url.URL, key, value string) {
	q := u.Query()
	q.Set(key, value)
	u.RawQuery = q.Encode()
}

// The signature case of AC-30 stays with the fake provider: this one signs every
// token rightly.
func TestGoogleMock_02AC28To35_TheRealCodePath(t *testing.T) {
	issuer := startMockIDP(t)
	verified := map[string]any{"email": "New@Example.com", "email_verified": true}

	t.Run("sign in, join and return", func(t *testing.T) {
		f := newSignInFixtureWith(t, issuer, nil)
		b := f.invited(t)
		authURL := b.begin(t, "/")
		if got := authURL.Query().Get("scope"); got != "openid email profile" {
			t.Errorf("scope = %q", got)
		}
		q := mockConsent(t, authURL, "mock-new", verified)
		if got := b.callback(t, q).Header.Get("Location"); got != outcomePage("join") {
			t.Fatalf("sent to %q; logs %s", got, f.logs.String())
		}
		if got, err := b.accept(t.Context(), "New"); err != nil || got != authv1.Outcome_OUTCOME_SIGNED_IN {
			t.Fatalf("accept: %v, %v", got, err)
		}
		if n := f.count(t, `SELECT count(*) FROM identities WHERE subject = 'mock-new'
			AND issuer = 'https://accounts.google.com' AND verified_email = 'new@example.com'`); n != 1 {
			t.Errorf("%d identities", n)
		}

		again := f.browser()
		q = mockConsent(t, again.begin(t, "/lists"), "mock-new", verified)
		res := again.callback(t, q)
		if got := res.Header.Get("Location"); got != "/lists" || again.cookies[auth.SessionCookie] == "" {
			t.Errorf("sent to %q, cookies %v", got, again.cookies)
		}
		logs := f.logs.String()
		if strings.Contains(logs, "eyJ") || strings.Contains(logs, q.Get("code")) {
			t.Errorf("a token or code was logged: %s", logs)
		}

		off := f.browser()
		q = mockConsent(t, off.begin(t, "//evil.example"), "mock-new", verified)
		if got := off.callback(t, q).Header.Get("Location"); got != "/" {
			t.Errorf("an off-site return_to sent to %q", got)
		}
	})

	// The discovery document names the issuer without the slash.
	t.Run("another issuer in discovery", func(t *testing.T) {
		f := newSignInFixtureWith(t, issuer+"/", nil)
		_, err := send(t.Context(), f.browser(), f.client.StartGoogleLogin, &authv1.StartGoogleLoginRequest{})
		if connect.CodeOf(err) != connect.CodeUnavailable {
			t.Errorf("err = %v, want unavailable", err)
		}
	})

	t.Run("refusals", func(t *testing.T) {
		f := newSignInFixtureWith(t, issuer, nil)
		for name, tc := range map[string]struct {
			cause  string
			claims map[string]any
			before func(*url.URL)
			after  func(*browser, url.Values)
		}{
			"another state": {cause: "state mismatch", after: func(_ *browser, q url.Values) { q.Set("state", "other") }},
			"no flow cookie": {cause: "no flow cookie", after: func(b *browser, _ url.Values) {
				delete(b.cookies, auth.OIDCCookie)
			}},
			"expired flow cookie": {cause: "no flow cookie", after: func(*browser, url.Values) { f.advance(10 * time.Minute) }},
			// The provider then expects another verifier than the flow's.
			"another PKCE verifier": {cause: "code exchange refused", before: func(u *url.URL) {
				set(u, "code_challenge", "E9Melhoa2OwvFrEMTJguCHaoeK1t8URWbuGJSstw-cM")
			}},
			"another nonce":    {cause: "nonce mismatch", before: func(u *url.URL) { set(u, "nonce", "other") }},
			"another audience": {cause: "invalid ID token", claims: map[string]any{"aud": []string{"someone-else"}}},
			"expired ID token": {cause: "invalid ID token", claims: map[string]any{"exp": 1}},
			"one more audience": {cause: "unexpected audience", claims: map[string]any{
				"aud": []string{"client-1", "someone-else"},
			}},
			"another issuer": {cause: "invalid ID token", claims: map[string]any{"iss": "https://evil.example"}},
			"response issuer": {cause: "response issuer mismatch", after: func(_ *browser, q url.Values) {
				q.Set("iss", "https://evil.example")
			}},
		} {
			f.logs.Reset()
			b := f.browser()
			authURL := b.begin(t, "/")
			if tc.before != nil {
				tc.before(authURL)
			}
			claims := map[string]any{"email": "gil@example.com", "email_verified": true}
			for k, v := range tc.claims {
				claims[k] = v
			}
			q := mockConsent(t, authURL, gil.sub, claims)
			if tc.after != nil {
				tc.after(b, q)
			}
			// callback also checks that the flow cookie is deleted.
			if got := b.callback(t, q).Header.Get("Location"); got != outcomePage("failed") {
				t.Errorf("%s: sent to %q", name, got)
			}
			if !strings.Contains(f.logs.String(), `"cause":"google sign-in failed: `+tc.cause+`"`) {
				t.Errorf("%s: want cause %q, logs %s", name, tc.cause, f.logs.String())
			}
			if b.cookies[auth.SessionCookie] != "" || f.count(t, sessionCount) != 0 {
				t.Fatalf("%s: a session was opened", name)
			}
		}

		// Anything but the boolean true proves no address.
		for _, claim := range []any{false, "true", nil} {
			b := f.invited(t)
			q := mockConsent(t, b.begin(t, "/"), "mock-unverified",
				map[string]any{"email": "a@example.com", "email_verified": claim})
			if got := b.callback(t, q).Header.Get("Location"); got != outcomePage("email_unverified") {
				t.Errorf("email_verified = %v: sent to %q", claim, got)
			}
		}
	})
}
