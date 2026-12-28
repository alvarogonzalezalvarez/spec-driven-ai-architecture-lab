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
	authv1 "github.com/alvarogonzalezalvarez/spec-driven-ai-architecture-lab/internal/gen/proto/giftlist/auth/v1"
	"github.com/alvarogonzalezalvarez/spec-driven-ai-architecture-lab/internal/gen/proto/giftlist/auth/v1/authv1connect"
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
	url    string
	client authv1connect.AuthServiceClient
	owner  *pgx.Conn
	mails  *outbox
	logs   *bytes.Buffer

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

func newSignInFixture(t *testing.T) *signInFixture {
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
	signIn := auth.NewSignIn(pool, sealer, []byte(codeKey), f.mails, sessions, invites, logger, f.clock)
	ts := httptest.NewServer(server.NewHandler(server.Deps{
		Health: okService(), Auth: auth.NewService(sessions, signIn, logger), Sessions: sessions,
		Invites: invites, Logger: logger, Static: spaFS(),
	}))
	t.Cleanup(ts.Close)
	f.url = ts.URL
	f.client = authv1connect.NewAuthServiceClient(ts.Client(), ts.URL)
	return f
}

// browser keeps the cookies of one browser.
type browser struct {
	f       *signInFixture
	cookies map[string]string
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
