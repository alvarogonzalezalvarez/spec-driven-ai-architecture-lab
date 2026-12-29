//go:build integration

package auth_test

import (
	"bytes"
	"errors"
	"io"
	"log/slog"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/alvarogonzalezalvarez/spec-driven-ai-architecture-lab/internal/auth"
	"github.com/alvarogonzalezalvarez/spec-driven-ai-architecture-lab/internal/migrate"
	"github.com/alvarogonzalezalvarez/spec-driven-ai-architecture-lab/internal/testdb"
)

const day = 24 * time.Hour

// logBuffer is safe for the concurrent logins of AC-05.
type logBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (l *logBuffer) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.buf.Write(p)
}

func (l *logBuffer) String() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.buf.String()
}

// fixture is a migrated database, a store connected as giftlist_app with a
// clock the test moves, and an owner connection to seed and inspect rows.
type fixture struct {
	t        *testing.T
	owner    *pgx.Conn
	sessions *auth.Sessions
	logs     *logBuffer
	mu       sync.Mutex
	now      time.Time
}

func newFixture(t *testing.T) *fixture {
	t.Helper()
	d := testdb.Start(t)
	if err := migrate.Run(t.Context(), d.OwnerDSN(), "up", io.Discard); err != nil {
		t.Fatalf("migrate up: %v", err)
	}
	pool, err := pgxpool.New(t.Context(), d.AppDSN())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	f := &fixture{
		t: t, owner: d.Owner(t), logs: &logBuffer{},
		now: time.Date(2027, 1, 10, 12, 0, 0, 0, time.UTC),
	}
	f.sessions = auth.NewSessions(pool, slog.New(slog.NewJSONHandler(f.logs, nil)), f.clock)
	return f
}

func (f *fixture) clock() time.Time {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.now
}

func (f *fixture) advance(d time.Duration) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.now = f.now.Add(d)
}

func (f *fixture) id(sql string, args ...any) pgtype.UUID {
	f.t.Helper()
	var id pgtype.UUID
	if err := f.owner.QueryRow(f.t.Context(), sql, args...).Scan(&id); err != nil {
		f.t.Fatalf("%s: %v", sql, err)
	}
	return id
}

func (f *fixture) user() pgtype.UUID {
	return f.id("INSERT INTO users DEFAULT VALUES RETURNING id")
}

func (f *fixture) family(name string) pgtype.UUID {
	return f.id("INSERT INTO families (name) VALUES ($1) RETURNING id", name)
}

// join adds a membership; age orders the memberships of a user.
func (f *fixture) join(user, family pgtype.UUID, role string, age time.Duration) pgtype.UUID {
	return f.id(`INSERT INTO memberships (user_id, family_id, role, display_name, created_at)
		VALUES ($1, $2, $3, 'name', $4) RETURNING id`, user, family, role, f.clock().Add(-age))
}

// member is a user with one family.
func (f *fixture) member() pgtype.UUID {
	f.t.Helper()
	user := f.user()
	f.join(user, f.family("family of "+user.String()), "member", 0)
	return user
}

func (f *fixture) login(in auth.NewSession) string {
	f.t.Helper()
	token, _, err := f.sessions.Create(f.t.Context(), in)
	if err != nil {
		f.t.Fatalf("Create: %v", err)
	}
	return token
}

func (f *fixture) valid(token string) bool {
	f.t.Helper()
	_, err := f.sessions.Authenticate(f.t.Context(), token)
	if err != nil && !errors.Is(err, auth.ErrNoSession) {
		f.t.Fatalf("Authenticate: %v", err)
	}
	return err == nil
}

func (f *fixture) exec(sql string, args ...any) {
	f.t.Helper()
	if _, err := f.owner.Exec(f.t.Context(), sql, args...); err != nil {
		f.t.Fatalf("%s: %v", sql, err)
	}
}

func (f *fixture) count(user pgtype.UUID) int {
	f.t.Helper()
	var n int
	if err := f.owner.QueryRow(f.t.Context(),
		"SELECT count(*) FROM sessions WHERE user_id = $1", user).Scan(&n); err != nil {
		f.t.Fatal(err)
	}
	return n
}

func TestSession_02AC02_TheSessionIsLookedUpOnEveryRequest(t *testing.T) {
	f := newFixture(t)
	user := f.member()
	token := f.login(auth.NewSession{UserID: user, UserAgent: strings.Repeat("é", 500) + "\xff"})

	var stored []byte
	var agent string
	if err := f.owner.QueryRow(t.Context(),
		"SELECT token_hash, user_agent FROM sessions").Scan(&stored, &agent); err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(stored, []byte(token)) || len(stored) != 32 {
		t.Errorf("token_hash holds %d bytes and must be a hash", len(stored))
	}
	if agent != strings.Repeat("é", 200) {
		t.Errorf("user_agent has %d bytes, want 200 runes", len(agent))
	}

	v, err := f.sessions.Authenticate(t.Context(), token)
	if err != nil || v.UserID != user || !v.MemberID.Valid || !v.FamilyID.Valid || v.Role != "member" {
		t.Fatalf("viewer = %+v, err %v", v, err)
	}
	for name, other := range map[string]string{"empty": "", "unknown": token + "x"} {
		if f.valid(other) {
			t.Errorf("%s token was accepted", name)
		}
	}
	f.exec("DELETE FROM sessions")
	if f.valid(token) {
		t.Error("a deleted session was still accepted")
	}
}

func TestSession_02AC02_ADisabledUserHasNoSession(t *testing.T) {
	f := newFixture(t)
	user := f.member()
	token := f.login(auth.NewSession{UserID: user})

	f.exec("UPDATE users SET disabled_at = now() WHERE id = $1", user)
	if f.valid(token) {
		t.Error("the session of a disabled user was accepted")
	}
	if _, _, err := f.sessions.Create(t.Context(), auth.NewSession{UserID: user}); !errors.Is(err, auth.ErrNoSession) {
		t.Errorf("Create for a disabled user: %v, want ErrNoSession", err)
	}
}

func TestSession_02AC03_ALoginEndsThePreviousSessionOfTheBrowser(t *testing.T) {
	f := newFixture(t)
	user := f.member()
	old := f.login(auth.NewSession{UserID: user})
	other := f.login(auth.NewSession{UserID: user})

	next := f.login(auth.NewSession{UserID: user, Previous: old})

	if f.valid(old) {
		t.Error("the previous session still works")
	}
	if !f.valid(other) || !f.valid(next) {
		t.Error("the other device or the new session was ended")
	}
}

func TestSession_02AC04_IdleTimeout(t *testing.T) {
	f := newFixture(t)
	token := f.login(auth.NewSession{UserID: f.member()})

	f.advance(30*day - time.Second)
	if !f.valid(token) {
		t.Fatal("refused before 30 idle days")
	}
	// That use restarted the idle period.
	f.advance(30 * day)
	if f.valid(token) {
		t.Fatal("accepted after 30 idle days")
	}
}

func TestSession_02AC04_AbsoluteLifetime(t *testing.T) {
	f := newFixture(t)
	token := f.login(auth.NewSession{UserID: f.member()})

	for range 3 {
		f.advance(29 * day)
		if !f.valid(token) {
			t.Fatal("refused while in use and younger than 90 days")
		}
	}
	f.advance(3*day - time.Second)
	if !f.valid(token) {
		t.Fatal("refused before 90 days")
	}
	f.advance(time.Second)
	if f.valid(token) {
		t.Fatal("accepted 90 days after login")
	}
}

func TestSession_02AC05_TheLeastRecentlyUsedSessionEnds(t *testing.T) {
	f := newFixture(t)
	user := f.member()
	var tokens []string
	for range 10 {
		tokens = append(tokens, f.login(auth.NewSession{UserID: user}))
		f.advance(time.Minute)
	}
	// Using the oldest makes the second one the least recently used.
	if !f.valid(tokens[0]) {
		t.Fatal("the first session is not valid")
	}
	f.advance(time.Minute)

	newest := f.login(auth.NewSession{UserID: user})

	if n := f.count(user); n != 10 {
		t.Errorf("%d sessions, want 10", n)
	}
	if f.valid(tokens[1]) {
		t.Error("the least recently used session survived")
	}
	if !f.valid(tokens[0]) || !f.valid(newest) {
		t.Error("a recently used session was ended")
	}
	if !strings.Contains(f.logs.String(), `"reason":"session limit"`) || strings.Contains(f.logs.String(), newest) {
		t.Errorf("logs = %s, want the limit event and no token", f.logs.String())
	}
}

func TestSession_02AC05_ConcurrentLoginsKeepTheLimit(t *testing.T) {
	f := newFixture(t)
	user := f.member()

	var wg sync.WaitGroup
	for range 30 {
		wg.Go(func() {
			if _, _, err := f.sessions.Create(t.Context(), auth.NewSession{UserID: user}); err != nil {
				t.Errorf("Create: %v", err)
			}
		})
	}
	wg.Wait()

	if n := f.count(user); n != 10 {
		t.Errorf("%d sessions after 30 concurrent logins, want 10", n)
	}
}

// Two browsers, each holding the other user's expired session, sign in at once.
// Each ends its previous session and then cleans up the expired ones of its
// user, which includes the row the other has just deleted.
func TestSession_02AC05_CrossedLoginsDoNotDeadlock(t *testing.T) {
	f := newFixture(t)
	ann, bob := f.member(), f.member()
	annToken := f.login(auth.NewSession{UserID: ann})
	bobToken := f.login(auth.NewSession{UserID: bob})
	f.advance(31 * day) // both idle out
	// Holds each login between its two deletions, so that they overlap.
	for _, sql := range []string{
		`CREATE FUNCTION slow_delete() RETURNS trigger LANGUAGE plpgsql
			AS 'BEGIN PERFORM pg_sleep(0.3); RETURN NULL; END'`,
		"CREATE TRIGGER slow_delete AFTER DELETE ON sessions FOR EACH STATEMENT EXECUTE FUNCTION slow_delete()",
	} {
		if _, err := f.owner.Exec(t.Context(), sql); err != nil {
			t.Fatal(err)
		}
	}

	var wg sync.WaitGroup
	for _, in := range []auth.NewSession{
		{UserID: bob, Previous: annToken},
		{UserID: ann, Previous: bobToken},
	} {
		wg.Go(func() {
			if _, _, err := f.sessions.Create(t.Context(), in); err != nil {
				t.Errorf("Create: %v", err)
			}
		})
	}
	wg.Wait()
}

func TestSession_02AC06_SignOutEndsTheSession(t *testing.T) {
	f := newFixture(t)
	user := f.member()
	token := f.login(auth.NewSession{UserID: user})
	other := f.login(auth.NewSession{UserID: user})
	v, err := f.sessions.Authenticate(t.Context(), token)
	if err != nil {
		t.Fatal(err)
	}

	if err := f.sessions.End(t.Context(), v); err != nil {
		t.Fatalf("End: %v", err)
	}

	if f.valid(token) {
		t.Error("the signed-out token still works")
	}
	if !f.valid(other) {
		t.Error("signing out ended another session")
	}
	if !strings.Contains(f.logs.String(), `"reason":"signed out"`) || !strings.Contains(f.logs.String(), user.String()) {
		t.Errorf("logs = %s, want the sign-out event with the user ID", f.logs.String())
	}
}

func TestSession_02AC09_SwitchingFamily(t *testing.T) {
	f := newFixture(t)
	user := f.user()
	first, second, foreign := f.family("first"), f.family("second"), f.family("foreign")
	oldest := f.join(user, first, "member", 2*day)
	newer := f.join(user, second, "admin", day)
	f.join(f.user(), foreign, "admin", 0)
	token := f.login(auth.NewSession{UserID: user})

	v, err := f.sessions.Authenticate(t.Context(), token)
	if err != nil || v.MemberID != oldest || v.FamilyID != first {
		t.Fatalf("a new session starts in %+v (err %v), want the oldest membership", v, err)
	}

	// A family of someone else, one that does not exist and a malformed ID
	// are the same answer, and change nothing.
	for name, id := range map[string]string{
		"foreign": foreign.String(), "nonexistent": "00000000-0000-7000-8000-000000000000", "malformed": "x",
	} {
		if _, _, err := f.sessions.SwitchFamily(t.Context(), v, id); !errors.Is(err, auth.ErrNoFamily) {
			t.Errorf("%s family: %v, want ErrNoFamily", name, err)
		}
	}
	if !f.valid(token) {
		t.Fatal("a refused switch ended the session")
	}

	f.advance(day)
	next, left, err := f.sessions.SwitchFamily(t.Context(), v, second.String())
	if err != nil {
		t.Fatalf("SwitchFamily: %v", err)
	}
	if left != auth.AbsoluteLifetime-day {
		t.Errorf("remaining lifetime = %v, want the original one less a day", left)
	}
	if f.valid(token) {
		t.Error("the previous ID still works")
	}
	got, err := f.sessions.Authenticate(t.Context(), next)
	if err != nil || got.MemberID != newer || got.FamilyID != second || got.Role != "admin" || !got.CreatedAt.Equal(v.CreatedAt) {
		t.Fatalf("viewer after switching = %+v (err %v)", got, err)
	}
	// The old scope cannot rotate the session again.
	if _, _, err := f.sessions.SwitchFamily(t.Context(), v, first.String()); !errors.Is(err, auth.ErrNoSession) {
		t.Errorf("switch with a replaced token: %v, want ErrNoSession", err)
	}

	list, err := f.sessions.Memberships(t.Context(), got)
	if err != nil || len(list) != 2 || list[0].FamilyName != "first" || list[1].FamilyName != "second" {
		t.Fatalf("memberships = %+v (err %v), want the two own families, oldest first", list, err)
	}
}

func TestSession_02AC02_FreshnessIsStoredAndSurvivesASwitch(t *testing.T) {
	f := newFixture(t)
	user := f.user()
	other := f.family("other")
	f.join(user, f.family("first"), "member", day)
	f.join(user, other, "admin", 0)
	verified := f.clock()

	stale, err := f.sessions.Authenticate(t.Context(), f.login(auth.NewSession{UserID: user}))
	if err != nil || !stale.FreshAt.IsZero() {
		t.Fatalf("a login without a code: fresh at %v (err %v), want never", stale.FreshAt, err)
	}
	v, err := f.sessions.Authenticate(t.Context(), f.login(auth.NewSession{UserID: user, FreshAt: verified}))
	if err != nil || !v.FreshAt.Equal(verified) {
		t.Fatalf("fresh at %v (err %v), want %v", v.FreshAt, err, verified)
	}

	next, _, err := f.sessions.SwitchFamily(t.Context(), v, other.String())
	if err != nil {
		t.Fatal(err)
	}
	got, err := f.sessions.Authenticate(t.Context(), next)
	if err != nil || !got.FreshAt.Equal(verified) {
		t.Fatalf("after switching: fresh at %v (err %v), want %v", got.FreshAt, err, verified)
	}
}

// A sign-out that authenticated before a concurrent rotation still ends the
// session.
func TestSession_02AC06_SignOutAfterARotationEndsTheSession(t *testing.T) {
	f := newFixture(t)
	user := f.user()
	other := f.family("other")
	f.join(user, f.family("first"), "member", day)
	f.join(user, other, "member", 0)
	v, err := f.sessions.Authenticate(t.Context(), f.login(auth.NewSession{UserID: user}))
	if err != nil {
		t.Fatal(err)
	}
	rotated, _, err := f.sessions.SwitchFamily(t.Context(), v, other.String())
	if err != nil {
		t.Fatal(err)
	}

	if err := f.sessions.End(t.Context(), v); err != nil {
		t.Fatalf("End: %v", err)
	}

	if f.valid(rotated) || f.count(user) != 0 {
		t.Error("the session survived the sign-out under its new ID")
	}
}

// A login whose clock reading is older than the other sessions' last use, as
// after waiting for the lock, must not evict itself.
func TestSession_02AC05_ANewLoginNeverEvictsItself(t *testing.T) {
	f := newFixture(t)
	user := f.member()
	for range 10 {
		f.login(auth.NewSession{UserID: user})
	}
	f.advance(-time.Minute)

	newest := f.login(auth.NewSession{UserID: user})

	if !f.valid(newest) {
		t.Error("the new session was evicted by its own login")
	}
	if n := f.count(user); n != 10 {
		t.Errorf("%d sessions, want 10", n)
	}
}
