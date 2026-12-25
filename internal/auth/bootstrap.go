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

// InvitationLifetime is how long an invitation can be accepted (ADR-003).
const InvitationLifetime = 14 * 24 * time.Hour

const connectTimeout = 30 * time.Second

// Invitation is a new invitation. Token is returned once: only its hash is
// stored.
type Invitation struct {
	FamilyID pgtype.UUID
	Token    string
	Expires  time.Time
	// Revoked counts the earlier bootstrap invitations that stopped working.
	Revoked int64
}

// Bootstrap creates the family if it does not exist, revokes its unused
// bootstrap invitations and creates one admin invitation (spec 02, "CLI"). It
// creates no user. dsn is that of giftlist_owner.
//
// Errors are fixed messages with at most a SQLSTATE: the driver's text can
// carry the connection settings.
func Bootstrap(ctx context.Context, dsn, family string, now time.Time) (Invitation, error) {
	connectCtx, cancel := context.WithTimeout(ctx, connectTimeout)
	defer cancel()
	conn, err := pgx.Connect(connectCtx, dsn)
	if err != nil {
		return Invitation{}, errors.New("cannot connect to the database (details withheld: they may contain connection settings)")
	}
	defer func() { _ = conn.Close(context.WithoutCancel(ctx)) }()

	token, hash := newToken()
	inv := Invitation{Token: token, Expires: now.Add(InvitationLifetime)}
	err = pgx.BeginFunc(ctx, conn, func(tx pgx.Tx) error {
		q := sqlcgen.New(tx)
		id, err := q.UpsertFamily(ctx, family)
		if err != nil {
			return fmt.Errorf("create family: %w", err)
		}
		inv.FamilyID = id
		inv.Revoked, err = q.RevokeBootstrapInvitations(ctx, sqlcgen.RevokeBootstrapInvitationsParams{
			Now: timestamp(now), FamilyID: id,
		})
		if err != nil {
			return fmt.Errorf("revoke invitations: %w", err)
		}
		if err := q.CreateInvitation(ctx, sqlcgen.CreateInvitationParams{
			FamilyID: id, Role: "admin", TokenHash: hash, ExpiresAt: timestamp(inv.Expires),
		}); err != nil {
			return fmt.Errorf("create invitation: %w", err)
		}
		return nil
	})
	if err != nil {
		var pgErr *pgconn.PgError
		if errors.As(err, &pgErr) {
			return Invitation{}, fmt.Errorf("bootstrap failed (SQLSTATE %s); has `app migrate up` run?", pgErr.Code)
		}
		return Invitation{}, errors.New("bootstrap failed: the database did not answer")
	}
	return inv, nil
}
