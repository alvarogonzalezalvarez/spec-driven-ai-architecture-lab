//go:build integration

package server_test

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"regexp"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"connectrpc.com/connect"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/alvarogonzalezalvarez/spec-driven-ai-architecture-lab/internal/auth"
	"github.com/alvarogonzalezalvarez/spec-driven-ai-architecture-lab/internal/auth/fakeoidc"
	"github.com/alvarogonzalezalvarez/spec-driven-ai-architecture-lab/internal/family"
	authv1 "github.com/alvarogonzalezalvarez/spec-driven-ai-architecture-lab/internal/gen/proto/giftlist/auth/v1"
	"github.com/alvarogonzalezalvarez/spec-driven-ai-architecture-lab/internal/gen/proto/giftlist/auth/v1/authv1connect"
	"github.com/alvarogonzalezalvarez/spec-driven-ai-architecture-lab/internal/gen/proto/giftlist/family/v1/familyv1connect"
	"github.com/alvarogonzalezalvarez/spec-driven-ai-architecture-lab/internal/mail"
	"github.com/alvarogonzalezalvarez/spec-driven-ai-architecture-lab/internal/migrate"
	"github.com/alvarogonzalezalvarez/spec-driven-ai-architecture-lab/internal/server"
	"github.com/alvarogonzalezalvarez/spec-driven-ai-architecture-lab/internal/testdb"
)

// outbox records the codes instead of sending them.
type outbox struct {
	mu    sync.Mutex
	codes []mail.Code
}

func (o *outbox) SendCode(c mail.Code) {
	o.mu.Lock()
	defer o.mu.Unlock()
	o.codes = append(o.codes, c)
}

func (o *outbox) sent() []mail.Code {
	o.mu.Lock()
	defer o.mu.Unlock()
	return slices.Clone(o.codes)
}

const (
	inviteLink = "the-invitation-link"
	codeKey    = "hhhhhhhhhhhhhhhhhhhhhhhhhhhhhhhh"
)

// signInFixture has a family with a pending invitation and these users:
// ann@ (email identity), dan@ (the same, disabled), gil@ (Google only) and
// dee@ (Google only, disabled).
type signInFixture struct {
	url      string
	client   authv1connect.AuthServiceClient
	family   familyv1connect.FamilyServiceClient
	sessions *auth.Sessions
	owner    *pgx.Conn
	mails    *outbox
	logs     *bytes.Buffer
	idp      *fakeoidc.Provider
	// clients counts the browsers that have a client address of their own.
	clients int

	mu  sync.Mutex
	now time.Time
}

func (f *signInFixture) clock() time.Time {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.now
}

func (f *signInFixture) advance(d time.Duration) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.now = f.now.Add(d)
}

func (f *signInFixture) exec(t *testing.T, sql string, args ...any) {
	t.Helper()
	if _, err := f.owner.Exec(t.Context(), sql, args...); err != nil {
		t.Fatalf("%s: %v", sql, err)
	}
}

func (f *signInFixture) count(t *testing.T, sql string) int {
	t.Helper()
	var n int
	if err := f.owner.QueryRow(t.Context(), sql).Scan(&n); err != nil {
		t.Fatalf("%s: %v", sql, err)
	}
	return n
}

// testIssuer is where the fake provider is discovered: not Google's, so that
// the stored issuer cannot be a copy of the configured one.
const testIssuer = "https://idp.example.test"

// appURL is the public origin of the fixture.
const appURL = "https://app.example.test"

func newSignInFixture(t *testing.T) *signInFixture {
	t.Helper()
	return newSignInFixtureAt(t, testIssuer)
}

// newSignInFixtureAt is newSignInFixture with another issuer of the fake
// provider.
func newSignInFixtureAt(t *testing.T, issuer string) *signInFixture {
	t.Helper()
	return newSignInFixtureWith(t, issuer, fakeoidc.New)
}

// newSignInFixtureWith is the fixture with the Google pathway of issuer. fake
// stands in for the provider; nil means a real one listens there.
func newSignInFixtureWith(
	t *testing.T, issuer string, fake func(*testing.T, string, func() time.Time) *fakeoidc.Provider,
) *signInFixture {
	t.Helper()
	d := testdb.Start(t)
	if err := migrate.Run(t.Context(), d.OwnerDSN(), "up", io.Discard); err != nil {
		t.Fatalf("migrate up: %v", err)
	}
	f := &signInFixture{
		owner: d.Owner(t), mails: &outbox{}, logs: &bytes.Buffer{},
		now: time.Now().UTC().Truncate(time.Second),
	}
	f.exec(t, "INSERT INTO families (name) VALUES ('The Lees')")
	hash := sha256.Sum256([]byte(inviteLink))
	f.exec(t, `INSERT INTO invitations (family_id, role, token_hash, expires_at)
		SELECT id, 'member', $1, now() + interval '14 days' FROM families`, hash[:])
	for _, u := range []struct {
		address, provider string
		disabled          bool
	}{
		{"ann@example.com", "email", false}, {"dan@example.com", "email", true},
		{"gil@example.com", "google", false}, {"dee@example.com", "google", true},
	} {
		f.exec(t, `WITH u AS (INSERT INTO users (disabled_at) VALUES (CASE WHEN $3 THEN now() END) RETURNING id),
			a AS (INSERT INTO verified_addresses (address, user_id) SELECT $1, id FROM u),
			m AS (INSERT INTO memberships (user_id, family_id, role, display_name)
				SELECT u.id, f.id, 'member', $1 FROM u, families f)
			INSERT INTO identities (user_id, provider, issuer, subject, verified_email)
			SELECT id, $2, CASE WHEN $2 = 'email' THEN 'urn:giftlist:email-otp' ELSE 'https://accounts.google.com' END,
				$1, $1 FROM u`, u.address, u.provider, u.disabled)
	}

	pool, err := pgxpool.New(t.Context(), d.AppDSN())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	sealer, err := auth.NewSealer(bytes.Repeat([]byte("c"), 32), f.clock)
	if err != nil {
		t.Fatal(err)
	}
	logger := slog.New(slog.NewJSONHandler(f.logs, nil))
	sessions := auth.NewSessions(pool, logger, f.clock)
	invites := auth.NewInvites(pool, sealer, logger, f.clock)
	f.sessions = sessions
	var providerClient *http.Client
	if fake != nil {
		f.idp = fake(t, issuer, f.clock)
		providerClient = f.idp.Client()
	}
	google := auth.NewGoogle(auth.GoogleConfig{
		ClientID: fakeoidc.ClientID, ClientSecret: fakeoidc.ClientSecret, Issuer: issuer,
		RedirectURL: appURL + auth.GoogleCallbackPath, HTTPClient: providerClient,
	}, sealer, f.clock)
	signIn := auth.NewSignIn(appURL, pool, sealer, []byte(codeKey), f.mails, google, sessions, invites, logger, f.clock)
	ts := httptest.NewServer(server.NewHandler(server.Deps{
		Health: okService(), Auth: auth.NewService(sessions, signIn, logger), Sessions: sessions,
		Family: family.NewService(pool, sessions, invites, appURL, logger), Invites: invites, Google: signIn, Logger: logger, Static: spaFS(), Now: f.clock,
		// The test is its own proxy, so that it can name the client.
		TrustedProxy: netip.MustParsePrefix("127.0.0.0/8"),
	}))
	t.Cleanup(ts.Close)
	f.url = ts.URL
	f.client = authv1connect.NewAuthServiceClient(ts.Client(), ts.URL)
	f.family = familyv1connect.NewFamilyServiceClient(ts.Client(), ts.URL)
	return f
}

// browser keeps the cookies of one browser.
type browser struct {
	f       *signInFixture
	cookies map[string]string
	// ip is the client that the limits see; empty is the test's own.
	ip string
	// userAgent is sent with the calls when set.
	userAgent string
}

func (f *signInFixture) browser() *browser { return &browser{f: f, cookies: map[string]string{}} }

// invited is a browser that opened the invitation link.
func (f *signInFixture) invited(t *testing.T) *browser {
	t.Helper()
	b := f.browser()
	b.keep(getPage(t, f.url+"/invite/"+inviteLink).header)
	if b.cookies[auth.InviteCookie] == "" {
		t.Fatal("no invitation cookie")
	}
	return b
}

func (b *browser) keep(h http.Header) {
	for name, c := range setCookies(h) {
		if c.MaxAge < 0 {
			delete(b.cookies, name)
		} else {
			b.cookies[name] = c.Value
		}
	}
}

func (b *browser) clone() *browser {
	other := b.f.browser()
	for k, v := range b.cookies {
		other.cookies[k] = v
	}
	return other
}

// send makes one call with the browser's cookies and keeps those it returns.
func send[Req, Res any](
	ctx context.Context, b *browser,
	method func(context.Context, *connect.Request[Req]) (*connect.Response[Res], error), msg *Req,
) (*connect.Response[Res], error) {
	req := connect.NewRequest(msg)
	req.Header().Set("Origin", b.f.url)
	if b.ip != "" {
		req.Header().Set("CF-Connecting-IP", b.ip)
	}
	if b.userAgent != "" {
		req.Header().Set("User-Agent", b.userAgent)
	}
	var pairs []string
	for name, value := range b.cookies {
		pairs = append(pairs, name+"="+value)
	}
	req.Header().Set("Cookie", strings.Join(pairs, "; "))
	res, err := method(ctx, req)
	if err == nil {
		b.keep(res.Header())
	}
	return res, err
}

func (b *browser) ask(t *testing.T, address string) http.Header {
	t.Helper()
	res, err := send(t.Context(), b, b.f.client.StartEmailCode, &authv1.StartEmailCodeRequest{Address: address})
	if err != nil {
		t.Fatalf("StartEmailCode: %v", err)
	}
	return res.Header()
}

// askCode asks for a code and returns the one that was mailed.
func (b *browser) askCode(t *testing.T, address string) string {
	t.Helper()
	before := len(b.f.mails.sent())
	b.ask(t, address)
	codes := b.f.mails.sent()
	if len(codes) != before+1 {
		t.Fatalf("%s: %d codes mailed, want 1", address, len(codes)-before)
	}
	return codes[before].Code
}

func (b *browser) verify(ctx context.Context, code string) (authv1.Outcome, error) {
	res, err := send(ctx, b, b.f.client.VerifyEmailCode, &authv1.VerifyEmailCodeRequest{Code: code})
	if err != nil {
		return 0, err
	}
	return res.Msg.GetOutcome(), nil
}

func (b *browser) options(t *testing.T) *authv1.GetSignInOptionsResponse {
	t.Helper()
	res, err := send(t.Context(), b, b.f.client.GetSignInOptions, &authv1.GetSignInOptionsRequest{})
	if err != nil {
		t.Fatalf("GetSignInOptions: %v", err)
	}
	return res.Msg
}

func wrong(code string) string {
	if code[0] == '0' {
		return "1" + code[1:]
	}
	return "0" + code[1:]
}

func refused(t *testing.T, what string, err error) {
	t.Helper()
	if connect.CodeOf(err) != connect.CodeInvalidArgument || !strings.HasSuffix(err.Error(), auth.ErrCode.Error()) {
		t.Errorf("%s: err = %v, want the one refusal", what, err)
	}
}

func TestSignIn_02AC25_EachSituationHasItsOutcome(t *testing.T) {
	f := newSignInFixture(t)
	outcome := func(b *browser, address string) authv1.Outcome {
		t.Helper()
		got, err := b.verify(t.Context(), b.askCode(t, address))
		if err != nil {
			t.Fatalf("%s: %v", address, err)
		}
		if b.cookies[auth.OTPCookie] != "" {
			t.Errorf("%s: the code cookie was not cleared", address)
		}
		return got
	}

	ann := f.invited(t)
	if got := outcome(ann, "  Ann@Example.com "); got != authv1.Outcome_OUTCOME_SIGNED_IN {
		t.Errorf("known identity: %v", got)
	}
	res, err := send(t.Context(), ann, f.client.GetViewer, &authv1.GetViewerRequest{})
	if err != nil {
		t.Fatalf("GetViewer: %v", err)
	}
	identities := res.Msg.GetIdentities()
	if res.Msg.GetAddress() != "ann@example.com" || len(identities) != 1 ||
		identities[0].GetProvider() != authv1.Provider_PROVIDER_EMAIL {
		t.Errorf("viewer = %v", res.Msg)
	}
	if got, want := res.Msg.GetFreshUntil().AsTime(), f.clock().Add(10*time.Minute); !got.Equal(want) {
		t.Errorf("fresh until %v, want %v", got, want)
	}
	if o := ann.options(t); o.GetInvitationFamilyName() != "The Lees" || o.GetPendingStep() != 0 {
		t.Errorf("signed in with an invitation: %v", o)
	}

	for name, tc := range map[string]struct {
		address string
		want    authv1.Outcome
	}{
		"disabled identity":            {"dan@example.com", authv1.Outcome_OUTCOME_FAILED},
		"disabled owner":               {"dee@example.com", authv1.Outcome_OUTCOME_FAILED},
		"owner without email identity": {"gil@example.com", authv1.Outcome_OUTCOME_USE_GOOGLE},
	} {
		b := f.invited(t)
		if got := outcome(b, tc.address); got != tc.want {
			t.Errorf("%s: %v, want %v", name, got, tc.want)
		}
		if b.cookies[auth.SessionCookie] != "" || b.cookies[auth.PendingCookie] != "" {
			t.Errorf("%s: left a session or a proof", name)
		}
	}

	users := f.count(t, "SELECT count(*) FROM users")
	join := f.invited(t)
	if name := join.options(t).GetInvitationFamilyName(); name != "" {
		t.Errorf("a stranger sees the family name %q", name)
	}
	if got := outcome(join, "new@example.com"); got != authv1.Outcome_OUTCOME_JOIN {
		t.Errorf("valid invitation: %v", got)
	}
	o := join.options(t)
	if o.GetPendingStep() != authv1.PendingStep_PENDING_STEP_JOIN || o.GetInvitationFamilyName() != "The Lees" {
		t.Errorf("after the proof: %v", o)
	}
	if join.cookies[auth.SessionCookie] != "" || f.count(t, "SELECT count(*) FROM users") != users {
		t.Error("the proof alone made a user or a session")
	}

	// The proof outlives the invitation: nothing is left to do with it.
	f.exec(t, "UPDATE invitations SET accepted_at = now()")
	if o := join.options(t); o.GetPendingStep() != 0 || o.GetInvitationPending() {
		t.Errorf("proof without a pending invitation: %v", o)
	}
	f.exec(t, "UPDATE invitations SET accepted_at = NULL")

	// A browser that asked while invited, whose invitation is then revoked.
	late := f.invited(t)
	code := late.askCode(t, "late@example.com")
	f.exec(t, "UPDATE invitations SET revoked_at = now()")
	// It gets no new code, and the one it holds keeps working.
	late.ask(t, "late@example.com")
	if got, err := late.verify(t.Context(), code); err != nil || got != authv1.Outcome_OUTCOME_NEEDS_INVITATION {
		t.Errorf("revoked invitation: %v, %v", got, err)
	}
	if late.cookies[auth.InviteCookie] != "" {
		t.Error("the dead invitation cookie was kept")
	}

	logs := f.logs.String()
	if !strings.Contains(logs, "OUTCOME_SIGNED_IN") || strings.Contains(logs, "@example.com") ||
		strings.Contains(logs, inviteLink) || strings.Contains(logs, code) {
		t.Errorf("logs = %s", logs)
	}
}

func TestSignIn_02AC20_ARequestWithoutACodeLooksTheSame(t *testing.T) {
	f := newSignInFixture(t)
	shape := func(h http.Header) string {
		var out []string
		for _, c := range setCookies(h) {
			out = append(out, fmt.Sprintf("%s %d %d %s %v %v %d", c.Name, len(c.Value), c.MaxAge, c.Path, c.Secure, c.HttpOnly, c.SameSite))
		}
		slices.Sort(out)
		return strings.Join(out, ";")
	}
	// Addresses of the same length, so that the cookies can be compared by size.
	with, without := f.browser(), f.browser()
	got, not := shape(with.ask(t, "ann@example.com")), shape(without.ask(t, "bob@example.com"))
	if got != not || got == "" {
		t.Errorf("cookies differ: %q and %q", got, not)
	}
	if codes := f.mails.sent(); len(codes) != 1 || codes[0].To != "ann@example.com" || codes[0].UserID == "" {
		t.Errorf("mailed %v, want one to ann", codes)
	}
	if n := f.count(t, "SELECT count(*) FROM login_codes"); n != 1 {
		t.Errorf("%d codes stored, want 1", n)
	}
	// The request without a code counts against nothing (AC-19).
	if n := f.count(t, "SELECT count(*) FROM code_sends"); n != 1 {
		t.Errorf("%d sends counted, want 1", n)
	}
	if a := without.options(t).GetCodeAddress(); a != "bob@example.com" {
		t.Errorf("code address = %q", a)
	}
	for name, b := range map[string]*browser{"with a code": with, "without": without} {
		start := time.Now()
		_, err := b.verify(t.Context(), "no code")
		refused(t, name, err)
		if took := time.Since(start); took < 250*time.Millisecond {
			t.Errorf("%s: verification answered in %v", name, took)
		}
		start = time.Now()
		b.ask(t, "bob@example.com")
		if took := time.Since(start); took < 250*time.Millisecond {
			t.Errorf("%s: request answered in %v", name, took)
		}
	}
	if logs := f.logs.String(); !strings.Contains(logs, "sign-in failed") || strings.Contains(logs, "@example.com") {
		t.Errorf("logs = %s", logs)
	}
}

func TestSignIn_02AC15_OnlyTheHMACOfAnEightDigitCodeIsStored(t *testing.T) {
	f := newSignInFixture(t)
	code := f.browser().askCode(t, "ann@example.com")
	if !regexp.MustCompile(`^[0-9]{8}$`).MatchString(code) {
		t.Errorf("code = %q", code)
	}
	var flowID [16]byte
	var purpose string
	var stored []byte
	if err := f.owner.QueryRow(t.Context(), "SELECT flow_id, purpose, mac FROM login_codes").
		Scan(&flowID, &purpose, &stored); err != nil {
		t.Fatal(err)
	}
	h := hmac.New(sha256.New, []byte(codeKey))
	h.Write(flowID[:])
	h.Write([]byte(purpose + "\x00" + code))
	if !hmac.Equal(stored, h.Sum(nil)) {
		t.Error("the stored value is not the HMAC of flow ID, purpose and code")
	}
	var row string
	if err := f.owner.QueryRow(t.Context(), "SELECT c::text FROM login_codes c").Scan(&row); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(row, code) {
		t.Errorf("the row holds the code: %s", row)
	}
}

func TestSignIn_02AC16_ACodeWorksOnceAndForTenMinutes(t *testing.T) {
	f := newSignInFixture(t)

	late := f.browser()
	code := late.askCode(t, "ann@example.com")
	f.advance(10 * time.Minute)
	_, err := late.verify(t.Context(), code)
	refused(t, "after 10 minutes", err)

	// The stored expiry holds on its own: a request that gets no code seals the
	// cookie of a live one again, for another ten minutes.
	stored := f.browser()
	code = stored.askCode(t, "ann@example.com")
	f.exec(t, "UPDATE login_codes SET expires_at = $1", f.clock())
	_, err = stored.verify(t.Context(), code)
	refused(t, "an expired row", err)

	b := f.browser()
	code = b.askCode(t, "ann@example.com")
	f.advance(10*time.Minute - time.Second)
	// The same browser, submitting several times at once.
	copies := []*browser{b.clone(), b.clone(), b.clone(), b.clone()}
	errs := make([]error, len(copies))
	var wg sync.WaitGroup
	for i, c := range copies {
		wg.Go(func() { _, errs[i] = c.verify(t.Context(), code) })
	}
	wg.Wait()
	successes := 0
	for _, err := range errs {
		if err == nil {
			successes++
		} else {
			refused(t, "concurrent use", err)
		}
	}
	if successes != 1 {
		t.Errorf("%d of %d succeeded, want 1", successes, len(copies))
	}
	_, err = b.verify(t.Context(), code)
	refused(t, "second use", err)
}

func TestSignIn_02AC17_ACodeIsBoundToItsBrowser(t *testing.T) {
	f := newSignInFixture(t)
	asker, other := f.browser(), f.browser()
	code := asker.askCode(t, "ann@example.com")

	_, err := other.verify(t.Context(), code)
	refused(t, "a browser without cookie", err)
	other.askCode(t, "ann@example.com")
	_, err = other.verify(t.Context(), code)
	refused(t, "a browser with its own code", err)

	if got, err := asker.verify(t.Context(), code); err != nil || got != authv1.Outcome_OUTCOME_SIGNED_IN {
		t.Errorf("the asker: %v, %v", got, err)
	}
}

func TestSignIn_02AC18_FiveWrongAttemptsEndACode(t *testing.T) {
	f := newSignInFixture(t)
	b := f.browser()
	code := b.askCode(t, "ann@example.com")

	copies := make([]*browser, 12)
	for i := range copies {
		copies[i] = b.clone()
	}
	var wg sync.WaitGroup
	for _, c := range copies {
		wg.Go(func() {
			_, err := c.verify(t.Context(), wrong(code))
			refused(t, "wrong code", err)
		})
	}
	wg.Wait()
	if n := f.count(t, "SELECT attempts FROM login_codes"); n != 5 {
		t.Errorf("%d attempts evaluated, want 5", n)
	}
	_, err := b.verify(t.Context(), code)
	refused(t, "the right code after five wrong ones", err)

	code = b.askCode(t, "ann@example.com")
	if got, err := b.verify(t.Context(), code); err != nil || got != authv1.Outcome_OUTCOME_SIGNED_IN {
		t.Errorf("a new code: %v, %v", got, err)
	}
}

func TestSignIn_02AC23_AskingAgainOnlyEndsTheSameBrowsersCode(t *testing.T) {
	f := newSignInFixture(t)
	first, second := f.browser(), f.browser()
	old := first.askCode(t, "ann@example.com")
	theirs := second.askCode(t, "ann@example.com")
	stale := first.clone()
	first.askCode(t, "ann@example.com")

	_, err := stale.verify(t.Context(), old)
	refused(t, "the replaced code", err)
	if _, err := second.verify(t.Context(), theirs); err != nil {
		t.Errorf("the other browser's code: %v", err)
	}
}

func TestSignIn_02AC22_TheAddressIsCheckedAndRepeated(t *testing.T) {
	f := newSignInFixture(t)
	b := f.browser()
	_, err := send(t.Context(), b, f.client.StartEmailCode,
		&authv1.StartEmailCodeRequest{Address: "ann\u200b@example.com"})
	if connect.CodeOf(err) != connect.CodeInvalidArgument || len(f.mails.sent()) != 0 {
		t.Errorf("unprintable address: err = %v, mailed %d", err, len(f.mails.sent()))
	}
	if a := b.options(t).GetCodeAddress(); a != "" {
		t.Errorf("code address before asking = %q", a)
	}
	b.ask(t, " Ann@Example.com")
	if a := b.options(t).GetCodeAddress(); a != "ann@example.com" {
		t.Errorf("code address = %q", a)
	}
}

func TestSignIn_02AC27_TheLocaleChoosesTheLanguage(t *testing.T) {
	f := newSignInFixture(t)
	for locale, want := range map[authv1.Locale]mail.Language{
		authv1.Locale_LOCALE_UNSPECIFIED: mail.Spanish,
		authv1.Locale_LOCALE_ES:          mail.Spanish,
		authv1.Locale_LOCALE_EN:          mail.English,
	} {
		if _, err := send(t.Context(), f.browser(), f.client.StartEmailCode,
			&authv1.StartEmailCodeRequest{Address: "ann@example.com", Locale: locale}); err != nil {
			t.Fatal(err)
		}
		codes := f.mails.sent()
		if got := codes[len(codes)-1].Language; got != want {
			t.Errorf("%v: language = %v, want %v", locale, got, want)
		}
	}
}

func (b *browser) accept(ctx context.Context, name string) (authv1.Outcome, error) {
	res, err := send(ctx, b, b.f.client.AcceptInvitation, &authv1.AcceptInvitationRequest{DisplayName: name})
	if err != nil {
		return 0, err
	}
	return res.Msg.GetOutcome(), nil
}

// proved is an invited browser that verified a code sent to address.
func (f *signInFixture) proved(t *testing.T, address string) *browser {
	t.Helper()
	b := f.invited(t)
	got, err := b.verify(t.Context(), b.askCode(t, address))
	if err != nil || got != authv1.Outcome_OUTCOME_JOIN {
		t.Fatalf("%s: %v, %v", address, got, err)
	}
	return b
}

const (
	pendingInvitations = "SELECT count(*) FROM invitations WHERE accepted_at IS NULL"
	everyRow           = `SELECT (SELECT count(*) FROM users) * 1000000 + (SELECT count(*) FROM memberships) * 10000
		+ (SELECT count(*) FROM identities) * 100 + (SELECT count(*) FROM verified_addresses)`
)

func TestSignIn_02AC24_AcceptingCreatesTheUserAndSignsThemIn(t *testing.T) {
	f := newSignInFixture(t)
	before := f.count(t, everyRow)
	b := f.proved(t, "new@example.com")
	if n := f.count(t, everyRow); n != before {
		t.Fatal("the proof alone created rows")
	}
	for name, bad := range map[string]string{
		"empty": " ", "control": "Ann\nLee", "too long": strings.Repeat("ñ", 81),
	} {
		if _, err := b.accept(t.Context(), bad); connect.CodeOf(err) != connect.CodeInvalidArgument {
			t.Errorf("%s: err = %v", name, err)
		}
	}
	f.advance(time.Minute)
	got, err := b.accept(t.Context(), "  "+strings.Repeat("ñ", 80)+" ")
	if err != nil || got != authv1.Outcome_OUTCOME_SIGNED_IN {
		t.Fatalf("accept: %v, %v", got, err)
	}
	if b.cookies[auth.SessionCookie] == "" || b.cookies[auth.InviteCookie] != "" || b.cookies[auth.PendingCookie] != "" {
		t.Errorf("cookies after accepting: %v", b.cookies)
	}
	res, err := send(t.Context(), b, f.client.GetViewer, &authv1.GetViewerRequest{})
	if err != nil {
		t.Fatalf("GetViewer: %v", err)
	}
	m := res.Msg.GetMemberships()
	if len(m) != 1 || m[0].GetDisplayName() != strings.Repeat("ñ", 80) || res.Msg.GetAddress() != "new@example.com" {
		t.Errorf("viewer = %v", res.Msg)
	}
	// Fresh from the code, not from the acceptance.
	if got, want := res.Msg.GetFreshUntil().AsTime(), f.clock().Add(9*time.Minute); !got.Equal(want) {
		t.Errorf("fresh until %v, want %v", got, want)
	}
	if n := f.count(t, "SELECT count(*) FROM invitations WHERE accepted_by IS NOT NULL"); n != 1 {
		t.Errorf("accepted_by set on %d invitations", n)
	}
	if logs := f.logs.String(); !strings.Contains(logs, "invitation accepted") || strings.Contains(logs, "@example.com") {
		t.Errorf("logs = %s", logs)
	}
}

func TestSignIn_02AC24_AMemberAddsAFamilyOrKeepsTheInvitation(t *testing.T) {
	f := newSignInFixture(t)
	ann := f.invited(t)
	if _, err := ann.verify(t.Context(), ann.askCode(t, "ann@example.com")); err != nil {
		t.Fatal(err)
	}
	// Already in the only family so far.
	if _, err := ann.accept(t.Context(), "Ann"); connect.CodeOf(err) != connect.CodeAlreadyExists {
		t.Errorf("member of the family: err = %v", err)
	}
	if n := f.count(t, pendingInvitations); n != 1 {
		t.Fatalf("the invitation was consumed: %d pending", n)
	}

	f.exec(t, "INSERT INTO families (name) VALUES ('Others')")
	f.exec(t, "UPDATE invitations SET family_id = (SELECT id FROM families WHERE name = 'Others')")
	// A pending proof of someone else in the same browser: the session wins.
	other := f.proved(t, "new@example.com")
	ann.cookies[auth.PendingCookie] = other.cookies[auth.PendingCookie]
	old := ann.cookies[auth.SessionCookie]
	users := f.count(t, "SELECT count(*) FROM users")
	got, err := ann.accept(t.Context(), "Annie")
	if err != nil || got != authv1.Outcome_OUTCOME_SIGNED_IN {
		t.Fatalf("accept: %v, %v", got, err)
	}
	if ann.cookies[auth.SessionCookie] == old || ann.cookies[auth.PendingCookie] != "" {
		t.Error("the session ID was not replaced, or the proof was kept")
	}
	if f.count(t, "SELECT count(*) FROM users") != users {
		t.Error("the pending proof made a user")
	}
	res, err := send(t.Context(), ann, f.client.GetViewer, &authv1.GetViewerRequest{})
	if err != nil {
		t.Fatalf("GetViewer: %v", err)
	}
	active := ""
	for _, m := range res.Msg.GetMemberships() {
		if m.GetFamilyId() == res.Msg.GetActiveFamilyId() {
			active = m.GetFamilyName()
		}
	}
	if len(res.Msg.GetMemberships()) != 2 || active != "Others" {
		t.Errorf("viewer = %v", res.Msg)
	}
	stale := ann.clone()
	stale.cookies[auth.SessionCookie] = old
	if _, err := send(t.Context(), stale, f.client.GetViewer, &authv1.GetViewerRequest{}); connect.CodeOf(err) != connect.CodeUnauthenticated {
		t.Errorf("the old session ID: err = %v", err)
	}
}

func TestSignIn_02AC14_AnInvitationMakesAtMostOneMembership(t *testing.T) {
	f := newSignInFixture(t)
	people := []*browser{f.proved(t, "one@example.com"), f.proved(t, "two@example.com")}
	before := f.count(t, "SELECT count(*) FROM memberships")
	outcomes := make([]authv1.Outcome, len(people))
	var wg sync.WaitGroup
	for i, b := range people {
		wg.Go(func() {
			var err error
			if outcomes[i], err = b.accept(t.Context(), "Someone"); err != nil {
				t.Errorf("accept: %v", err)
			}
		})
	}
	wg.Wait()
	slices.Sort(outcomes)
	want := []authv1.Outcome{authv1.Outcome_OUTCOME_SIGNED_IN, authv1.Outcome_OUTCOME_NEEDS_INVITATION}
	slices.Sort(want)
	if !slices.Equal(outcomes, want) || f.count(t, "SELECT count(*) FROM memberships") != before+1 {
		t.Errorf("outcomes = %v", outcomes)
	}
}

func TestSignIn_02AC14_ADeadInvitationGivesNothing(t *testing.T) {
	f := newSignInFixture(t)
	for name, change := range map[string]string{
		"used":    "UPDATE invitations SET accepted_at = now()",
		"revoked": "UPDATE invitations SET revoked_at = now()",
		"expired": "UPDATE invitations SET expires_at = '2000-01-01'",
	} {
		f.exec(t, `UPDATE invitations SET accepted_at = NULL, revoked_at = NULL,
			expires_at = now() + interval '14 days'`)
		b := f.proved(t, name+"@example.com")
		before := f.count(t, everyRow)
		f.exec(t, change)
		got, err := b.accept(t.Context(), "Someone")
		if err != nil || got != authv1.Outcome_OUTCOME_NEEDS_INVITATION || f.count(t, everyRow) != before {
			t.Errorf("%s: %v, %v", name, got, err)
		}
		if b.cookies[auth.InviteCookie] != "" || b.cookies[auth.SessionCookie] != "" {
			t.Errorf("%s: cookies %v", name, b.cookies)
		}
	}
}

func TestSignIn_02AC24_AcceptanceChecksTheAddressAgain(t *testing.T) {
	f := newSignInFixture(t)
	// What happens to the address between the proof and the acceptance.
	for name, tc := range map[string]struct {
		// identity says whether an email identity appears too.
		identity, disabled bool
		want               authv1.Outcome
	}{
		"taken by google":   {false, false, authv1.Outcome_OUTCOME_USE_GOOGLE},
		"disabled owner":    {false, true, authv1.Outcome_OUTCOME_FAILED},
		"disabled identity": {true, true, authv1.Outcome_OUTCOME_FAILED},
	} {
		address := strings.ReplaceAll(name, " ", ".") + "@example.com"
		b := f.proved(t, address)
		f.exec(t, `WITH u AS (INSERT INTO users (disabled_at) VALUES (CASE WHEN $2 THEN now() END) RETURNING id),
			a AS (INSERT INTO verified_addresses (address, user_id) SELECT $1, id FROM u)
			INSERT INTO identities (user_id, provider, issuer, subject, verified_email)
			SELECT id, 'email', 'urn:giftlist:email-otp', $1, $1 FROM u WHERE $3`, address, tc.disabled, tc.identity)
		before := f.count(t, everyRow)
		got, err := b.accept(t.Context(), "Someone")
		if err != nil || got != tc.want || f.count(t, everyRow) != before || f.count(t, pendingInvitations) != 1 {
			t.Errorf("%s: %v, %v", name, got, err)
		}
	}
}

func TestSignIn_02AC24_RejectingOnlyClearsTheCookies(t *testing.T) {
	f := newSignInFixture(t)
	stranger := f.invited(t)
	if _, err := stranger.accept(t.Context(), "Someone"); connect.CodeOf(err) != connect.CodeUnauthenticated {
		t.Errorf("no session and no proof: err = %v", err)
	}
	b := f.proved(t, "new@example.com")
	before := f.count(t, everyRow)
	if _, err := send(t.Context(), b, f.client.RejectInvitation, &authv1.RejectInvitationRequest{}); err != nil {
		t.Fatal(err)
	}
	if b.cookies[auth.InviteCookie] != "" || b.cookies[auth.PendingCookie] != "" {
		t.Errorf("cookies = %v", b.cookies)
	}
	if f.count(t, everyRow) != before || f.count(t, pendingInvitations) != 1 {
		t.Error("rejecting changed the database")
	}
}

// The address gets its user while the acceptance is writing it: the acceptance
// hits the unique constraint, tries again and joins that user.
func TestSignIn_02AC24_AnAddressTakenMidAcceptanceGetsNoSecondUser(t *testing.T) {
	f := newSignInFixture(t)
	b := f.proved(t, "new@example.com")
	users := f.count(t, "SELECT count(*) FROM users")

	tx, err := f.owner.Begin(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = tx.Rollback(context.Background()) }()
	if _, err := tx.Exec(t.Context(), `WITH u AS (INSERT INTO users DEFAULT VALUES RETURNING id),
		a AS (INSERT INTO verified_addresses (address, user_id) SELECT 'new@example.com', id FROM u)
		INSERT INTO identities (user_id, provider, issuer, subject, verified_email)
		SELECT id, 'email', 'urn:giftlist:email-otp', 'new@example.com', 'new@example.com' FROM u`); err != nil {
		t.Fatal(err)
	}

	var outcome authv1.Outcome
	done := make(chan error, 1)
	go func() {
		var err error
		outcome, err = b.accept(t.Context(), "New")
		done <- err
	}()
	// Commit only once the acceptance waits for this transaction.
	for waiting := 0; waiting == 0; {
		if err := tx.QueryRow(t.Context(), "SELECT count(*) FROM pg_locks WHERE NOT granted").Scan(&waiting); err != nil {
			t.Fatal(err)
		}
		select {
		case err := <-done:
			t.Fatalf("accepted without waiting: %v, %v", outcome, err)
		case <-time.After(10 * time.Millisecond):
		}
	}
	if err := tx.Commit(t.Context()); err != nil {
		t.Fatal(err)
	}

	if err := <-done; err != nil || outcome != authv1.Outcome_OUTCOME_SIGNED_IN {
		t.Fatalf("accept: %v, %v", outcome, err)
	}
	if n := f.count(t, "SELECT count(*) FROM users"); n != users+1 {
		t.Errorf("%d users, want only the one that took the address", n-users)
	}
	res, err := send(t.Context(), b, f.client.GetViewer, &authv1.GetViewerRequest{})
	if err != nil || len(res.Msg.GetMemberships()) != 1 {
		t.Errorf("viewer = %v, %v", res, err)
	}
}

const oneClient = "203.0.113.7"

// sends asks for a code from a browser and reports whether one was mailed.
func (b *browser) sends(t *testing.T, address string) bool {
	t.Helper()
	before := len(b.f.mails.sent())
	b.ask(t, address)
	return len(b.f.mails.sent()) > before
}

// seed records n earlier sends, made ago. An empty address or client stands for
// a different one in each row.
func (f *signInFixture) seed(t *testing.T, n int, address, client string, ago time.Duration) {
	t.Helper()
	f.exec(t, `INSERT INTO code_sends (kind, address, client, sent_at)
		SELECT 'sign_in', COALESCE(NULLIF($2, ''), 'x' || g || '@example.com'),
			COALESCE(NULLIF($3, ''), '198.51.100.' || g), $4
		FROM generate_series(1, $1::int) g`, n, address, client, f.clock().Add(-ago))
}

func TestSignIn_02AC19_EachLimitStopsTheNextCode(t *testing.T) {
	f := newSignInFixture(t)
	const ann = "ann@example.com"
	for _, tc := range []struct {
		limit           string
		already         int
		address, client string
		ago             time.Duration
	}{
		{"per address and client, 15 min", 2, ann, oneClient, time.Minute},
		{"per address and client, day", 4, ann, oneClient, 2 * time.Hour},
		{"per address, day", 19, ann, "", 2 * time.Hour},
		{"per client, hour", 9, "", oneClient, 2 * time.Minute},
		{"per client, day", 19, "", oneClient, 2 * time.Hour},
		{"global per day", 99, "", "", 2 * time.Hour},
	} {
		f.exec(t, "DELETE FROM code_sends")
		f.logs.Reset()
		f.seed(t, tc.already, tc.address, tc.client, tc.ago)
		b := f.browser()
		b.ip = oneClient
		if !b.sends(t, ann) {
			t.Errorf("%s: the last code within the limit was not sent", tc.limit)
		}
		stored := f.count(t, "SELECT count(*) FROM code_sends")
		if b.sends(t, ann) {
			t.Errorf("%s: a code over the limit was sent", tc.limit)
		}
		if n := f.count(t, "SELECT count(*) FROM code_sends"); n != stored {
			t.Errorf("%s: the refused request was counted", tc.limit)
		}
		logs := f.logs.String()
		level := `"level":"WARN"`
		if tc.limit == "global per day" {
			level = `"level":"ERROR"`
		}
		if !strings.Contains(logs, `"limit":"`+tc.limit+`"`) || !strings.Contains(logs, level) ||
			strings.Contains(logs, "@example.com") || strings.Contains(logs, oneClient) {
			t.Errorf("%s: logs = %s", tc.limit, logs)
		}
	}
}

func TestSignIn_02AC19_TheWindowsRoll(t *testing.T) {
	f := newSignInFixture(t)
	b := f.browser()
	for i := range 3 {
		if !b.sends(t, "ann@example.com") {
			t.Fatalf("code %d was not sent", i+1)
		}
	}
	if b.sends(t, "ann@example.com") {
		t.Error("a fourth code within 15 minutes")
	}
	f.advance(15 * time.Minute)
	if !b.sends(t, "ann@example.com") {
		t.Error("no code after the 15 minutes")
	}
	f.advance(24 * time.Hour)
	b.sends(t, "ann@example.com")
	if n := f.count(t, "SELECT count(*) FROM code_sends"); n != 1 {
		t.Errorf("%d sends kept, want only the last", n)
	}
}

func TestSignIn_02AC19_ConcurrentRequestsStayWithinTheLimit(t *testing.T) {
	f := newSignInFixture(t)
	var wg sync.WaitGroup
	for range 10 {
		b := f.browser()
		wg.Go(func() { b.ask(t, "ann@example.com") })
	}
	wg.Wait()
	if n := len(f.mails.sent()); n != 3 {
		t.Errorf("%d codes sent, want 3", n)
	}
}

func TestSignIn_02AC19_AnInvitationCausesFiveCodes(t *testing.T) {
	f := newSignInFixture(t)
	invited := func(address string, client int) bool {
		t.Helper()
		b := f.invited(t)
		b.ip = fmt.Sprintf("192.0.2.%d", client)
		return b.sends(t, address)
	}
	// Neither a member's code nor a request that gets none counts.
	if !invited("ann@example.com", 1) {
		t.Fatal("a member got no code")
	}
	f.browser().ask(t, "stranger@example.com")
	for i := range 5 {
		if !invited(fmt.Sprintf("new%d@example.com", i), i+2) {
			t.Fatalf("code %d of the invitation was not sent", i+1)
		}
	}
	if invited("sixth@example.com", 9) {
		t.Error("a sixth code for one invitation")
	}
	if !invited("ann@example.com", 10) {
		t.Error("the invitation's limit stopped a member")
	}
	if n := f.count(t, "SELECT codes_sent FROM invitations"); n != 5 {
		t.Errorf("codes_sent = %d, want 5", n)
	}
	if !strings.Contains(f.logs.String(), `"limit":"per invitation"`) {
		t.Errorf("logs = %s", f.logs.String())
	}
}

func TestSignIn_02AC21_OneIPv6PrefixIsOneClient(t *testing.T) {
	f := newSignInFixture(t)
	from := func(ip string) bool {
		t.Helper()
		b := f.browser()
		b.ip = ip
		return b.sends(t, "ann@example.com")
	}
	for i := range 3 {
		if !from(fmt.Sprintf("2001:db8:1:2::%d", i+1)) {
			t.Fatalf("code %d was not sent", i+1)
		}
	}
	if from("2001:db8:1:2:ffff::9") {
		t.Error("another address of the same /64 got a code")
	}
	if !from("2001:db8:1:3::1") {
		t.Error("another /64 got no code")
	}
}

// The database fails after the code or the invitation would have been used:
// neither is lost.
func TestSignIn_02AC16_AFailureAfterTheCodeKeepsIt(t *testing.T) {
	f := newSignInFixture(t)
	b := f.browser()
	code := b.askCode(t, "ann@example.com")
	f.exec(t, "REVOKE INSERT ON sessions FROM giftlist_app")
	if _, err := b.verify(t.Context(), code); connect.CodeOf(err) != connect.CodeUnavailable {
		t.Fatalf("err = %v, want unavailable", err)
	}
	f.exec(t, "GRANT INSERT ON sessions TO giftlist_app")
	if got, err := b.verify(t.Context(), code); err != nil || got != authv1.Outcome_OUTCOME_SIGNED_IN {
		t.Errorf("the same code again: %v, %v", got, err)
	}
}

func TestSignIn_02AC24_AFailedSessionKeepsTheInvitation(t *testing.T) {
	f := newSignInFixture(t)
	b := f.proved(t, "new@example.com")
	before := f.count(t, everyRow)
	f.exec(t, "REVOKE INSERT ON sessions FROM giftlist_app")
	if _, err := b.accept(t.Context(), "New"); connect.CodeOf(err) != connect.CodeUnavailable {
		t.Fatalf("err = %v, want unavailable", err)
	}
	if f.count(t, everyRow) != before || f.count(t, pendingInvitations) != 1 {
		t.Error("the failed acceptance left something behind")
	}
	f.exec(t, "GRANT INSERT ON sessions TO giftlist_app")
	if got, err := b.accept(t.Context(), "New"); err != nil || got != authv1.Outcome_OUTCOME_SIGNED_IN {
		t.Errorf("accepting again: %v, %v", got, err)
	}
}

// boundCode stores a fresh-login code of the only session, already expired.
func (f *signInFixture) boundCode(t *testing.T) {
	t.Helper()
	b := f.browser()
	if _, err := b.verify(t.Context(), b.askCode(t, "ann@example.com")); err != nil {
		t.Fatalf("sign in: %v", err)
	}
	f.exec(t, `INSERT INTO login_codes (flow_id, purpose, address, mac, session_id, expires_at)
		SELECT uuidv7(), 'fresh', 'ann@example.com', sha256(''), id, $1 FROM sessions`,
		f.clock().Add(-time.Minute))
}

const boundCodes = "SELECT count(*) FROM login_codes WHERE purpose = 'fresh'"

func TestSignIn_02AC19_OldSendsAndExpiredCodesAreDeletedOnTheNextRequest(t *testing.T) {
	f := newSignInFixture(t)
	f.boundCode(t)
	f.advance(25 * time.Hour)

	// Also by a request that gets no code.
	f.browser().ask(t, "nobody@example.com")

	if n := f.count(t, boundCodes); n != 0 {
		t.Errorf("%d expired codes", n)
	}
	if n := f.count(t, "SELECT count(*) FROM code_sends"); n != 0 {
		t.Errorf("%d old sends", n)
	}
}

// Ending a session holds its codes until it commits, and whoever ends it may be
// waiting for what a send holds.
func TestSignIn_02AC16_AnExpiredCodeThatIsHeldIsLeftForALaterSend(t *testing.T) {
	f := newSignInFixture(t)
	f.boundCode(t)
	tx, err := f.owner.Begin(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := tx.Exec(t.Context(), "SELECT 1 FROM login_codes WHERE purpose = 'fresh' FOR UPDATE"); err != nil {
		t.Fatal(err)
	}

	// A wait would end in Unavailable when the request times out.
	f.browser().askCode(t, "ann@example.com")

	if err := tx.Rollback(t.Context()); err != nil {
		t.Fatal(err)
	}
	if n := f.count(t, boundCodes); n != 1 {
		t.Errorf("%d codes, want the held one left for the next send", n)
	}
}
