package auth

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5/pgtype"

	sqlcgen "github.com/alvarogonzalezalvarez/spec-driven-ai-architecture-lab/internal/gen/sqlc"
)

// The caller's own sessions (spec 02, "Sessions"). A session is named by its
// row ID, never by its token.

// ErrUnknownSession means the user has no session with that ID, whether or not
// someone else has.
var ErrUnknownSession = errors.New("no such session")

// SessionInfo is one session of a user.
type SessionInfo struct {
	ID         pgtype.UUID
	CreatedAt  time.Time
	LastUsedAt time.Time
	UserAgent  string
	Current    bool
}

// List returns the sessions of the viewer's user that have not expired, the most
// recently used first.
func (s *Sessions) List(ctx context.Context, v Viewer) ([]SessionInfo, error) {
	now := s.now()
	rows, err := sqlcgen.New(s.pool).ListSessions(ctx, sqlcgen.ListSessionsParams{
		UserID:        v.UserID,
		IdleBefore:    timestamp(now.Add(-IdleTimeout)),
		CreatedBefore: timestamp(now.Add(-AbsoluteLifetime)),
	})
	if err != nil {
		return nil, fmt.Errorf("list sessions: %w", err)
	}
	out := make([]SessionInfo, len(rows))
	for i, r := range rows {
		out[i] = SessionInfo{
			ID: r.ID, CreatedAt: r.CreatedAt.Time, LastUsedAt: r.LastSeenAt.Time,
			UserAgent: r.UserAgent, Current: r.ID == v.SessionID,
		}
	}
	return out, nil
}

// EndOne ends the session of the viewer's user with that ID, and reports whether
// it is the viewer's own.
func (s *Sessions) EndOne(ctx context.Context, v Viewer, sessionID string) (current bool, err error) {
	var id pgtype.UUID
	if err := id.Scan(sessionID); err != nil {
		return false, ErrUnknownSession
	}
	err = s.endOwn(ctx, v, "ended by the user", func(q *sqlcgen.Queries) (int64, error) {
		n, err := q.EndUserSession(ctx, sqlcgen.EndUserSessionParams{ID: id, UserID: v.UserID})
		if err == nil && n == 0 {
			return 0, ErrUnknownSession
		}
		return n, err
	})
	return id == v.SessionID, err
}

// EndOthers ends every session of the viewer's user but the viewer's.
func (s *Sessions) EndOthers(ctx context.Context, v Viewer) error {
	return s.endOwn(ctx, v, "other sessions ended by the user", func(q *sqlcgen.Queries) (int64, error) {
		return q.EndOtherSessions(ctx, sqlcgen.EndOtherSessionsParams{UserID: v.UserID, KeepID: v.SessionID})
	})
}

// EndAll ends every session of the viewer's user.
func (s *Sessions) EndAll(ctx context.Context, v Viewer) error {
	return s.endOwn(ctx, v, "signed out everywhere", func(q *sqlcgen.Queries) (int64, error) {
		return q.EndUserSessions(ctx, v.UserID)
	})
}

// endOwn deletes sessions of the viewer's user under the user's lock, so that a
// login in flight cannot slip past, and only while the viewer's own session
// still stands: one that was just ended ends nothing.
func (s *Sessions) endOwn(
	ctx context.Context, v Viewer, reason string, end func(*sqlcgen.Queries) (int64, error),
) error {
	var count int64
	err := s.inTx(ctx, func(q *sqlcgen.Queries) error {
		if err := q.LockUserSessions(ctx, v.UserID); err != nil {
			return fmt.Errorf("lock sessions: %w", err)
		}
		if err := lockSession(ctx, q, v); err != nil {
			return err
		}
		var err error
		count, err = end(q)
		return err
	})
	if err != nil {
		return err
	}
	if count > 0 {
		s.ended(ctx, v.UserID, reason, count)
	}
	return nil
}
