//go:build integration

package server_test

import (
	"context"
	"fmt"
	"net/http"
	"net/url"
	"regexp"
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
	if f.holder(t, dee.email) != dee.sub || f.holder(t, gil.email) != "none" {
		t.Errorf("dee@ is held by %q, gil@ by %q", f.holder(t, dee.email), f.holder(t, gil.email))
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

// An unknown Google account with the address of a user gets no session and
// writes nothing: rows 1, 3 and 4.
func TestGoogle_02AC36_TheAddressOfAUserGivesNoAccess(t *testing.T) {
	f := newSignInFixture(t)
	before := f.count(t, everyRow)
	for email, tc := range map[string]struct {
		want  string
		proof bool
	}{
		"ann@example.com": {want: "confirm_link", proof: true},
		"gil@example.com": {want: "ask_operator"},
		"dee@example.com": {want: "failed"},
		"dan@example.com": {want: "failed"},
	} {
		for _, invited := range []bool{false, true} {
			b := f.browser()
			if invited {
				b = f.invited(t)
			}
			got := b.google(t, person{sub: "stranger", email: email})
			if got != outcomePage(tc.want) || b.cookies[auth.SessionCookie] != "" ||
				(b.cookies[auth.PendingCookie] != "") != tc.proof {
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

// holder is who holds an address: the subject of each identity of that user
// that references it, or "none".
func (f *signInFixture) holder(t *testing.T, address string) string {
	t.Helper()
	var got string
	if err := f.owner.QueryRow(t.Context(), `SELECT COALESCE(string_agg(i.subject, ',' ORDER BY i.subject COLLATE "C"), 'none')
		FROM verified_addresses a JOIN identities i ON i.verified_email = a.address AND i.user_id = a.user_id
		WHERE a.address = $1`, address).Scan(&got); err != nil {
		t.Fatal(err)
	}
	return got
}

func (f *signInFixture) addresses(t *testing.T) int {
	t.Helper()
	return f.count(t, "SELECT count(*) FROM verified_addresses")
}

func TestGoogle_02AC38_AFreeAddressReplacesTheOldOne(t *testing.T) {
	f := newSignInFixture(t)
	total := f.addresses(t)
	b := f.browser()
	if got := b.google(t, person{sub: gil.sub, email: "Gil.New@Example.com"}); got != "/" {
		t.Fatalf("sent to %q", got)
	}
	if v := b.viewer(t); v.GetAddress() != "gil.new@example.com" {
		t.Errorf("address = %q", v.GetAddress())
	}
	if f.holder(t, "gil.new@example.com") != gil.sub || f.addresses(t) != total {
		t.Errorf("the old address is still there: %d addresses", f.addresses(t))
	}
	if logs := f.logs.String(); !strings.Contains(logs, "address replaced") || strings.Contains(logs, "gil.new@") {
		t.Errorf("logs = %s", logs)
	}
}

func TestGoogle_02AC38_AnUnverifiedOrUnchangedAddressChangesNothing(t *testing.T) {
	f := newSignInFixture(t)
	for name, who := range map[string]person{
		"unverified":   {sub: gil.sub, email: "gil.new@example.com", unverified: true},
		"another case": {sub: gil.sub, email: "GIL@example.com"},
	} {
		if got := f.browser().google(t, who); got != "/" {
			t.Errorf("%s: sent to %q", name, got)
		}
		if f.holder(t, "gil@example.com") != gil.sub || f.holder(t, "gil.new@example.com") != "none" {
			t.Errorf("%s: the address changed", name)
		}
	}
	if strings.Contains(f.logs.String(), "identity changed") {
		t.Errorf("logs = %s", f.logs.String())
	}
}

func TestGoogle_02AC38_AnAddressOfAnotherUserIsNotStored(t *testing.T) {
	f := newSignInFixture(t)
	total := f.addresses(t)
	b := f.browser()
	if got := b.google(t, person{sub: gil.sub, email: "ann@example.com"}); got != "/" {
		t.Fatalf("sent to %q", got)
	}
	v := b.viewer(t)
	if v.GetAddress() != "" || f.holder(t, "ann@example.com") != "ann@example.com" ||
		f.holder(t, "gil@example.com") != "none" || f.addresses(t) != total-1 {
		t.Errorf("address = %q, %d addresses", v.GetAddress(), f.addresses(t))
	}
	logs := f.logs.String()
	ids := regexp.MustCompile(`"level":"WARN".*"user_id":"([0-9a-f-]{36})","owner_user_id":"([0-9a-f-]{36})"`).
		FindStringSubmatch(logs)
	if ids == nil || f.count(t, fmt.Sprintf(`SELECT count(*) FROM identities g, identities a
		WHERE g.subject = 'gil@example.com' AND a.subject = 'ann@example.com'
		AND g.user_id = '%s' AND a.user_id = '%s'`, ids[1], ids[2])) != 1 {
		t.Errorf("no warning with both users: %s", logs)
	}
	if !strings.Contains(logs, "address released") || strings.Contains(logs, "@example.com") {
		t.Errorf("logs = %s", logs)
	}

	// The next sign-in, with a free address, takes it.
	if got := f.browser().google(t, person{sub: gil.sub, email: "gil.new@example.com"}); got != "/" ||
		f.holder(t, "gil.new@example.com") != gil.sub {
		t.Errorf("after the release: %q", got)
	}
}

// The addresses of a user are shared by their identities: one that the email
// identity holds is neither deleted nor foreign.
func TestGoogle_02AC38_TheUsersOwnEmailIdentityKeepsItsAddress(t *testing.T) {
	f := newSignInFixture(t)
	f.exec(t, `INSERT INTO identities (user_id, provider, issuer, subject, verified_email)
		SELECT user_id, 'google', 'https://accounts.google.com', 'ann-google', 'ann@example.com'
		FROM identities WHERE subject = 'ann@example.com'`)
	total := f.addresses(t)
	for _, step := range []struct{ email, annHolds string }{
		{"ann.new@example.com", "ann@example.com"},
		{"ann@example.com", "ann-google,ann@example.com"},
	} {
		if got := f.browser().google(t, person{sub: "ann-google", email: step.email}); got != "/" {
			t.Fatalf("sent to %q", got)
		}
		if got := f.holder(t, "ann@example.com"); got != step.annHolds {
			t.Errorf("after %s: ann@ is held by %q, want %q", step.email, got, step.annHolds)
		}
	}
	if f.addresses(t) != total {
		t.Errorf("%d addresses, want %d", f.addresses(t), total)
	}
}

// Another user takes the address while the sign-in is storing it: the callback
// hits the unique constraint, tries again and finds its owner.
func TestGoogle_02AC38_AnAddressTakenMidSignInIsNotStored(t *testing.T) {
	f := newSignInFixture(t)
	b := f.browser()
	q := b.consent(t, person{sub: gil.sub, email: "new@example.com"}, "/")

	tx, err := f.owner.Begin(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = tx.Rollback(context.Background()) }()
	if _, err := tx.Exec(t.Context(), `WITH u AS (INSERT INTO users DEFAULT VALUES RETURNING id)
		INSERT INTO verified_addresses (address, user_id) SELECT 'new@example.com', id FROM u`); err != nil {
		t.Fatal(err)
	}

	// The request runs in another goroutine, which must not end the test.
	req, err := http.NewRequestWithContext(t.Context(), http.MethodGet,
		f.url+auth.GoogleCallbackPath+"?"+q.Encode(), nil)
	if err != nil {
		t.Fatal(err)
	}
	for name, value := range b.cookies {
		req.AddCookie(&http.Cookie{Name: name, Value: value, Secure: true, HttpOnly: true, SameSite: http.SameSiteLaxMode})
	}
	var location string
	done := make(chan error, 1)
	go func() {
		res, err := noRedirect.Do(req)
		if err == nil {
			location = res.Header.Get("Location")
			err = res.Body.Close()
		}
		done <- err
	}()
	// Commit only once the sign-in waits for this transaction.
	for waiting := 0; waiting == 0; {
		if err := tx.QueryRow(t.Context(), "SELECT count(*) FROM pg_locks WHERE NOT granted").Scan(&waiting); err != nil {
			t.Fatal(err)
		}
		select {
		case err := <-done:
			t.Fatalf("signed in without waiting: %q, %v", location, err)
		case <-time.After(10 * time.Millisecond):
		}
	}
	if err := tx.Commit(t.Context()); err != nil {
		t.Fatal(err)
	}

	if err := <-done; err != nil || location != "/" {
		t.Fatalf("callback: %q, %v", location, err)
	}
	if f.holder(t, gil.email) != "none" || f.holder(t, "new@example.com") != "none" ||
		!strings.Contains(f.logs.String(), "owner_user_id") {
		t.Errorf("gil@ is held by %q; logs = %s", f.holder(t, gil.email), f.logs.String())
	}
	if n := f.count(t, "SELECT count(*) FROM sessions"); n != 1 {
		t.Errorf("%d sessions, want the one of the second try", n)
	}
}

// annAtGoogle is a Google account, unknown to the app, of the address of ann's
// email identity.
var annAtGoogle = person{sub: "sub-ann", email: "Ann@Example.com"}

const (
	googleIdentities = "SELECT count(*) FROM identities WHERE provider = 'google'"
	sessionCount     = "SELECT count(*) FROM sessions"
)

// newClient is a browser of a client of its own, so that the send limits of one
// do not reach the others.
func (f *signInFixture) newClient() *browser {
	f.clients++
	b := f.browser()
	b.ip = fmt.Sprintf("192.0.2.%d", f.clients)
	return b
}

// linking is a browser that waits to confirm the link of annAtGoogle, with the
// code that was mailed for it.
func (f *signInFixture) linking(t *testing.T) (*browser, string) {
	t.Helper()
	b := f.newClient()
	if got := b.google(t, annAtGoogle); got != outcomePage("confirm_link") {
		t.Fatalf("sent to %q", got)
	}
	return b, b.askCode(t, "")
}

func TestGoogle_02AC36_AnOwnerWithBothIdentitiesMayStillUseACode(t *testing.T) {
	f := newSignInFixture(t)
	f.exec(t, `INSERT INTO identities (user_id, provider, issuer, subject, verified_email)
		SELECT user_id, 'google', 'https://accounts.google.com', 'ann-google', 'ann@example.com'
		FROM identities WHERE subject = 'ann@example.com'`)
	b := f.browser()
	if got := b.google(t, annAtGoogle); got != outcomePage("ask_operator_or_code") || b.cookies[auth.PendingCookie] != "" {
		t.Errorf("sent to %q, cookies %v", got, b.cookies)
	}
}

func TestGoogle_02AC37_AConfirmedLinkSignsInWithBoth(t *testing.T) {
	f := newSignInFixture(t)
	before := f.count(t, googleIdentities)
	b := f.browser()
	b.google(t, annAtGoogle)
	if o := b.options(t); o.GetPendingStep() != authv1.PendingStep_PENDING_STEP_CONFIRM_LINK {
		t.Errorf("options = %v", o)
	}
	// The address of the request is not looked at.
	code := b.askCode(t, "someone.else@example.com")
	if mails := f.mails.sent(); mails[len(mails)-1].To != "ann@example.com" {
		t.Errorf("mailed to %q", mails[len(mails)-1].To)
	}
	if f.count(t, googleIdentities) != before || f.count(t, sessionCount) != 0 {
		t.Error("linked before the code was verified")
	}
	got, err := b.verify(t.Context(), code)
	if err != nil || got != authv1.Outcome_OUTCOME_SIGNED_IN {
		t.Fatalf("verify: %v, %v", got, err)
	}
	if b.cookies[auth.PendingCookie] != "" || b.cookies[auth.OTPCookie] != "" {
		t.Errorf("cookies = %v", b.cookies)
	}
	v := b.viewer(t)
	if len(v.GetIdentities()) != 2 || v.GetFreshUntil() == nil {
		t.Errorf("viewer = %v", v)
	}
	if !strings.Contains(f.logs.String(), "google linked") || strings.Contains(f.logs.String(), "@example.com") {
		t.Errorf("logs = %s", f.logs.String())
	}
	if to := f.browser().google(t, annAtGoogle); to != "/" {
		t.Errorf("the next Google sign-in went to %q", to)
	}
}

func TestGoogle_02AC37_NothingElseLinks(t *testing.T) {
	f := newSignInFixture(t)
	f.exec(t, `WITH u AS (INSERT INTO users DEFAULT VALUES RETURNING id),
		a AS (INSERT INTO verified_addresses (address, user_id) SELECT 'bob@example.com', id FROM u),
		m AS (INSERT INTO memberships (user_id, family_id, role, display_name)
			SELECT u.id, f.id, 'member', 'Bob' FROM u, families f)
		INSERT INTO identities (user_id, provider, issuer, subject, verified_email)
		SELECT id, 'email', 'urn:giftlist:email-otp', 'bob@example.com', 'bob@example.com' FROM u`)
	before := f.count(t, everyRow)

	for name, attempt := range map[string]func() (*browser, string){
		"a wrong code": func() (*browser, string) {
			b, code := f.linking(t)
			return b, wrong(code)
		},
		"a sign-in code": func() (*browser, string) {
			signIn := f.newClient().askCode(t, "ann@example.com")
			b, code := f.linking(t)
			if signIn == code {
				signIn = wrong(code)
			}
			return b, signIn
		},
		"a session": func() (*browser, string) {
			b, code := f.linking(t)
			other := f.newClient()
			other.google(t, gil)
			f.exec(t, "UPDATE sessions SET user_agent = 'other'")
			b.cookies[auth.SessionCookie] = other.cookies[auth.SessionCookie]
			return b, code
		},
		"no proof": func() (*browser, string) {
			b, code := f.linking(t)
			delete(b.cookies, auth.PendingCookie)
			return b, code
		},
		"a proof of another address": func() (*browser, string) {
			b, code := f.linking(t)
			if got := b.google(t, person{sub: "sub-bob", email: "bob@example.com"}); got != outcomePage("confirm_link") {
				t.Fatalf("the second proof: %q", got)
			}
			return b, code
		},
	} {
		b, code := attempt()
		sessions := f.count(t, sessionCount)
		_, err := b.verify(t.Context(), code)
		refused(t, name, err)
		if f.count(t, everyRow) != before || f.count(t, sessionCount) != sessions {
			t.Fatalf("%s: something was written", name)
		}
	}

	// Without the code there is nothing to accept either.
	f.exec(t, "DELETE FROM sessions")
	b := f.invited(t)
	b.google(t, annAtGoogle)
	if _, err := b.accept(t.Context(), "Ann"); connect.CodeOf(err) != connect.CodeUnauthenticated {
		t.Errorf("accept with a link proof: %v", err)
	}
	if f.count(t, everyRow) != before || f.count(t, sessionCount) != 0 {
		t.Error("accepting wrote something")
	}
}

func TestGoogle_02AC37_AChangeSinceTheProofIsRefused(t *testing.T) {
	for name, change := range map[string]string{
		"owner disabled": `UPDATE users SET disabled_at = now() WHERE id =
			(SELECT user_id FROM identities WHERE subject = 'ann@example.com')`,
		"owner linked": `INSERT INTO identities (user_id, provider, issuer, subject, verified_email)
			SELECT user_id, 'google', 'https://accounts.google.com', 'another', NULL
			FROM identities WHERE subject = 'ann@example.com'`,
		"address released": `DELETE FROM identities WHERE subject = 'ann@example.com';
			DELETE FROM verified_addresses WHERE address = 'ann@example.com'`,
		"subject taken": `UPDATE identities SET subject = 'sub-ann' WHERE subject = 'gil@example.com'`,
	} {
		f := newSignInFixture(t)
		b, code := f.linking(t)
		f.exec(t, change)
		before := f.count(t, everyRow)
		got, err := b.verify(t.Context(), code)
		if err != nil || got != authv1.Outcome_OUTCOME_FAILED {
			t.Errorf("%s: %v, %v", name, got, err)
		}
		if f.count(t, everyRow) != before || f.count(t, sessionCount) != 0 || b.cookies[auth.PendingCookie] != "" {
			t.Errorf("%s: something stayed: %v", name, b.cookies)
		}
		if f.count(t, "SELECT count(*) FROM login_codes") != 0 {
			t.Errorf("%s: the code is still there", name)
		}
	}
}

func TestGoogle_02AC37_ALinkCodeUsesTheSignInBudgetOnly(t *testing.T) {
	f := newSignInFixture(t)
	b := f.invited(t)
	b.google(t, annAtGoogle)
	b.askCode(t, "")
	b.askCode(t, "")
	for query, want := range map[string]int{
		"SELECT count(*) FROM code_sends WHERE kind = 'sign_in' AND address = 'ann@example.com'": 2,
		"SELECT count(*) FROM login_codes WHERE purpose = 'link'":                                1,
		"SELECT codes_sent FROM invitations":                                                     0,
	} {
		if got := f.count(t, query); got != want {
			t.Errorf("%s = %d, want %d", query, got, want)
		}
	}
}

// A session takes precedence over a pending link.
func TestGoogle_02AC37_ASignedInBrowserAsksForItsOwnAddress(t *testing.T) {
	f := newSignInFixture(t)
	b := f.browser()
	if got := b.google(t, gil); got != "/" {
		t.Fatalf("sent to %q", got)
	}
	b.google(t, annAtGoogle)
	b.askCode(t, "ann@example.com")
	if n := f.count(t, "SELECT count(*) FROM login_codes WHERE purpose = 'sign_in'"); n != 1 {
		t.Errorf("%d sign-in codes", n)
	}
}

// A sign-in code asked for before the link proof is of its own flow: it signs
// in by email and links nothing.
func TestGoogle_02AC37_ASignInCodeLinksNothing(t *testing.T) {
	f := newSignInFixture(t)
	before := f.count(t, googleIdentities)
	b := f.browser()
	code := b.askCode(t, "ann@example.com")
	if got := b.google(t, annAtGoogle); got != outcomePage("confirm_link") {
		t.Fatalf("sent to %q", got)
	}
	got, err := b.verify(t.Context(), code)
	if err != nil || got != authv1.Outcome_OUTCOME_SIGNED_IN || f.count(t, googleIdentities) != before {
		t.Errorf("verify: %v, %v; %d Google identities", got, err, f.count(t, googleIdentities))
	}
}

func TestGoogle_02AC37_ADisabledOwnerIsSentNoCode(t *testing.T) {
	f := newSignInFixture(t)
	b, _ := f.linking(t)
	f.exec(t, `UPDATE users SET disabled_at = now() WHERE id =
		(SELECT user_id FROM identities WHERE subject = 'ann@example.com')`)
	sends := f.count(t, "SELECT count(*) FROM code_sends")
	if b.sends(t, "") || f.count(t, "SELECT count(*) FROM code_sends") != sends || b.cookies[auth.OTPCookie] == "" {
		t.Errorf("a code was sent or counted; cookies %v", b.cookies)
	}
}

// The subject is taken while the link is being written: it hits the unique
// constraint, tries again and refuses.
func TestGoogle_02AC37_ASubjectTakenMidLinkIsRefused(t *testing.T) {
	f := newSignInFixture(t)
	b, code := f.linking(t)

	tx, err := f.owner.Begin(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = tx.Rollback(context.Background()) }()
	if _, err := tx.Exec(t.Context(), `WITH u AS (INSERT INTO users DEFAULT VALUES RETURNING id)
		INSERT INTO identities (user_id, provider, issuer, subject)
		SELECT id, 'google', 'https://accounts.google.com', 'sub-ann' FROM u`); err != nil {
		t.Fatal(err)
	}

	var outcome authv1.Outcome
	done := make(chan error, 1)
	go func() {
		var err error
		outcome, err = b.verify(t.Context(), code)
		done <- err
	}()
	// Commit only once the link waits for this transaction.
	for waiting := 0; waiting == 0; {
		if err := tx.QueryRow(t.Context(), "SELECT count(*) FROM pg_locks WHERE NOT granted").Scan(&waiting); err != nil {
			t.Fatal(err)
		}
		select {
		case err := <-done:
			t.Fatalf("verified without waiting: %v, %v", outcome, err)
		case <-time.After(10 * time.Millisecond):
		}
	}
	if err := tx.Commit(t.Context()); err != nil {
		t.Fatal(err)
	}

	if err := <-done; err != nil || outcome != authv1.Outcome_OUTCOME_FAILED || f.count(t, sessionCount) != 0 {
		t.Errorf("verify: %v, %v", outcome, err)
	}
}

// A request that gets no code keeps the live code of this browser for the same
// address, also when a link has since come to wait: it still signs in by email
// and links nothing.
func TestGoogle_02AC37_ALinkRequestOverTheLimitKeepsTheSignInCode(t *testing.T) {
	f := newSignInFixture(t)
	before := f.count(t, googleIdentities)
	b := f.newClient()
	b.askCode(t, "ann@example.com")
	b.askCode(t, "ann@example.com")
	code := b.askCode(t, "ann@example.com")
	if got := b.google(t, annAtGoogle); got != outcomePage("confirm_link") {
		t.Fatalf("sent to %q", got)
	}
	if b.sends(t, "") {
		t.Fatal("a code over the limit was sent")
	}
	got, err := b.verify(t.Context(), code)
	if err != nil || got != authv1.Outcome_OUTCOME_SIGNED_IN || f.count(t, googleIdentities) != before {
		t.Errorf("verify: %v, %v", got, err)
	}
}
