package auth

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	sqlcgen "github.com/alvarogonzalezalvarez/spec-driven-ai-architecture-lab/internal/gen/sqlc"
)

// The caller's own sessions (spec 02, "Sessions"), and an admin ending those of
// a member (spec 02, "Administration"). A session is named by its row ID, never
// by its token.

var (
	// ErrUnknownSession means the user has no session with that ID, whether or
	// not someone else has.
	ErrUnknownSession = errors.New("no such session")
	// ErrUnknownMember means the family has no member with that ID, whether or
	// not another one has.
	ErrUnknownMember = errors.New("no such member")
)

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

// EndMember ends every session of a member of the viewer's active family, and
// reports whether that member is the viewer. The caller has checked that the
// viewer is a fresh admin.
func (s *Sessions) EndMember(ctx context.Context, v Viewer, memberID string) (self bool, err error) {
	var id pgtype.UUID
	if err := id.Scan(memberID); err != nil {
		return false, ErrUnknownMember
	}
	var user pgtype.UUID
	var count int64
	err = s.inTx(ctx, func(q *sqlcgen.Queries) error {
		find := func() (pgtype.UUID, error) {
			found, err := q.MemberUser(ctx, sqlcgen.MemberUserParams{ID: id, FamilyID: v.FamilyID})
			if errors.Is(err, pgx.ErrNoRows) {
				return found, ErrUnknownMember
			}
			if err != nil {
				return found, fmt.Errorf("find member: %w", err)
			}
			return found, nil
		}
		var err error
		if user, err = find(); err != nil {
			return err
		}
		// Both, so that two admins who end each other take turns.
		if err := lockUsers(ctx, q, v.UserID, user); err != nil {
			return err
		}
		if err := lockSession(ctx, q, v); err != nil {
			return err
		}
		// Deleted while this waited for the lock.
		if _, err := find(); err != nil {
			return err
		}
		count, err = q.EndUserSessions(ctx, user)
		if err != nil {
			return fmt.Errorf("end sessions: %w", err)
		}
		return nil
	})
	if err != nil {
		return false, err
	}
	if count > 0 {
		s.logger.InfoContext(ctx, "session ended", "user_id", user.String(),
			"reason", "ended by an admin", "count", count, "admin_user_id", v.UserID.String())
	}
	return user == v.UserID, nil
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
