//go:build integration

package main

import (
	"net/http"
	"testing"
	"time"

	"connectrpc.com/connect"

	authv1 "github.com/alvarogonzalezalvarez/spec-driven-ai-architecture-lab/internal/gen/proto/giftlist/auth/v1"
	"github.com/alvarogonzalezalvarez/spec-driven-ai-architecture-lab/internal/gen/proto/giftlist/auth/v1/authv1connect"
	"github.com/alvarogonzalezalvarez/spec-driven-ai-architecture-lab/internal/mail/mailtest"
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

// A code is being sent to a relay that never answers when SIGTERM arrives: the
// send is abandoned and the shutdown stays within its 10 s.
func TestApp_02AC26_AHangingMailRelayDoesNotStretchTheShutdown(t *testing.T) {
	d := testdb.Start(t)
	if code, _, stderr := runApp(t, map[string]string{"MIGRATE_DATABASE_URL": d.OwnerDSN()}, "migrate", "up"); code != 0 {
		t.Fatalf("migrate up: exit %d (%q)", code, stderr)
	}
	// A code is only sent to an address that has an email identity.
	if _, err := d.Owner(t).Exec(t.Context(), `WITH u AS (INSERT INTO users DEFAULT VALUES RETURNING id),
		a AS (INSERT INTO verified_addresses (address, user_id) SELECT 'ann@example.com', id FROM u)
		INSERT INTO identities (user_id, provider, issuer, subject, verified_email)
		SELECT id, 'email', 'urn:giftlist:email-otp', 'ann@example.com', 'ann@example.com' FROM u`); err != nil {
		t.Fatal(err)
	}
	sink := mailtest.Start(t, mailtest.Options{Hang: true})
	vars := serveVars(map[string]string{"DATABASE_URL": d.AppDSN(), "HTTP_ADDR": "127.0.0.1:0"})
	vars["SMTP_ADDR"] = sink.Addr
	vars["SMTP_ALLOW_PLAINTEXT"] = "true"
	addr, terminate := startServe(t, vars)

	req := connect.NewRequest(&authv1.StartEmailCodeRequest{Address: "ann@example.com"})
	req.Header().Set("Origin", "http://"+addr)
	client := authv1connect.NewAuthServiceClient(http.DefaultClient, "http://"+addr)
	if _, err := client.StartEmailCode(t.Context(), req); err != nil {
		t.Fatalf("StartEmailCode: %v", err)
	}

	start := time.Now()
	if code := terminate(); code != 0 {
		t.Fatalf("serve exit code = %d after SIGTERM, want 0", code)
	}
	// The lower bound shows that a send was in flight.
	if elapsed := time.Since(start); elapsed < 5*time.Second || elapsed >= server.ShutdownTimeout {
		t.Fatalf("shutdown took %v, want the abandoned send within %v", elapsed, server.ShutdownTimeout)
	}
}
