//go:build integration

package server_test

import (
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"connectrpc.com/connect"

	"github.com/alvarogonzalezalvarez/spec-driven-ai-architecture-lab/internal/auth"
	authv1 "github.com/alvarogonzalezalvarez/spec-driven-ai-architecture-lab/internal/gen/proto/giftlist/auth/v1"
)

func (b *browser) sessionList(t *testing.T) []*authv1.Session {
	t.Helper()
	res, err := send(t.Context(), b, b.f.client.ListSessions, &authv1.ListSessionsRequest{})
	if err != nil {
		t.Fatalf("ListSessions: %v", err)
	}
	return res.Msg.GetSessions()
}

// sessionID is the row ID of the browser's own session.
func (b *browser) sessionID(t *testing.T) string {
	t.Helper()
	for _, s := range b.sessionList(t) {
		if s.GetCurrent() {
			return s.GetId()
		}
	}
	t.Fatal("no current session")
	return ""
}

func (b *browser) end(t *testing.T, id string) error {
	t.Helper()
	_, err := send(t.Context(), b, b.f.client.EndSession, &authv1.EndSessionRequest{SessionId: id})
	return err
}

// alive reports whether the browser's session still works.
func (b *browser) alive(t *testing.T) bool {
	t.Helper()
	_, err := send(t.Context(), b.clone(), b.f.client.GetViewer, &authv1.GetViewerRequest{})
	if err != nil && connect.CodeOf(err) != connect.CodeUnauthenticated {
		t.Fatalf("GetViewer: %v", err)
	}
	return err == nil
}

func clearsEverything(t *testing.T, header map[string][]string) {
	t.Helper()
	cleared := setCookies(header)
	for _, name := range []string{auth.SessionCookie, auth.InviteCookie, auth.OTPCookie, auth.PendingCookie} {
		if c := cleared[name]; c == nil || c.MaxAge >= 0 {
			t.Errorf("%s was not cleared: %v", name, c)
		}
	}
}

// logged checks the security event of sessions that the user of b ended.
func (f *signInFixture) logged(t *testing.T, reason string, count int, b *browser) {
	t.Helper()
	var user string
	if err := f.owner.QueryRow(t.Context(),
		"SELECT user_id::text FROM verified_addresses WHERE address = 'ann@example.com'").Scan(&user); err != nil {
		t.Fatal(err)
	}
	logs := f.logs.String()
	if !strings.Contains(logs, `"user_id":"`+user+`","reason":"`+reason+`","count":`+strconv.Itoa(count)+`}`) {
		t.Errorf("no event %q of the user", reason)
	}
	if token := b.cookies[auth.SessionCookie]; token != "" && strings.Contains(logs, token) {
		t.Error("a session token was logged")
	}
}

// userWith signs in as address from a browser that names itself userAgent.
func (f *signInFixture) userWith(t *testing.T, address, userAgent string) *browser {
	t.Helper()
	b := f.newClient()
	b.userAgent = userAgent
	if _, err := b.verify(t.Context(), b.askCode(t, address)); err != nil {
		t.Fatalf("sign in: %v", err)
	}
	return b
}

func TestSessions_02AC58_AUserSeesOnlyTheirOwnSessions(t *testing.T) {
	f := newSignInFixture(t)
	first := f.userWith(t, "ann@example.com", "first")
	f.advance(time.Minute)
	f.userWith(t, "ann@example.com", "second")
	f.userWith(t, "ann@example.com", "idle")
	f.userWith(t, "ann@example.com", "old")
	f.googled(t)
	f.advance(time.Minute)
	// The older of the two is now the more recently used.
	first.viewer(t)
	f.advance(time.Minute)
	current := f.userWith(t, "ann@example.com", "current")
	// Expired, and still stored: no login came after.
	f.exec(t, "UPDATE sessions SET last_seen_at = $1 WHERE user_agent = 'idle'", f.clock().Add(-auth.IdleTimeout))
	f.exec(t, "UPDATE sessions SET created_at = $1 WHERE user_agent = 'old'", f.clock().Add(-auth.AbsoluteLifetime))

	sessions := current.sessionList(t)

	var agents []string
	for _, s := range sessions {
		agents = append(agents, s.GetUserAgent())
		if s.GetCurrent() != (s.GetUserAgent() == "current") || s.GetId() == current.cookies[auth.SessionCookie] {
			t.Errorf("session = %v", s)
		}
	}
	if !slices.Equal(agents, []string{"current", "first", "second"}) {
		t.Fatalf("sessions of %v", agents)
	}
	got := sessions[1]
	if created, used := f.clock().Add(-3*time.Minute), f.clock().Add(-time.Minute); !got.GetCreatedAt().AsTime().Equal(created) ||
		!got.GetLastUsedAt().AsTime().Equal(used) {
		t.Errorf("first session = %v, want created %v and used %v", got, created, used)
	}
}

func TestSessions_02AC58_AUserEndsAnyOfTheirOwn(t *testing.T) {
	f := newSignInFixture(t)
	other := f.userWith(t, "ann@example.com", "other")
	current := f.userWith(t, "ann@example.com", "current")
	stranger := f.googled(t)
	f.exec(t, "UPDATE sessions SET fresh_at = $1", f.clock())
	theirs, mine := stranger.sessionID(t), other.sessionID(t)

	foreign := current.end(t, theirs)
	missing := current.end(t, "00000000-0000-7000-8000-000000000000")
	garbage := current.end(t, "not-an-id")
	for _, err := range []error{foreign, missing, garbage} {
		if connect.CodeOf(err) != connect.CodeNotFound || err.Error() != foreign.Error() {
			t.Errorf("err = %v, want the same NotFound", err)
		}
	}
	if !stranger.alive(t) {
		t.Fatal("another user's session ended")
	}

	if err := current.end(t, mine); err != nil {
		t.Fatalf("EndSession: %v", err)
	}
	if other.alive(t) || !current.alive(t) {
		t.Fatal("the wrong session ended")
	}
	f.logged(t, "ended by the user", 1, current)

	res, err := send(t.Context(), current.clone(), f.client.EndSession,
		&authv1.EndSessionRequest{SessionId: current.sessionID(t)})
	if err != nil {
		t.Fatalf("ending the current one: %v", err)
	}
	clearsEverything(t, res.Header())
	if current.alive(t) {
		t.Error("the current session still works")
	}
}

func TestSessions_02AC58_AUserEndsTheOthersOrAll(t *testing.T) {
	f := newSignInFixture(t)
	other := f.userWith(t, "ann@example.com", "other")
	current := f.userWith(t, "ann@example.com", "current")
	stranger := f.googled(t)

	if _, err := send(t.Context(), current, f.client.EndOtherSessions, &authv1.EndOtherSessionsRequest{}); err != nil {
		t.Fatalf("EndOtherSessions: %v", err)
	}
	if other.alive(t) || !current.alive(t) || !stranger.alive(t) {
		t.Fatal("the wrong sessions ended")
	}
	f.logged(t, "other sessions ended by the user", 1, current)

	again := f.userWith(t, "ann@example.com", "again")
	res, err := send(t.Context(), current.clone(), f.client.SignOutEverywhere, &authv1.SignOutEverywhereRequest{})
	if err != nil {
		t.Fatalf("SignOutEverywhere: %v", err)
	}
	clearsEverything(t, res.Header())
	if again.alive(t) || current.alive(t) || !stranger.alive(t) {
		t.Error("the wrong sessions ended")
	}
	f.logged(t, "signed out everywhere", 2, current)
}

// A session that ends while it asks for others to end ends nothing: without the
// user's lock or its own row held, the request would not wait here.
func TestSessions_02AC58_ASessionThatEndsMeanwhileEndsNothing(t *testing.T) {
	const gate = "SELECT pg_advisory_xact_lock(hashtextextended(user_id::text, 0)) FROM sessions"
	for name, call := range map[string]func(t *testing.T, b *browser, other string) error{
		"one": func(t *testing.T, b *browser, other string) error {
			_, err := send(t.Context(), b, b.f.client.EndSession, &authv1.EndSessionRequest{SessionId: other})
			return err
		},
		"the others": func(t *testing.T, b *browser, _ string) error {
			_, err := send(t.Context(), b, b.f.client.EndOtherSessions, &authv1.EndOtherSessionsRequest{})
			return err
		},
		"all": func(t *testing.T, b *browser, _ string) error {
			_, err := send(t.Context(), b, b.f.client.SignOutEverywhere, &authv1.SignOutEverywhereRequest{})
			return err
		},
	} {
		t.Run(name, func(t *testing.T) {
			f := newSignInFixture(t)
			other := f.userWith(t, "ann@example.com", "other")
			current := f.userWith(t, "ann@example.com", "current")
			id := other.sessionID(t)

			err := f.endSessionsDuring(t, gate, "user_agent = 'current'",
				func() error { return call(t, current, id) })

			if connect.CodeOf(err) != connect.CodeUnauthenticated {
				t.Errorf("err = %v, want Unauthenticated", err)
			}
			if !other.alive(t) {
				t.Error("the other session ended")
			}
		})
	}
}

func TestSessions_02AC49_SessionsAreOnlyForAFreshSession(t *testing.T) {
	f := newSignInFixture(t)
	stale := f.googled(t)
	verified := f.userWith(t, "ann@example.com", "verified")
	f.advance(auth.FreshFor)

	for name, b := range map[string]*browser{"opened by Google": stale, "verified 10 minutes ago": verified} {
		_, list := send(t.Context(), b, f.client.ListSessions, &authv1.ListSessionsRequest{})
		one := b.end(t, "00000000-0000-7000-8000-000000000000")
		_, others := send(t.Context(), b, f.client.EndOtherSessions, &authv1.EndOtherSessionsRequest{})
		_, all := send(t.Context(), b, f.client.SignOutEverywhere, &authv1.SignOutEverywhereRequest{})
		for _, err := range []error{list, one, others, all} {
			if connect.CodeOf(err) != connect.CodeFailedPrecondition {
				t.Errorf("%s: %v, want FailedPrecondition", name, err)
			}
		}
		if !b.alive(t) {
			t.Errorf("%s: the session ended", name)
		}
	}
}
