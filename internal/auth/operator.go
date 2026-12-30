package auth

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgtype"

	sqlcgen "github.com/alvarogonzalezalvarez/spec-driven-ai-architecture-lab/internal/gen/sqlc"
)

// Operator commands (spec 02, "CLI"). Each runs as giftlist_owner on a
// connection of its own. Those that end sessions take the user's lock, so that a
// login in flight cannot slip past them.

const (
	connectTimeout = 30 * time.Second
	// deadlockDetected is PostgreSQL's SQLSTATE for it.
	deadlockDetected = "40P01"
)

// The identities that a recovery removes.
const (
	RemoveGoogle = providerGoogle
	RemoveEmail  = providerEmail
	RemoveAll    = "all"
)

var (
	// ErrNoUser means there is no user with that ID.
	ErrNoUser = errors.New("no such user")
	errRemove = errors.New("a recovery removes google, email or all")
)

// UserMembership is one line of `app user list`: a user in one family. Family,
// Role and DisplayName are empty for a user without any.
type UserMembership struct {
	UserID      pgtype.UUID
	Disabled    bool
	Family      string
	Role        string
	DisplayName string
}

// Ended is what a command ended of a user.
type Ended struct {
	Sessions    int64
	Invitations int64
}

// ownerTx runs fn in one transaction of giftlist_owner, whose DSN is dsn.
//
// fn runs once more, so it must not keep state of an earlier run, in two cases.
// An acceptance in flight can hold an invitation that the command revokes while
// it waits for the user's lock, and PostgreSQL may end the command's side of
// that deadlock. Another transaction can take the address that a recovery is
// about to store: the second run finds its owner.
//
// Errors are fixed messages with at most a SQLSTATE: the driver's text can
// carry the connection settings. ErrNoUser and ErrAddressTaken pass as they
// are.
func ownerTx(ctx context.Context, dsn, command string, fn func(*sqlcgen.Queries) error) error {
	connectCtx, cancel := context.WithTimeout(ctx, connectTimeout)
	defer cancel()
	conn, err := pgx.Connect(connectCtx, dsn)
	if err != nil {
		return errors.New("cannot connect to the database (details withheld: they may contain connection settings)")
	}
	defer func() { _ = conn.Close(context.WithoutCancel(ctx)) }()

	run := func() error {
		return pgx.BeginFunc(ctx, conn, func(tx pgx.Tx) error {
			return fn(sqlcgen.New(tx))
		})
	}
	err = run()
	if pgErr := (*pgconn.PgError)(nil); errors.As(err, &pgErr) &&
		(pgErr.Code == deadlockDetected || pgErr.Code == uniqueViolation) {
		err = run()
	}
	if err == nil || errors.Is(err, ErrNoUser) || errors.Is(err, ErrAddressTaken) {
		return err
	}
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) {
		return fmt.Errorf("%s failed (SQLSTATE %s); has `app migrate up` run?", command, pgErr.Code)
	}
	return fmt.Errorf("%s failed: the database did not answer", command)
}

// ListUsers returns every user with their families.
func ListUsers(ctx context.Context, dsn string) ([]UserMembership, error) {
	var out []UserMembership
	err := ownerTx(ctx, dsn, "user list", func(q *sqlcgen.Queries) error {
		rows, err := q.ListUsers(ctx)
		if err != nil {
			return fmt.Errorf("list users: %w", err)
		}
		out = nil
		for _, r := range rows {
			out = append(out, UserMembership{
				UserID: r.ID, Disabled: r.DisabledAt.Valid, Family: r.FamilyName.String,
				Role: r.Role.String, DisplayName: r.DisplayName.String,
			})
		}
		return nil
	})
	return out, err
}

// DisableUser disables user, ends their sessions and revokes their pending
// invitations.
func DisableUser(ctx context.Context, dsn string, user pgtype.UUID, now time.Time) (Ended, error) {
	var ended Ended
	err := ownerTx(ctx, dsn, "user disable", func(q *sqlcgen.Queries) error {
		if err := q.LockUserSessions(ctx, user); err != nil {
			return fmt.Errorf("lock sessions: %w", err)
		}
		n, err := q.DisableUser(ctx, sqlcgen.DisableUserParams{Now: timestamp(now), ID: user})
		if err != nil {
			return fmt.Errorf("disable user: %w", err)
		}
		if n == 0 {
			return ErrNoUser
		}
		ended, err = endUser(ctx, q, user, now)
		return err
	})
	return ended, err
}

// EnableUser lets a disabled user sign in again. It brings nothing back.
func EnableUser(ctx context.Context, dsn string, user pgtype.UUID) error {
	return ownerTx(ctx, dsn, "user enable", func(q *sqlcgen.Queries) error {
		n, err := q.EnableUser(ctx, user)
		if err != nil {
			return fmt.Errorf("enable user: %w", err)
		}
		if n == 0 {
			return ErrNoUser
		}
		return nil
	})
}

// DeleteUser deletes user with their memberships, identities, addresses and
// sessions, and revokes their pending invitations.
func DeleteUser(ctx context.Context, dsn string, user pgtype.UUID, now time.Time) (Ended, error) {
	var ended Ended
	err := ownerTx(ctx, dsn, "user delete", func(q *sqlcgen.Queries) error {
		if err := lockUser(ctx, q, user); err != nil {
			return err
		}
		// First: the deletion clears created_by, which is how they are found.
		var err error
		if ended, err = endUser(ctx, q, user, now); err != nil {
			return err
		}
		if _, err := q.DeleteUser(ctx, user); err != nil {
			return fmt.Errorf("delete user: %w", err)
		}
		return nil
	})
	return ended, err
}

// EndSessions ends the sessions of user and reports how many there were.
func EndSessions(ctx context.Context, dsn string, user pgtype.UUID) (int64, error) {
	var count int64
	err := ownerTx(ctx, dsn, "user sessions end", func(q *sqlcgen.Queries) error {
		if err := lockUser(ctx, q, user); err != nil {
			return err
		}
		var err error
		if count, err = q.EndUserSessions(ctx, user); err != nil {
			return fmt.Errorf("end sessions: %w", err)
		}
		return nil
	})
	return count, err
}

// EndAllSessions ends every session and reports how many there were.
func EndAllSessions(ctx context.Context, dsn string) (int64, error) {
	var count int64
	err := ownerTx(ctx, dsn, "user sessions end", func(q *sqlcgen.Queries) error {
		if err := q.LockSessionsTable(ctx); err != nil {
			return fmt.Errorf("lock sessions: %w", err)
		}
		var err error
		if count, err = q.EndAllSessions(ctx); err != nil {
			return fmt.Errorf("end sessions: %w", err)
		}
		return nil
	})
	return count, err
}

// RecoverUser recovers the account of a user who lost a Google account or a
// mailbox (spec 02, "Account recovery"): it removes the identities that remove
// names, makes address the email identity, ends every session and revokes the
// pending invitations the user created. The operator has confirmed the address,
// so no code proves it. ErrAddressTaken: it is another user's, and nothing
// changed.
func RecoverUser(
	ctx context.Context, dsn string, user pgtype.UUID, remove, address string, now time.Time,
) (Ended, error) {
	var ended Ended
	if remove != RemoveGoogle && remove != RemoveEmail && remove != RemoveAll {
		return ended, errRemove
	}
	address, err := normalizeAddress(address)
	if err != nil {
		return ended, err
	}
	err = ownerTx(ctx, dsn, "user recover", func(q *sqlcgen.Queries) error {
		if err := lockUser(ctx, q, user); err != nil {
			return err
		}
		// First: it refuses a taken address before any write. It also replaces
		// an earlier email identity, which is all that RemoveEmail asks for.
		if _, err := setEmailIdentity(ctx, q, user, address); err != nil {
			return err
		}
		if remove != RemoveEmail {
			if err := removeGoogle(ctx, q, user); err != nil {
				return err
			}
		}
		var err error
		ended, err = endUser(ctx, q, user, now)
		return err
	})
	return ended, err
}

// removeGoogle deletes the Google identity of user, if any, and its address if
// nothing else uses it.
func removeGoogle(ctx context.Context, q *sqlcgen.Queries, user pgtype.UUID) error {
	identities, err := q.ListIdentities(ctx, user)
	if err != nil {
		return fmt.Errorf("list identities: %w", err)
	}
	for _, i := range identities {
		if i.Provider != providerGoogle {
			continue
		}
		if err := q.DeleteIdentity(ctx, sqlcgen.DeleteIdentityParams{UserID: user, Provider: providerGoogle}); err != nil {
			return fmt.Errorf("delete identity: %w", err)
		}
		if i.VerifiedEmail.Valid {
			if err := q.DeleteUnusedAddress(ctx, i.VerifiedEmail.String); err != nil {
				return fmt.Errorf("delete the address: %w", err)
			}
		}
	}
	return nil
}

// lockUser takes the user's lock and fails if there is no such user.
func lockUser(ctx context.Context, q *sqlcgen.Queries, user pgtype.UUID) error {
	if err := q.LockUserSessions(ctx, user); err != nil {
		return fmt.Errorf("lock sessions: %w", err)
	}
	_, err := q.UserExists(ctx, user)
	if errors.Is(err, pgx.ErrNoRows) {
		return ErrNoUser
	}
	if err != nil {
		return fmt.Errorf("find user: %w", err)
	}
	return nil
}

// endUser ends the sessions of user and revokes the pending invitations they
// created. The caller holds the user's lock.
func endUser(ctx context.Context, q *sqlcgen.Queries, user pgtype.UUID, now time.Time) (Ended, error) {
	var ended Ended
	var err error
	if ended.Sessions, err = q.EndUserSessions(ctx, user); err != nil {
		return ended, fmt.Errorf("end sessions: %w", err)
	}
	ended.Invitations, err = q.RevokeUserInvitations(ctx, sqlcgen.RevokeUserInvitationsParams{
		Now: timestamp(now), UserID: user,
	})
	if err != nil {
		return ended, fmt.Errorf("revoke invitations: %w", err)
	}
	return ended, nil
}
