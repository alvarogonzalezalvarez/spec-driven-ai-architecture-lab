package auth

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgtype"

	sqlcgen "github.com/alvarogonzalezalvarez/spec-driven-ai-architecture-lab/internal/gen/sqlc"
	"github.com/alvarogonzalezalvarez/spec-driven-ai-architecture-lab/internal/mail"
)

// Changes to the caller's own identities (spec 02, "One address, one user").
// Each one runs in Sessions.change: under the user's lock, with a new session
// ID.

var (
	// ErrAddressTaken means the address is another user's. Only whoever proved
	// its mailbox learns it.
	ErrAddressTaken = errors.New("the address belongs to another account")
	// ErrNoIdentity means the user has no identity of that provider.
	ErrNoIdentity = errors.New("no such identity")
	// ErrLastIdentity means unlinking would leave no way in, or no address.
	ErrLastIdentity = errors.New("the account needs an identity and a verified address")
)

// StartAddEmail emails a code to address, whoever it belongs to, if the limits
// leave room for one. The cookie it returns is the same either way.
func (s *SignIn) StartAddEmail(
	ctx context.Context, v Viewer, b Browser, address string, language mail.Language,
) ([]*http.Cookie, error) {
	address, err := normalizeAddress(address)
	if err != nil {
		return nil, err
	}
	session := v.SessionID.Bytes
	flow := codeFlow{Purpose: purposeAddEmail, Address: address, Session: session[:]}

	cookie, err := s.issueCode(ctx, b, flow, language,
		func(q *sqlcgen.Queries, now time.Time) (sendDecision, error) {
			if err := lockSession(ctx, q, v); err != nil {
				return sendDecision{}, err
			}
			limit, err := reachedAddEmailLimit(ctx, q, v.UserID, address, now)
			if err != nil {
				return sendDecision{}, err
			}
			return sendDecision{send: limit == "", kind: sendAddEmail, userID: v.UserID, limit: limit}, nil
		})
	if err != nil {
		return nil, fmt.Errorf("start add email: %w", err)
	}
	return []*http.Cookie{cookie}, nil
}

// VerifyAddEmail checks the add-email code of this session and makes its address
// the email identity of the user, replacing the one they had.
func (s *SignIn) VerifyAddEmail(ctx context.Context, v Viewer, b Browser, code string) ([]*http.Cookie, error) {
	flow, ok := s.openFlow(b.OTP)
	if !ok || flow.Purpose != purposeAddEmail || !boundTo(flow, v) {
		return nil, s.refusedAddEmail(ctx, v)
	}
	address, err := s.checkCode(ctx, flow, code)
	if errors.Is(err, ErrCode) {
		return nil, s.refusedAddEmail(ctx, v)
	}
	if err != nil {
		return nil, fmt.Errorf("verify add email: %w", err)
	}
	var change string
	add := func() (string, time.Duration, error) {
		return s.sessions.change(ctx, v, time.Time{}, func(q *sqlcgen.Queries) error {
			if err := consumeCode(ctx, q, flow); err != nil {
				return err
			}
			change, err = setEmailIdentity(ctx, q, v.UserID, address)
			return err
		})
	}
	token, left, err := add()
	// Someone else took the address meanwhile: a second try finds its owner.
	if pgErr := (*pgconn.PgError)(nil); errors.As(err, &pgErr) && pgErr.Code == uniqueViolation {
		token, left, err = add()
	}
	switch {
	case errors.Is(err, ErrCode):
		return nil, s.refusedAddEmail(ctx, v)
	case errors.Is(err, ErrAddressTaken):
		s.logger.InfoContext(ctx, "add email refused", "user_id", v.UserID.String(), "cause", "address taken")
		return nil, ErrAddressTaken
	case err != nil:
		return nil, fmt.Errorf("verify add email: %w", err)
	}
	s.logIdentityChange(ctx, v.UserID, change)
	return []*http.Cookie{NewSessionCookie(token, left), ClearCookie(OTPCookie)}, nil
}

func (s *SignIn) refusedAddEmail(ctx context.Context, v Viewer) error {
	s.logger.InfoContext(ctx, "add email failed", "user_id", v.UserID.String())
	return ErrCode
}

// setEmailIdentity makes address the email identity of user and says what that
// changed, "" for nothing. ErrAddressTaken comes before any write.
func setEmailIdentity(ctx context.Context, q *sqlcgen.Queries, user pgtype.UUID, address string) (string, error) {
	owner, err := q.AddressOwner(ctx, address)
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		if err := q.InsertVerifiedAddress(ctx, sqlcgen.InsertVerifiedAddressParams{
			Address: address, UserID: user,
		}); err != nil {
			return "", fmt.Errorf("store address: %w", err)
		}
	case err != nil:
		return "", fmt.Errorf("find address owner: %w", err)
	case owner.UserID != user:
		return "", ErrAddressTaken
	}
	identities, err := q.ListIdentities(ctx, user)
	if err != nil {
		return "", fmt.Errorf("list identities: %w", err)
	}
	change, previous := "email added", ""
	for _, i := range identities {
		if i.Provider == providerEmail {
			change, previous = "email replaced", i.VerifiedEmail.String
		}
	}
	if previous == address {
		return "", nil
	}
	if previous != "" {
		if err := q.DeleteIdentity(ctx, sqlcgen.DeleteIdentityParams{UserID: user, Provider: providerEmail}); err != nil {
			return "", fmt.Errorf("delete the earlier identity: %w", err)
		}
	}
	if err := q.InsertIdentity(ctx, sqlcgen.InsertIdentityParams{
		UserID: user, Provider: providerEmail, Issuer: emailIssuer, Subject: address,
		VerifiedEmail: pgtype.Text{String: address, Valid: true},
	}); err != nil {
		return "", fmt.Errorf("store identity: %w", err)
	}
	if previous != "" {
		if err := q.DeleteUnusedAddress(ctx, previous); err != nil {
			return "", fmt.Errorf("delete the old address: %w", err)
		}
	}
	return change, nil
}

// Unlink removes the viewer's identity of that provider, unless it is what keeps
// the account with a way in and a verified address.
func (s *SignIn) Unlink(ctx context.Context, v Viewer, provider string) ([]*http.Cookie, error) {
	token, left, err := s.sessions.change(ctx, v, time.Time{}, func(q *sqlcgen.Queries) error {
		identities, err := q.ListIdentities(ctx, v.UserID)
		if err != nil {
			return fmt.Errorf("list identities: %w", err)
		}
		var target *Identity
		var rest []Identity
		for _, i := range identitiesOf(identities) {
			if i.Provider == provider {
				target = &i
			} else {
				rest = append(rest, i)
			}
		}
		switch {
		case target == nil:
			return ErrNoIdentity
		// Without an identity there is no address either.
		case freshAddress(rest) == "":
			return ErrLastIdentity
		}
		if err := q.DeleteIdentity(ctx, sqlcgen.DeleteIdentityParams{UserID: v.UserID, Provider: provider}); err != nil {
			return fmt.Errorf("delete identity: %w", err)
		}
		if target.Email != "" {
			if err := q.DeleteUnusedAddress(ctx, target.Email); err != nil {
				return fmt.Errorf("delete the address: %w", err)
			}
		}
		return nil
	})
	if err != nil {
		return nil, fmt.Errorf("unlink: %w", err)
	}
	s.logIdentityChange(ctx, v.UserID, provider+" unlinked")
	return []*http.Cookie{NewSessionCookie(token, left)}, nil
}

// logIdentityChange is the security event of a change, with no address.
func (s *SignIn) logIdentityChange(ctx context.Context, user pgtype.UUID, change string) {
	if change != "" {
		s.logger.InfoContext(ctx, "identity changed", "user_id", user.String(), "change", change)
	}
}
