//go:build integration

package migrate_test

import (
	"bytes"
	"regexp"
	"strings"
	"testing"

	"github.com/alvarogonzalezalvarez/spec-driven-ai-architecture-lab/internal/migrate"
	"github.com/alvarogonzalezalvarez/spec-driven-ai-architecture-lab/internal/testdb"
)

func TestMigrate_AC07_UpDownUpUpOnAFreshDatabase(t *testing.T) {
	d := testdb.Start(t)
	owner := d.Owner(t)

	// ADR-002 pins PostgreSQL 18.7: the test database must be that version.
	var version string
	if err := owner.QueryRow(t.Context(), "SHOW server_version").Scan(&version); err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(version, "18.7") {
		t.Fatalf("server_version = %q, want 18.7 (ADR-002)", version)
	}

	run := func(action string) string {
		t.Helper()
		var out bytes.Buffer
		if err := migrate.Run(t.Context(), d.OwnerDSN(), action, &out); err != nil {
			t.Fatalf("migrate %s: %v", action, err)
		}
		return out.String()
	}
	appUsage := func() bool {
		t.Helper()
		var ok bool
		err := owner.QueryRow(t.Context(),
			"SELECT has_schema_privilege('giftlist_app', 'giftlist', 'USAGE')").Scan(&ok)
		if err != nil {
			t.Fatal(err)
		}
		return ok
	}
	appliedRows := func() int {
		t.Helper()
		var n int
		err := owner.QueryRow(t.Context(),
			"SELECT count(*) FROM goose_db_version WHERE version_id > 0 AND is_applied").Scan(&n)
		if err != nil {
			t.Fatal(err)
		}
		return n
	}

	if got := run("up"); !strings.Contains(got, "applied 00001_init.sql") {
		t.Fatalf("up: output %q, want it to report 00001_init.sql as applied", got)
	}
	if !appUsage() {
		t.Fatal("after up: giftlist_app has no USAGE on the schema")
	}

	// Down reverts one migration at a time, the latest first.
	if got := run("down"); !strings.Contains(got, "reverted 00003_email_codes.sql") {
		t.Fatalf("down: output %q, want it to report 00003_email_codes.sql as reverted", got)
	}
	if got := run("down"); !strings.Contains(got, "reverted 00002_auth.sql") {
		t.Fatalf("second down: output %q, want it to report 00002_auth.sql as reverted", got)
	}
	if got := run("down"); !strings.Contains(got, "reverted 00001_init.sql") {
		t.Fatalf("third down: output %q, want it to report 00001_init.sql as reverted", got)
	}
	if appUsage() {
		t.Fatal("after down: giftlist_app still has USAGE on the schema")
	}

	got := run("up")
	for _, want := range []string{"applied 00001_init.sql", "applied 00002_auth.sql", "applied 00003_email_codes.sql"} {
		if !strings.Contains(got, want) {
			t.Fatalf("second up: output %q, want %q", got, want)
		}
	}

	// One more up changes nothing.
	rowsBefore, usageBefore := appliedRows(), appUsage()
	if got := run("up"); !strings.Contains(got, "up to date") {
		t.Fatalf("third up: output %q, want it to say the database is up to date", got)
	}
	if rowsBefore != appliedRows() || usageBefore != appUsage() {
		t.Fatal("a repeated up changed the migration state or the privileges")
	}
	status := run("status")
	for _, name := range []string{"00001_init.sql", "00002_auth.sql", "00003_email_codes.sql"} {
		if !regexp.MustCompile(`(?m)^applied\s+.*` + regexp.QuoteMeta(name) + `$`).MatchString(status) {
			t.Fatalf("status: output %q, want %s applied", status, name)
		}
	}
}

// goose answers ErrNoNextVersion when there is nothing left to revert; migrate
// reports it as a normal outcome and not as a failure.
func TestMigrate_AC07_DownWithNothingToRevertSucceeds(t *testing.T) {
	d := testdb.Start(t)

	var out bytes.Buffer
	for _, action := range []string{"up", "down", "down", "down"} {
		out.Reset()
		if err := migrate.Run(t.Context(), d.OwnerDSN(), action, &out); err != nil {
			t.Fatalf("migrate %s: %v", action, err)
		}
	}

	out.Reset()
	if err := migrate.Run(t.Context(), d.OwnerDSN(), "down", &out); err != nil {
		t.Fatalf("down with nothing left: %v, want success when nothing is left to revert", err)
	}
	if !strings.Contains(out.String(), "nothing to revert") {
		t.Fatalf("down with nothing left: output %q, want %q", out.String(), "nothing to revert")
	}
}
