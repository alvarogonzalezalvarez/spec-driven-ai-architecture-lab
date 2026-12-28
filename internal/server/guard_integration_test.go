//go:build integration

package server_test

import (
	"bytes"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"connectrpc.com/connect"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/alvarogonzalezalvarez/spec-driven-ai-architecture-lab/internal/auth"
	authv1 "github.com/alvarogonzalezalvarez/spec-driven-ai-architecture-lab/internal/gen/proto/giftlist/auth/v1"
	"github.com/alvarogonzalezalvarez/spec-driven-ai-architecture-lab/internal/gen/proto/giftlist/auth/v1/authv1connect"
	"github.com/alvarogonzalezalvarez/spec-driven-ai-architecture-lab/internal/migrate"
	"github.com/alvarogonzalezalvarez/spec-driven-ai-architecture-lab/internal/server"
	"github.com/alvarogonzalezalvarez/spec-driven-ai-architecture-lab/internal/testdb"
)

// withSession builds a same-origin call that carries the session cookie.
func withSession[T any](msg *T, origin, token string) *connect.Request[T] {
	req := connect.NewRequest(msg)
	req.Header().Set("Origin", origin)
	req.Header().Set("Cookie", auth.SessionCookie+"="+token)
	return req
}

func setCookies(h http.Header) map[string]*http.Cookie {
	out := map[string]*http.Cookie{}
	for _, c := range (&http.Response{Header: h}).Cookies() {
		out[c.Name] = c
	}
	return out
}

// httpFixture is the whole slice A surface over HTTP, with the real
// interceptor, service and database, and a signed-in member of two families.
type httpFixture struct {
	url                    string
	client                 authv1connect.AuthServiceClient
	pool                   *pgxpool.Pool
	logs                   *bytes.Buffer
	user                   pgtype.UUID
	first, second, foreign pgtype.UUID
	token                  string
}

func newHTTPFixture(t *testing.T) *httpFixture {
	t.Helper()
	d := testdb.Start(t)
	if err := migrate.Run(t.Context(), d.OwnerDSN(), "up", io.Discard); err != nil {
		t.Fatalf("migrate up: %v", err)
	}
	owner := d.Owner(t)
	id := func(sql string, args ...any) pgtype.UUID {
		t.Helper()
		var v pgtype.UUID
		if err := owner.QueryRow(t.Context(), sql, args...).Scan(&v); err != nil {
			t.Fatalf("%s: %v", sql, err)
		}
		return v
	}
	user := id("INSERT INTO users DEFAULT VALUES RETURNING id")
	first := id("INSERT INTO families (name) VALUES ('first') RETURNING id")
	second := id("INSERT INTO families (name) VALUES ('second') RETURNING id")
	foreign := id("INSERT INTO families (name) VALUES ('foreign') RETURNING id")
	for i, family := range []pgtype.UUID{first, second} {
		id(`INSERT INTO memberships (user_id, family_id, role, display_name, created_at)
			VALUES ($1, $2, 'member', 'Ann', now() - make_interval(days => $3)) RETURNING id`, user, family, 2-i)
	}

	pool, err := pgxpool.New(t.Context(), d.AppDSN())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	var logs bytes.Buffer
	logger := slog.New(slog.NewJSONHandler(&logs, nil))
	sessions := auth.NewSessions(pool, logger, time.Now)
	ts := httptest.NewServer(server.NewHandler(server.Deps{
		Health: okService(), Auth: auth.NewService(sessions, nil, logger), Sessions: sessions,
		Logger: logger, Static: spaFS(),
	}))
	t.Cleanup(ts.Close)
	client := authv1connect.NewAuthServiceClient(ts.Client(), ts.URL)

	token, _, err := sessions.Create(t.Context(), auth.NewSession{UserID: user})
	if err != nil {
		t.Fatal(err)
	}
	return &httpFixture{
		url: ts.URL, client: client, pool: pool, logs: &logs, user: user,
		first: first, second: second, foreign: foreign, token: token,
	}
}

func (f *httpFixture) getViewer(t *testing.T, token string) (*connect.Response[authv1.GetViewerResponse], error) {
	t.Helper()
	return f.client.GetViewer(t.Context(), withSession(&authv1.GetViewerRequest{}, f.url, token))
}

func (f *httpFixture) switchTo(t *testing.T, token, family string) (*connect.Response[authv1.SwitchFamilyResponse], error) {
	t.Helper()
	return f.client.SwitchFamily(t.Context(),
		withSession(&authv1.SwitchFamilyRequest{FamilyId: family}, f.url, token))
}

func TestServer_02AC09_SessionOverHTTP(t *testing.T) {
	f := newHTTPFixture(t)

	res, err := f.getViewer(t, f.token)
	if err != nil {
		t.Fatalf("GetViewer: %v", err)
	}
	if res.Msg.GetActiveFamilyId() != f.first.String() || len(res.Msg.GetMemberships()) != 2 ||
		res.Msg.GetMemberships()[0].GetRole() != authv1.Role_ROLE_MEMBER || res.Msg.GetFreshUntil() != nil {
		t.Fatalf("GetViewer = %v", res.Msg)
	}

	_, foreignErr := f.switchTo(t, f.token, f.foreign.String())
	_, missingErr := f.switchTo(t, f.token, "00000000-0000-7000-8000-000000000000")
	if connect.CodeOf(foreignErr) != connect.CodeNotFound || missingErr == nil || foreignErr.Error() != missingErr.Error() {
		t.Fatalf("foreign family: %v; nonexistent family: %v; want the same NotFound", foreignErr, missingErr)
	}

	switched, err := f.switchTo(t, f.token, f.second.String())
	if err != nil {
		t.Fatalf("SwitchFamily: %v", err)
	}
	cookie := setCookies(switched.Header())[auth.SessionCookie]
	if cookie == nil || cookie.Value == f.token || !cookie.Secure || !cookie.HttpOnly ||
		cookie.SameSite != http.SameSiteLaxMode || cookie.MaxAge <= 0 {
		t.Fatalf("new session cookie = %v", cookie)
	}
	if _, err := f.getViewer(t, f.token); connect.CodeOf(err) != connect.CodeUnauthenticated {
		t.Errorf("previous token: %v, want Unauthenticated", err)
	}
	res, err = f.getViewer(t, cookie.Value)
	if err != nil || res.Msg.GetActiveFamilyId() != f.second.String() {
		t.Fatalf("after switching: %v (err %v)", res, err)
	}

	// A cross-origin sign-out changes nothing.
	refused := post(t, f.url+signOut, map[string]string{
		"Origin": "https://evil.example", "Cookie": auth.SessionCookie + "=" + cookie.Value,
	})
	if refused.StatusCode != http.StatusForbidden {
		t.Errorf("cross-origin sign-out: status %d", refused.StatusCode)
	}
	if _, err := f.getViewer(t, cookie.Value); err != nil {
		t.Fatalf("the session did not survive a refused sign-out: %v", err)
	}

	out, err := f.client.SignOut(t.Context(), withSession(&authv1.SignOutRequest{}, f.url, cookie.Value))
	if err != nil {
		t.Fatalf("SignOut: %v", err)
	}
	cleared := setCookies(out.Header())
	for _, name := range []string{auth.SessionCookie, auth.InviteCookie, auth.OTPCookie, auth.PendingCookie} {
		if c := cleared[name]; c == nil || c.MaxAge >= 0 || c.Value != "" {
			t.Errorf("%s was not cleared: %v", name, c)
		}
	}
	if _, err := f.getViewer(t, cookie.Value); connect.CodeOf(err) != connect.CodeUnauthenticated {
		t.Errorf("after signing out: %v, want Unauthenticated", err)
	}
}

func TestServer_02AC11_SecurityEventsCarryUserIDsAndNoToken(t *testing.T) {
	f := newHTTPFixture(t)
	switched, err := f.switchTo(t, f.token, f.second.String())
	if err != nil {
		t.Fatalf("SwitchFamily: %v", err)
	}
	cookie := setCookies(switched.Header())[auth.SessionCookie]
	if cookie == nil {
		t.Fatal("no session cookie after switching")
	}
	if _, err := f.client.SignOut(t.Context(), withSession(&authv1.SignOutRequest{}, f.url, cookie.Value)); err != nil {
		t.Fatalf("SignOut: %v", err)
	}

	got := f.logs.String()
	if !strings.Contains(got, `"reason":"signed out"`) || !strings.Contains(got, f.user.String()) {
		t.Errorf("logs = %s, want the sign-out event with the user ID", got)
	}
	for _, secret := range []string{f.token, cookie.Value} {
		if strings.Contains(got, secret) {
			t.Error("a session token was logged")
		}
	}
}

func TestServer_02AC02_AnUnreachableDatabaseIsUnavailable(t *testing.T) {
	f := newHTTPFixture(t)
	f.pool.Close()

	if _, err := f.getViewer(t, f.token); connect.CodeOf(err) != connect.CodeUnavailable {
		t.Errorf("closed pool: %v, want Unavailable", err)
	}
	if strings.Contains(f.logs.String(), f.token) {
		t.Error("a session token was logged")
	}
}
