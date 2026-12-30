//go:build integration

package server_test

import (
	"context"
	"errors"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"connectrpc.com/connect"

	"github.com/alvarogonzalezalvarez/spec-driven-ai-architecture-lab/internal/auth"
	authv1 "github.com/alvarogonzalezalvarez/spec-driven-ai-architecture-lab/internal/gen/proto/giftlist/auth/v1"
)

// verified is a browser of gil, who signed in with Google and then with a
// fresh-login code.
func (f *signInFixture) verified(t *testing.T) *browser {
	t.Helper()
	b := f.googled(t)
	if err := b.verifyFresh(t.Context(), b.freshCode(t)); err != nil {
		t.Fatalf("VerifyFreshLogin: %v", err)
	}
	return b
}

func (b *browser) startAdd(ctx context.Context, address string) error {
	_, err := send(ctx, b, b.f.client.StartAddEmail, &authv1.StartAddEmailRequest{Address: address})
	return err
}

// addCode asks for an add-email code and returns the one that was mailed.
func (b *browser) addCode(t *testing.T, address string) string {
	t.Helper()
	before := len(b.f.mails.sent())
	if err := b.startAdd(t.Context(), address); err != nil {
		t.Fatalf("StartAddEmail: %v", err)
	}
	codes := b.f.mails.sent()
	if len(codes) != before+1 || codes[before].To != address {
		t.Fatalf("mails = %v, want one more, to %s", codes, address)
	}
	return codes[before].Code
}

func (b *browser) verifyAdd(ctx context.Context, code string) error {
	_, err := send(ctx, b, b.f.client.VerifyAddEmail, &authv1.VerifyAddEmailRequest{Code: code})
	return err
}

func (b *browser) unlink(t *testing.T, p authv1.Provider) error {
	t.Helper()
	_, err := send(t.Context(), b, b.f.client.UnlinkIdentity, &authv1.UnlinkIdentityRequest{Provider: p})
	return err
}

// identities lists the browser's identities as "provider address".
func (b *browser) identities(t *testing.T) []string {
	t.Helper()
	var out []string
	for _, i := range b.viewer(t).GetIdentities() {
		out = append(out, strings.TrimPrefix(i.GetProvider().String(), "PROVIDER_")+" "+i.GetEmail())
	}
	return out
}

// everything is every address and identity, to see that nothing changed.
func (f *signInFixture) everything(t *testing.T) string {
	t.Helper()
	var out string
	if err := f.owner.QueryRow(t.Context(), `SELECT concat(
		(SELECT string_agg(concat(address, ' ', user_id), ',' ORDER BY address) FROM verified_addresses), ';',
		(SELECT string_agg(concat(user_id, ' ', provider, ' ', subject, ' ', verified_email), ','
			ORDER BY user_id, provider) FROM identities))`).Scan(&out); err != nil {
		t.Fatal(err)
	}
	return out
}

// changed checks what every identity change does to the session that made it.
func (f *signInFixture) changed(t *testing.T, b, old *browser, change string) {
	t.Helper()
	if b.cookies[auth.SessionCookie] == old.cookies[auth.SessionCookie] || old.alive(t) || !b.alive(t) {
		t.Errorf("%s: the session kept its ID", change)
	}
	if !strings.Contains(f.logs.String(), `"msg":"identity changed"`) ||
		!strings.Contains(f.logs.String(), `"change":"`+change+`"`) {
		t.Errorf("no %q event", change)
	}
}

// addressTaken checks the refusal of an address of another account.
func addressTaken(t *testing.T, err error) {
	t.Helper()
	var refusal *connect.Error
	if !errors.As(err, &refusal) || refusal.Code() != connect.CodeAlreadyExists {
		t.Fatalf("err = %v, want AlreadyExists", err)
	}
	if c := setCookies(refusal.Meta())[auth.OTPCookie]; c == nil || c.MaxAge >= 0 {
		t.Errorf("the code cookie was not cleared: %v", c)
	}
}

func TestIdentity_02AC53_AnAddressIsAddedOnlyOnceItsCodeIsVerified(t *testing.T) {
	f := newSignInFixture(t)
	b := f.verified(t)
	before := f.everything(t)
	code := b.addCode(t, "new@example.com")

	if got := f.everything(t); got != before {
		t.Fatalf("before verifying: %s", got)
	}
	v := b.viewer(t)
	if v.GetPendingCodePurpose() != authv1.CodePurpose_CODE_PURPOSE_ADD_EMAIL ||
		v.GetPendingCodeAddress() != "new@example.com" || b.options(t).GetCodeAddress() != "" {
		t.Errorf("viewer = %v", v)
	}
	old := b.clone()
	if err := b.verifyAdd(t.Context(), code); err != nil {
		t.Fatalf("VerifyAddEmail: %v", err)
	}

	want := []string{"EMAIL new@example.com", "GOOGLE " + gil.email}
	if got := b.identities(t); !slices.Equal(got, want) {
		t.Errorf("identities = %v, want %v", got, want)
	}
	if b.viewer(t).GetAddress() != "new@example.com" || b.cookies[auth.OTPCookie] != "" {
		t.Error("the address or the cookie is not as expected")
	}
	f.changed(t, b, old, "email added")
	if strings.Contains(f.logs.String(), "new@example.com") {
		t.Error("an address was logged")
	}
}

func TestIdentity_02AC53_AddingASecondAddressReplacesTheFirst(t *testing.T) {
	f := newSignInFixture(t)
	b := f.signedIn(t, "ann@example.com")
	old := b.clone()

	if err := b.verifyAdd(t.Context(), b.addCode(t, "new@example.com")); err != nil {
		t.Fatalf("VerifyAddEmail: %v", err)
	}

	if got := b.identities(t); !slices.Equal(got, []string{"EMAIL new@example.com"}) {
		t.Errorf("identities = %v", got)
	}
	if n := f.count(t, "SELECT count(*) FROM verified_addresses WHERE address = 'ann@example.com'"); n != 0 {
		t.Error("the old address is still held")
	}
	f.changed(t, b, old, "email replaced")
	f.signedIn(t, "new@example.com")
}

func TestIdentity_02AC53_TheAddEmailLimitsAreApart(t *testing.T) {
	f := newSignInFixture(t)
	b := f.verified(t)
	sends := func(kind string) int {
		return f.count(t, "SELECT count(*) FROM code_sends WHERE kind = '"+kind+"'")
	}
	signIn, fresh := sends("sign_in"), sends("fresh")
	// asks returns how many codes n requests for address cause.
	asks := func(n int, address string) int {
		t.Helper()
		before := len(f.mails.sent())
		for range n {
			if err := b.startAdd(t.Context(), address); err != nil {
				t.Fatalf("StartAddEmail: %v", err)
			}
		}
		return len(f.mails.sent()) - before
	}

	if got := asks(4, "one@example.com"); got != 3 {
		t.Errorf("%d codes to one address, want 3", got)
	}
	if got := asks(3, "two@example.com"); got != 2 {
		t.Errorf("%d more codes of one user, want 2", got)
	}
	f.exec(t, "DELETE FROM code_sends WHERE kind = 'add_email'")
	f.exec(t, `INSERT INTO code_sends (kind, address, client, user_id, sent_at)
		SELECT 'add_email', 'other@example.com', '', uuidv7(), $1 FROM generate_series(1, 20)`, f.clock())
	if got := asks(1, "three@example.com"); got != 0 {
		t.Error("a 21st code was sent")
	}
	if sends("sign_in") != signIn || sends("fresh") != fresh {
		t.Error("another budget was used")
	}
}

func TestIdentity_02AC54_AnAddressOfAnotherUserIsNotAdded(t *testing.T) {
	f := newSignInFixture(t)
	b := f.verified(t)
	code := b.addCode(t, "ann@example.com")
	before, token := f.everything(t), b.cookies[auth.SessionCookie]

	addressTaken(t, b.verifyAdd(t.Context(), code))

	if got := f.everything(t); got != before {
		t.Errorf("changed: %s", got)
	}
	if b.cookies[auth.SessionCookie] != token || !b.alive(t) {
		t.Error("the session changed")
	}
	refused(t, "the spent code", b.verifyAdd(t.Context(), code))
}

// whileHeld runs calls while a transaction of the owner holds what gate took,
// and commits it, after then, once every call waits for it. Each call starts
// once the earlier ones wait, so that they queue in the order given.
func (f *signInFixture) whileHeld(t *testing.T, gate, then []string, calls ...func()) {
	t.Helper()
	tx, err := f.owner.Begin(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	var wg sync.WaitGroup
	// The rollback first, so that calls left waiting by a failure can end.
	defer wg.Wait()
	defer func() { _ = tx.Rollback(context.Background()) }()
	run := func(statements []string) {
		t.Helper()
		for _, sql := range statements {
			if _, err := tx.Exec(t.Context(), sql); err != nil {
				t.Fatalf("%s: %v", sql, err)
			}
		}
	}
	run(gate)
	for i, call := range calls {
		wg.Go(call)
		for deadline := time.Now().Add(3 * time.Second); ; time.Sleep(10 * time.Millisecond) {
			var n int
			if err := tx.QueryRow(t.Context(), "SELECT count(*) FROM pg_locks WHERE NOT granted").Scan(&n); err != nil {
				t.Fatal(err)
			}
			if n > i {
				break
			}
			if time.Now().After(deadline) {
				t.Fatalf("%d of %d calls waited", n, len(calls))
			}
		}
	}
	run(then)
	if err := tx.Commit(t.Context()); err != nil {
		t.Fatal(err)
	}
}

// userLock takes the lock of the user who has the identity with that subject.
func userLock(subject string) []string {
	return []string{"SELECT pg_advisory_xact_lock(hashtextextended(user_id::text, 0)) " +
		"FROM identities WHERE subject = '" + subject + "'"}
}

func TestIdentity_02AC54_OfTwoUsersAddingOneAddressOnlyOneGetsIt(t *testing.T) {
	f := newSignInFixture(t)
	users := []*browser{f.verified(t), f.signedIn(t, "ann@example.com")}
	codes := []string{users[0].addCode(t, "both@example.com"), users[1].addCode(t, "both@example.com")}

	errs := make([]error, len(users))
	var wg sync.WaitGroup
	for i := range users {
		wg.Go(func() { errs[i] = users[i].verifyAdd(t.Context(), codes[i]) })
	}
	wg.Wait()

	lost := 0
	for _, err := range errs {
		if err != nil {
			addressTaken(t, err)
			lost++
		}
	}
	if lost != 1 {
		t.Errorf("%d refused, want 1: %v", lost, errs)
	}
	if n := f.count(t, "SELECT count(*) FROM identities WHERE verified_email = 'both@example.com'"); n != 1 {
		t.Errorf("%d identities with the address", n)
	}
}

// The address is taken between the look for its owner and the write.
func TestIdentity_02AC54_AnAddressTakenMeanwhileIsNotAdded(t *testing.T) {
	f := newSignInFixture(t)
	b := f.verified(t)
	code := b.addCode(t, "new@example.com")
	token := b.cookies[auth.SessionCookie]

	var err error
	f.whileHeld(t, []string{`WITH u AS (INSERT INTO users DEFAULT VALUES RETURNING id)
		INSERT INTO verified_addresses (address, user_id) SELECT 'new@example.com', id FROM u`}, nil,
		func() { err = b.verifyAdd(t.Context(), code) })

	addressTaken(t, err)
	if b.cookies[auth.SessionCookie] != token || f.count(t, "SELECT count(*) FROM login_codes") != 0 {
		t.Error("the session changed or the code is not spent")
	}
}

// An identity removed while it logs in opens no session.
func TestIdentity_02AC57_ARemovedIdentityOpensNoSession(t *testing.T) {
	remove := func(subject string) []string {
		return []string{"DELETE FROM identities WHERE subject = '" + subject + "'"}
	}
	t.Run("by email code", func(t *testing.T) {
		f := newSignInFixture(t)
		b := f.newClient()
		code := b.askCode(t, "ann@example.com")
		sessions := f.count(t, "SELECT count(*) FROM sessions")

		var outcome authv1.Outcome
		var err error
		f.whileHeld(t, userLock("ann@example.com"), remove("ann@example.com"),
			func() { outcome, err = b.verify(t.Context(), code) })

		if err != nil || outcome != authv1.Outcome_OUTCOME_FAILED {
			t.Errorf("outcome = %v, %v, want FAILED", outcome, err)
		}
		if f.count(t, "SELECT count(*) FROM sessions") != sessions {
			t.Error("a session was opened")
		}
	})
	t.Run("by Google", func(t *testing.T) {
		f := newSignInFixture(t)
		f.googled(t)
		b := f.newClient()
		// Unverified, so that nothing else looks at the identity again.
		query := b.consent(t, person{sub: gil.sub, email: gil.email, unverified: true}, "/")
		sessions := f.count(t, "SELECT count(*) FROM sessions")

		var sentTo string
		f.whileHeld(t, userLock(gil.sub), remove(gil.sub),
			func() { sentTo = b.callback(t, query).Header.Get("Location") })

		if sentTo != "/sign-in?outcome=failed" {
			t.Errorf("sent to %q", sentTo)
		}
		if f.count(t, "SELECT count(*) FROM sessions") != sessions {
			t.Error("a session was opened")
		}
	})
}

// giveAnnGoogle adds a Google identity to ann, with an address or with none.
func (f *signInFixture) giveAnnGoogle(t *testing.T, address any) {
	t.Helper()
	f.exec(t, `INSERT INTO identities (user_id, provider, issuer, subject, verified_email)
		SELECT user_id, 'google', 'https://accounts.google.com', 'sub-ann', $1
		FROM verified_addresses WHERE address = 'ann@example.com'`, address)
}

// giveAnnOtherGoogle adds a Google identity to ann with an address of its own.
func (f *signInFixture) giveAnnOtherGoogle(t *testing.T) {
	t.Helper()
	f.exec(t, `INSERT INTO verified_addresses (address, user_id)
		SELECT 'other@example.com', user_id FROM verified_addresses WHERE address = 'ann@example.com'`)
	f.giveAnnGoogle(t, "other@example.com")
}

func TestIdentity_02AC56_TheLastIdentityOrAddressStays(t *testing.T) {
	f := newSignInFixture(t)
	ann := f.signedIn(t, "ann@example.com")
	google := f.verified(t)

	for name, tc := range map[string]struct {
		b    *browser
		p    authv1.Provider
		want connect.Code
	}{
		"the only email identity":  {ann, authv1.Provider_PROVIDER_EMAIL, connect.CodeFailedPrecondition},
		"the only Google identity": {google, authv1.Provider_PROVIDER_GOOGLE, connect.CodeFailedPrecondition},
		"one they do not have":     {ann, authv1.Provider_PROVIDER_GOOGLE, connect.CodeNotFound},
		"none":                     {ann, authv1.Provider_PROVIDER_UNSPECIFIED, connect.CodeNotFound},
	} {
		before := f.everything(t)
		if err := tc.b.unlink(t, tc.p); connect.CodeOf(err) != tc.want {
			t.Errorf("%s: %v, want %v", name, err, tc.want)
		}
		if f.everything(t) != before || !tc.b.alive(t) {
			t.Errorf("%s: something changed", name)
		}
	}

	f.giveAnnGoogle(t, nil)
	if err := ann.unlink(t, authv1.Provider_PROVIDER_EMAIL); connect.CodeOf(err) != connect.CodeFailedPrecondition {
		t.Errorf("leaving no verified address: %v", err)
	}
}

func TestIdentity_02AC56_UnlinkingFreesAnAddressThatNothingElseUses(t *testing.T) {
	for name, tc := range map[string]struct {
		provider      authv1.Provider
		unlinked      string
		freed, stayed string
		left          string
	}{
		"Google": {
			authv1.Provider_PROVIDER_GOOGLE, "google unlinked",
			"other@example.com", "ann@example.com", "EMAIL ann@example.com",
		},
		"email": {
			authv1.Provider_PROVIDER_EMAIL, "email unlinked",
			"ann@example.com", "other@example.com", "GOOGLE other@example.com",
		},
	} {
		t.Run(name, func(t *testing.T) {
			f := newSignInFixture(t)
			b := f.signedIn(t, "ann@example.com")
			f.giveAnnOtherGoogle(t)
			old := b.clone()

			if err := b.unlink(t, tc.provider); err != nil {
				t.Fatalf("UnlinkIdentity: %v", err)
			}

			if got := b.identities(t); !slices.Equal(got, []string{tc.left}) {
				t.Errorf("identities = %v", got)
			}
			if f.count(t, "SELECT count(*) FROM verified_addresses WHERE address = '"+tc.freed+"'") != 0 ||
				f.count(t, "SELECT count(*) FROM verified_addresses WHERE address = '"+tc.stayed+"'") != 1 {
				t.Error("the wrong address was freed")
			}
			f.changed(t, b, old, tc.unlinked)
		})
	}
}

func TestIdentity_02AC56_OfTwoUnlinksAtOnceOnlyOneIsDone(t *testing.T) {
	f := newSignInFixture(t)
	first, second := f.signedIn(t, "ann@example.com"), f.signedIn(t, "ann@example.com")
	f.giveAnnOtherGoogle(t)

	errs := make([]error, 2)
	f.whileHeld(t, userLock("ann@example.com"), nil,
		func() { errs[0] = first.unlink(t, authv1.Provider_PROVIDER_EMAIL) },
		func() { errs[1] = second.unlink(t, authv1.Provider_PROVIDER_GOOGLE) })

	if (errs[0] == nil) == (errs[1] == nil) ||
		connect.CodeOf(errors.Join(errs...)) != connect.CodeFailedPrecondition {
		t.Errorf("errs = %v, want one refused", errs)
	}
	if n := f.count(t, `SELECT count(*) FROM identities WHERE user_id IN
		(SELECT user_id FROM verified_addresses WHERE address IN ('ann@example.com', 'other@example.com'))`); n != 1 {
		t.Errorf("%d identities left", n)
	}
}

func TestIdentity_02AC57_UnlinkingGivesANewIDAndTheOthersCanBeEnded(t *testing.T) {
	f := newSignInFixture(t)
	other := f.signedIn(t, "ann@example.com")
	b := f.signedIn(t, "ann@example.com")
	f.giveAnnGoogle(t, "ann@example.com")
	old := b.clone()

	if err := b.unlink(t, authv1.Provider_PROVIDER_EMAIL); err != nil {
		t.Fatalf("UnlinkIdentity: %v", err)
	}

	if got := b.identities(t); !slices.Equal(got, []string{"GOOGLE ann@example.com"}) {
		t.Errorf("identities = %v", got)
	}
	f.changed(t, b, old, "email unlinked")
	if !other.alive(t) {
		t.Fatal("the other session ended without being asked")
	}
	if _, err := send(t.Context(), b, f.client.EndOtherSessions, &authv1.EndOtherSessionsRequest{}); err != nil {
		t.Fatalf("EndOtherSessions: %v", err)
	}
	if other.alive(t) || !b.alive(t) {
		t.Error("the wrong sessions ended")
	}
}

func TestIdentity_02AC49_IdentitiesAreOnlyForAFreshSession(t *testing.T) {
	f := newSignInFixture(t)
	b := f.googled(t)
	before := f.everything(t)

	for _, err := range []error{
		b.startAdd(t.Context(), "new@example.com"),
		b.verifyAdd(t.Context(), "12345678"),
		b.unlink(t, authv1.Provider_PROVIDER_GOOGLE),
	} {
		if connect.CodeOf(err) != connect.CodeFailedPrecondition {
			t.Errorf("err = %v, want FailedPrecondition", err)
		}
	}
	if f.everything(t) != before || len(f.mails.sent()) != 0 {
		t.Error("something happened")
	}
}

func TestIdentity_02AC52_AnAddEmailCodeServesOnlyItsPurposeAndSession(t *testing.T) {
	f := newSignInFixture(t)
	first, second := f.signedIn(t, "ann@example.com"), f.signedIn(t, "ann@example.com")
	code := first.addCode(t, "new@example.com")

	stolen := second.clone()
	stolen.cookies[auth.OTPCookie] = first.cookies[auth.OTPCookie]
	refused(t, "in another session", stolen.verifyAdd(t.Context(), code))
	refused(t, "as a fresh-login code", first.clone().verifyFresh(t.Context(), code))
	_, err := first.clone().verify(t.Context(), code)
	refused(t, "as a sign-in code", err)
	refused(t, "a fresh-login code as an add-email one", second.verifyAdd(t.Context(), second.freshCode(t)))

	if err := first.verifyAdd(t.Context(), code); err != nil {
		t.Errorf("in its own session: %v", err)
	}
}
