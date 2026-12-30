//go:build integration

package server_test

import (
	"context"
	"crypto/sha256"
	"testing"
	"time"

	"connectrpc.com/connect"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/alvarogonzalezalvarez/spec-driven-ai-architecture-lab/internal/auth"
	authv1 "github.com/alvarogonzalezalvarez/spec-driven-ai-architecture-lab/internal/gen/proto/giftlist/auth/v1"
)

// ownerDSN is where the operator commands connect.
func (f *signInFixture) ownerDSN() string { return f.owner.Config().ConnString() }

func (f *signInFixture) userID(t *testing.T, address string) pgtype.UUID {
	t.Helper()
	var id pgtype.UUID
	if err := f.owner.QueryRow(t.Context(),
		"SELECT user_id FROM verified_addresses WHERE address = $1", address).Scan(&id); err != nil {
		t.Fatalf("user of %s: %v", address, err)
	}
	return id
}

// invitationBy is a pending invitation that the user of address created.
func (f *signInFixture) invitationBy(t *testing.T, address, token string) {
	t.Helper()
	hash := sha256.Sum256([]byte(token))
	f.exec(t, `INSERT INTO invitations (family_id, role, token_hash, created_by, expires_at)
		SELECT f.id, 'member', $1, a.user_id, now() + interval '14 days'
		FROM families f, verified_addresses a WHERE f.name = 'The Lees' AND a.address = $2`, hash[:], address)
}

// usable reports whether the invitation link still gives its cookie.
func (f *signInFixture) usable(t *testing.T, token string) bool {
	t.Helper()
	return setCookies(getPage(t, f.url+"/invite/"+token).header)[auth.InviteCookie] != nil
}

var operatorCommands = map[string]func(context.Context, string, pgtype.UUID) error{
	"disable": func(ctx context.Context, dsn string, user pgtype.UUID) error {
		_, err := auth.DisableUser(ctx, dsn, user, time.Now())
		return err
	},
	"delete": func(ctx context.Context, dsn string, user pgtype.UUID) error {
		_, err := auth.DeleteUser(ctx, dsn, user, time.Now())
		return err
	},
}

func TestOperator_02AC62_ADisabledOrDeletedUserGetsNoSession(t *testing.T) {
	for name, command := range operatorCommands {
		t.Run(name, func(t *testing.T) {
			f := newSignInFixture(t)
			ann, gils := f.signedIn(t, "ann@example.com"), f.googled(t)
			for _, address := range []string{"ann@example.com", gil.email} {
				if err := command(t.Context(), f.ownerDSN(), f.userID(t, address)); err != nil {
					t.Fatalf("%s %s: %v", name, address, err)
				}
			}
			if ann.alive(t) || gils.alive(t) {
				t.Error("a session still works")
			}

			// By code: none is accepted, or none is even sent once they are gone.
			b, sent := f.browser(), len(f.mails.sent())
			b.ask(t, "ann@example.com")
			if name == "disable" {
				got, err := b.verify(t.Context(), f.mails.sent()[sent].Code)
				if err != nil || got != authv1.Outcome_OUTCOME_FAILED {
					t.Errorf("by code: %v, %v", got, err)
				}
			} else if n := len(f.mails.sent()); n != sent {
				t.Error("a code was sent to a deleted user")
			}

			want := outcomePage("failed")
			if name == "delete" {
				want = outcomePage("needs_invitation")
			}
			if got := f.browser().google(t, gil); got != want {
				t.Errorf("by Google: %q, want %q", got, want)
			}
			if n := f.count(t, sessionCount); n != 0 {
				t.Errorf("%d sessions", n)
			}
		})
	}
}

// A login that has read the user as enabled must not leave a session behind.
func TestOperator_02AC62_ALoginInFlightLeavesNoSession(t *testing.T) {
	for name, command := range operatorCommands {
		t.Run(name, func(t *testing.T) {
			f := newSignInFixture(t)
			b := f.browser()
			code := b.askCode(t, "ann@example.com")
			user := f.userID(t, "ann@example.com")
			var commandErr error
			f.whileHeld(t, userLock("ann@example.com"), nil,
				// Either order: the outcome of the login depends on it.
				func() { _, _ = b.verify(context.Background(), code) },
				func() { commandErr = command(context.Background(), f.ownerDSN(), user) })
			if commandErr != nil {
				t.Fatalf("%s: %v", name, commandErr)
			}
			if n := f.count(t, sessionCount); n != 0 {
				t.Errorf("%d sessions", n)
			}
		})
	}
}

// A signed-in user accepts an invitation while the operator acts on them: the
// two take turns instead of deadlocking. The command queues first: in the other
// order there would be no cycle to avoid.
func TestOperator_02AC62_AnAcceptanceInFlightDoesNotDeadlock(t *testing.T) {
	for name, command := range operatorCommands {
		t.Run(name, func(t *testing.T) {
			f := newSignInFixture(t)
			f.exec(t, "INSERT INTO families (name) VALUES ('The Parks')")
			hash := sha256.Sum256([]byte("parks"))
			f.exec(t, `INSERT INTO invitations (family_id, role, token_hash, expires_at)
				SELECT id, 'member', $1, now() + interval '14 days' FROM families WHERE name = 'The Parks'`, hash[:])
			b := f.signedIn(t, "ann@example.com")
			b.keep(getPage(t, f.url+"/invite/parks").header)
			user := f.userID(t, "ann@example.com")
			var acceptErr, commandErr error
			f.whileHeld(t, userLock("ann@example.com"), nil,
				func() { commandErr = command(context.Background(), f.ownerDSN(), user) },
				func() { _, acceptErr = b.accept(context.Background(), "Ann") })
			if commandErr != nil {
				t.Fatalf("%s: %v", name, commandErr)
			}
			if acceptErr != nil && connect.CodeOf(acceptErr) != connect.CodeUnauthenticated {
				t.Errorf("accept: %v", acceptErr)
			}
			if n := f.count(t, sessionCount); n != 0 {
				t.Errorf("%d sessions", n)
			}
		})
	}
}

// An invited person who became a user after their proof accepts while the
// operator acts on that user.
func TestOperator_02AC62_AnAcceptanceByProofGivesNoSession(t *testing.T) {
	for name, command := range operatorCommands {
		t.Run(name, func(t *testing.T) {
			f := newSignInFixture(t)
			b := f.proved(t, "new@example.com")
			f.exec(t, "INSERT INTO families (name) VALUES ('The Parks')")
			f.exec(t, `WITH u AS (INSERT INTO users DEFAULT VALUES RETURNING id),
				a AS (INSERT INTO verified_addresses (address, user_id) SELECT 'new@example.com', id FROM u),
				m AS (INSERT INTO memberships (user_id, family_id, role, display_name)
					SELECT u.id, f.id, 'member', 'New' FROM u, families f WHERE f.name = 'The Parks')
				INSERT INTO identities (user_id, provider, issuer, subject, verified_email)
				SELECT id, 'email', 'urn:giftlist:email-otp', 'new@example.com', 'new@example.com' FROM u`)
			user := f.userID(t, "new@example.com")
			var outcome authv1.Outcome
			var acceptErr, commandErr error
			f.whileHeld(t, userLock("new@example.com"), nil,
				func() { commandErr = command(context.Background(), f.ownerDSN(), user) },
				func() { outcome, acceptErr = b.accept(context.Background(), "New") })
			if commandErr != nil {
				t.Fatalf("%s: %v", name, commandErr)
			}
			if acceptErr != nil || outcome != authv1.Outcome_OUTCOME_FAILED {
				t.Errorf("accept: %v, %v", outcome, acceptErr)
			}
			if n := f.count(t, sessionCount); n != 0 {
				t.Errorf("%d sessions", n)
			}
		})
	}
}

func TestOperator_02AC61_EndingAUsersSessionsWaitsForALoginInFlight(t *testing.T) {
	f := newSignInFixture(t)
	user := f.userID(t, "ann@example.com")
	// What a login does: the user's lock, then the session.
	login := append(userLock("ann@example.com"),
		`INSERT INTO sessions (token_hash, user_id, membership_id, created_at, last_seen_at)
		SELECT sha256('in flight'), user_id, id, now(), now() FROM memberships
		WHERE user_id = '`+user.String()+`'`)
	var ended int64
	var endErr error
	f.whileHeld(t, login, nil,
		func() { ended, endErr = auth.EndSessions(context.Background(), f.ownerDSN(), user) })
	if endErr != nil || ended != 1 {
		t.Errorf("ended %d, %v; want the one in flight", ended, endErr)
	}
}

// The command loses a deadlock with whoever holds one of the invitations it
// revokes and then asks for the user's lock, as an acceptance does.
func TestOperator_02AC69_ACommandThatLosesADeadlockRunsAgain(t *testing.T) {
	for name, command := range operatorCommands {
		t.Run(name, func(t *testing.T) {
			f := newSignInFixture(t)
			f.invitationBy(t, "ann@example.com", "by-ann")
			user := f.userID(t, "ann@example.com")
			var commandErr error
			f.whileHeld(t,
				[]string{"SELECT 1 FROM invitations WHERE created_by = '" + user.String() + "' FOR UPDATE"},
				// The command waits for that row by now: this closes the cycle.
				userLock("ann@example.com"),
				func() { commandErr = command(context.Background(), f.ownerDSN(), user) })
			if commandErr != nil {
				t.Fatalf("%s: %v", name, commandErr)
			}
			if f.usable(t, "by-ann") {
				t.Error("the invitation still works")
			}
		})
	}
}

// A login of any user that is being written when all sessions end does not
// survive it.
func TestOperator_02AC61_EndingAllWaitsForALoginInFlight(t *testing.T) {
	f := newSignInFixture(t)
	var ended int64
	var endErr error
	f.whileHeld(t, []string{`INSERT INTO sessions (token_hash, user_id, membership_id, created_at, last_seen_at)
		SELECT sha256('in flight'), user_id, id, now(), now() FROM memberships LIMIT 1`}, nil,
		func() { ended, endErr = auth.EndAllSessions(context.Background(), f.ownerDSN()) })
	if endErr != nil || ended != 1 {
		t.Errorf("ended %d, %v; want the one in flight", ended, endErr)
	}
	if n := f.count(t, sessionCount); n != 0 {
		t.Errorf("%d sessions", n)
	}
}

func TestOperator_02AC69_TheInvitationsOfTheUserStopWorking(t *testing.T) {
	for name, command := range operatorCommands {
		t.Run(name, func(t *testing.T) {
			f := newSignInFixture(t)
			f.invitationBy(t, "ann@example.com", "by-ann")
			f.invitationBy(t, gil.email, "by-gil")
			if err := command(t.Context(), f.ownerDSN(), f.userID(t, "ann@example.com")); err != nil {
				t.Fatalf("%s: %v", name, err)
			}
			if f.usable(t, "by-ann") {
				t.Error("the user's invitation still works")
			}
			if !f.usable(t, "by-gil") || !f.usable(t, inviteLink) {
				t.Error("another invitation stopped working")
			}
		})
	}
}

func TestOperator_02AC70_EnablingBringsNothingBack(t *testing.T) {
	f := newSignInFixture(t)
	f.invitationBy(t, "ann@example.com", "by-ann")
	old := f.signedIn(t, "ann@example.com")
	user := f.userID(t, "ann@example.com")
	if _, err := auth.DisableUser(t.Context(), f.ownerDSN(), user, time.Now()); err != nil {
		t.Fatal(err)
	}
	if err := auth.EnableUser(t.Context(), f.ownerDSN(), user); err != nil {
		t.Fatal(err)
	}
	if old.alive(t) || f.usable(t, "by-ann") {
		t.Error("an ended session or a revoked invitation came back")
	}
	if !f.signedIn(t, "ann@example.com").alive(t) {
		t.Error("the enabled user cannot sign in")
	}
}
