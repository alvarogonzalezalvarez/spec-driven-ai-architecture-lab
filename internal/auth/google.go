package auth

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/coreos/go-oidc/v3/oidc"
	"golang.org/x/oauth2"
)

// The OpenID Connect side of the Google pathway (spec 02, ADR-003): the flow
// cookie, the authorization request and the checks on what comes back. It
// opens no session.

const (
	// flowLifetime is how long a browser has to come back from the provider.
	flowLifetime = 10 * time.Minute
	// providerTimeout bounds each request to the provider.
	providerTimeout = 5 * time.Second

	maxReturnTo = 512 // bytes, so that the flow cookie stays small
	maxSubject  = 255 // bytes, the limit of OpenID Connect Core

	// The purposes of a flow: signing in, or linking while signed in.
	flowSignIn = "sign_in"
	flowLink   = "link"
)

var (
	// ErrGoogleUnavailable means the provider's discovery could not be used.
	// The next attempt tries again.
	ErrGoogleUnavailable = errors.New("google sign-in is unavailable")
	// ErrGoogleFlow means a callback that proves nothing. Its text adds a fixed
	// cause and never what the request or the provider said.
	ErrGoogleFlow = errors.New("google sign-in failed")
)

func flowFailed(cause string) error { return fmt.Errorf("%w: %s", ErrGoogleFlow, cause) }

// GoogleConfig is the OAuth client of the app.
type GoogleConfig struct {
	ClientID     string
	ClientSecret string
	// Issuer is where the provider is discovered (OIDC_ISSUER).
	Issuer string
	// RedirectURL is the public URL of the callback.
	RedirectURL string
	// HTTPClient makes the requests to the provider; nil means a client with
	// providerTimeout.
	HTTPClient *http.Client
}

// Google runs the authorization code flow with PKCE against the provider.
type Google struct {
	config GoogleConfig
	sealer *Sealer
	client *http.Client
	now    func() time.Time

	mu sync.Mutex
	// found is the provider once it has been discovered; a failure is not kept.
	found *discovered
}

// discovered is what one successful discovery gives.
type discovered struct {
	endpoint oauth2.Endpoint
	verifier *oidc.IDTokenVerifier
	// requireISS: the provider says it returns `iss` in the authorization
	// response (RFC 9207), so a response without it is refused.
	requireISS bool
}

// NewGoogle returns the pathway. It asks nothing of the provider yet, so the
// server starts without it (spec 02, AC-31).
func NewGoogle(config GoogleConfig, sealer *Sealer, now func() time.Time) *Google {
	client := config.HTTPClient
	if client == nil {
		client = &http.Client{Timeout: providerTimeout}
	}
	return &Google{config: config, sealer: sealer, client: client, now: now}
}

// oidcFlow is the content of __Host-oidc.
type oidcFlow struct {
	State    string `json:"s"`
	Nonce    string `json:"n"`
	Verifier string `json:"v"`
	ReturnTo string `json:"r"`
	Purpose  string `json:"p"`
	// Session is the row ID of the session that started a link.
	Session []byte `json:"i,omitempty"`
}

// GoogleLogin is what a completed flow proves.
type GoogleLogin struct {
	Subject string
	// Address is set only when the provider says it verified it.
	Address string
	Name    string
	// ReturnTo is the local path to go to after signing in.
	ReturnTo string
}

// openFlow reads the flow cookie. It returns the zero flow, of no purpose, if
// there is nothing to read.
func (g *Google) openFlow(cookie string) oidcFlow {
	var flow oidcFlow
	data, err := g.sealer.Open(OIDCCookie, cookie)
	if err != nil || json.Unmarshal(data, &flow) != nil {
		return oidcFlow{}
	}
	return flow
}

// Start returns the URL of the provider and the cookie that binds its answer to
// this browser.
func (g *Google) Start(ctx context.Context, returnTo string) (string, *http.Cookie, error) {
	return g.start(ctx, oidcFlow{Purpose: flowSignIn, ReturnTo: localPath(returnTo)})
}

// StartLink is Start for a flow that links the account to the user of the
// session with that row ID.
func (g *Google) StartLink(ctx context.Context, session []byte) (string, *http.Cookie, error) {
	return g.start(ctx, oidcFlow{Purpose: flowLink, Session: session})
}

func (g *Google) start(ctx context.Context, flow oidcFlow) (string, *http.Cookie, error) {
	provider, err := g.discover(ctx)
	if err != nil {
		return "", nil, err
	}
	flow.State, flow.Nonce, flow.Verifier = rand.Text(), rand.Text(), oauth2.GenerateVerifier()
	cookie := g.flowCookie(flow)
	config := g.oauth(provider)
	return config.AuthCodeURL(flow.State, oidc.Nonce(flow.Nonce), oauth2.S256ChallengeOption(flow.Verifier),
		// So that "use another account" does not sign the same one in again.
		oauth2.SetAuthURLParam("prompt", "select_account")), cookie, nil
}

func (g *Google) flowCookie(flow oidcFlow) *http.Cookie {
	var data bytes.Buffer
	encoder := json.NewEncoder(&data)
	// Escaping "&" as six bytes would let a long return path outgrow what a
	// browser keeps.
	encoder.SetEscapeHTML(false)
	_ = encoder.Encode(flow) // strings always encode
	return hostCookie(OIDCCookie, g.sealer.Seal(OIDCCookie, data.Bytes(), flowLifetime), int(flowLifetime.Seconds()))
}

// Finish checks the callback's query against the flow cookie, exchanges the
// code and checks the ID token. Every refusal is ErrGoogleFlow or
// ErrGoogleUnavailable. The caller deletes the cookie whatever it returns.
func (g *Google) Finish(ctx context.Context, cookie string, query url.Values) (GoogleLogin, error) {
	return g.finish(ctx, g.openFlow(cookie), query)
}

// finish is Finish for a flow already read, for a caller that decides by its
// purpose: a second read could find the cookie expired.
func (g *Google) finish(ctx context.Context, flow oidcFlow, query url.Values) (GoogleLogin, error) {
	var none GoogleLogin
	if flow.State == "" {
		return none, flowFailed("no flow cookie")
	}
	if flow.Purpose != flowSignIn && flow.Purpose != flowLink {
		return none, flowFailed("another purpose")
	}
	if !equalSecret(query.Get("state"), flow.State) {
		return none, flowFailed("state mismatch")
	}
	provider, err := g.discover(ctx)
	if err != nil {
		return none, err
	}
	if iss := query.Get("iss"); (query.Has("iss") || provider.requireISS) && iss != g.config.Issuer {
		return none, flowFailed("response issuer mismatch")
	}
	if query.Get("error") != "" || query.Get("code") == "" {
		return none, flowFailed("no code from the provider")
	}

	ctx = oidc.ClientContext(ctx, g.client)
	config := g.oauth(provider)
	token, err := config.Exchange(ctx, query.Get("code"), oauth2.VerifierOption(flow.Verifier))
	if err != nil {
		// The error of x/oauth2 carries the response body: it is dropped.
		return none, flowFailed("code exchange refused")
	}
	// Only the ID token is read: no access or refresh token is kept (AC-35).
	raw, ok := token.Extra("id_token").(string)
	if !ok {
		return none, flowFailed("no ID token")
	}
	login, err := g.verify(ctx, provider, raw, flow.Nonce)
	if err != nil {
		return none, err
	}
	login.ReturnTo = localPath(flow.ReturnTo)
	return login, nil
}

// verify checks the ID token. go-oidc checks its signature, issuer and expiry,
// and that the audience holds the client ID; the rest is checked here.
func (g *Google) verify(ctx context.Context, provider *discovered, raw, nonce string) (GoogleLogin, error) {
	var none GoogleLogin
	id, err := provider.verifier.Verify(ctx, raw)
	if err != nil {
		return none, flowFailed("invalid ID token")
	}
	if !equalSecret(id.Nonce, nonce) {
		return none, flowFailed("nonce mismatch")
	}
	// Exactly this client, with no other audience (AC-32).
	if len(id.Audience) != 1 || id.Audience[0] != g.config.ClientID {
		return none, flowFailed("unexpected audience")
	}
	if id.Subject == "" || len(id.Subject) > maxSubject {
		return none, flowFailed("unusable subject")
	}
	var claims struct {
		Email string `json:"email"`
		// Any type: only the boolean true counts.
		Verified any    `json:"email_verified"`
		Name     string `json:"name"`
	}
	if err := id.Claims(&claims); err != nil {
		return none, flowFailed("unreadable claims")
	}
	login := GoogleLogin{Subject: id.Subject, Name: truncate(claims.Name, maxDisplayName)}
	if claims.Verified == true {
		if address, err := normalizeAddress(claims.Email); err == nil {
			login.Address = address
		}
	}
	return login, nil
}

// discover returns the provider, asking for its discovery document until one
// attempt succeeds. go-oidc refuses a document whose issuer is not the
// configured one.
func (g *Google) discover(ctx context.Context) (*discovered, error) {
	g.mu.Lock()
	found := g.found
	g.mu.Unlock()
	if found != nil {
		return found, nil
	}
	// Outside the lock: a provider that hangs must not queue every attempt.
	provider, err := oidc.NewProvider(oidc.ClientContext(ctx, g.client), g.config.Issuer)
	if err != nil {
		return nil, ErrGoogleUnavailable
	}
	var metadata struct {
		JWKSURL     string `json:"jwks_uri"`
		ResponseISS bool   `json:"authorization_response_iss_parameter_supported"`
	}
	if err := provider.Claims(&metadata); err != nil {
		return nil, ErrGoogleUnavailable
	}
	endpoint := provider.Endpoint()
	// A document that lacks one is misconfigured: it is not kept either.
	if endpoint.AuthURL == "" || endpoint.TokenURL == "" || metadata.JWKSURL == "" {
		return nil, ErrGoogleUnavailable
	}
	// Stated, so that x/oauth2 does not try a code twice to find out. Google
	// takes the client secret in the body.
	endpoint.AuthStyle = oauth2.AuthStyleInParams

	g.mu.Lock()
	defer g.mu.Unlock()
	if g.found == nil {
		g.found = &discovered{
			endpoint:   endpoint,
			verifier:   provider.Verifier(&oidc.Config{ClientID: g.config.ClientID, Now: g.now}),
			requireISS: metadata.ResponseISS,
		}
	}
	return g.found, nil
}

func (g *Google) oauth(provider *discovered) oauth2.Config {
	return oauth2.Config{
		ClientID:     g.config.ClientID,
		ClientSecret: g.config.ClientSecret,
		Endpoint:     provider.endpoint,
		RedirectURL:  g.config.RedirectURL,
		Scopes:       []string{oidc.ScopeOpenID, "email", "profile"},
	}
}

// localPath returns s if it is a path of this app, else "/" (spec 02, AC-41).
// A browser reads "//host" and "/\host" as another site, and drops tabs and
// newlines before it reads; so only visible ASCII without a backslash passes.
func localPath(s string) string {
	if len(s) > maxReturnTo || !strings.HasPrefix(s, "/") || strings.HasPrefix(s, "//") ||
		strings.ContainsFunc(s, func(r rune) bool { return r <= ' ' || r > '~' || r == '\\' }) {
		return "/"
	}
	return s
}

// equalSecret compares in constant time; an empty value never matches.
func equalSecret(got, want string) bool {
	return want != "" && subtle.ConstantTimeCompare([]byte(got), []byte(want)) == 1
}
