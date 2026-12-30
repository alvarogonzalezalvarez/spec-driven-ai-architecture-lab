//go:build integration

package main

import (
	"io"
	"strings"
	"testing"

	"github.com/alvarogonzalezalvarez/spec-driven-ai-architecture-lab/internal/migrate"
	"github.com/alvarogonzalezalvarez/spec-driven-ai-architecture-lab/internal/testdb"
)

func TestApp_02AC61_02AC63_02AC70_TheOperatorManagesUsers(t *testing.T) {
	d := testdb.Start(t)
	if err := migrate.Run(t.Context(), d.OwnerDSN(), "up", io.Discard); err != nil {
		t.Fatalf("migrate up: %v", err)
	}
	owner := d.Owner(t)
	exec := func(sql string, args ...any) {
		t.Helper()
		if _, err := owner.Exec(t.Context(), sql, args...); err != nil {
			t.Fatalf("%s: %v", sql, err)
		}
	}
	id := func(sql string, args ...any) string {
		t.Helper()
		var out string
		if err := owner.QueryRow(t.Context(), sql, args...).Scan(&out); err != nil {
			t.Fatalf("%s: %v", sql, err)
		}
		return out
	}
	exec("INSERT INTO families (name) VALUES ('García')")
	newUser := func(name, address string) string {
		t.Helper()
		user := id("INSERT INTO users DEFAULT VALUES RETURNING id::text")
		exec("INSERT INTO verified_addresses (address, user_id) VALUES ($1, $2)", address, user)
		exec(`INSERT INTO memberships (user_id, family_id, role, display_name)
			SELECT $1, id, 'member', $2 FROM families`, user, name)
		return user
	}
	ana, luis := newUser("Ana", "ana@example.com"), newUser("Luis", "luis@example.com")
	signIn := func(user, token string) {
		t.Helper()
		exec(`INSERT INTO sessions (token_hash, user_id, membership_id, created_at, last_seen_at)
			SELECT sha256($2::bytea), user_id, id, now(), now() FROM memberships WHERE user_id = $1`,
			user, []byte(token))
	}
	sessions := func() string { return id("SELECT count(*)::text FROM sessions") }

	vars := map[string]string{"MIGRATE_DATABASE_URL": d.OwnerDSN()}
	user := func(args ...string) (string, string) {
		t.Helper()
		code, stdout, stderr := runApp(t, vars, append([]string{"user"}, args...)...)
		if code != 0 {
			t.Fatalf("user %v: exit %d, stderr %s", args, code, stderr)
		}
		return stdout, stderr
	}
	// The security event names the command and the user.
	logged := func(stderr string, parts ...string) {
		t.Helper()
		for _, part := range append(parts, `"msg":"operator command"`) {
			if !strings.Contains(stderr, part) {
				t.Errorf("the event %s does not hold %s", stderr, part)
			}
		}
	}

	stdout, stderr := user("list")
	want := ana + "\tenabled\tGarcía\tmember\tAna\n" + luis + "\tenabled\tGarcía\tmember\tLuis\n"
	if stdout != want {
		t.Errorf("list = %q, want %q", stdout, want)
	}
	logged(stderr, `"command":"user list"`)

	signIn(ana, "a")
	signIn(luis, "l")
	_, stderr = user("sessions", "end", "--user", ana)
	logged(stderr, `"command":"user sessions end"`, ana, `"ended_sessions":1`)
	if n := sessions(); n != "1" {
		t.Errorf("%s sessions, want the other user's", n)
	}
	signIn(ana, "a")
	_, stderr = user("sessions", "end", "--all")
	logged(stderr, `"all_users":true`, `"ended_sessions":2`)
	if n := sessions(); n != "0" {
		t.Errorf("%s sessions after ending all", n)
	}

	signIn(ana, "a")
	_, stderr = user("disable", "--user", ana)
	logged(stderr, `"command":"user disable"`, ana, `"ended_sessions":1`)
	stdout, _ = user("list")
	if !strings.Contains(stdout, ana+"\tdisabled\t") || sessions() != "0" {
		t.Errorf("after disable: %q", stdout)
	}
	_, stderr = user("enable", "--user", ana)
	logged(stderr, `"command":"user enable"`, ana)
	if stdout, _ = user("list"); stdout != want {
		t.Errorf("after enable: %q", stdout)
	}

	recovery := func(address string) []string {
		return []string{"recover", "--user", ana, "--remove", "all", "--email", address}
	}
	signIn(ana, "a")
	_, stderr = user(recovery("  Ana.New@Example.com ")...)
	logged(stderr, `"command":"user recover"`, ana, `"removed":"all"`, `"ended_sessions":1`)
	if strings.Contains(strings.ToLower(stderr), "example.com") {
		t.Errorf("the event holds an address: %s", stderr)
	}
	if got := id("SELECT subject FROM identities WHERE user_id = $1", ana); got != "ana.new@example.com" {
		t.Errorf("email identity of %q", got)
	}
	for address, want := range map[string]string{
		"luis@example.com": "belongs to another account",
		"not an address":   "invalid email address",
	} {
		code, stdout, stderr := runApp(t, vars, append([]string{"user"}, recovery(address)...)...)
		if code != 1 || stdout != "" || !strings.Contains(stderr, want) || strings.Contains(stderr, address) {
			t.Errorf("recover to %q: exit %d, stderr %q; want %q", address, code, stderr, want)
		}
		logged(stderr, `"command":"user recover"`, ana, `"failed":`)
	}

	_, stderr = user("delete", "--user", ana)
	logged(stderr, `"command":"user delete"`, ana)
	if stdout, _ = user("list"); strings.Contains(stdout, ana) {
		t.Errorf("after delete: %q", stdout)
	}

	for _, args := range [][]string{
		{"disable"}, {"enable"}, {"delete"}, {"sessions", "end"},
	} {
		code, stdout, stderr := runApp(t, vars, append(append([]string{"user"}, args...), "--user", ana)...)
		if code != 1 || stdout != "" || !strings.Contains(stderr, "no such user") {
			t.Errorf("%v of a deleted user: exit %d, stderr %q", args, code, stderr)
		}
	}
}
