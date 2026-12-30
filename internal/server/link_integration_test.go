//go:build integration

package server_test

import (
	"net/url"
	"slices"
	"strings"
	"testing"
	"time"

	"connectrpc.com/connect"

	"github.com/alvarogonzalezalvarez/spec-driven-ai-architecture-lab/internal/auth"
	authv1 "github.com/alvarogonzalezalvarez/spec-driven-ai-architecture-lab/internal/gen/proto/giftlist/auth/v1"
)

const (
	linked      = "/account?outcome=linked"
	linkRefused = "/account?outcome=link_refused"
)

// linkConsent begins a link from this browser and lets p consent: the query of
// the redirect back.
func (b *browser) linkConsent(t *testing.T, p person) url.Values {
	t.Helper()
	res, err := send(t.Context(), b, b.f.client.StartGoogleLink, &authv1.StartGoogleLinkRequest{})
	if err != nil {
		t.Fatalf("StartGoogleLink: %v", err)
	}
	b.f.idp.Claims = map[string]any{"sub": p.sub, "email": p.email, "email_verified": !p.unverified}
	return b.f.idp.Authorize(t, res.Msg.GetAuthorizationUrl())
}

func (b *browser) link(t *testing.T, q url.Values) string {
	t.Helper()
	return b.callback(t, q).Header.Get("Location")
}

var other = person{sub: "sub-other", email: "other@example.com"}

func TestLink_02AC55_AFreshSessionLinksGoogle(t *testing.T) {
	for name, tc := range map[string]struct {
		p       person
		want    string
		address int // verified addresses of the user afterwards
	}{
		"a new address":         {other, "GOOGLE other@example.com", 2},
		"the user's own":        {person{sub: "sub-ann", email: "ann@example.com"}, "GOOGLE ann@example.com", 1},
		"an unverified address": {person{sub: "sub-ann", email: "new@example.com", unverified: true}, "GOOGLE ", 1},
	} {
		t.Run(name, func(t *testing.T) {
			f := newSignInFixture(t)
			b := f.signedIn(t, "ann@example.com")
			query := b.linkConsent(t, tc.p)
			old := b.clone()
			b.cookies[auth.PendingCookie] = "a proof that waits"

			if got := b.link(t, query); got != linked {
				t.Fatalf("sent to %q", got)
			}

			if got := b.identities(t); !slices.Equal(got, []string{"EMAIL ann@example.com", tc.want}) {
				t.Errorf("identities = %v", got)
			}
			if n := f.count(t, `SELECT count(*) FROM verified_addresses WHERE user_id =
				(SELECT user_id FROM verified_addresses WHERE address = 'ann@example.com')`); n != tc.address {
				t.Errorf("%d verified addresses, want %d", n, tc.address)
			}
			f.changed(t, b, old, "google linked")
			if b.cookies[auth.PendingCookie] != "" {
				t.Error("the pending proof was kept")
			}
			if f.newClient().google(t, tc.p) != "/" {
				t.Error("the linked account does not sign in")
			}
		})
	}
}

const (
	notGoogle = "google sign-in failed: "
	notLinked = "link refused: "
)

// refusedLink follows query back from b and checks that nothing changed, and
// that it was refused for cause.
func (f *signInFixture) refusedLink(t *testing.T, b *browser, query url.Values, cause string) {
	t.Helper()
	b.cookies[auth.PendingCookie] = "a proof that waits"
	before, token := f.everything(t), b.cookies[auth.SessionCookie]
	sessions := f.count(t, "SELECT count(*) FROM sessions")
	if got := b.link(t, query); got != linkRefused {
		t.Errorf("sent to %q, want %q", got, linkRefused)
	}
	if got := f.everything(t); got != before {
		t.Errorf("changed: %s", got)
	}
	if b.cookies[auth.SessionCookie] != token || f.count(t, "SELECT count(*) FROM sessions") != sessions {
		t.Error("a session changed")
	}
	if b.cookies[auth.PendingCookie] != "" {
		t.Error("the pending proof was kept")
	}
	// A rotation that sent no cookie would leave this token dead.
	if token != "" && !b.alive(t) {
		t.Error("the session changed")
	}
	if !strings.Contains(f.logs.String(), `"cause":"`+cause+`"`) {
		t.Errorf("no security event for %q: %s", cause, f.logs)
	}
}

func TestLink_02AC54_WhatIsSomeoneElsesIsNotLinked(t *testing.T) {
	for name, tc := range map[string]struct {
		p     person
		cause string
	}{
		"an address of another user": {
			person{sub: "sub-ann", email: gil.email}, "the address belongs to another user",
		},
		"a subject of another user": {
			person{sub: gil.sub, email: "new@example.com"}, "the Google account is linked",
		},
	} {
		t.Run(name, func(t *testing.T) {
			f := newSignInFixture(t)
			f.googled(t)
			b := f.signedIn(t, "ann@example.com")

			f.refusedLink(t, b, b.linkConsent(t, tc.p), notLinked+tc.cause)
		})
	}
}

// The address is taken between the look for its owner and the write.
func TestLink_02AC54_AnAddressTakenMeanwhileIsNotLinked(t *testing.T) {
	f := newSignInFixture(t)
	b := f.signedIn(t, "ann@example.com")
	query := b.linkConsent(t, other)

	var sentTo string
	f.whileHeld(t, []string{`WITH u AS (INSERT INTO users DEFAULT VALUES RETURNING id)
		INSERT INTO verified_addresses (address, user_id) SELECT 'other@example.com', id FROM u`}, nil,
		func() { sentTo = b.link(t, query) })

	if sentTo != linkRefused {
		t.Errorf("sent to %q", sentTo)
	}
	if n := f.count(t, "SELECT count(*) FROM identities WHERE provider = 'google' AND subject = 'sub-other'"); n != 0 {
		t.Error("linked")
	}
}

func TestLink_02AC55_AnyOtherCallbackChangesNothing(t *testing.T) {
	// Each returns the browser that follows the callback, and its query.
	cases := map[string]struct {
		cause   string
		prepare func(t *testing.T, f *signInFixture, b *browser) (*browser, url.Values)
	}{
		"another session of the user": {notLinked + "another session", func(t *testing.T, f *signInFixture, b *browser) (*browser, url.Values) {
			query := b.linkConsent(t, other)
			second := f.signedIn(t, "ann@example.com")
			second.cookies[auth.OIDCCookie] = b.cookies[auth.OIDCCookie]
			return second, query
		}},
		"no session": {notLinked + "no session", func(t *testing.T, _ *signInFixture, b *browser) (*browser, url.Values) {
			query := b.linkConsent(t, other)
			delete(b.cookies, auth.SessionCookie)
			return b, query
		}},
		"no longer fresh": {notLinked + "session not fresh", func(t *testing.T, f *signInFixture, b *browser) (*browser, url.Values) {
			f.advance(auth.FreshFor - time.Minute)
			query := b.linkConsent(t, other)
			f.advance(time.Minute)
			return b, query
		}},
		"consent refused": {notGoogle + "no code from the provider", func(t *testing.T, _ *signInFixture, b *browser) (*browser, url.Values) {
			query := b.linkConsent(t, other)
			query.Del("code")
			query.Set("error", "access_denied")
			return b, query
		}},
		"another state": {notGoogle + "state mismatch", func(t *testing.T, _ *signInFixture, b *browser) (*browser, url.Values) {
			query := b.linkConsent(t, other)
			query.Set("state", "another")
			return b, query
		}},
		"a user who has Google": {notLinked + "the user has a Google identity", func(t *testing.T, f *signInFixture, b *browser) (*browser, url.Values) {
			query := b.linkConsent(t, other)
			f.giveAnnGoogle(t, "ann@example.com")
			return b, query
		}},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			f := newSignInFixture(t)
			b, query := tc.prepare(t, f, f.signedIn(t, "ann@example.com"))

			f.refusedLink(t, b, query, tc.cause)
		})
	}
}

// The flow expires while its code is exchanged: it is still a link.
func TestLink_02AC55_AFlowThatExpiresOnTheWayDoesNotSignIn(t *testing.T) {
	f := newSignInFixture(t)
	f.googled(t)
	b := f.signedIn(t, "ann@example.com")
	query := b.linkConsent(t, gil)
	f.idp.Exchanging = func() { f.advance(10 * time.Minute) }

	f.refusedLink(t, b, query, notLinked+"session not fresh")
}

func TestLink_02AC55_ASessionThatEndsMeanwhileLinksNothing(t *testing.T) {
	f := newSignInFixture(t)
	b := f.signedIn(t, "ann@example.com")
	query := b.linkConsent(t, other)
	before := f.everything(t)

	var sentTo string
	f.whileHeld(t, userLock("ann@example.com"), []string{`DELETE FROM sessions WHERE user_id =
		(SELECT user_id FROM verified_addresses WHERE address = 'ann@example.com')`},
		func() { sentTo = b.link(t, query) })

	if sentTo != linkRefused || f.everything(t) != before {
		t.Errorf("sent to %q, or something changed", sentTo)
	}
	if !strings.Contains(f.logs.String(), `"cause":"`+notLinked+`session ended"`) {
		t.Error("no security event")
	}
}

func TestLink_02AC49_LinkingStartsOnlyFromAFreshSession(t *testing.T) {
	f := newSignInFixture(t)
	b := f.googled(t)

	_, err := send(t.Context(), b, f.client.StartGoogleLink, &authv1.StartGoogleLinkRequest{})

	if connect.CodeOf(err) != connect.CodeFailedPrecondition || b.cookies[auth.OIDCCookie] != "" {
		t.Errorf("err = %v, want FailedPrecondition and no flow", err)
	}
}
