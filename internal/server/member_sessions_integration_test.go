//go:build integration

package server_test

import (
	"context"
	"strings"
	"testing"

	"connectrpc.com/connect"

	authv1 "github.com/alvarogonzalezalvarez/spec-driven-ai-architecture-lab/internal/gen/proto/giftlist/auth/v1"
	familyv1 "github.com/alvarogonzalezalvarez/spec-driven-ai-architecture-lab/internal/gen/proto/giftlist/family/v1"
)

// memberID is that of the membership of address in family.
func (f *signInFixture) memberID(t *testing.T, address, family string) string {
	t.Helper()
	var id string
	if err := f.owner.QueryRow(t.Context(), `SELECT m.id::text FROM memberships m
		JOIN families f ON f.id = m.family_id
		JOIN verified_addresses a ON a.user_id = m.user_id
		WHERE a.address = $1 AND f.name = $2`, address, family).Scan(&id); err != nil {
		t.Fatalf("member %s of %s: %v", address, family, err)
	}
	return id
}

func (b *browser) endMember(ctx context.Context, id string) (map[string][]string, error) {
	res, err := send(ctx, b, b.f.family.EndMemberSessions, &familyv1.EndMemberSessionsRequest{MemberId: id})
	if err != nil {
		return nil, err
	}
	return res.Header(), nil
}

func TestMembers_02AC60_AnAdminEndsEverySessionOfAMember(t *testing.T) {
	f := newSignInFixture(t)
	ann := f.admin(t, "ann@example.com")
	// The member is also in another family: every session of theirs ends.
	f.exec(t, "INSERT INTO families (name) VALUES ('The Parks')")
	f.exec(t, `INSERT INTO memberships (user_id, family_id, role, display_name)
		SELECT a.user_id, f.id, 'member', 'Gil' FROM verified_addresses a, families f
		WHERE a.address = $1 AND f.name = 'The Parks'`, gil.email)
	one, two := f.googled(t), f.googled(t)
	var parks string
	if err := f.owner.QueryRow(t.Context(), "SELECT id::text FROM families WHERE name = 'The Parks'").
		Scan(&parks); err != nil {
		t.Fatal(err)
	}
	if _, err := send(t.Context(), two, f.client.SwitchFamily,
		&authv1.SwitchFamilyRequest{FamilyId: parks}); err != nil {
		t.Fatalf("SwitchFamily: %v", err)
	}

	header, err := ann.endMember(t.Context(), f.memberID(t, gil.email, "The Lees"))
	if err != nil {
		t.Fatalf("EndMemberSessions: %v", err)
	}
	if len(setCookies(header)) != 0 {
		t.Error("the admin's cookies changed")
	}
	if one.alive(t) || two.alive(t) || !ann.alive(t) {
		t.Error("the member keeps a session, or the admin lost theirs")
	}
	if !strings.Contains(f.logs.String(), `"reason":"ended by an admin"`) {
		t.Error("no event")
	}
}

func TestMembers_02AC60_AMemberOfAnotherFamilyIsUnknown(t *testing.T) {
	f := newSignInFixture(t)
	ann := f.admin(t, "ann@example.com")
	f.exec(t, "INSERT INTO families (name) VALUES ('The Parks')")
	f.exec(t, `INSERT INTO memberships (user_id, family_id, role, display_name)
		SELECT a.user_id, f.id, 'member', 'Gil' FROM verified_addresses a, families f
		WHERE a.address = $1 AND f.name = 'The Parks'`, gil.email)
	b := f.googled(t)

	var message string
	for name, id := range map[string]string{
		"another family's": f.memberID(t, gil.email, "The Parks"),
		"nonexistent":      "0190a000-0000-7000-8000-000000000001",
		"not an ID":        "x",
	} {
		_, err := ann.endMember(t.Context(), id)
		if connect.CodeOf(err) != connect.CodeNotFound {
			t.Fatalf("%s: %v", name, err)
		}
		if message == "" {
			message = err.Error()
		} else if err.Error() != message {
			t.Errorf("%s: %q, others %q", name, err.Error(), message)
		}
	}
	if !b.alive(t) {
		t.Error("the session ended")
	}
}

func TestMembers_02AC60_AnAdminWhoNamesThemselfIsSignedOut(t *testing.T) {
	f := newSignInFixture(t)
	ann := f.admin(t, "ann@example.com")
	other := f.signedIn(t, "ann@example.com")
	header, err := ann.clone().endMember(t.Context(), f.memberID(t, "ann@example.com", "The Lees"))
	if err != nil {
		t.Fatalf("EndMemberSessions: %v", err)
	}
	clearsEverything(t, header)
	if ann.alive(t) || other.alive(t) {
		t.Error("a session still works")
	}
}

func TestMembers_02AC60_OnlyAFreshAdminEndsThem(t *testing.T) {
	f := newSignInFixture(t)
	member := f.signedIn(t, "ann@example.com")
	stale := f.googled(t)
	f.exec(t, "UPDATE memberships SET role = 'admin' WHERE display_name = $1", gil.email)
	target := f.memberID(t, "ann@example.com", "The Lees")
	for name, tc := range map[string]struct {
		b    *browser
		want connect.Code
	}{
		"member":      {member, connect.CodePermissionDenied},
		"stale admin": {stale, connect.CodeFailedPrecondition},
		"no session":  {f.browser(), connect.CodeUnauthenticated},
	} {
		if _, err := tc.b.endMember(t.Context(), target); connect.CodeOf(err) != tc.want {
			t.Errorf("%s: %v, want %v", name, err, tc.want)
		}
	}
	if !member.alive(t) {
		t.Error("the session ended")
	}
}

// A login that the member has in flight must not leave a session behind.
func TestMembers_02AC60_ALoginInFlightLeavesNoSession(t *testing.T) {
	f := newSignInFixture(t)
	f.exec(t, "UPDATE memberships SET role = 'admin' WHERE display_name = $1", gil.email)
	admin := f.verified(t)
	b := f.browser()
	code := b.askCode(t, "ann@example.com")
	id := f.memberID(t, "ann@example.com", "The Lees")
	var got authv1.Outcome
	var loginErr, err error
	f.whileHeld(t, userLock("ann@example.com"), nil,
		func() { got, loginErr = b.verify(context.Background(), code) },
		func() { _, err = admin.endMember(context.Background(), id) })
	if loginErr != nil || got != authv1.Outcome_OUTCOME_SIGNED_IN {
		t.Fatalf("login: %v, %v", got, loginErr)
	}
	if err != nil {
		t.Fatalf("EndMemberSessions: %v", err)
	}
	if n := f.count(t, `SELECT count(*) FROM sessions s JOIN verified_addresses a ON a.user_id = s.user_id
		WHERE a.address = 'ann@example.com'`); n != 0 {
		t.Errorf("the login left %d sessions", n)
	}
}

// The member is deleted while the call waits for their lock.
func TestMembers_02AC60_AMemberDeletedMeanwhileIsUnknown(t *testing.T) {
	f := newSignInFixture(t)
	f.exec(t, "UPDATE memberships SET role = 'admin' WHERE display_name = $1", gil.email)
	admin := f.verified(t)
	id := f.memberID(t, "ann@example.com", "The Lees")
	var err error
	f.whileHeld(t, userLock("ann@example.com"),
		[]string{`DELETE FROM users WHERE id =
			(SELECT user_id FROM verified_addresses WHERE address = 'ann@example.com')`},
		func() { _, err = admin.endMember(context.Background(), id) })
	if connect.CodeOf(err) != connect.CodeNotFound {
		t.Errorf("EndMemberSessions: %v, want NotFound", err)
	}
}

// Two admins who end each other at once: one of them does it.
func TestMembers_02AC60_TwoAdminsEndingEachOtherDoNotDeadlock(t *testing.T) {
	f := newSignInFixture(t)
	ann := f.admin(t, "ann@example.com")
	f.exec(t, "UPDATE memberships SET role = 'admin' WHERE display_name = $1", gil.email)
	other := f.verified(t)
	annID := f.memberID(t, "ann@example.com", "The Lees")
	gilID := f.memberID(t, gil.email, "The Lees")

	errs := make([]error, 2)
	f.whileHeld(t, userLock("ann@example.com"), nil,
		func() { _, errs[0] = ann.endMember(context.Background(), gilID) },
		func() { _, errs[1] = other.endMember(context.Background(), annID) })

	ok, refused := 0, 0
	for _, err := range errs {
		switch {
		case err == nil:
			ok++
		case connect.CodeOf(err) == connect.CodeUnauthenticated:
			refused++
		default:
			t.Errorf("EndMemberSessions: %v", err)
		}
	}
	if ok != 1 || refused != 1 {
		t.Errorf("%d succeeded, %d refused", ok, refused)
	}
}
