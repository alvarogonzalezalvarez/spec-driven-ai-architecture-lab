package migrate_test

import (
	"bytes"
	"context"
	"strings"
	"testing"

	"github.com/alvarogonzalezalvarez/spec-driven-ai-architecture-lab/internal/migrate"
)

// marker stands in for a DSN password; leaks lists what an error or report
// must never carry: the password, host and user (spec 01, AC-11).
const marker = "SECRETPW"

var leaks = []string{marker, "127.0.0.1", "giftlist_owner"}

func assertNoLeak(t *testing.T, label, text string) {
	t.Helper()
	for _, s := range leaks {
		if strings.Contains(text, s) {
			t.Errorf("%s leaks %q: %s", label, s, text)
		}
	}
}

func TestMigrate_AC11_MalformedDSNDoesNotLeakItsParts(t *testing.T) {
	var out bytes.Buffer
	err := migrate.Run(context.Background(),
		"postgres://giftlist_owner:"+marker+"@127.0.0.1:not-a-port/db", "up", &out)
	if err == nil {
		t.Fatal("want an error for a malformed DSN")
	}
	assertNoLeak(t, "error", err.Error())
	assertNoLeak(t, "output", out.String())
}

func TestMigrate_AC11_UnreachableDatabaseDoesNotLeakItsParts(t *testing.T) {
	var out bytes.Buffer
	// Port 1 refuses the connection at once, with no real server involved.
	err := migrate.Run(context.Background(),
		"postgres://giftlist_owner:"+marker+"@127.0.0.1:1/db?sslmode=disable", "up", &out)
	if err == nil {
		t.Fatal("want an error for an unreachable database")
	}
	assertNoLeak(t, "error", err.Error())
	assertNoLeak(t, "output", out.String())
}

func TestMigrate_UnknownActionIsRejectedBeforeConnecting(t *testing.T) {
	err := migrate.Run(context.Background(), "postgres://unused", "sideways", &bytes.Buffer{})
	if err == nil || !strings.Contains(err.Error(), "up, down or status") {
		t.Fatalf("Run() = %v, want an error listing the valid actions", err)
	}
}
