//go:build integration

package server_test

import (
	"context"
	"crypto/sha256"
	"errors"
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

type operatorCommand func(context.Context, string, pgtype.UUID) error

// accessCommands are those after which the user cannot sign in as before.
var accessCommands = map[string]operatorCommand{
	"disable": func(ctx context.Context, dsn string, user pgtype.UUID) error {
		_, err := auth.DisableUser(ctx, dsn, user, time.Now())
		return err
	},
	"delete": func(ctx context.Context, dsn string, user pgtype.UUID) error {
		_, err := auth.DeleteUser(ctx, dsn, user, time.Now())
		return err
	},
}

// operatorCommands are those that act on one user and end their sessions.
var operatorCommands = map[string]operatorCommand{
	"disable": accessCommands["disable"],
	"delete":  accessCommands["delete"],
	"recover": func(ctx context.Context, dsn string, user pgtype.UUID) error {
		_, err := auth.RecoverUser(ctx, dsn, user, auth.RemoveAll, "recovered@example.com", time.Now())
		return err
	},
}

func TestOperator_02AC62_ADisabledOrDeletedUserGetsNoSession(t *testing.T) {
	for name, command := range accessCommands {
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

func TestOperator_02AC63_ARecoveredAccountSignsInWithTheNewAddressOnly(t *testing.T) {
	for name, tc := range map[string]struct {
		// lost is the address of the user before; google whether their identity
		// is Google's.
		lost, remove string
		google       bool
	}{
		"a lost Google account": {gil.email, auth.RemoveGoogle, true},
		"a lost mailbox":        {"ann@example.com", auth.RemoveEmail, false},
		"both":                  {gil.email, auth.RemoveAll, true},
	} {
		t.Run(name, func(t *testing.T) {
			f := newSignInFixture(t)
			var old *browser
			if tc.google {
				old = f.googled(t)
			} else {
				old = f.signedIn(t, tc.lost)
			}
			user := f.userID(t, tc.lost)
			ended, err := auth.RecoverUser(t.Context(), f.ownerDSN(), user, tc.remove, "Back@Example.com", time.Now())
			if err != nil || ended.Sessions != 1 {
				t.Fatalf("RecoverUser: %+v, %v", ended, err)
			}
			if old.alive(t) {
				t.Error("the old session still works")
			}
			if tc.google {
				if got := f.browser().google(t, gil); got != outcomePage("needs_invitation") {
					t.Errorf("the removed Google account: %q", got)
				}
			} else {
				sent := len(f.mails.sent())
				f.browser().ask(t, tc.lost)
				if len(f.mails.sent()) != sent {
					t.Error("a code was sent to the lost address")
				}
			}
			if f.userID(t, "back@example.com") != user {
				t.Error("the new address is not the user's")
			}
			if !f.signedIn(t, "back@example.com").alive(t) {
				t.Error("the new address does not sign in")
			}
		})
	}
}

func TestOperator_02AC63_AnAddressOfAnotherUserChangesNothing(t *testing.T) {
	f := newSignInFixture(t)
	f.invitationBy(t, gil.email, "by-gil")
	b := f.googled(t)
	before := f.everything(t)
	_, err := auth.RecoverUser(t.Context(), f.ownerDSN(), f.userID(t, gil.email),
		auth.RemoveAll, "ann@example.com", time.Now())
	if !errors.Is(err, auth.ErrAddressTaken) {
		t.Fatalf("RecoverUser: %v", err)
	}
	if after := f.everything(t); after != before {
		t.Errorf("identities: %q, were %q", after, before)
	}
	if !b.alive(t) || !f.usable(t, "by-gil") {
		t.Error("a session or an invitation was ended")
	}
}

// Of a user with both identities, only those named go.
func TestOperator_02AC63_OnlyTheNamedIdentitiesAreRemoved(t *testing.T) {
	for _, remove := range []string{auth.RemoveEmail, auth.RemoveGoogle, auth.RemoveAll} {
		for name, address := range map[string]string{
			"one address": "ann@example.com", "two addresses": "other@example.com",
		} {
			t.Run(remove+", "+name, func(t *testing.T) {
				f := newSignInFixture(t)
				if address == "ann@example.com" {
					f.giveAnnGoogle(t, address)
				} else {
					f.giveAnnOtherGoogle(t)
				}
				user := f.userID(t, "ann@example.com")
				if _, err := auth.RecoverUser(t.Context(), f.ownerDSN(), user, remove,
					"back@example.com", time.Now()); err != nil {
					t.Fatalf("RecoverUser: %v", err)
				}

				// Read before Google signs in, which can change its address.
				var addresses string
				if err := f.owner.QueryRow(t.Context(), `SELECT string_agg(address, ',' ORDER BY address)
					FROM verified_addresses WHERE user_id = $1`, user).Scan(&addresses); err != nil {
					t.Fatal(err)
				}
				wantAddresses, wantGoogle := "back@example.com", outcomePage("needs_invitation")
				if remove == auth.RemoveEmail {
					// The Google identity keeps its address.
					wantAddresses, wantGoogle = address+",back@example.com", "/"
					if address > "back@example.com" {
						wantAddresses = "back@example.com," + address
					}
				}
				if addresses != wantAddresses {
					t.Errorf("addresses %q, want %q", addresses, wantAddresses)
				}
				// A code for the lost address signs nobody in by email.
				if got := f.count(t, "SELECT count(*) FROM identities WHERE subject = 'ann@example.com'"); got != 0 {
					t.Error("the old email identity stayed")
				}
				if got := f.browser().google(t, person{sub: "sub-ann", email: address}); got != wantGoogle {
					t.Errorf("by Google: %q, want %q", got, wantGoogle)
				}
			})
		}
	}
}

// Another transaction takes the address while the recovery stores it.
func TestOperator_02AC63_AnAddressTakenMeanwhileChangesNothing(t *testing.T) {
	f := newSignInFixture(t)
	b := f.signedIn(t, "ann@example.com")
	user := f.userID(t, "ann@example.com")
	var err error
	f.whileHeld(t, []string{`WITH u AS (INSERT INTO users DEFAULT VALUES RETURNING id)
		INSERT INTO verified_addresses (address, user_id) SELECT 'back@example.com', id FROM u`}, nil,
		func() {
			_, err = auth.RecoverUser(context.Background(), f.ownerDSN(), user, auth.RemoveAll,
				"back@example.com", time.Now())
		})
	if !errors.Is(err, auth.ErrAddressTaken) {
		t.Fatalf("RecoverUser: %v", err)
	}
	if !b.alive(t) {
		t.Error("the session ended")
	}
}
