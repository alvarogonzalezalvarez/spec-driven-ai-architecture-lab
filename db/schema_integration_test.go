//go:build integration

package db_test

import (
	"bytes"
	"errors"
	"io"
	"maps"
	"slices"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5/pgconn"

	"github.com/alvarogonzalezalvarez/spec-driven-ai-architecture-lab/internal/migrate"
	"github.com/alvarogonzalezalvarez/spec-driven-ai-architecture-lab/internal/testdb"
)

// wantGrants is the table of spec 02, "Database": every table of the schema and
// every privilege giftlist_app holds on it. Column privileges read as
// "UPDATE(column)". A table that is not listed here fails the test.
var wantGrants = map[string][]string{
	"families":           {"SELECT"},
	"users":              {"INSERT", "SELECT"},
	"memberships":        {"INSERT", "SELECT"},
	"verified_addresses": {"DELETE", "INSERT", "SELECT"},
	"identities":         {"DELETE", "INSERT", "SELECT", "UPDATE(verified_email)"},
	"invitations": {
		"INSERT", "SELECT", "UPDATE(accepted_at)", "UPDATE(accepted_by)",
		"UPDATE(codes_sent)", "UPDATE(revoked_at)",
	},
	"sessions": {
		"DELETE", "INSERT", "SELECT", "UPDATE(fresh_at)", "UPDATE(last_seen_at)",
		"UPDATE(membership_id)", "UPDATE(token_hash)",
	},
	"login_codes": {"DELETE", "INSERT", "SELECT", "UPDATE(attempts)"},
	"code_sends":  {"DELETE", "INSERT", "SELECT"},
	// goose's own bookkeeping: nothing for the runtime role.
	"goose_db_version":        {},
	"goose_db_version_id_seq": {},
}

func TestSchema_02AC01_UpDownUpGrantsExactlyWhatTheSpecLists(t *testing.T) {
	d := testdb.Start(t)
	ctx := t.Context()
	run := func(action string) string {
		t.Helper()
		var out bytes.Buffer
		if err := migrate.Run(ctx, d.OwnerDSN(), action, &out); err != nil {
			t.Fatalf("migrate %s: %v", action, err)
		}
		return out.String()
	}
	owner := d.Owner(t)

	// Up, down until nothing is left, up again.
	run("up")
	for steps := 0; !strings.Contains(run("down"), "nothing to revert"); steps++ {
		if steps > 100 {
			t.Fatal("down never reached the empty schema")
		}
	}
	var left int
	if err := owner.QueryRow(ctx, `SELECT count(*) FROM pg_tables
		WHERE schemaname = 'giftlist' AND tablename <> 'goose_db_version'`).Scan(&left); err != nil {
		t.Fatal(err)
	}
	if left != 0 {
		t.Fatalf("%d tables are left after reverting every migration, want none", left)
	}
	run("up")

	// The grants as the catalog records them, table and column level, for
	// giftlist_app and for PUBLIC.
	rows, err := owner.Query(ctx, `
		SELECT c.relname, COALESCE(g.privilege, '')
		FROM pg_class c
		JOIN pg_namespace n ON n.oid = c.relnamespace AND n.nspname = 'giftlist'
		LEFT JOIN LATERAL (
			SELECT a.privilege_type AS privilege
			FROM aclexplode(c.relacl) a
			WHERE a.grantee IN (0, 'giftlist_app'::regrole::oid)
			UNION ALL
			SELECT a.privilege_type || '(' || att.attname || ')'
			FROM pg_attribute att, aclexplode(att.attacl) a
			WHERE att.attrelid = c.oid AND a.grantee IN (0, 'giftlist_app'::regrole::oid)
		) g ON true
		WHERE c.relkind IN ('r', 'p', 'v', 'm', 'S', 'f')`)
	if err != nil {
		t.Fatal(err)
	}
	got := map[string][]string{}
	for rows.Next() {
		var table, privilege string
		if err := rows.Scan(&table, &privilege); err != nil {
			t.Fatal(err)
		}
		if got[table] == nil {
			got[table] = []string{}
		}
		if privilege != "" {
			got[table] = append(got[table], privilege)
		}
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}

	for _, table := range slices.Sorted(maps.Keys(got)) {
		if _, listed := wantGrants[table]; !listed {
			t.Errorf("table %s exists and the test does not list its grants", table)
		}
	}
	for _, table := range slices.Sorted(maps.Keys(wantGrants)) {
		have, exists := got[table]
		if !exists {
			t.Errorf("table %s does not exist", table)
			continue
		}
		slices.Sort(have)
		if !slices.Equal(have, wantGrants[table]) {
			t.Errorf("%s: giftlist_app holds %v, want %v", table, have, wantGrants[table])
		}
	}
}

// The constraints that spec 02 relies on: an identity cannot point at another
// user's address, and a session cannot take another user's membership.
func TestSchema_02AC01_RowsCannotCrossUsers(t *testing.T) {
	d := testdb.Start(t)
	ctx := t.Context()
	if err := migrate.Run(ctx, d.OwnerDSN(), "up", io.Discard); err != nil {
		t.Fatalf("migrate up: %v", err)
	}
	owner := d.Owner(t)

	var family, alice, bob, aliceMember string
	for _, q := range []struct {
		into *string
		sql  string
		args []any
	}{
		{&family, "INSERT INTO families (name) VALUES ('f') RETURNING id", nil},
		{&alice, "INSERT INTO users DEFAULT VALUES RETURNING id", nil},
		{&bob, "INSERT INTO users DEFAULT VALUES RETURNING id", nil},
	} {
		if err := owner.QueryRow(ctx, q.sql, q.args...).Scan(q.into); err != nil {
			t.Fatalf("%s: %v", q.sql, err)
		}
	}
	if err := owner.QueryRow(ctx, `INSERT INTO memberships (user_id, family_id, role, display_name)
		VALUES ($1, $2, 'member', 'Alice') RETURNING id`, alice, family).Scan(&aliceMember); err != nil {
		t.Fatal(err)
	}
	if _, err := owner.Exec(ctx,
		"INSERT INTO verified_addresses (address, user_id) VALUES ('a@example.com', $1)", alice); err != nil {
		t.Fatal(err)
	}

	wantSQLState := func(what, state string, sql string, args ...any) {
		t.Helper()
		_, err := owner.Exec(ctx, sql, args...)
		var pgErr *pgconn.PgError
		if !errors.As(err, &pgErr) || pgErr.Code != state {
			t.Errorf("%s: error = %v, want SQLSTATE %s", what, err, state)
		}
	}
	const (
		foreignKey = "23503"
		unique     = "23505"
		check      = "23514"
	)
	wantSQLState("an address for a second user", unique,
		"INSERT INTO verified_addresses (address, user_id) VALUES ('a@example.com', $1)", bob)
	wantSQLState("an identity with another user's address", foreignKey,
		`INSERT INTO identities (user_id, provider, issuer, subject, verified_email)
		 VALUES ($1, 'google', 'https://accounts.google.com', 'sub', 'a@example.com')`, bob)
	wantSQLState("an email identity without its address", check,
		`INSERT INTO identities (user_id, provider, issuer, subject)
		 VALUES ($1, 'email', 'urn:giftlist:email-otp', 'a@example.com')`, alice)
	wantSQLState("a session with another user's membership", foreignKey,
		`INSERT INTO sessions (token_hash, user_id, membership_id, created_at, last_seen_at)
		 VALUES (sha256('x'), $1, $2, now(), now())`, bob, aliceMember)
}

// Spec 02, "Database": deleting a user takes their memberships, identities,
// addresses and sessions with them; invitations stay, with the reference
// cleared.
func TestSchema_02AC01_DeletingAUserCascades(t *testing.T) {
	d := testdb.Start(t)
	ctx := t.Context()
	if err := migrate.Run(ctx, d.OwnerDSN(), "up", io.Discard); err != nil {
		t.Fatalf("migrate up: %v", err)
	}
	owner := d.Owner(t)

	var user string
	if err := owner.QueryRow(ctx, "INSERT INTO users DEFAULT VALUES RETURNING id").Scan(&user); err != nil {
		t.Fatal(err)
	}
	for _, stmt := range []string{
		"INSERT INTO families (name) VALUES ('f')",
		`INSERT INTO memberships (user_id, family_id, role, display_name)
		 SELECT $1, id, 'admin', 'Alice' FROM families`,
		"INSERT INTO verified_addresses (address, user_id) VALUES ('a@example.com', $1)",
		`INSERT INTO identities (user_id, provider, issuer, subject, verified_email)
		 VALUES ($1, 'email', 'urn:giftlist:email-otp', 'a@example.com', 'a@example.com')`,
		`INSERT INTO sessions (token_hash, user_id, membership_id, created_at, last_seen_at)
		 SELECT sha256('s'), $1, id, now(), now() FROM memberships`,
		`INSERT INTO invitations (family_id, role, token_hash, created_by, expires_at, accepted_at, accepted_by)
		 SELECT id, 'member', sha256('i'), $1, now(), now(), $1 FROM families`,
	} {
		var args []any
		if strings.Contains(stmt, "$1") {
			args = []any{user}
		}
		if _, err := owner.Exec(ctx, stmt, args...); err != nil {
			t.Fatalf("%s: %v", stmt, err)
		}
	}

	if _, err := owner.Exec(ctx, "DELETE FROM users WHERE id = $1", user); err != nil {
		t.Fatalf("delete the user: %v", err)
	}

	for _, table := range []string{"memberships", "identities", "verified_addresses", "sessions"} {
		var n int
		if err := owner.QueryRow(ctx, "SELECT count(*) FROM "+table).Scan(&n); err != nil {
			t.Fatal(err)
		}
		if n != 0 {
			t.Errorf("%s keeps %d rows of the deleted user", table, n)
		}
	}
	var invitations, referencing int
	if err := owner.QueryRow(ctx, `SELECT count(*),
		count(*) FILTER (WHERE created_by IS NOT NULL OR accepted_by IS NOT NULL)
		FROM invitations`).Scan(&invitations, &referencing); err != nil {
		t.Fatal(err)
	}
	if invitations != 1 || referencing != 0 {
		t.Errorf("invitations = %d, still referencing the user = %d; want 1 and 0", invitations, referencing)
	}
}
