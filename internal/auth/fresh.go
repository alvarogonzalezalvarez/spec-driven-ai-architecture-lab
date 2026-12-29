package auth

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"net/http"
	"time"

	sqlcgen "github.com/alvarogonzalezalvarez/spec-driven-ai-architecture-lab/internal/gen/sqlc"
	"github.com/alvarogonzalezalvarez/spec-driven-ai-architecture-lab/internal/mail"
)

// Fresh login (spec 02, "Codes"; ADR-003): a session proves its mailbox again,
// which opens no session and creates no identity.

// ErrNoAddress means the user has no verified address to send a code to.
var ErrNoAddress = errors.New("no verified address")

// freshAddress is the address of a user, and where their fresh-login code goes:
// the one of the email identity, else the one Google returned, else "".
func freshAddress(identities []Identity) string {
	address := ""
	for _, i := range identities {
		if i.Email != "" && (address == "" || i.Provider == providerEmail) {
			address = i.Email
		}
	}
	return address
}

// boundTo reports whether flow is a code of the viewer's session.
func boundTo(flow codeFlow, v Viewer) bool {
	return v.SessionID.Valid && bytes.Equal(flow.Session, v.SessionID.Bytes[:])
}

// StartFresh emails a fresh-login code, if the limits leave room for one. The
// cookie it returns is the same either way.
func (s *SignIn) StartFresh(
	ctx context.Context, v Viewer, b Browser, language mail.Language,
) ([]*http.Cookie, error) {
	identities, err := sqlcgen.New(s.pool).ListIdentities(ctx, v.UserID)
	if err != nil {
		return nil, fmt.Errorf("start fresh login: %w", err)
	}
	address := freshAddress(identitiesOf(identities))
	if address == "" {
		return nil, ErrNoAddress
	}
	session := v.SessionID.Bytes
	flow := codeFlow{Purpose: purposeFresh, Address: address, Session: session[:]}

	cookie, err := s.issueCode(ctx, b, flow, language,
		func(q *sqlcgen.Queries, now time.Time) (sendDecision, error) {
			if err := lockSession(ctx, q, v); err != nil {
				return sendDecision{}, err
			}
			limit, err := reachedFreshLimit(ctx, q, v, now)
			if err != nil {
				return sendDecision{}, err
			}
			return sendDecision{send: limit == "", kind: sendFresh, userID: v.UserID, limit: limit}, nil
		})
	if err != nil {
		return nil, fmt.Errorf("start fresh login: %w", err)
	}
	return []*http.Cookie{cookie}, nil
}

// VerifyFresh checks the fresh-login code of this session. It then makes the
// session fresh under a new ID, and returns the cookies that say so.
func (s *SignIn) VerifyFresh(ctx context.Context, v Viewer, b Browser, code string) ([]*http.Cookie, error) {
	flow, ok := s.openFlow(b.OTP)
	if !ok || flow.Purpose != purposeFresh || !boundTo(flow, v) {
		return nil, s.refusedFresh(ctx, v)
	}
	address, err := s.checkCode(ctx, flow, code)
	if errors.Is(err, ErrCode) {
		return nil, s.refusedFresh(ctx, v)
	}
	if err != nil {
		return nil, fmt.Errorf("verify fresh login: %w", err)
	}
	token, left, err := s.sessions.change(ctx, v, s.now(), func(q *sqlcgen.Queries) error {
		if err := consumeCode(ctx, q, flow); err != nil {
			return err
		}
		identities, err := q.ListIdentities(ctx, v.UserID)
		if err != nil {
			return fmt.Errorf("list identities: %w", err)
		}
		// The address can have changed since the code was sent to it.
		if freshAddress(identitiesOf(identities)) != address {
			return ErrCode
		}
		return nil
	})
	if errors.Is(err, ErrCode) {
		return nil, s.refusedFresh(ctx, v)
	}
	if err != nil {
		return nil, fmt.Errorf("verify fresh login: %w", err)
	}
	s.logger.InfoContext(ctx, "fresh login", "user_id", v.UserID.String())
	return []*http.Cookie{NewSessionCookie(token, left), ClearCookie(OTPCookie)}, nil
}

// refusedFresh records a failed fresh login and returns ErrCode.
func (s *SignIn) refusedFresh(ctx context.Context, v Viewer) error {
	s.logger.InfoContext(ctx, "fresh login failed", "user_id", v.UserID.String())
	return ErrCode
}

// PendingCode is the fresh-login or add-email code that this session asked for
// and that waits to be typed: its purpose and address, or two empty strings. It
// reads the cookie alone, so it says nothing about whether a code was sent.
func (s *SignIn) PendingCode(v Viewer, b Browser) (purpose, address string) {
	if b.OTP == "" {
		return "", ""
	}
	flow, ok := s.openFlow(b.OTP)
	if !ok || !boundTo(flow, v) {
		return "", ""
	}
	return flow.Purpose, flow.Address
}
