//go:build integration

package main

import (
	"testing"
	"time"

	"github.com/alvarogonzalezalvarez/spec-driven-ai-architecture-lab/internal/server"
	"github.com/alvarogonzalezalvarez/spec-driven-ai-architecture-lab/internal/testdb"
)

// AC-05 through the real thing: `app migrate up` as giftlist_owner, then `app
// serve` as giftlist_app against the migrated database, then `app healthcheck`
// asking the real HealthService, which pings with the sqlc query. Healthcheck
// exits 0 only when both statuses are SERVING. The server then stops on
// SIGTERM with exit 0 (AC-10) while holding real pooled connections.
func TestApp_AC05_ServesAgainstTheMigratedDatabaseAsTheAppRole(t *testing.T) {
	d := testdb.Start(t)

	code, stdout, stderr := runApp(t, map[string]string{"MIGRATE_DATABASE_URL": d.OwnerDSN()}, "migrate", "up")
	if code != 0 {
		t.Fatalf("migrate up: exit %d (stdout=%q stderr=%q)", code, stdout, stderr)
	}

	addr, terminate := startServe(t, serveVars(map[string]string{
		"DATABASE_URL": d.AppDSN(),
		"HTTP_ADDR":    "127.0.0.1:0",
	}))

	code, stdout, stderr = runApp(t, map[string]string{"HTTP_ADDR": addr}, "healthcheck")
	if code != 0 {
		t.Errorf("healthcheck: exit %d, want 0 (stdout=%q stderr=%q)", code, stdout, stderr)
	}

	start := time.Now()
	if code := terminate(); code != 0 {
		t.Fatalf("serve exit code = %d after SIGTERM, want 0", code)
	}
	if elapsed := time.Since(start); elapsed >= server.ShutdownTimeout {
		t.Fatalf("shutdown took %v, want less than %v", elapsed, server.ShutdownTimeout)
	}
}
