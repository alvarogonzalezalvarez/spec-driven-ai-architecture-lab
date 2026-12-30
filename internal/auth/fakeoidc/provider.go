// Package fakeoidc is an OpenID provider inside the test process: discovery,
// keys and a token endpoint that enforces single-use codes and PKCE S256. Its
// HTTP client answers in memory, so the issuer can be any URL, Google's
// included. It is linked into tests only.
package fakeoidc

import (
	"crypto/rand"
	"crypto/rsa"
	"encoding/json"
	"errors"
	"io"
	"maps"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/coreos/go-oidc/v3/oidc"
	"github.com/coreos/go-oidc/v3/oidc/oidctest"
	"golang.org/x/oauth2"
)

// The OAuth client that the provider knows.
const (
	ClientID     = "client-1"
	ClientSecret = "client-secret-1"
)

const keyID = "k1"

// Provider is the fake. Its fields change how it misbehaves; set them before
// the call they affect.
type Provider struct {
	Issuer string
	// Down makes every request fail, as an unreachable provider does.
	Down bool
	// DiscoveryIssuer, when set, is the issuer that discovery claims.
	DiscoveryIssuer string
	// Omit, when set, is a field that discovery leaves out.
	Omit string
	// AdvertiseISS makes discovery promise `iss` in authorization responses.
	AdvertiseISS bool
	// WrongKey signs ID tokens with a key that is not published.
	WrongKey bool
	// Claims changes the claims of the next ID token; a nil value removes one.
	Claims map[string]any
	// Exchanging, when set, runs while a code is being exchanged.
	Exchanging func()

	now        func() time.Time
	key, other *rsa.PrivateKey
	keys       http.Handler
	mu         sync.Mutex
	grants     map[string]grant
	requests   int
}

// grant is what an authorization request left behind for its code.
type grant struct{ challenge, nonce, redirectURI string }

var testKeys = sync.OnceValues(func() ([2]*rsa.PrivateKey, error) {
	var keys [2]*rsa.PrivateKey
	for i := range keys {
		key, err := rsa.GenerateKey(rand.Reader, 2048)
		if err != nil {
			return keys, err
		}
		keys[i] = key
	}
	return keys, nil
})

// New returns a provider with the given issuer and clock.
func New(t *testing.T, issuer string, now func() time.Time) *Provider {
	t.Helper()
	keys, err := testKeys()
	if err != nil {
		t.Fatal(err)
	}
	published := &oidctest.Server{PublicKeys: []oidctest.PublicKey{
		{PublicKey: keys[0].Public(), KeyID: keyID, Algorithm: oidc.RS256},
	}}
	return &Provider{
		Issuer: issuer, now: now, key: keys[0], other: keys[1], keys: published,
		grants: map[string]grant{},
	}
}

// Client is the HTTP client that reaches this provider and nothing else.
func (p *Provider) Client() *http.Client { return &http.Client{Transport: p} }

// RoundTrip answers a request without a network.
func (p *Provider) RoundTrip(r *http.Request) (*http.Response, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.requests++
	if p.Down || !strings.HasPrefix(r.URL.String(), p.Issuer+"/") {
		return nil, errors.New("fakeoidc: unreachable")
	}
	path := strings.TrimPrefix(r.URL.String(), p.Issuer)
	w := httptest.NewRecorder()
	switch path {
	case "/.well-known/openid-configuration":
		p.discovery(w)
	case "/keys":
		req := r.Clone(r.Context())
		req.URL = &url.URL{Path: "/keys"}
		p.keys.ServeHTTP(w, req)
	case "/token":
		p.token(w, r)
	default:
		w.WriteHeader(http.StatusNotFound)
	}
	return w.Result(), nil
}

// Requests counts what has been asked of the provider.
func (p *Provider) Requests() int {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.requests
}

// Authorize plays the user's consent: it reads the authorization URL and
// returns the query of the redirect back to the app.
func (p *Provider) Authorize(t *testing.T, authURL string) url.Values {
	t.Helper()
	u, err := url.Parse(authURL)
	if err != nil {
		t.Fatal(err)
	}
	q := u.Query()
	if !strings.HasPrefix(authURL, p.Issuer+"/auth?") || q.Get("response_type") != "code" ||
		q.Get("client_id") != ClientID || q.Get("code_challenge_method") != "S256" {
		t.Fatalf("authorization URL = %s", authURL)
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	code := rand.Text()
	p.grants[code] = grant{q.Get("code_challenge"), q.Get("nonce"), q.Get("redirect_uri")}
	out := url.Values{"code": {code}, "state": {q.Get("state")}}
	if p.AdvertiseISS {
		out.Set("iss", p.Issuer)
	}
	return out
}

func (p *Provider) discovery(w http.ResponseWriter) {
	issuer := p.Issuer
	if p.DiscoveryIssuer != "" {
		issuer = p.DiscoveryIssuer
	}
	w.Header().Set("Content-Type", "application/json")
	document := map[string]any{
		"issuer": issuer, "authorization_endpoint": p.Issuer + "/auth",
		"token_endpoint": p.Issuer + "/token", "jwks_uri": p.Issuer + "/keys",
		"id_token_signing_alg_values_supported":          []string{oidc.RS256},
		"authorization_response_iss_parameter_supported": p.AdvertiseISS,
	}
	delete(document, p.Omit)
	_ = json.NewEncoder(w).Encode(document)
}

func (p *Provider) token(w http.ResponseWriter, r *http.Request) {
	if p.Exchanging != nil {
		p.Exchanging()
	}
	body, err := io.ReadAll(r.Body)
	if err != nil {
		w.WriteHeader(http.StatusBadRequest)
		return
	}
	form, err := url.ParseQuery(string(body))
	if err != nil {
		w.WriteHeader(http.StatusBadRequest)
		return
	}
	g, known := p.grants[form.Get("code")]
	delete(p.grants, form.Get("code"))
	w.Header().Set("Content-Type", "application/json")
	if !known || form.Get("grant_type") != "authorization_code" ||
		form.Get("client_id") != ClientID || form.Get("client_secret") != ClientSecret ||
		form.Get("redirect_uri") != g.redirectURI ||
		oauth2.S256ChallengeFromVerifier(form.Get("code_verifier")) != g.challenge {
		w.WriteHeader(http.StatusBadRequest)
		_, _ = io.WriteString(w, `{"error":"invalid_grant"}`)
		return
	}
	claims := map[string]any{
		"iss": p.Issuer, "aud": ClientID, "sub": "sub-1", "nonce": g.nonce,
		"email": "New.Person@Example.com", "email_verified": true, "name": "New Person",
		"iat": p.now().Unix(), "exp": p.now().Add(time.Hour).Unix(),
	}
	maps.Copy(claims, p.Claims)
	maps.DeleteFunc(claims, func(_ string, v any) bool { return v == nil })
	// Maps of JSON values always marshal.
	payload, _ := json.Marshal(claims)
	key := p.key
	if p.WrongKey {
		key = p.other
	}
	_ = json.NewEncoder(w).Encode(map[string]any{
		"access_token": "access-token-1", "refresh_token": "refresh-token-1", "token_type": "Bearer",
		"id_token": oidctest.SignIDToken(key, keyID, oidc.RS256, string(payload)),
	})
}
