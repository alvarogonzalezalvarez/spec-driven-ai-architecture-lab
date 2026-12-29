package auth

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	authv1 "github.com/alvarogonzalezalvarez/spec-driven-ai-architecture-lab/internal/gen/proto/giftlist/auth/v1"
	sqlcgen "github.com/alvarogonzalezalvarez/spec-driven-ai-architecture-lab/internal/gen/sqlc"
)

// The Google pathway of spec 02: it turns a flow that Google completed into
// one of the outcomes of the table.

const (
	providerGoogle = "google"
	// googleIssuer is the issuer that every Google identity is stored with,
	// whatever the token says and wherever the provider was discovered
	// (ADR-003).
	googleIssuer = "https://accounts.google.com"

	// GoogleCallbackPath is where the provider sends the browser back.
	GoogleCallbackPath = "/auth/google/callback"
	// signInPath is the SPA page that shows an outcome.
	signInPath = "/sign-in"

	// callbackTimeout bounds the callback, which is not an RPC and so has no
	// interceptor deadline: the code exchange, the keys and the database.
	callbackTimeout = 8 * time.Second
)

// ErrGoogleOff means this server has no Google client.
var ErrGoogleOff = errors.New("google sign-in is not configured")

// StartGoogle begins a Google flow: the URL to go to and the cookie to set.
func (s *SignIn) StartGoogle(ctx context.Context, returnTo string) (string, *http.Cookie, error) {
	if s.google == nil {
		return "", nil, ErrGoogleOff
	}
	return s.google.Start(ctx, returnTo)
}

// GoogleCallback finishes a Google flow (spec 02, "How an outcome reaches the
// SPA"). It returns where to send the browser and the cookies to set: the flow
// cookie is deleted in every case (AC-28). The location holds nothing personal.
func (s *SignIn) GoogleCallback(ctx context.Context, h http.Header, query url.Values) (string, []*http.Cookie) {
	ctx, cancel := context.WithTimeout(ctx, callbackTimeout)
	defer cancel()
	b := browserOf(h)
	cookies := []*http.Cookie{ClearCookie(OIDCCookie)}
	// A flow of this browser replaces the proof it was holding, or removes it:
	// an old one must not outlive what the person did next.
	// A result that brings its own proof needs no removal: one response must not
	// set a cookie twice.
	forgetProof := func(result ...*http.Cookie) []*http.Cookie {
		cookies := append(cookies, result...)
		replaced := slices.ContainsFunc(result, func(c *http.Cookie) bool { return c.Name == PendingCookie })
		if b.OIDC == "" || replaced {
			return cookies
		}
		return append(cookies, ClearCookie(PendingCookie))
	}

	if s.google == nil {
		return outcomeLocation(authv1.Outcome_OUTCOME_FAILED), forgetProof()
	}
	login, err := s.google.Finish(ctx, b.OIDC, query)
	if err != nil {
		// The text is one of a few fixed causes (google.go).
		s.logger.InfoContext(ctx, "sign-in failed", "pathway", providerGoogle, "cause", err.Error())
		return outcomeLocation(authv1.Outcome_OUTCOME_FAILED), forgetProof()
	}
	var result proofResult
	err = pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		result, err = s.googleProof(ctx, sqlcgen.New(tx), b, login)
		return err
	})
	if err != nil {
		logStoreError(ctx, s.logger, "google sign-in", err)
		return outcomeLocation(authv1.Outcome_OUTCOME_FAILED), forgetProof()
	}
	s.sessions.logOpened(ctx, result.opened)
	attrs := []any{"pathway", providerGoogle, "outcome", result.outcome.String()}
	if result.userID.Valid {
		attrs = append(attrs, "user_id", result.userID.String())
	}
	s.logger.InfoContext(ctx, "sign-in", attrs...)

	cookies = forgetProof(result.cookies...)
	if result.outcome == authv1.Outcome_OUTCOME_SIGNED_IN {
		return login.ReturnTo, cookies
	}
	return outcomeLocation(result.outcome), cookies
}

// outcomeLocation is the sign-in page for an outcome, named by its value in
// lower case.
func outcomeLocation(o authv1.Outcome) string {
	return signInPath + "?outcome=" + strings.ToLower(strings.TrimPrefix(o.String(), "OUTCOME_"))
}

// googleProof is the outcome table of spec 02 for a Google flow; the first row
// that matches wins. Only a verified address counts as proved.
func (s *SignIn) googleProof(
	ctx context.Context, q *sqlcgen.Queries, b Browser, login GoogleLogin,
) (proofResult, error) {
	var none proofResult
	identity, err := q.IdentityUser(ctx, sqlcgen.IdentityUserParams{Issuer: googleIssuer, Subject: login.Subject})
	known := err == nil
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return none, fmt.Errorf("find identity: %w", err)
	}
	var owner sqlcgen.AddressOwnerRow
	owned := false
	if login.Address != "" {
		owner, err = q.AddressOwner(ctx, login.Address)
		owned = err == nil
		if err != nil && !errors.Is(err, pgx.ErrNoRows) {
			return none, fmt.Errorf("find address owner: %w", err)
		}
	}

	switch {
	// For a known identity only its own user counts: the sign-in of a user
	// whose Google address became someone else's still succeeds (AC-38).
	case known && identity.DisabledAt.Valid:
		return proofResult{outcome: authv1.Outcome_OUTCOME_FAILED, userID: identity.UserID}, nil
	case known:
		// Not fresh: only an emailed code makes a session fresh.
		opened, err := s.sessions.open(ctx, q, NewSession{
			UserID: identity.UserID, UserAgent: b.UserAgent, Previous: b.Session,
		})
		if errors.Is(err, ErrNoSession) {
			return proofResult{outcome: authv1.Outcome_OUTCOME_FAILED, userID: identity.UserID}, nil
		}
		if err != nil {
			return none, err
		}
		return proofResult{
			outcome: authv1.Outcome_OUTCOME_SIGNED_IN, userID: identity.UserID, opened: opened,
			cookies: []*http.Cookie{NewSessionCookie(opened.token, AbsoluteLifetime)},
		}, nil
	case owned:
		// Rows 1, 3 and 4. Until linking exists, every one fails closed.
		return proofResult{outcome: authv1.Outcome_OUTCOME_FAILED, userID: owner.UserID}, nil
	}

	_, pending, stale, err := s.invitation(ctx, q, b)
	if err != nil {
		return none, err
	}
	if !pending {
		return proofResult{outcome: authv1.Outcome_OUTCOME_NEEDS_INVITATION, cookies: stale}, nil
	}
	if login.Address == "" {
		return proofResult{outcome: authv1.Outcome_OUTCOME_EMAIL_UNVERIFIED}, nil
	}
	cookie := s.proofCookie(proof{
		Issuer: googleIssuer, Subject: login.Subject, Address: login.Address, Name: login.Name,
	})
	return proofResult{outcome: authv1.Outcome_OUTCOME_JOIN, cookies: []*http.Cookie{cookie}}, nil
}
