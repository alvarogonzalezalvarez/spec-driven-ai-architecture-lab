package auth

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"

	sqlcgen "github.com/alvarogonzalezalvarez/spec-driven-ai-architecture-lab/internal/gen/sqlc"
)

// Session lifetimes and limit (ADR-003, "Sessions").
const (
	IdleTimeout      = 30 * 24 * time.Hour
	AbsoluteLifetime = 90 * 24 * time.Hour
	MaxSessions      = 10
	// FreshFor is how long a verified email code keeps a session fresh.
	FreshFor = 10 * time.Minute

	maxUserAgent = 200 // runes
)

var (
	// ErrNoSession means there is no usable session: unknown, ended, expired
	// or of a disabled user. It never says which.
	ErrNoSession = errors.New("no valid session")
	// ErrNoFamily means the user has no membership in that family, whether or
	// not the family exists.
	ErrNoFamily = errors.New("no such family")
)

// Viewer is the server-side scope of a request (spec 02, request guard). It
// comes from the session row only, never from client input.
type Viewer struct {
	SessionID pgtype.UUID
	UserID    pgtype.UUID
	MemberID  pgtype.UUID
	FamilyID  pgtype.UUID
	Role      string
	CreatedAt time.Time
	// FreshAt is when this session last verified an email code; zero if never.
	FreshAt time.Time

	tokenHash []byte
}

// FreshUntil is when the session stops being fresh, and whether it still is at
// now.
func (v Viewer) FreshUntil(now time.Time) (time.Time, bool) {
	until := v.FreshAt.Add(FreshFor)
	return until, !v.FreshAt.IsZero() && now.Before(until)
}

// Sessions keeps the server-side sessions in PostgreSQL.
type Sessions struct {
	pool   *pgxpool.Pool
	logger *slog.Logger
	now    func() time.Time
}

// NewSessions returns a store on pool. now is the clock of every lifetime.
func NewSessions(pool *pgxpool.Pool, logger *slog.Logger, now func() time.Time) *Sessions {
	return &Sessions{pool: pool, logger: logger, now: now}
}

// NewSession says which session to open.
type NewSession struct {
	UserID pgtype.UUID
	// Issuer and Subject, when set, name the identity that logs in. It must
	// still be the user's once their lock is held: it may have been removed
	// since it was looked up.
	Issuer, Subject string
	// MembershipID is the family to start in; unset picks the oldest.
	MembershipID pgtype.UUID
	// FreshAt is when the login verified an email code; zero if it did not.
	FreshAt   time.Time
	UserAgent string
	// Previous is the token the browser held before this login, if any: that
	// session ends.
	Previous string
}

// Create opens a session and returns its token and remaining lifetime. It ends
// the previous session of the browser and, past the limit, the least recently
// used ones of the user. ErrNoSession: the user is disabled or has no family.
func (s *Sessions) Create(ctx context.Context, in NewSession) (string, time.Duration, error) {
	var opened openedSession
	err := s.inTx(ctx, func(q *sqlcgen.Queries) error {
		var err error
		opened, err = s.open(ctx, q, in)
		return err
	})
	if err != nil {
		return "", 0, err
	}
	s.logOpened(ctx, opened)
	return opened.token, AbsoluteLifetime, nil
}

// openedSession is a session that open made, and what it ended on the way.
type openedSession struct {
	token     string
	userID    pgtype.UUID
	replaced  pgtype.UUID
	overLimit int64
}

// open is Create within the caller's transaction, so that what leads to a
// session and the session itself commit or fail together. The caller calls
// logOpened after the commit. ErrNoSession is returned before any write.
func (s *Sessions) open(ctx context.Context, q *sqlcgen.Queries, in NewSession) (openedSession, error) {
	var out, none openedSession
	token, hash := newToken()
	now := s.now()
	if err := lockOwners(ctx, q, in); err != nil {
		return none, err
	}
	if in.Subject != "" {
		identity, err := q.IdentityUser(ctx, sqlcgen.IdentityUserParams{Issuer: in.Issuer, Subject: in.Subject})
		if errors.Is(err, pgx.ErrNoRows) || err == nil && identity.UserID != in.UserID {
			return none, ErrNoSession
		}
		if err != nil {
			return none, fmt.Errorf("find identity: %w", err)
		}
	}
	membership, err := q.SessionMembership(ctx, sqlcgen.SessionMembershipParams{
		UserID: in.UserID, MembershipID: in.MembershipID,
	})
	if errors.Is(err, pgx.ErrNoRows) {
		return none, ErrNoSession
	}
	if err != nil {
		return none, fmt.Errorf("find membership: %w", err)
	}
	if in.Previous != "" {
		out.replaced, err = q.DeleteSessionByTokenHash(ctx, hashToken(in.Previous))
		if err != nil && !errors.Is(err, pgx.ErrNoRows) {
			return none, fmt.Errorf("end previous session: %w", err)
		}
	}
	if err := q.DeleteExpiredSessions(ctx, sqlcgen.DeleteExpiredSessionsParams{
		UserID:        in.UserID,
		IdleBefore:    timestamp(now.Add(-IdleTimeout)),
		CreatedBefore: timestamp(now.Add(-AbsoluteLifetime)),
	}); err != nil {
		return none, fmt.Errorf("delete expired sessions: %w", err)
	}
	created, err := q.InsertSession(ctx, sqlcgen.InsertSessionParams{
		TokenHash:    hash,
		UserID:       in.UserID,
		MembershipID: membership,
		Now:          timestamp(now),
		FreshAt:      timestamp(in.FreshAt),
		UserAgent:    truncate(in.UserAgent, maxUserAgent),
	})
	if err != nil {
		return none, fmt.Errorf("insert session: %w", err)
	}
	out.overLimit, err = q.DeleteSessionsOverLimit(ctx, sqlcgen.DeleteSessionsOverLimitParams{
		UserID: in.UserID, NewID: created, Keep: MaxSessions - 1,
	})
	if err != nil {
		return none, fmt.Errorf("apply session limit: %w", err)
	}
	out.token, out.userID = token, in.UserID
	return out, nil
}

// lockOwners serialises the session writes of the user logging in and of the
// owner of the session being replaced, who can be someone else. Both locks are
// taken before any write and always in the same order: two logins that replace
// each other's sessions would otherwise deadlock.
func lockOwners(ctx context.Context, q *sqlcgen.Queries, in NewSession) error {
	users := []pgtype.UUID{in.UserID}
	if in.Previous != "" {
		owner, err := q.SessionOwner(ctx, hashToken(in.Previous))
		if err != nil && !errors.Is(err, pgx.ErrNoRows) {
			return fmt.Errorf("find previous session: %w", err)
		}
		if err == nil && owner != in.UserID {
			users = append(users, owner)
		}
	}
	return lockUsers(ctx, q, users...)
}

// lockUsers takes the lock of each user, once, in the order of their IDs: every
// transaction that holds several takes them so.
func lockUsers(ctx context.Context, q *sqlcgen.Queries, users ...pgtype.UUID) error {
	slices.SortFunc(users, func(a, b pgtype.UUID) int { return bytes.Compare(a.Bytes[:], b.Bytes[:]) })
	for _, user := range slices.Compact(users) {
		if err := q.LockUserSessions(ctx, user); err != nil {
			return fmt.Errorf("lock sessions: %w", err)
		}
	}
	return nil
}

// logOpened records the sessions that opening one ended. It runs after the
// commit, so that an event never reports a rollback.
func (s *Sessions) logOpened(ctx context.Context, o openedSession) {
	if o.replaced.Valid {
		s.ended(ctx, o.replaced, "replaced by a new login", 1)
	}
	if o.overLimit > 0 {
		s.ended(ctx, o.userID, "session limit", o.overLimit)
	}
}

// Authenticate looks the token up and records the use of the session. Any
// other error than ErrNoSession means the database could not answer, and the
// caller must fail closed.
func (s *Sessions) Authenticate(ctx context.Context, token string) (Viewer, error) {
	if token == "" {
		return Viewer{}, ErrNoSession
	}
	now := s.now()
	hash := hashToken(token)
	row, err := sqlcgen.New(s.pool).TouchSession(ctx, sqlcgen.TouchSessionParams{
		Now:           timestamp(now),
		TokenHash:     hash,
		IdleBefore:    timestamp(now.Add(-IdleTimeout)),
		CreatedBefore: timestamp(now.Add(-AbsoluteLifetime)),
	})
	if errors.Is(err, pgx.ErrNoRows) {
		return Viewer{}, ErrNoSession
	}
	if err != nil {
		return Viewer{}, fmt.Errorf("look up session: %w", err)
	}
	return Viewer{
		SessionID: row.ID,
		UserID:    row.UserID,
		MemberID:  row.MembershipID,
		FamilyID:  row.FamilyID,
		Role:      row.Role,
		CreatedAt: row.CreatedAt.Time,
		FreshAt:   row.FreshAt.Time,
		tokenHash: hash,
	}, nil
}

// End ends the viewer's session (sign-out).
func (s *Sessions) End(ctx context.Context, v Viewer) error {
	_, err := sqlcgen.New(s.pool).DeleteSession(ctx, v.SessionID)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil // already gone
	}
	if err != nil {
		return fmt.Errorf("end session: %w", err)
	}
	s.ended(ctx, v.UserID, "signed out", 1)
	return nil
}

// SwitchFamily makes familyID the active family and gives the session a new
// token, because the role can change with the family. It returns the token and
// the remaining lifetime.
func (s *Sessions) SwitchFamily(ctx context.Context, v Viewer, familyID string) (string, time.Duration, error) {
	var family pgtype.UUID
	if err := family.Scan(familyID); err != nil {
		return "", 0, ErrNoFamily
	}
	token, hash := newToken()
	err := s.inTx(ctx, func(q *sqlcgen.Queries) error {
		membership, err := q.MembershipInFamily(ctx, sqlcgen.MembershipInFamilyParams{
			UserID: v.UserID, FamilyID: family,
		})
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrNoFamily
		}
		if err != nil {
			return fmt.Errorf("find membership: %w", err)
		}
		n, err := q.RotateSession(ctx, sqlcgen.RotateSessionParams{
			NewTokenHash: hash, MembershipID: membership, ID: v.SessionID, OldTokenHash: v.tokenHash,
		})
		if err != nil {
			return fmt.Errorf("rotate session: %w", err)
		}
		if n == 0 {
			// Ended or rotated since it was authenticated.
			return ErrNoSession
		}
		return nil
	})
	if err != nil {
		return "", 0, err
	}
	return token, v.CreatedAt.Add(AbsoluteLifetime).Sub(s.now()), nil
}

// change runs fn and gives the viewer's session a new token, in one
// transaction: under the user's lock and with the session row held, so that what
// fn verifies or writes and the new ID commit together, and a session that ends
// meanwhile changes nothing. freshAt, unless zero, becomes the time of the
// session's last verified code. It returns the token and the remaining
// lifetime. When fn returns ErrAddressTaken, which it must before writing
// anything but the code it consumed, that commits and the ID stays.
func (s *Sessions) change(
	ctx context.Context, v Viewer, freshAt time.Time, fn func(*sqlcgen.Queries) error,
) (string, time.Duration, error) {
	token, hash := newToken()
	var refused error
	err := s.inTx(ctx, func(q *sqlcgen.Queries) error {
		refused = nil
		if err := q.LockUserSessions(ctx, v.UserID); err != nil {
			return fmt.Errorf("lock sessions: %w", err)
		}
		if err := lockSession(ctx, q, v); err != nil {
			return err
		}
		if err := fn(q); errors.Is(err, ErrAddressTaken) {
			refused = err
			return nil
		} else if err != nil {
			return err
		}
		if _, err := q.RotateSession(ctx, sqlcgen.RotateSessionParams{
			NewTokenHash: hash, MembershipID: v.MemberID, FreshAt: timestamp(freshAt),
			ID: v.SessionID, OldTokenHash: v.tokenHash,
		}); err != nil {
			return fmt.Errorf("rotate session: %w", err)
		}
		return nil
	})
	if err == nil {
		err = refused
	}
	if err != nil {
		return "", 0, err
	}
	return token, v.CreatedAt.Add(AbsoluteLifetime).Sub(s.now()), nil
}

// lockSession holds the viewer's session until commit. ErrNoSession: it ended,
// or got a new ID, since the request was authenticated.
func lockSession(ctx context.Context, q *sqlcgen.Queries, v Viewer) error {
	_, err := q.LockSession(ctx, sqlcgen.LockSessionParams{ID: v.SessionID, TokenHash: v.tokenHash})
	if errors.Is(err, pgx.ErrNoRows) {
		return ErrNoSession
	}
	if err != nil {
		return fmt.Errorf("lock session: %w", err)
	}
	return nil
}

// Membership is one family of a user.
type Membership struct {
	MemberID    pgtype.UUID
	FamilyID    pgtype.UUID
	FamilyName  string
	Role        string
	DisplayName string
}

// Memberships lists the families of the viewer, oldest first.
func (s *Sessions) Memberships(ctx context.Context, v Viewer) ([]Membership, error) {
	rows, err := sqlcgen.New(s.pool).ListMemberships(ctx, v.UserID)
	if err != nil {
		return nil, fmt.Errorf("list memberships: %w", err)
	}
	out := make([]Membership, len(rows))
	for i, r := range rows {
		out[i] = Membership{
			MemberID: r.ID, FamilyID: r.FamilyID, FamilyName: r.FamilyName,
			Role: r.Role, DisplayName: r.DisplayName,
		}
	}
	return out, nil
}

// Identity is one way a user signs in.
type Identity struct {
	Provider string
	Email    string
}

// Identities lists the identities of the viewer.
func (s *Sessions) Identities(ctx context.Context, v Viewer) ([]Identity, error) {
	rows, err := sqlcgen.New(s.pool).ListIdentities(ctx, v.UserID)
	if err != nil {
		return nil, fmt.Errorf("list identities: %w", err)
	}
	return identitiesOf(rows), nil
}

func identitiesOf(rows []sqlcgen.ListIdentitiesRow) []Identity {
	out := make([]Identity, len(rows))
	for i, r := range rows {
		out[i] = Identity{Provider: r.Provider, Email: r.VerifiedEmail.String}
	}
	return out
}

// ended logs the security event. It carries the user ID and no token.
func (s *Sessions) ended(ctx context.Context, user pgtype.UUID, reason string, count int64) {
	s.logger.InfoContext(ctx, "session ended", "user_id", user.String(), "reason", reason, "count", count)
}

func (s *Sessions) inTx(ctx context.Context, f func(*sqlcgen.Queries) error) error {
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		return f(sqlcgen.New(tx))
	})
	if err != nil {
		return fmt.Errorf("session transaction: %w", err)
	}
	return nil
}

// timestamp maps the zero time to NULL.
func timestamp(t time.Time) pgtype.Timestamptz {
	return pgtype.Timestamptz{Time: t, Valid: !t.IsZero()}
}

// truncate keeps at most n runes of valid UTF-8, which PostgreSQL requires.
func truncate(s string, n int) string {
	r := []rune(strings.ToValidUTF8(s, ""))
	if len(r) > n {
		r = r[:n]
	}
	return string(r)
}
