//go:build integration

package server_test

import (
	"slices"
	"testing"

	"connectrpc.com/connect"

	authv1 "github.com/alvarogonzalezalvarez/spec-driven-ai-architecture-lab/internal/gen/proto/giftlist/auth/v1"
	familyv1 "github.com/alvarogonzalezalvarez/spec-driven-ai-architecture-lab/internal/gen/proto/giftlist/family/v1"
)

// members is the names and roles that the browser's family page would list.
func (b *browser) members(t *testing.T) []string {
	t.Helper()
	res, err := send(t.Context(), b, b.f.family.ListMembers, &familyv1.ListMembersRequest{})
	if err != nil {
		t.Fatalf("ListMembers: %v", err)
	}
	var out []string
	for _, m := range res.Msg.GetMembers() {
		// The ID is that of the membership of this name, not of the user.
		var got int
		if err := b.f.owner.QueryRow(t.Context(),
			"SELECT count(*) FROM memberships WHERE id::text = $1 AND display_name = $2",
			m.GetMemberId(), m.GetDisplayName()).Scan(&got); err != nil {
			t.Fatal(err)
		}
		if got != 1 {
			t.Errorf("%s: %q is not their member ID", m.GetDisplayName(), m.GetMemberId())
		}
		out = append(out, m.GetDisplayName()+" "+m.GetRole().String())
	}
	return out
}

func TestFamily_02AC64_AMemberListsTheMembersOfTheActiveFamily(t *testing.T) {
	f := newSignInFixture(t)
	f.exec(t, "INSERT INTO families (name) VALUES ('The Parks')")
	f.exec(t, `INSERT INTO memberships (user_id, family_id, role, display_name, created_at)
		SELECT a.user_id, f.id, 'admin', 'Ann Park', now() + interval '1 hour'
		FROM verified_addresses a, families f WHERE a.address = 'ann@example.com' AND f.name = 'The Parks'`)
	b := f.signedIn(t, "ann@example.com")

	// The oldest family is the active one; its members by name.
	lees := []string{
		"ann@example.com ROLE_MEMBER", "dan@example.com ROLE_MEMBER",
		"dee@example.com ROLE_MEMBER", "gil@example.com ROLE_MEMBER",
	}
	if got := b.members(t); !slices.Equal(got, lees) {
		t.Errorf("The Lees = %v", got)
	}

	var parks string
	if err := f.owner.QueryRow(t.Context(), "SELECT id::text FROM families WHERE name = 'The Parks'").
		Scan(&parks); err != nil {
		t.Fatal(err)
	}
	if _, err := send(t.Context(), b, f.client.SwitchFamily,
		&authv1.SwitchFamilyRequest{FamilyId: parks}); err != nil {
		t.Fatalf("SwitchFamily: %v", err)
	}
	if got := b.members(t); !slices.Equal(got, []string{"Ann Park ROLE_ADMIN"}) {
		t.Errorf("The Parks = %v", got)
	}

	_, err := send(t.Context(), f.browser(), f.family.ListMembers, &familyv1.ListMembersRequest{})
	if connect.CodeOf(err) != connect.CodeUnauthenticated {
		t.Errorf("without a session: %v", err)
	}
}
