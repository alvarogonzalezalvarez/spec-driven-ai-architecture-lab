package auth

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	sqlcgen "github.com/alvarogonzalezalvarez/spec-driven-ai-architecture-lab/internal/gen/sqlc"
)

// What an admin does with the invitations of their active family (spec 02,
// "Administration"). The caller has checked that they are a fresh admin.

var (
	// ErrInvitationRole means the role is not one that can be invited.
	ErrInvitationRole = errors.New("an invitation is for a member or an admin")
	// ErrInvitationLabel means the label is too long or has control characters.
	ErrInvitationLabel = errors.New("a label has at most 80 characters and no control characters")
	// ErrUnknownInvitation means the family has no pending invitation with that
	// ID, whether or not another one has.
	ErrUnknownInvitation = errors.New("no such invitation")
)

const maxLabel = 80 // runes

// NewInvitation is an invitation that an admin created. Token is returned once:
// only its hash is stored.
type NewInvitation struct {
	Token      string
	FamilyName string
}

// PendingInvitation is one that can still be accepted.
type PendingInvitation struct {
	ID        pgtype.UUID
	Role      string
	Label     string
	CreatedAt time.Time
	Expires   time.Time
}

// Create makes an invitation of role to the viewer's active family. It takes the
// viewer's lock and holds their session, so that a command that disables,
// deletes or recovers them cannot leave it pending. ErrNoSession: the session
// ended meanwhile.
func (i *Invites) Create(ctx context.Context, v Viewer, role, label string) (NewInvitation, error) {
	if role != "admin" && role != "member" {
		return NewInvitation{}, ErrInvitationRole
	}
	label = strings.TrimSpace(label)
	if !utf8.ValidString(label) || utf8.RuneCountInString(label) > maxLabel ||
		strings.ContainsFunc(label, unicode.IsControl) {
		return NewInvitation{}, ErrInvitationLabel
	}
	token, hash := newToken()
	out := NewInvitation{Token: token}
	err := pgx.BeginFunc(ctx, i.pool, func(tx pgx.Tx) error {
		q := sqlcgen.New(tx)
		if err := q.LockUserSessions(ctx, v.UserID); err != nil {
			return fmt.Errorf("lock sessions: %w", err)
		}
		if err := lockSession(ctx, q, v); err != nil {
			return err
		}
		var err error
		if out.FamilyName, err = q.FamilyName(ctx, v.FamilyID); err != nil {
			return fmt.Errorf("find family: %w", err)
		}
		if err := q.CreateInvitation(ctx, sqlcgen.CreateInvitationParams{
			FamilyID: v.FamilyID, Role: role, Label: label, TokenHash: hash, CreatedBy: v.UserID,
			ExpiresAt: timestamp(i.now().Add(InvitationLifetime)),
		}); err != nil {
			return fmt.Errorf("create invitation: %w", err)
		}
		return nil
	})
	if err != nil {
		return NewInvitation{}, fmt.Errorf("invitation transaction: %w", err)
	}
	i.logger.InfoContext(ctx, "invitation created",
		"user_id", v.UserID.String(), "family_id", v.FamilyID.String(), "role", role)
	return out, nil
}

// List returns the pending invitations of the viewer's active family, the newest
// first.
func (i *Invites) List(ctx context.Context, v Viewer) ([]PendingInvitation, error) {
	rows, err := sqlcgen.New(i.pool).ListInvitations(ctx, sqlcgen.ListInvitationsParams{
		FamilyID: v.FamilyID, Now: timestamp(i.now()),
	})
	if err != nil {
		return nil, fmt.Errorf("list invitations: %w", err)
	}
	out := make([]PendingInvitation, len(rows))
	for n, r := range rows {
		out[n] = PendingInvitation{
			ID: r.ID, Role: r.Role, Label: r.Label, CreatedAt: r.CreatedAt.Time, Expires: r.ExpiresAt.Time,
		}
	}
	return out, nil
}

// Revoke stops a pending invitation of the viewer's active family.
func (i *Invites) Revoke(ctx context.Context, v Viewer, invitationID string) error {
	var id pgtype.UUID
	if err := id.Scan(invitationID); err != nil {
		return ErrUnknownInvitation
	}
	n, err := sqlcgen.New(i.pool).RevokeInvitation(ctx, sqlcgen.RevokeInvitationParams{
		ID: id, FamilyID: v.FamilyID, Now: timestamp(i.now()),
	})
	if err != nil {
		return fmt.Errorf("revoke invitation: %w", err)
	}
	if n == 0 {
		return ErrUnknownInvitation
	}
	i.logger.InfoContext(ctx, "invitation revoked",
		"user_id", v.UserID.String(), "family_id", v.FamilyID.String(), "invitation_id", id.String())
	return nil
}
