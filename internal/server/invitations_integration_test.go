//go:build integration

package server_test

import (
	"context"
	"slices"
	"strings"
	"testing"

	"connectrpc.com/connect"

	"github.com/alvarogonzalezalvarez/spec-driven-ai-architecture-lab/internal/auth"
	authv1 "github.com/alvarogonzalezalvarez/spec-driven-ai-architecture-lab/internal/gen/proto/giftlist/auth/v1"
	familyv1 "github.com/alvarogonzalezalvarez/spec-driven-ai-architecture-lab/internal/gen/proto/giftlist/family/v1"
)

const pendingByAdmin = `SELECT count(*) FROM invitations
	WHERE created_by IS NOT NULL AND accepted_at IS NULL AND revoked_at IS NULL`

// admin makes the user of address an admin and signs them in by code, which is
// fresh.
func (f *signInFixture) admin(t *testing.T, address string) *browser {
	t.Helper()
	f.exec(t, "UPDATE memberships SET role = 'admin' WHERE display_name = $1", address)
	return f.signedIn(t, address)
}

// invite returns the token of a new invitation.
func (b *browser) invite(ctx context.Context, role authv1.Role, label string) (string, string, error) {
	res, err := send(ctx, b, b.f.family.CreateInvitation,
		&familyv1.CreateInvitationRequest{Role: role, Label: label})
	if err != nil {
		return "", "", err
	}
	token, _ := strings.CutPrefix(res.Msg.GetLink(), appURL+"/invite/")
	return token, res.Msg.GetFamilyName(), nil
}

func (b *browser) invitations(t *testing.T) []*familyv1.Invitation {
	t.Helper()
	res, err := send(t.Context(), b, b.f.family.ListInvitations, &familyv1.ListInvitationsRequest{})
	if err != nil {
		t.Fatalf("ListInvitations: %v", err)
	}
	return res.Msg.GetInvitations()
}

func (b *browser) revoke(ctx context.Context, id string) error {
	_, err := send(ctx, b, b.f.family.RevokeInvitation, &familyv1.RevokeInvitationRequest{InvitationId: id})
	return err
}

// labels are those of the invitations that the browser lists.
func (b *browser) labels(t *testing.T) []string {
	t.Helper()
	var out []string
	for _, i := range b.invitations(t) {
		out = append(out, i.GetLabel())
	}
	return out
}

func TestInvitations_02AC59_AnAdminCreatesListsAndRevokes(t *testing.T) {
	f := newSignInFixture(t)
	ann := f.admin(t, "ann@example.com")
	// The invitation of the fixture, which bootstrap would have made.
	if got := ann.labels(t); !slices.Equal(got, []string{""}) {
		t.Fatalf("pending before: %q", got)
	}

	token, familyName, err := ann.invite(t.Context(), authv1.Role_ROLE_ADMIN, "  Aunt May  ")
	if err != nil || len(token) != 43 || familyName != "The Lees" {
		t.Fatalf("CreateInvitation: %q, %q, %v", token, familyName, err)
	}
	if strings.Contains(f.logs.String(), token) || strings.Contains(f.logs.String(), "Aunt May") {
		t.Error("the log holds the token or the label")
	}
	if got := ann.labels(t); !slices.Equal(got, []string{"Aunt May", ""}) {
		t.Errorf("labels = %q", got)
	}
	listed, err := send(t.Context(), ann, f.family.ListInvitations, &familyv1.ListInvitationsRequest{})
	if err != nil {
		t.Fatalf("ListInvitations: %v", err)
	}
	var lees string
	if err := f.owner.QueryRow(t.Context(), "SELECT id::text FROM families WHERE name = 'The Lees'").
		Scan(&lees); err != nil {
		t.Fatal(err)
	}
	if got := listed.Msg.GetFamilyId(); got != lees {
		t.Errorf("family = %q, want %q", got, lees)
	}
	made := ann.invitations(t)[0]
	if made.GetRole() != authv1.Role_ROLE_ADMIN ||
		made.GetExpiresAt().AsTime().Sub(f.clock()) != auth.InvitationLifetime {
		t.Errorf("invitation = %v", made)
	}

	// The role chosen is the one that joining gives.
	f.exec(t, "DELETE FROM invitations WHERE created_by IS NULL")
	b := f.browser()
	b.keep(getPage(t, f.url+"/invite/"+token).header)
	if got, err := b.verify(t.Context(), b.askCode(t, "may@example.com")); err != nil ||
		got != authv1.Outcome_OUTCOME_JOIN {
		t.Fatalf("verify: %v, %v", got, err)
	}
	if got, err := b.accept(t.Context(), "May"); err != nil || got != authv1.Outcome_OUTCOME_SIGNED_IN {
		t.Fatalf("accept: %v, %v", got, err)
	}
	if got := b.viewer(t).GetMemberships()[0].GetRole(); got != authv1.Role_ROLE_ADMIN {
		t.Errorf("role = %v", got)
	}

	token, _, err = ann.invite(t.Context(), authv1.Role_ROLE_MEMBER, strings.Repeat("ñ", 80))
	if err != nil || !f.usable(t, token) {
		t.Fatalf("a label of 80: %v", err)
	}
	if err := ann.revoke(t.Context(), ann.invitations(t)[0].GetInvitationId()); err != nil {
		t.Fatalf("RevokeInvitation: %v", err)
	}
	if f.usable(t, token) || len(ann.invitations(t)) != 0 {
		t.Error("the revoked invitation is still pending")
	}
}

func TestInvitations_02AC59_ABadRoleOrLabelIsRefused(t *testing.T) {
	f := newSignInFixture(t)
	ann := f.admin(t, "ann@example.com")
	for name, tc := range map[string]struct {
		role  authv1.Role
		label string
	}{
		"no role":      {authv1.Role_ROLE_UNSPECIFIED, ""},
		"unknown role": {authv1.Role(9), ""},
		"long label":   {authv1.Role_ROLE_MEMBER, strings.Repeat("a", 81)},
		"control char": {authv1.Role_ROLE_MEMBER, "a\nb"},
	} {
		if _, _, err := ann.invite(t.Context(), tc.role, tc.label); connect.CodeOf(err) != connect.CodeInvalidArgument {
			t.Errorf("%s: %v", name, err)
		}
	}
	if n := f.count(t, pendingByAdmin); n != 0 {
		t.Errorf("%d invitations", n)
	}
}

// Every ID that is not a pending invitation of the family gets one answer.
func TestInvitations_02AC59_AnotherFamilysInvitationsCannotBeSeenOrRevoked(t *testing.T) {
	f := newSignInFixture(t)
	ann := f.admin(t, "ann@example.com")
	f.exec(t, "INSERT INTO families (name) VALUES ('The Parks')")
	ids := map[string]string{"nonexistent": "0190a000-0000-7000-8000-000000000001", "not an ID": "x"}
	for name, set := range map[string]struct{ family, columns, values string }{
		"another family's": {"The Parks", "", ""},
		"revoked":          {"The Lees", ", revoked_at", ", now()"},
		"accepted":         {"The Lees", ", accepted_at", ", now()"},
		"expired":          {"The Lees", "", ""},
	} {
		expires := "now() + interval '1 day'"
		if name == "expired" {
			expires = "now() - interval '1 day'"
		}
		var id string
		if err := f.owner.QueryRow(t.Context(), `INSERT INTO invitations
			(family_id, role, token_hash, expires_at`+set.columns+`)
			SELECT id, 'member', sha256($1::bytea), `+expires+set.values+`
			FROM families WHERE name = $2 RETURNING id::text`, name, set.family).Scan(&id); err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		ids[name] = id
	}

	if got := ann.invitations(t); len(got) != 1 {
		t.Errorf("listed: %v", got)
	}
	var message string
	for name, id := range ids {
		err := ann.revoke(t.Context(), id)
		if connect.CodeOf(err) != connect.CodeNotFound {
			t.Errorf("%s: %v", name, err)
			continue
		}
		if message == "" {
			message = err.Error()
		} else if err.Error() != message {
			t.Errorf("%s: %q, others %q", name, err.Error(), message)
		}
	}
	if n := f.count(t, "SELECT count(*) FROM invitations WHERE revoked_at IS NOT NULL"); n != 1 {
		t.Errorf("%d revoked, want the seeded one", n)
	}
}

func TestInvitations_02AC59_OnlyAFreshAdminManagesThem(t *testing.T) {
	f := newSignInFixture(t)
	member := f.signedIn(t, "ann@example.com")
	stale := f.googled(t)
	f.exec(t, "UPDATE memberships SET role = 'admin' WHERE display_name = $1", gil.email)

	for name, tc := range map[string]struct {
		b    *browser
		want connect.Code
	}{
		"member":      {member, connect.CodePermissionDenied},
		"stale admin": {stale, connect.CodeFailedPrecondition},
		"no session":  {f.browser(), connect.CodeUnauthenticated},
	} {
		_, _, create := tc.b.invite(t.Context(), authv1.Role_ROLE_MEMBER, "")
		_, list := send(t.Context(), tc.b, f.family.ListInvitations, &familyv1.ListInvitationsRequest{})
		revoke := tc.b.revoke(t.Context(), "0190a000-0000-7000-8000-000000000001")
		for method, err := range map[string]error{"create": create, "list": list, "revoke": revoke} {
			if connect.CodeOf(err) != tc.want {
				t.Errorf("%s, %s: %v, want %v", name, method, err, tc.want)
			}
		}
	}
	if n := f.count(t, pendingByAdmin); n != 0 {
		t.Errorf("%d invitations", n)
	}
}

// The creation of an invitation and each operator's command take turns, in
// either order, and none of the admin's stays pending.
func TestInvitations_02AC69_NoneOfAnAdminActedOnStaysPending(t *testing.T) {
	// Without the creator: deleting them clears it, so a leaked invitation would
	// not be told apart. Only the fixture's may stay.
	const pending = "SELECT count(*) FROM invitations WHERE accepted_at IS NULL AND revoked_at IS NULL"
	for name, command := range operatorCommands {
		for _, commandFirst := range []bool{true, false} {
			order := map[bool]string{true: "command first", false: "creation first"}[commandFirst]
			t.Run(name+", "+order, func(t *testing.T) {
				f := newSignInFixture(t)
				ann := f.admin(t, "ann@example.com")
				user := f.userID(t, "ann@example.com")
				var createErr, commandErr error
				calls := []func(){
					func() { commandErr = command(context.Background(), f.ownerDSN(), user) },
					func() {
						_, _, createErr = ann.invite(context.Background(), authv1.Role_ROLE_MEMBER, "")
					},
				}
				if !commandFirst {
					slices.Reverse(calls)
				}
				f.whileHeld(t, userLock("ann@example.com"), nil, calls...)

				if commandErr != nil {
					t.Fatalf("%s: %v", name, commandErr)
				}
				// After the command the session is gone.
				if commandFirst && connect.CodeOf(createErr) != connect.CodeUnauthenticated {
					t.Errorf("CreateInvitation: %v, want Unauthenticated", createErr)
				}
				if !commandFirst && createErr != nil {
					t.Errorf("CreateInvitation: %v", createErr)
				}
				if n := f.count(t, pending); n != 1 {
					t.Errorf("%d pending invitations, want the fixture's", n)
				}
			})
		}
	}
}
