//go:build integration

package db_test

import (
	"errors"
	"io"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5/pgconn"

	"github.com/alvarogonzalezalvarez/spec-driven-ai-architecture-lab/internal/migrate"
	"github.com/alvarogonzalezalvarez/spec-driven-ai-architecture-lab/internal/testdb"
)

// insufficientPrivilege is SQLSTATE 42501, what PostgreSQL answers when a role
// lacks a privilege or is not the owner.
const insufficientPrivilege = "42501"

func wantDenied(t *testing.T, err error, what string) {
	t.Helper()
	var pgErr *pgconn.PgError
	if !errors.As(err, &pgErr) {
		t.Errorf("%s: got %v, want a PostgreSQL permission error", what, err)
		return
	}
	if pgErr.Code != insufficientPrivilege {
		t.Errorf("%s: SQLSTATE %s (%s), want %s", what, pgErr.Code, pgErr.Message, insufficientPrivilege)
	}
}

// AC-08 with the default-deny convention (db/migrations/00001_init.sql): the
// runtime role has no access to what the owner creates until a migration
// grants it explicitly, and it never holds DDL rights.
func TestRoles_AC08_RuntimeRoleIsDefaultDenyAndNeverDDL(t *testing.T) {
	d := testdb.Start(t)
	ctx := t.Context()
	if err := migrate.Run(ctx, d.OwnerDSN(), "up", io.Discard); err != nil {
		t.Fatalf("migrate up: %v", err)
	}
	owner, app := d.Owner(t), d.App(t)

	// Identity: giftlist_app is not the owner of the schema.
	var user, schemaOwner string
	err := app.QueryRow(ctx, `SELECT current_user,
		(SELECT pg_get_userbyid(nspowner) FROM pg_namespace WHERE nspname = 'giftlist')`).Scan(&user, &schemaOwner)
	if err != nil {
		t.Fatal(err)
	}
	if user != "giftlist_app" || schemaOwner != "giftlist_owner" {
		t.Fatalf("connected as %q, schema owned by %q; want giftlist_app and giftlist_owner", user, schemaOwner)
	}

	// Neither role carries a dangerous attribute (spec 01, section 2).
	for _, role := range []string{"giftlist_owner", "giftlist_app"} {
		var super, bypassRLS, createDB, createRole, replication bool
		err := owner.QueryRow(ctx, `SELECT rolsuper, rolbypassrls, rolcreatedb, rolcreaterole, rolreplication
			FROM pg_roles WHERE rolname = $1`, role).Scan(&super, &bypassRLS, &createDB, &createRole, &replication)
		if err != nil {
			t.Fatalf("read pg_roles for %s: %v", role, err)
		}
		for attr, set := range map[string]bool{
			"rolsuper": super, "rolbypassrls": bypassRLS, "rolcreatedb": createDB,
			"rolcreaterole": createRole, "rolreplication": replication,
		} {
			if set {
				t.Errorf("%s has %s = true, want false", role, attr)
			}
		}
	}

	// The migration bookkeeping belongs to the owner: the runtime role can
	// neither read nor rewrite it. The table must exist, so that a denial is
	// not just a missing relation.
	var versionTable *string
	if err := owner.QueryRow(ctx, "SELECT to_regclass('giftlist.goose_db_version')::text").Scan(&versionTable); err != nil {
		t.Fatal(err)
	}
	if versionTable == nil {
		t.Fatal("giftlist.goose_db_version does not exist after migrate up")
	}
	for what, stmt := range map[string]string{
		"SELECT goose_db_version": "SELECT * FROM giftlist.goose_db_version",
		"INSERT goose_db_version": "INSERT INTO giftlist.goose_db_version (version_id, is_applied) VALUES (99, true)",
		"UPDATE goose_db_version": "UPDATE giftlist.goose_db_version SET is_applied = false",
		"DELETE goose_db_version": "DELETE FROM giftlist.goose_db_version",
	} {
		_, err := app.Exec(ctx, stmt)
		wantDenied(t, err, what)
	}

	// The runtime role cannot become the owner.
	_, err = app.Exec(ctx, "SET ROLE giftlist_owner")
	wantDenied(t, err, "SET ROLE giftlist_owner")

	// No DDL anywhere, before and after any grant.
	ddl := map[string]string{
		"CREATE TABLE in giftlist": "CREATE TABLE giftlist.t_app (x int)",
		"CREATE TABLE in public":   "CREATE TABLE public.t_app (x int)",
		"CREATE TEMP TABLE":        "CREATE TEMP TABLE t_tmp (x int)",
		"CREATE SCHEMA":            "CREATE SCHEMA evil",
	}
	for what, stmt := range ddl {
		_, err := app.Exec(ctx, stmt)
		wantDenied(t, err, what)
	}

	// Default-deny: a table created by the owner is invisible to giftlist_app.
	if _, err := owner.Exec(ctx, "CREATE TABLE giftlist.items (id serial PRIMARY KEY, name text NOT NULL)"); err != nil {
		t.Fatal(err)
	}
	// No default privilege grants access to anyone: no default ACL entry has
	// PUBLIC or giftlist_app as grantee.
	var grantingDefaults int
	err = owner.QueryRow(ctx, `SELECT count(*) FROM pg_default_acl d, aclexplode(d.defaclacl) a
		WHERE a.grantee = 0 OR a.grantee = 'giftlist_app'::regrole::oid`).Scan(&grantingDefaults)
	if err != nil {
		t.Fatal(err)
	}
	if grantingDefaults != 0 {
		t.Errorf("%d default ACL entries grant to PUBLIC or giftlist_app, want none: grants must be explicit per object", grantingDefaults)
	}
	// The one default privilege is the global REVOKE of PUBLIC's EXECUTE on
	// routines created by the owner (db/init/01-roles.sql): a single entry, for
	// giftlist_owner, in no schema, for functions.
	var defaults, revokeEntries int
	err = owner.QueryRow(ctx, `SELECT count(*),
		count(*) FILTER (WHERE defaclrole = 'giftlist_owner'::regrole AND defaclnamespace = 0 AND defaclobjtype = 'f')
		FROM pg_default_acl`).Scan(&defaults, &revokeEntries)
	if err != nil {
		t.Fatal(err)
	}
	if defaults != 1 || revokeEntries != 1 {
		t.Errorf("pg_default_acl has %d entries (%d of them the global function revoke), want exactly that one", defaults, revokeEntries)
	}
	_, err = app.Exec(ctx, "SELECT * FROM giftlist.items")
	wantDenied(t, err, "SELECT before any GRANT")
	_, err = app.Exec(ctx, "INSERT INTO giftlist.items (name) VALUES ('x')")
	wantDenied(t, err, "INSERT before any GRANT")

	// An explicit GRANT, as a migration would do, gives exactly DML.
	for _, stmt := range []string{
		"GRANT SELECT, INSERT, UPDATE, DELETE ON giftlist.items TO giftlist_app",
		"GRANT USAGE ON SEQUENCE giftlist.items_id_seq TO giftlist_app",
	} {
		if _, err := owner.Exec(ctx, stmt); err != nil {
			t.Fatal(err)
		}
	}
	for _, stmt := range []string{
		"INSERT INTO giftlist.items (name) VALUES ('a')",
		"UPDATE giftlist.items SET name = 'b'",
		"SELECT * FROM giftlist.items",
		"DELETE FROM giftlist.items",
	} {
		if _, err := app.Exec(ctx, stmt); err != nil {
			t.Errorf("after the GRANT: %q failed: %v", stmt, err)
		}
	}

	// ...and DDL still fails, TRUNCATE included (it was not granted).
	for what, stmt := range map[string]string{
		"TRUNCATE":                 "TRUNCATE giftlist.items",
		"ALTER TABLE":              "ALTER TABLE giftlist.items ADD COLUMN y int",
		"DROP TABLE":               "DROP TABLE giftlist.items",
		"CREATE TABLE after GRANT": "CREATE TABLE giftlist.t_app2 (x int)",
	} {
		_, err := app.Exec(ctx, stmt)
		wantDenied(t, err, what+" after the GRANT")
	}
}

// AC-08, functions and procedures. PostgreSQL grants EXECUTE on every new
// function to PUBLIC unless a default privilege revokes it, and giftlist_app
// holds USAGE on the schema, so without that revoke default-deny would not hold
// for function-only designs (ADR-004). Each routine must stay unreachable
// until a migration grants it by name.
func TestRoles_AC08_FunctionsAndProceduresAreDefaultDeny(t *testing.T) {
	d := testdb.Start(t)
	ctx := t.Context()
	if err := migrate.Run(ctx, d.OwnerDSN(), "up", io.Discard); err != nil {
		t.Fatalf("migrate up: %v", err)
	}
	owner, app := d.Owner(t), d.App(t)

	for _, stmt := range []string{
		"CREATE FUNCTION giftlist.f_probe() RETURNS int LANGUAGE sql AS 'SELECT 1'",
		"CREATE FUNCTION giftlist.f_other() RETURNS int LANGUAGE sql AS 'SELECT 2'",
		"CREATE PROCEDURE giftlist.p_probe() LANGUAGE sql AS 'SELECT 1'",
	} {
		if _, err := owner.Exec(ctx, stmt); err != nil {
			t.Fatalf("%s: %v", stmt, err)
		}
	}

	// Default-deny: nothing is callable before an explicit GRANT.
	_, err := app.Exec(ctx, "SELECT giftlist.f_probe()")
	wantDenied(t, err, "call a function before any GRANT")
	_, err = app.Exec(ctx, "CALL giftlist.p_probe()")
	wantDenied(t, err, "call a procedure before any GRANT")

	// A grant by name opens exactly that routine.
	for _, stmt := range []string{
		"GRANT EXECUTE ON FUNCTION giftlist.f_probe() TO giftlist_app",
		"GRANT EXECUTE ON PROCEDURE giftlist.p_probe() TO giftlist_app",
	} {
		if _, err := owner.Exec(ctx, stmt); err != nil {
			t.Fatalf("%s: %v", stmt, err)
		}
	}
	for _, stmt := range []string{"SELECT giftlist.f_probe()", "CALL giftlist.p_probe()"} {
		if _, err := app.Exec(ctx, stmt); err != nil {
			t.Errorf("after the GRANT: %q failed: %v", stmt, err)
		}
	}
	_, err = app.Exec(ctx, "SELECT giftlist.f_other()")
	wantDenied(t, err, "call a function that was not granted")
}

// AC-08, the init script's guard. The script must fail closed when a password
// variable is unset or empty: it creates no role at all (so no role can end up
// with an empty password) and says which variable is missing. The cases run in
// one container with no init script; each is judged on its own (a run that
// wrongly created roles is undone before the next one), and a last run with
// both variables set proves that the harness runs the script (a broken harness
// would make the four failures meaningless).
func TestRoles_AC08_InitScriptFailsClosedWithoutPasswords(t *testing.T) {
	b := testdb.StartBare(t)
	const filler = "throwaway-value" // not a credential: only has to be non-empty

	for _, tc := range []struct {
		name string
		env  []string
		want string
	}{
		{"owner unset", []string{"GIFTLIST_APP_PASSWORD=" + filler}, "GIFTLIST_OWNER_PASSWORD is not set"},
		{"owner empty", []string{"GIFTLIST_OWNER_PASSWORD=", "GIFTLIST_APP_PASSWORD=" + filler}, "GIFTLIST_OWNER_PASSWORD is not set"},
		{"app unset", []string{"GIFTLIST_OWNER_PASSWORD=" + filler}, "GIFTLIST_APP_PASSWORD is not set"},
		{"app empty", []string{"GIFTLIST_OWNER_PASSWORD=" + filler, "GIFTLIST_APP_PASSWORD="}, "GIFTLIST_APP_PASSWORD is not set"},
	} {
		out, code := b.RunInitScript(t, tc.env)
		if code == 0 {
			t.Errorf("%s: the script exited 0, want a failure", tc.name)
		}
		if !strings.Contains(out, tc.want) {
			t.Errorf("%s: output %q does not contain %q", tc.name, out, tc.want)
		}
		// Narrow on purpose: this only looks at psql's own output and only for the
		// other variable's value. It does not look at the server log.
		if strings.Contains(out, filler) {
			t.Errorf("%s: the output repeats a password value", tc.name)
		}
		if roles := b.Query(t, `SELECT count(*) FROM pg_roles WHERE rolname LIKE 'giftlist\_%'`); roles != "0" {
			t.Errorf("%s: %s giftlist role(s) exist after the run, want none", tc.name, roles)
			b.Reset(t) // judge the next case on its own, not on what this one left
		}
	}

	// Control: with both variables set the same script succeeds and creates the
	// two roles, each with a password.
	out, code := b.RunInitScript(t, []string{"GIFTLIST_OWNER_PASSWORD=" + filler, "GIFTLIST_APP_PASSWORD=" + filler})
	if code != 0 {
		t.Fatalf("control run with both passwords set failed (exit %d): %s", code, out)
	}
	if roles := b.Query(t, `SELECT count(*) FROM pg_roles WHERE rolname LIKE 'giftlist\_%'`); roles != "2" {
		t.Fatalf("control run: %s giftlist roles, want 2", roles)
	}
	if bare := b.Query(t, `SELECT count(*) FROM pg_authid WHERE rolname LIKE 'giftlist\_%' AND rolpassword IS NULL`); bare != "0" {
		t.Fatalf("control run: %s giftlist role(s) without a password, want none", bare)
	}
}
