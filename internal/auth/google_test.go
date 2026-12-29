package auth

import (
	"bytes"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"

	"golang.org/x/oauth2"

	"github.com/alvarogonzalezalvarez/spec-driven-ai-architecture-lab/internal/auth/fakeoidc"
)

const (
	fakeIssuer  = "https://idp.example.test"
	redirectURL = "https://app.example.test/auth/google/callback"
)

type googleFixture struct {
	idp    *fakeoidc.Provider
	google *Google
	now    time.Time
}

func newGoogleFixture(t *testing.T) *googleFixture {
	t.Helper()
	f := &googleFixture{now: time.Now().Truncate(time.Second)}
	clock := func() time.Time { return f.now }
	sealer, err := NewSealer(bytes.Repeat([]byte("c"), 32), clock)
	if err != nil {
		t.Fatal(err)
	}
	f.idp = fakeoidc.New(t, fakeIssuer, clock)
	f.google = NewGoogle(GoogleConfig{
		ClientID: fakeoidc.ClientID, ClientSecret: fakeoidc.ClientSecret,
		Issuer: fakeIssuer, RedirectURL: redirectURL, HTTPClient: f.idp.Client(),
	}, sealer, clock)
	return f
}

// start begins a flow and lets the provider consent: the cookie and the query
// that the callback would get.
func (f *googleFixture) start(t *testing.T, returnTo string) (string, url.Values) {
	t.Helper()
	authURL, cookie, err := f.google.Start(t.Context(), returnTo)
	if err != nil {
		t.Fatalf("Start: %v", err)
	}
	return cookie.Value, f.idp.Authorize(t, authURL)
}

// refused checks that a fresh flow, changed by change, proves nothing, with the
// expected cause.
func refusedFlow(t *testing.T, name, cause string, change func(f *googleFixture, cookie *string, q url.Values)) {
	t.Helper()
	f := newGoogleFixture(t)
	cookie, q := f.start(t, "/")
	change(f, &cookie, q)
	login, err := f.google.Finish(t.Context(), cookie, q)
	if !errors.Is(err, ErrGoogleFlow) || !strings.HasSuffix(err.Error(), ": "+cause) || login != (GoogleLogin{}) {
		t.Errorf("%s: login = %+v, err = %v, want a refusal for %q", name, login, err, cause)
	}
}

func claim(name string, value any) func(*googleFixture, *string, url.Values) {
	return func(f *googleFixture, _ *string, _ url.Values) { f.idp.Claims = map[string]any{name: value} }
}

func TestGoogle_02AC35_02AC65_AFlowProvesTheSubjectAndTheVerifiedAddress(t *testing.T) {
	f := newGoogleFixture(t)
	authURL, cookie, err := f.google.Start(t.Context(), "/account?tab=1")
	if err != nil {
		t.Fatal(err)
	}
	u, err := url.Parse(authURL)
	if err != nil {
		t.Fatal(err)
	}
	q := u.Query()
	if q.Get("scope") != "openid email profile" || q.Has("access_type") || q.Get("prompt") != "select_account" ||
		q.Get("redirect_uri") != redirectURL || q.Get("nonce") == "" || q.Get("state") == "" {
		t.Errorf("authorization request = %v", q)
	}
	if cookie.Name != OIDCCookie || !cookie.Secure || !cookie.HttpOnly || cookie.Path != "/" || cookie.MaxAge != 600 {
		t.Errorf("flow cookie = %+v", cookie)
	}
	login, err := f.google.Finish(t.Context(), cookie.Value, f.idp.Authorize(t, authURL))
	if err != nil {
		t.Fatalf("Finish: %v", err)
	}
	want := GoogleLogin{
		Subject: "sub-1", Address: "new.person@example.com", Name: "New Person", ReturnTo: "/account?tab=1",
	}
	if login != want {
		t.Errorf("login = %+v, want %+v", login, want)
	}
}

func TestGoogle_02AC28_AFlowNeedsItsStateVerifierAndCookie(t *testing.T) {
	refusedFlow(t, "wrong state", "state mismatch", func(_ *googleFixture, _ *string, q url.Values) { q.Set("state", "other") })
	refusedFlow(t, "no state", "state mismatch", func(_ *googleFixture, _ *string, q url.Values) { q.Del("state") })
	refusedFlow(t, "no cookie", "no flow cookie", func(_ *googleFixture, c *string, _ url.Values) { *c = "" })
	refusedFlow(t, "expired cookie", "no flow cookie", func(f *googleFixture, _ *string, _ url.Values) { f.now = f.now.Add(flowLifetime) })
	refusedFlow(t, "cookie of another flow", "state mismatch", func(f *googleFixture, c *string, _ url.Values) {
		other, _ := f.start(t, "/")
		*c = other
	})
	refusedFlow(t, "provider error", "no code from the provider", func(_ *googleFixture, _ *string, q url.Values) { q.Set("error", "access_denied") })
	refusedFlow(t, "no code", "no code from the provider", func(_ *googleFixture, _ *string, q url.Values) { q.Del("code") })
	// A code asked for with another verifier: the provider refuses the exchange.
	refusedFlow(t, "wrong verifier", "code exchange refused", func(f *googleFixture, _ *string, q url.Values) {
		authURL, _, err := f.google.Start(t.Context(), "/")
		if err != nil {
			t.Fatal(err)
		}
		u, err := url.Parse(authURL)
		if err != nil {
			t.Fatal(err)
		}
		changed := u.Query()
		changed.Set("code_challenge", oauth2.S256ChallengeFromVerifier(oauth2.GenerateVerifier()))
		u.RawQuery = changed.Encode()
		q.Set("code", f.idp.Authorize(t, u.String()).Get("code"))
	})
}

func TestGoogle_02AC29_TheNonceMustBeTheFlows(t *testing.T) {
	refusedFlow(t, "wrong nonce", "nonce mismatch", claim("nonce", "other"))
	refusedFlow(t, "no nonce", "nonce mismatch", claim("nonce", nil))
}

func TestGoogle_02AC30_TheSignatureAndExpiryAreChecked(t *testing.T) {
	refusedFlow(t, "wrong signature", "invalid ID token", func(f *googleFixture, _ *string, _ url.Values) { f.idp.WrongKey = true })
	refusedFlow(t, "expired", "invalid ID token", func(f *googleFixture, _ *string, _ url.Values) {
		f.idp.Claims = map[string]any{"exp": f.now.Add(-time.Second).Unix()}
	})
	refusedFlow(t, "no expiry", "invalid ID token", claim("exp", nil))
	refusedFlow(t, "another issuer", "invalid ID token", claim("iss", "https://evil.example.test"))
}

func TestGoogle_02AC31_DiscoveryIsRetriedAndMustNameTheIssuer(t *testing.T) {
	f := newGoogleFixture(t)
	if n := f.idp.Requests(); n != 0 {
		t.Fatalf("%d requests before anyone tried Google", n)
	}
	for name, breaks := range map[string]func(){
		"unreachable":               func() { f.idp.Down = true },
		"another issuer":            func() { f.idp.DiscoveryIssuer = "https://evil.example.test" },
		"no authorization endpoint": func() { f.idp.Omit = "authorization_endpoint" },
		"no token endpoint":         func() { f.idp.Omit = "token_endpoint" },
		"no keys":                   func() { f.idp.Omit = "jwks_uri" },
	} {
		f.idp.Down, f.idp.DiscoveryIssuer, f.idp.Omit = false, "", ""
		breaks()
		if _, _, err := f.google.Start(t.Context(), "/"); !errors.Is(err, ErrGoogleUnavailable) {
			t.Errorf("%s: err = %v", name, err)
		}
	}
	f.idp.Down, f.idp.DiscoveryIssuer, f.idp.Omit = false, "", ""
	cookie, q := f.start(t, "/")
	if _, err := f.google.Finish(t.Context(), cookie, q); err != nil {
		t.Errorf("after the provider came back: %v", err)
	}
}

func TestGoogle_02AC32_TheAudienceIsExactlyTheClient(t *testing.T) {
	for name, aud := range map[string]any{
		"another client":    "client-2",
		"an extra audience": []string{fakeoidc.ClientID, "client-2"},
		"none":              nil,
	} {
		cause := "unexpected audience"
		if name != "an extra audience" {
			cause = "invalid ID token" // go-oidc refuses it first
		}
		refusedFlow(t, name, cause, claim("aud", aud))
	}
	f := newGoogleFixture(t)
	f.idp.Claims = map[string]any{"aud": []string{fakeoidc.ClientID}}
	cookie, q := f.start(t, "/")
	if _, err := f.google.Finish(t.Context(), cookie, q); err != nil {
		t.Errorf("a list with only the client: %v", err)
	}
}

func TestGoogle_02AC33_TheResponseIssuerIsChecked(t *testing.T) {
	const cause = "response issuer mismatch"
	refusedFlow(t, "wrong", cause, func(_ *googleFixture, _ *string, q url.Values) { q.Set("iss", "https://evil.example.test") })
	refusedFlow(t, "empty", cause, func(_ *googleFixture, _ *string, q url.Values) { q.Set("iss", "") })

	f := newGoogleFixture(t)
	f.idp.AdvertiseISS = true
	cookie, q := f.start(t, "/")
	q.Del("iss")
	if _, err := f.google.Finish(t.Context(), cookie, q); err == nil || !strings.HasSuffix(err.Error(), cause) {
		t.Errorf("missing while advertised: err = %v", err)
	}
	q.Set("iss", fakeIssuer)
	if _, err := f.google.Finish(t.Context(), cookie, q); err != nil {
		t.Errorf("the right one: %v", err)
	}
}

func TestGoogle_02AC35_OnlyAVerifiedAddressAndAUsableSubjectCount(t *testing.T) {
	for name, claims := range map[string]map[string]any{
		"not verified":     {"email_verified": false},
		"verified as text": {"email_verified": "true"},
		"no claim":         {"email_verified": nil},
		"no address":       {"email": nil},
		"not an address":   {"email": "nobody"},
	} {
		f := newGoogleFixture(t)
		f.idp.Claims = claims
		cookie, q := f.start(t, "/")
		login, err := f.google.Finish(t.Context(), cookie, q)
		if err != nil || login.Address != "" || login.Subject != "sub-1" {
			t.Errorf("%s: login = %+v, %v", name, login, err)
		}
	}
	refusedFlow(t, "no subject", "unusable subject", claim("sub", nil))
	refusedFlow(t, "long subject", "unusable subject", claim("sub", strings.Repeat("s", maxSubject+1)))
}

func TestGoogle_02AC41_OnlyALocalPathIsReturnedTo(t *testing.T) {
	for in, want := range map[string]string{
		"/": "/", "/account?tab=1#x": "/account?tab=1#x", "/a/b%2Fc": "/a/b%2Fc",
		"": "/", "account": "/", "https://evil.example": "/", "//evil.example": "/",
		`/\evil.example`: "/", `\\evil.example`: "/", "/\t/evil.example": "/", "/\n/evil.example": "/",
		"/ a": "/", "/ñ": "/", "/" + strings.Repeat("a", maxReturnTo): "/",
	} {
		if got := localPath(in); got != want {
			t.Errorf("localPath(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestGoogle_02AC41_TheFlowNeverCarriesAnotherSite(t *testing.T) {
	for _, returnTo := range []string{"//evil.example", `/\evil.example`, "https://evil.example"} {
		f := newGoogleFixture(t)
		cookie, q := f.start(t, returnTo)
		data, err := f.google.sealer.Open(OIDCCookie, cookie)
		if err != nil || bytes.Contains(data, []byte("evil")) {
			t.Errorf("%q: the cookie holds %s, %v", returnTo, data, err)
		}
		if login, err := f.google.Finish(t.Context(), cookie, q); err != nil || login.ReturnTo != "/" {
			t.Errorf("%q: return to %q, %v", returnTo, login.ReturnTo, err)
		}
	}
	// The path is checked again on the way out of the cookie.
	f := newGoogleFixture(t)
	cookie, q := f.start(t, "/")
	data, err := f.google.sealer.Open(OIDCCookie, cookie)
	var flow oidcFlow
	if err != nil || json.Unmarshal(data, &flow) != nil {
		t.Fatalf("open the flow: %v", err)
	}
	flow.ReturnTo = "//evil.example"
	login, err := f.google.Finish(t.Context(), f.google.flowCookie(flow).Value, q)
	if err != nil || login.ReturnTo != "/" {
		t.Errorf("a cookie with another site: return to %q, %v", login.ReturnTo, err)
	}
}

func TestGoogle_02AC41_TheLongestReturnPathFitsInACookie(t *testing.T) {
	for _, filler := range []string{"a", "&", "<", `"`} {
		f := newGoogleFixture(t)
		returnTo := "/" + strings.Repeat(filler, maxReturnTo-1)
		_, cookie, err := f.google.Start(t.Context(), returnTo)
		if err != nil {
			t.Fatal(err)
		}
		// Browsers keep about 4096 bytes of name, value and attributes.
		if n := len(cookie.String()); n > 4000 {
			t.Errorf("%q: a cookie of %d bytes", filler, n)
		}
	}
}

func TestGoogle_02AC28_AFlowOfAnotherPurposeSignsNobodyIn(t *testing.T) {
	refusedFlow(t, "no purpose", "another purpose", func(f *googleFixture, c *string, q url.Values) {
		*c = f.google.flowCookie(oidcFlow{State: q.Get("state")}).Value
	})
}

func TestGoogle_02AC31_WithoutAClientGoogleSignInIsOff(t *testing.T) {
	logger := slog.New(slog.DiscardHandler)
	sealer := newGoogleFixture(t).google.sealer
	signIn := NewSignIn("", nil, sealer, nil, nil, nil, nil, nil, logger, time.Now)

	if _, _, err := signIn.StartGoogle(t.Context(), "/"); !errors.Is(err, ErrGoogleOff) {
		t.Errorf("start: %v", err)
	}
	options, _, err := signIn.Options(t.Context(), Browser{})
	if err != nil || options.GoogleEnabled {
		t.Errorf("options = %+v, %v", options, err)
	}
	location, cookies := signIn.GoogleCallback(t.Context(), http.Header{}, url.Values{"code": {"c"}})
	if location != "/sign-in?outcome=failed" || len(cookies) != 1 || cookies[0].Name != OIDCCookie {
		t.Errorf("callback to %q with %v", location, cookies)
	}
}
