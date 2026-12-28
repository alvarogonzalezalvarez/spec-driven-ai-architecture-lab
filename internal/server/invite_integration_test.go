//go:build integration

package server_test

import (
	"bytes"
	"crypto/sha256"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/alvarogonzalezalvarez/spec-driven-ai-architecture-lab/internal/auth"
	"github.com/alvarogonzalezalvarez/spec-driven-ai-architecture-lab/internal/migrate"
	"github.com/alvarogonzalezalvarez/spec-driven-ai-architecture-lab/internal/server"
	"github.com/alvarogonzalezalvarez/spec-driven-ai-architecture-lab/internal/testdb"
)

func TestServer_02AC13_OpeningAnInvitationChangesNothing(t *testing.T) {
	d := testdb.Start(t)
	if err := migrate.Run(t.Context(), d.OwnerDSN(), "up", io.Discard); err != nil {
		t.Fatalf("migrate up: %v", err)
	}
	owner := d.Owner(t)
	if _, err := owner.Exec(t.Context(), "INSERT INTO families (name) VALUES ('f')"); err != nil {
		t.Fatal(err)
	}
	// One invitation of each kind, named after what it is.
	for link, columns := range map[string]string{
		"pending-link":  "now() + interval '1 day', NULL, NULL",
		"expired-link":  "now() - interval '1 second', NULL, NULL",
		"accepted-link": "now() + interval '1 day', now(), NULL",
		"revoked-link":  "now() + interval '1 day', NULL, now()",
	} {
		hash := sha256.Sum256([]byte(link))
		if _, err := owner.Exec(t.Context(), `INSERT INTO invitations
			(family_id, role, token_hash, expires_at, accepted_at, revoked_at)
			SELECT id, 'member', $1, `+columns+` FROM families`, hash[:]); err != nil {
			t.Fatal(err)
		}
	}
	snapshot := func() string {
		t.Helper()
		var rows string
		if err := owner.QueryRow(t.Context(),
			"SELECT string_agg(i::text, E'\n' ORDER BY i.id) FROM invitations i").Scan(&rows); err != nil {
			t.Fatal(err)
		}
		return rows
	}
	before := snapshot()

	pool, err := pgxpool.New(t.Context(), d.AppDSN())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	sealer, err := auth.NewSealer(bytes.Repeat([]byte("c"), 32), time.Now)
	if err != nil {
		t.Fatal(err)
	}
	var logs bytes.Buffer
	logger := slog.New(slog.NewJSONHandler(&logs, &slog.HandlerOptions{Level: slog.LevelDebug}))
	ts := httptest.NewServer(server.NewHandler(server.Deps{
		Health: okService(), Static: spaFS(), Logger: logger,
		Invites: auth.NewInvites(pool, sealer, logger, time.Now),
	}))
	t.Cleanup(ts.Close)

	for range 3 {
		res := getPage(t, ts.URL+"/invite/pending-link")
		cookie := setCookies(res.header)[auth.InviteCookie]
		if res.status != http.StatusOK || cookie == nil {
			t.Fatalf("status %d, cookie %v", res.status, cookie)
		}
		if !cookie.Secure || !cookie.HttpOnly || cookie.Path != "/" || cookie.Domain != "" ||
			cookie.SameSite != http.SameSiteLaxMode || cookie.MaxAge != 1800 {
			t.Errorf("cookie = %s", cookie)
		}
		if strings.Contains(cookie.Value, "pending-link") {
			t.Error("the cookie holds the token in clear")
		}
		token, err := sealer.Open(auth.InviteCookie, cookie.Value)
		if err != nil || string(token) != "pending-link" {
			t.Errorf("sealed token = %q (err %v)", token, err)
		}
	}
	for _, link := range []string{"expired-link", "accepted-link", "revoked-link", "unknown-link"} {
		res := getPage(t, ts.URL+"/invite/"+link)
		if res.status != http.StatusOK || res.header.Get("Set-Cookie") != "" {
			t.Errorf("%s: status %d, cookie %q", link, res.status, res.header.Get("Set-Cookie"))
		}
	}
	if after := snapshot(); after != before {
		t.Errorf("invitations changed:\n%s\n%s", before, after)
	}

	pool.Close()
	res := getPage(t, ts.URL+"/invite/pending-link")
	if res.status != http.StatusServiceUnavailable || res.header.Get("Set-Cookie") != "" {
		t.Errorf("without a database: status %d, cookie %q", res.status, res.header.Get("Set-Cookie"))
	}
	if got := logs.String(); got == "" || strings.Contains(got, "-link") {
		t.Errorf("logs = %q, want the failure and no token", got)
	}
}
