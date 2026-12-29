//go:build integration

package server_test

import (
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"

	"connectrpc.com/connect"

	"github.com/alvarogonzalezalvarez/spec-driven-ai-architecture-lab/internal/auth"
	authv1 "github.com/alvarogonzalezalvarez/spec-driven-ai-architecture-lab/internal/gen/proto/giftlist/auth/v1"
)

// person is what Google says about whoever consents.
type person struct {
	sub, email string
	unverified bool
}

// consent begins a flow from this browser and lets p consent: the query of the
// redirect back.
func (b *browser) consent(t *testing.T, p person, returnTo string) url.Values {
	t.Helper()
	res, err := send(t.Context(), b, b.f.client.StartGoogleLogin,
		&authv1.StartGoogleLoginRequest{ReturnTo: returnTo})
	if err != nil {
		t.Fatalf("StartGoogleLogin: %v", err)
	}
	b.f.idp.Claims = map[string]any{"sub": p.sub, "email": p.email, "email_verified": !p.unverified}
	return b.f.idp.Authorize(t, res.Msg.GetAuthorizationUrl())
}

// callback follows the redirect back with the browser's cookies.
func (b *browser) callback(t *testing.T, q url.Values) reply {
	t.Helper()
	req, err := http.NewRequestWithContext(t.Context(), http.MethodGet,
		b.f.url+auth.GoogleCallbackPath+"?"+q.Encode(), nil)
	if err != nil {
		t.Fatal(err)
	}
	for name, value := range b.cookies {
		req.AddCookie(&http.Cookie{Name: name, Value: value, Secure: true, HttpOnly: true, SameSite: http.SameSiteLaxMode})
	}
	res, err := noRedirect.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = res.Body.Close() }()
	b.keep(res.Header)
	if c := setCookies(res.Header)[auth.OIDCCookie]; res.StatusCode != http.StatusSeeOther || c == nil || c.MaxAge >= 0 {
		t.Fatalf("callback = %d, cookies %v; want 303 and no flow cookie", res.StatusCode, res.Header["Set-Cookie"])
	}
	return reply{StatusCode: res.StatusCode, Header: res.Header}
}

// google signs in with Google and returns where the browser is sent.
func (b *browser) google(t *testing.T, p person) string {
	t.Helper()
	return b.callback(t, b.consent(t, p, "/")).Header.Get("Location")
}

func (b *browser) viewer(t *testing.T) *authv1.GetViewerResponse {
	t.Helper()
	res, err := send(t.Context(), b, b.f.client.GetViewer, &authv1.GetViewerRequest{})
	if err != nil {
		t.Fatalf("GetViewer: %v", err)
	}
	return res.Msg
}

func outcomePage(name string) string { return "/sign-in?outcome=" + name }

var (
	gil      = person{sub: "gil@example.com", email: "gil@example.com"}
	dee      = person{sub: "dee@example.com", email: "dee@example.com"}
	newcomer = person{sub: "sub-new", email: "New@Example.com"}
)

func TestGoogle_02AC36_EachSituationHasItsOutcome(t *testing.T) {
	f := newSignInFixture(t)
	users := f.count(t, "SELECT count(*) FROM users")
	for name, tc := range map[string]struct {
		who            person
		invited        bool
		want           string
		session, proof bool
	}{
		"1: disabled identity":          {who: dee, invited: true, want: outcomePage("failed")},
		"2: known identity":             {who: gil, want: "/", session: true},
		"6: no invitation":              {who: newcomer, want: outcomePage("needs_invitation")},
		"6 before 7":                    {who: person{sub: "s", email: "a@example.com", unverified: true}, want: outcomePage("needs_invitation")},
		"7: address not verified":       {who: person{sub: "s", email: "a@example.com", unverified: true}, invited: true, want: outcomePage("email_unverified")},
		"8: join":                       {who: newcomer, invited: true, want: outcomePage("join"), proof: true},
		"unverified address of another": {who: person{sub: "s", email: "gil@example.com", unverified: true}, invited: true, want: outcomePage("email_unverified")},
	} {
		b := f.browser()
		if tc.invited {
			b = f.invited(t)
		}
		if got := b.google(t, tc.who); got != tc.want {
			t.Errorf("%s: sent to %q, want %q", name, got, tc.want)
		}
		if (b.cookies[auth.SessionCookie] != "") != tc.session || (b.cookies[auth.PendingCookie] != "") != tc.proof {
			t.Errorf("%s: cookies %v", name, b.cookies)
		}
	}
	if f.count(t, "SELECT count(*) FROM users") != users {
		t.Error("a proof alone made a user")
	}
}

func TestGoogle_02AC24_AcceptingJoinsAGoogleUserWhoIsNotFresh(t *testing.T) {
	f := newSignInFixture(t)
	b := f.invited(t)
	b.google(t, newcomer)
	o := b.options(t)
	if !o.GetGoogleEnabled() || o.GetPendingStep() != authv1.PendingStep_PENDING_STEP_JOIN ||
		o.GetInvitationFamilyName() != "The Lees" {
		t.Errorf("after the proof: %v", o)
	}
	got, err := b.accept(t.Context(), "New")
	if err != nil || got != authv1.Outcome_OUTCOME_SIGNED_IN {
		t.Fatalf("accept: %v, %v", got, err)
	}
	v := b.viewer(t)
	ids := v.GetIdentities()
	if v.GetFreshUntil() != nil || len(ids) != 1 || ids[0].GetProvider() != authv1.Provider_PROVIDER_GOOGLE ||
		v.GetAddress() != "new@example.com" {
		t.Errorf("viewer = %v", v)
	}
	if n := f.count(t, "SELECT count(*) FROM sessions WHERE fresh_at IS NOT NULL"); n != 0 {
		t.Errorf("%d sessions have a time of verification", n)
	}
	if n := f.count(t, `SELECT count(*) FROM identities
		WHERE issuer = 'https://accounts.google.com' AND subject = 'sub-new'`); n != 1 {
		t.Errorf("%d identities with Google's issuer", n)
	}
}

func TestGoogle_02AC24_AnAddressTakenSinceTheProofFails(t *testing.T) {
	f := newSignInFixture(t)
	b := f.invited(t)
	b.google(t, newcomer)
	f.exec(t, `WITH u AS (INSERT INTO users DEFAULT VALUES RETURNING id),
		a AS (INSERT INTO verified_addresses (address, user_id) SELECT 'new@example.com', id FROM u)
		INSERT INTO identities (user_id, provider, issuer, subject, verified_email)
		SELECT id, 'email', 'urn:giftlist:email-otp', 'new@example.com', 'new@example.com' FROM u`)
	before := f.count(t, everyRow)
	got, err := b.accept(t.Context(), "New")
	if err != nil || got != authv1.Outcome_OUTCOME_FAILED || f.count(t, everyRow) != before ||
		f.count(t, pendingInvitations) != 1 {
		t.Errorf("accept: %v, %v", got, err)
	}
	if b.cookies[auth.PendingCookie] != "" || b.cookies[auth.InviteCookie] == "" {
		t.Errorf("cookies = %v", b.cookies)
	}
}

func TestGoogle_02AC34_AReturningUserIsFoundByIssuerAndSubject(t *testing.T) {
	// The configured issuer is Google's, so that a token without the scheme is
	// accepted.
	f := newSignInFixtureAt(t, "https://accounts.google.com")
	users := f.count(t, "SELECT count(*) FROM users")
	b := f.browser()
	q := b.consent(t, person{sub: gil.sub, email: "moved@example.com"}, "/")
	f.idp.Claims["iss"] = "accounts.google.com"
	if got := b.callback(t, q).Header.Get("Location"); got != "/" {
		t.Fatalf("sent to %q", got)
	}
	ids := b.viewer(t).GetIdentities()
	if len(ids) != 1 || ids[0].GetProvider() != authv1.Provider_PROVIDER_GOOGLE {
		t.Errorf("identities = %v", ids)
	}

	// The subject of ann's email identity, from Google, is someone else.
	other := f.invited(t)
	if got := other.google(t, person{sub: "ann@example.com", email: "other@example.com"}); got != outcomePage("join") {
		t.Errorf("the same subject under another issuer: %q", got)
	}
	if f.count(t, "SELECT count(*) FROM users") != users {
		t.Error("users were added")
	}
}

// A known user whose Google address is now that of a disabled user signs in.
func TestGoogle_02AC38_ADisabledOwnerOfTheNewAddressDoesNotBlock(t *testing.T) {
	f := newSignInFixture(t)
	b := f.browser()
	if got := b.google(t, person{sub: gil.sub, email: dee.email}); got != "/" {
		t.Errorf("sent to %q", got)
	}
}

func TestGoogle_02AC28_ARefusedCallbackOpensNoSession(t *testing.T) {
	f := newSignInFixture(t)
	for name, change := range map[string]func(*browser, url.Values){
		"wrong state": func(_ *browser, q url.Values) { q.Set("state", "other") },
		"no cookie":   func(b *browser, _ url.Values) { delete(b.cookies, auth.OIDCCookie) },
		"expired":     func(*browser, url.Values) { f.advance(10 * time.Minute) },
	} {
		b := f.browser()
		q := b.consent(t, gil, "/")
		change(b, q)
		if got := b.callback(t, q).Header.Get("Location"); got != outcomePage("failed") {
			t.Errorf("%s: sent to %q", name, got)
		}
		if b.cookies[auth.SessionCookie] != "" || f.count(t, "SELECT count(*) FROM sessions") != 0 {
			t.Errorf("%s: a session was opened", name)
		}
	}
}

func TestGoogle_02AC35_NothingOfGooglesReachesTheBrowserOrTheLogs(t *testing.T) {
	f := newSignInFixture(t)
	b := f.browser()
	q := b.consent(t, gil, "/lists?x=1")
	res := b.callback(t, q)
	if got := res.Header.Get("Location"); got != "/lists?x=1" {
		t.Errorf("sent to %q", got)
	}
	if res.Header.Get("Cache-Control") != "private, no-store" || res.Header.Get("Referrer-Policy") != "same-origin" {
		t.Errorf("headers = %v", res.Header)
	}
	var headers strings.Builder
	if err := res.Header.Write(&headers); err != nil {
		t.Fatal(err)
	}
	secrets := []string{"access-token-1", "refresh-token-1", "eyJ", q.Get("code"), q.Get("state"), gil.email}
	logs := f.logs.String()
	for _, secret := range secrets {
		if strings.Contains(headers.String(), secret) || strings.Contains(logs, secret) {
			t.Errorf("%q is in the headers or the logs: %s %s", secret, headers.String(), logs)
		}
	}
	if !strings.Contains(logs, `"pathway":"google"`) || !strings.Contains(logs, "OUTCOME_SIGNED_IN") {
		t.Errorf("logs = %s", logs)
	}
}

func TestGoogle_02AC31_AnUnreachableProviderLeavesEmailSignInWorking(t *testing.T) {
	f := newSignInFixture(t)
	f.idp.Down = true
	b := f.browser()
	_, err := send(t.Context(), b, f.client.StartGoogleLogin, &authv1.StartGoogleLoginRequest{})
	if connect.CodeOf(err) != connect.CodeUnavailable {
		t.Errorf("err = %v, want unavailable", err)
	}
	if got, err := b.verify(t.Context(), b.askCode(t, "ann@example.com")); err != nil ||
		got != authv1.Outcome_OUTCOME_SIGNED_IN {
		t.Errorf("sign in by code: %v, %v", got, err)
	}
	f.idp.Down = false
	if got := f.browser().google(t, gil); got != "/" {
		t.Errorf("after the provider came back: %q", got)
	}
}

// Until linking exists, an unknown Google account with the address of a user
// gets nothing: rows 1, 3 and 4 fail closed.
func TestGoogle_02AC36_TheAddressOfAUserGivesNoAccess(t *testing.T) {
	f := newSignInFixture(t)
	before := f.count(t, everyRow)
	for _, email := range []string{"ann@example.com", "gil@example.com", "dee@example.com"} {
		for _, invited := range []bool{false, true} {
			b := f.browser()
			if invited {
				b = f.invited(t)
			}
			got := b.google(t, person{sub: "stranger", email: email})
			if got != outcomePage("failed") || b.cookies[auth.SessionCookie] != "" || b.cookies[auth.PendingCookie] != "" {
				t.Errorf("%s, invited %t: %q, cookies %v", email, invited, got, b.cookies)
			}
		}
	}
	if f.count(t, everyRow) != before {
		t.Error("rows were written")
	}
}

func TestGoogle_02AC36_ACallbackReplacesOrDeletesTheOldProof(t *testing.T) {
	f := newSignInFixture(t)
	for name, tc := range map[string]struct {
		next   func(*browser) url.Values
		edit   func(*browser)
		proved bool
	}{
		"refused flow": {next: func(b *browser) url.Values {
			q := b.consent(t, newcomer, "/")
			q.Set("state", "other")
			return q
		}},
		"signed in": {next: func(b *browser) url.Values { return b.consent(t, gil, "/") }},
		"failed":    {next: func(b *browser) url.Values { return b.consent(t, dee, "/") }},
		"unverified": {next: func(b *browser) url.Values {
			return b.consent(t, person{sub: "s", email: "a@example.com", unverified: true}, "/")
		}},
		"no flow of this browser": {
			next:   func(b *browser) url.Values { return b.consent(t, gil, "/") },
			edit:   func(b *browser) { delete(b.cookies, auth.OIDCCookie) },
			proved: true,
		},
	} {
		b := f.invited(t)
		if got := b.google(t, newcomer); got != outcomePage("join") {
			t.Fatalf("%s: first proof: %q", name, got)
		}
		old := b.cookies[auth.PendingCookie]
		q := tc.next(b)
		if tc.edit != nil {
			tc.edit(b)
		}
		b.callback(t, q)
		if got := b.cookies[auth.PendingCookie]; (got == old) != tc.proved || !tc.proved && got != "" {
			t.Errorf("%s: proof kept = %t, cookie %q", name, got == old, got)
		}
	}

	// A new proof takes the place of the old one, in one Set-Cookie.
	b := f.invited(t)
	b.google(t, newcomer)
	res := b.callback(t, b.consent(t, person{sub: "sub-other", email: "other@example.com"}, "/"))
	n := 0
	for _, c := range res.Header.Values("Set-Cookie") {
		if strings.HasPrefix(c, auth.PendingCookie+"=") {
			n++
		}
	}
	if n != 1 || b.cookies[auth.PendingCookie] == "" {
		t.Errorf("%d cookies for the new proof: %v", n, res.Header.Values("Set-Cookie"))
	}
}

func TestGoogle_02AC03_SigningInAgainEndsThePreviousSession(t *testing.T) {
	f := newSignInFixture(t)
	b := f.browser()
	b.google(t, gil)
	old := f.browser()
	old.cookies[auth.SessionCookie] = b.cookies[auth.SessionCookie]
	b.google(t, gil)
	_, err := send(t.Context(), old, f.client.GetViewer, &authv1.GetViewerRequest{})
	if connect.CodeOf(err) != connect.CodeUnauthenticated {
		t.Errorf("the previous session: %v, want unauthenticated", err)
	}
	b.viewer(t)
}
