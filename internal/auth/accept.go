package auth

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgtype"

	authv1 "github.com/alvarogonzalezalvarez/spec-driven-ai-architecture-lab/internal/gen/proto/giftlist/auth/v1"
	sqlcgen "github.com/alvarogonzalezalvarez/spec-driven-ai-architecture-lab/internal/gen/sqlc"
)

var (
	// ErrDisplayName means the name is not one that a family can show.
	ErrDisplayName = errors.New("the name must have 1 to 80 characters")
	// ErrAlreadyMember means the invitation is for a family that the user is
	// already in. It is not consumed.
	ErrAlreadyMember = errors.New("already a member of this family")
	// ErrNoProof means the caller has neither a session nor a verified proof.
	ErrNoProof = errors.New("sign in first")
)

const (
	maxDisplayName = 80 // runes
	// uniqueViolation is PostgreSQL's SQLSTATE for it.
	uniqueViolation = "23505"
)

func normalizeDisplayName(s string) (string, error) {
	s = strings.TrimSpace(s)
	n := utf8.RuneCountInString(s)
	if !utf8.ValidString(s) || n == 0 || n > maxDisplayName || strings.ContainsFunc(s, unicode.IsControl) {
		return "", ErrDisplayName
	}
	return s, nil
}

// refusal ends an acceptance with an outcome and nothing written.
type refusal struct {
	outcome authv1.Outcome
	userID  pgtype.UUID
}

func (refusal) Error() string { return "invitation not accepted" }

// acceptance is what an accepted invitation made.
type acceptance struct {
	userID, membershipID, invitationID pgtype.UUID
	newUser                            bool
}

// Accept joins the family of the browser's invitation under displayName: the
// signed-in user, else the user of the pending proof, who is created if there
// is none (spec 02, AC-24). The outcome is SIGNED_IN when it joined.
func (s *SignIn) Accept(ctx context.Context, b Browser, displayName string) (authv1.Outcome, []*http.Cookie, error) {
	var none authv1.Outcome
	name, err := normalizeDisplayName(displayName)
	if err != nil {
		return none, nil, err
	}
	// A session takes precedence over a pending proof.
	viewer, signedIn, err := s.session(ctx, b)
	if err != nil {
		return none, nil, err
	}
	pending, proved := s.openProof(b.Pending)
	// A proof that waits for a link to be confirmed joins nobody.
	proved = proved && pending.Step == stepJoin
	if !signedIn && !proved {
		return none, nil, ErrNoProof
	}
	needsInvitation := []*http.Cookie{ClearCookie(InviteCookie)}
	invitation := s.inviteToken(b)
	if invitation == "" {
		return authv1.Outcome_OUTCOME_NEEDS_INVITATION, needsInvitation, nil
	}

	var done acceptance
	var opened openedSession
	var token string
	var hash []byte
	if signedIn {
		token, hash = newToken()
	}
	join := func(tx pgx.Tx) error {
		q := sqlcgen.New(tx)
		now := timestamp(s.now())
		// First, so that concurrent acceptances take turns: only one finds the
		// invitation pending.
		claimed, err := q.ClaimInvitation(ctx, sqlcgen.ClaimInvitationParams{Now: now, TokenHash: hashToken(invitation)})
		if errors.Is(err, pgx.ErrNoRows) {
			return refusal{outcome: authv1.Outcome_OUTCOME_NEEDS_INVITATION}
		}
		if err != nil {
			return fmt.Errorf("claim invitation: %w", err)
		}
		done = acceptance{userID: viewer.UserID, invitationID: claimed.ID}
		if !signedIn {
			if done.userID, done.newUser, err = userOfProof(ctx, q, pending); err != nil {
				return err
			}
		}
		// The user's lock before any row that refers to them: an operator
		// command holds it while it changes or deletes the user.
		if err := lockOwners(ctx, q, NewSession{UserID: done.userID, Previous: b.Session}); err != nil {
			return err
		}
		if signedIn {
			// Ended since it was authenticated, the user perhaps with it.
			if err := lockSession(ctx, q, viewer); err != nil {
				return err
			}
		}
		if !signedIn {
			// Deleted while this waited for the lock.
			_, err := q.UserExists(ctx, done.userID)
			if errors.Is(err, pgx.ErrNoRows) {
				return refusal{authv1.Outcome_OUTCOME_FAILED, done.userID}
			}
			if err != nil {
				return fmt.Errorf("find user: %w", err)
			}
		}
		done.membershipID, err = q.InsertMembership(ctx, sqlcgen.InsertMembershipParams{
			UserID: done.userID, FamilyID: claimed.FamilyID, Role: claimed.Role, DisplayName: name, CreatedAt: now,
		})
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrAlreadyMember // rolls the claim back
		}
		if err != nil {
			return fmt.Errorf("add membership: %w", err)
		}
		if err := q.SetInvitationAcceptedBy(ctx, sqlcgen.SetInvitationAcceptedByParams{
			UserID: done.userID, ID: claimed.ID,
		}); err != nil {
			return fmt.Errorf("record who accepted: %w", err)
		}
		if !signedIn {
			// In the same transaction: an acceptance never commits without the
			// session that it promises.
			opened, err = s.sessions.open(ctx, q, NewSession{
				UserID: done.userID, Issuer: pending.Issuer, Subject: pending.Subject,
				MembershipID: done.membershipID, UserAgent: b.UserAgent,
				Previous: b.Session, FreshAt: pending.verifiedAt(),
			})
			if errors.Is(err, ErrNoSession) {
				// Disabled, or without that identity, since it was looked up.
				return refusal{authv1.Outcome_OUTCOME_FAILED, done.userID}
			}
			return err
		}
		rotated, err := q.RotateSession(ctx, sqlcgen.RotateSessionParams{
			NewTokenHash: hash, MembershipID: done.membershipID, ID: viewer.SessionID, OldTokenHash: viewer.tokenHash,
		})
		if err != nil {
			return fmt.Errorf("rotate session: %w", err)
		}
		if rotated == 0 {
			return ErrNoSession // ended since it was authenticated
		}
		return nil
	}
	err = pgx.BeginFunc(ctx, s.pool, join)
	// Another acceptance took the same address meanwhile: a second try finds
	// its user.
	if pgErr := (*pgconn.PgError)(nil); errors.As(err, &pgErr) && pgErr.Code == uniqueViolation {
		err = pgx.BeginFunc(ctx, s.pool, join)
	}
	var refused refusal
	switch {
	case errors.As(err, &refused):
		s.logAcceptance(ctx, refused.outcome, refused.userID)
		if refused.outcome == authv1.Outcome_OUTCOME_NEEDS_INVITATION {
			return refused.outcome, needsInvitation, nil
		}
		// A Google proof that can no longer join is dropped: signing in with
		// Google again gives the outcome that applies now.
		if !signedIn && pending.Issuer == googleIssuer {
			return refused.outcome, []*http.Cookie{ClearCookie(PendingCookie)}, nil
		}
		return refused.outcome, nil, nil
	case errors.Is(err, ErrNoSession):
		return none, nil, ErrNoProof
	case errors.Is(err, ErrAlreadyMember):
		return none, nil, ErrAlreadyMember
	case err != nil:
		return none, nil, fmt.Errorf("accept invitation: %w", err)
	}

	if done.newUser {
		s.logger.InfoContext(ctx, "identity changed", "user_id", done.userID.String(), "change", "user created")
	}
	s.logger.InfoContext(ctx, "invitation accepted",
		"user_id", done.userID.String(), "invitation_id", done.invitationID.String())
	left := viewer.CreatedAt.Add(AbsoluteLifetime).Sub(s.now())
	if !signedIn {
		s.sessions.logOpened(ctx, opened)
		token, left = opened.token, AbsoluteLifetime
	}
	return authv1.Outcome_OUTCOME_SIGNED_IN, []*http.Cookie{
		NewSessionCookie(token, left), ClearCookie(InviteCookie), ClearCookie(PendingCookie),
	}, nil
}

func (s *SignIn) logAcceptance(ctx context.Context, outcome authv1.Outcome, userID pgtype.UUID) {
	attrs := []any{"outcome", outcome.String()}
	if userID.Valid {
		attrs = append(attrs, "user_id", userID.String())
	}
	s.logger.InfoContext(ctx, "invitation not accepted", attrs...)
}

// userOfProof returns the user that a verified proof belongs to now, creating
// one if neither its identity nor its address is taken. It looks again, so that
// a change since the proof cannot give an address a second user.
func userOfProof(ctx context.Context, q *sqlcgen.Queries, p proof) (pgtype.UUID, bool, error) {
	var none pgtype.UUID
	identity, err := q.IdentityUser(ctx, sqlcgen.IdentityUserParams{Issuer: p.Issuer, Subject: p.Subject})
	if err == nil {
		if identity.DisabledAt.Valid {
			return none, false, refusal{authv1.Outcome_OUTCOME_FAILED, identity.UserID}
		}
		return identity.UserID, false, nil
	}
	if !errors.Is(err, pgx.ErrNoRows) {
		return none, false, fmt.Errorf("find identity: %w", err)
	}
	provider := providerEmail
	if p.Issuer == googleIssuer {
		provider = providerGoogle
	}
	owner, err := q.AddressOwner(ctx, p.Address)
	if err == nil {
		// "Use Google" is no answer to a proof that Google gave.
		outcome := authv1.Outcome_OUTCOME_USE_GOOGLE
		if owner.DisabledAt.Valid || provider == providerGoogle {
			outcome = authv1.Outcome_OUTCOME_FAILED
		}
		return none, false, refusal{outcome, owner.UserID}
	}
	if !errors.Is(err, pgx.ErrNoRows) {
		return none, false, fmt.Errorf("find address owner: %w", err)
	}

	userID, err := q.InsertUser(ctx)
	if err != nil {
		return none, false, fmt.Errorf("create user: %w", err)
	}
	if err := q.InsertVerifiedAddress(ctx, sqlcgen.InsertVerifiedAddressParams{
		Address: p.Address, UserID: userID,
	}); err != nil {
		return none, false, fmt.Errorf("store address: %w", err)
	}
	if err := q.InsertIdentity(ctx, sqlcgen.InsertIdentityParams{
		UserID: userID, Provider: provider, Issuer: p.Issuer, Subject: p.Subject,
		VerifiedEmail: pgtype.Text{String: p.Address, Valid: true},
	}); err != nil {
		return none, false, fmt.Errorf("store identity: %w", err)
	}
	return userID, true, nil
}
