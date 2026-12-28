//go:build integration

package main

import (
	"crypto/sha256"
	"encoding/base64"
	"io"
	"strings"
	"sync"
	"testing"

	"github.com/alvarogonzalezalvarez/spec-driven-ai-architecture-lab/internal/migrate"
	"github.com/alvarogonzalezalvarez/spec-driven-ai-architecture-lab/internal/testdb"
)

func TestApp_02AC10_02AC14_BootstrapPrintsOneAdminInvitationAndCreatesNoUser(t *testing.T) {
	d := testdb.Start(t)
	if err := migrate.Run(t.Context(), d.OwnerDSN(), "up", io.Discard); err != nil {
		t.Fatalf("migrate up: %v", err)
	}
	owner := d.Owner(t)
	count := func(sql string, args ...any) int {
		t.Helper()
		var n int
		if err := owner.QueryRow(t.Context(), sql, args...).Scan(&n); err != nil {
			t.Fatalf("%s: %v", sql, err)
		}
		return n
	}
	const pending = `SELECT count(*) FROM invitations i JOIN families f ON f.id = i.family_id
		WHERE f.name = 'García' AND i.created_by IS NULL
		AND i.accepted_at IS NULL AND i.revoked_at IS NULL`

	// A fresh installation has no user, password, hint or secret question.
	if n := count("SELECT count(*) FROM users") + count("SELECT count(*) FROM invitations"); n != 0 {
		t.Fatalf("a fresh installation has %d users or invitations", n)
	}
	const columns = `SELECT count(*) FROM information_schema.columns WHERE table_schema = 'giftlist'`
	if n := count(columns + " AND table_name = 'users'"); n == 0 {
		t.Fatal("found no column of giftlist.users: the check below would pass vacuously")
	}
	if n := count(columns + " AND column_name ~* 'passw|hint|question|answer|secret'"); n != 0 {
		t.Errorf("%d columns look like a password, hint or secret question", n)
	}

	vars := map[string]string{
		"MIGRATE_DATABASE_URL": d.OwnerDSN(), "PUBLIC_BASE_URL": "https://gifts.example.com/",
	}
	bootstrap := func() string {
		t.Helper()
		code, stdout, stderr := runApp(t, vars, "admin", "bootstrap", "--family", "García")
		if code != 0 {
			t.Errorf("bootstrap: exit %d, stderr %s", code, stderr)
			return ""
		}
		link := strings.TrimSuffix(stdout, "\n")
		token, ok := strings.CutPrefix(link, "https://gifts.example.com/invite/")
		if !ok || strings.Contains(link, "\n") {
			t.Errorf("stdout = %q, want one invitation link", stdout)
			return ""
		}
		if strings.Contains(stderr, token) || !strings.Contains(stderr, `"msg":"operator command"`) {
			t.Errorf("stderr must log the command without the token: %s", stderr)
		}
		return token
	}

	// Invitations that bootstrap must leave alone: of another family, already
	// accepted, and created by a member.
	seed := func(sql string) {
		t.Helper()
		if _, err := owner.Exec(t.Context(), sql); err != nil {
			t.Fatalf("%s: %v", sql, err)
		}
	}
	seed(`INSERT INTO families (name) VALUES ('García'), ('López')`)
	seed(`INSERT INTO users DEFAULT VALUES`)
	seed(`INSERT INTO invitations (family_id, role, token_hash, expires_at, accepted_at, created_by)
		SELECT f.id, 'admin', sha256(v.label::bytea), now() + interval '1 day',
		       CASE WHEN v.label = 'accepted' THEN now() END,
		       CASE WHEN v.label = 'by a member' THEN (SELECT id FROM users) END
		FROM (VALUES ('other family', 'López'), ('accepted', 'García'), ('by a member', 'García'))
		     AS v (label, family)
		JOIN families f ON f.name = v.family`)
	untouched := func() int {
		t.Helper()
		return count(`SELECT count(*) FROM invitations WHERE revoked_at IS NULL
			AND token_hash IN (sha256('other family'), sha256('accepted'), sha256('by a member'))`)
	}

	first := bootstrap()
	raw, err := base64.RawURLEncoding.DecodeString(first)
	if err != nil || len(raw) != 32 {
		t.Fatalf("token decodes to %d bytes (err %v), want 32", len(raw), err)
	}
	hash := sha256.Sum256([]byte(first))
	if count(`SELECT count(*) FROM invitations i JOIN families f ON f.id = i.family_id
		WHERE i.token_hash = $1 AND f.name = 'García' AND i.role = 'admin' AND i.created_by IS NULL
		AND i.expires_at BETWEEN now() + interval '14 days' - interval '1 minute'
		                     AND now() + interval '14 days' + interval '1 minute'`, hash[:]) != 1 {
		t.Error("the stored invitation is not a 14-day admin invitation with the hash of the token")
	}

	// Again, and concurrently: one family, one usable invitation, no user.
	second := bootstrap()
	if second == first {
		t.Error("the same token twice")
	}
	if n := count(pending+" AND token_hash = $1", hash[:]); n != 0 {
		t.Error("the first invitation was not revoked")
	}
	var wg sync.WaitGroup
	for range 8 {
		wg.Go(func() { bootstrap() })
	}
	wg.Wait()

	if n := count(pending); n != 1 {
		t.Errorf("%d usable invitations, want 1", n)
	}
	if n := count("SELECT count(*) FROM families"); n != 2 {
		t.Errorf("%d families, want the 2 that existed", n)
	}
	if n := count("SELECT count(*) FROM users"); n != 1 {
		t.Errorf("%d users, want only the seeded one", n)
	}
	if n := untouched(); n != 3 {
		t.Errorf("%d of the 3 invitations that are not pending bootstrap ones survived", n)
	}
}
