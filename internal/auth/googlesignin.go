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
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgtype"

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
	flow := s.google.openFlow(b.OIDC)
	login, err := s.google.finish(ctx, flow, query)
	if flow.Purpose == flowLink {
		location, result := s.linkCallback(ctx, b, flow.Session, login, err)
		return location, forgetProof(result...)
	}
	if err != nil {
		// The text is one of a few fixed causes (google.go).
		s.logger.InfoContext(ctx, "sign-in failed", "pathway", providerGoogle, "cause", err.Error())
		return outcomeLocation(authv1.Outcome_OUTCOME_FAILED), forgetProof()
	}
	var result proofResult
	apply := func(tx pgx.Tx) error {
		result, err = s.googleProof(ctx, sqlcgen.New(tx), b, login)
		return err
	}
	err = pgx.BeginFunc(ctx, s.pool, apply)
	// Someone else took the address meanwhile: a second try finds its owner.
	if pgErr := (*pgconn.PgError)(nil); errors.As(err, &pgErr) && pgErr.Code == uniqueViolation {
		err = pgx.BeginFunc(ctx, s.pool, apply)
	}
	if err != nil {
		logStoreError(ctx, s.logger, "google sign-in", err)
		return outcomeLocation(authv1.Outcome_OUTCOME_FAILED), forgetProof()
	}
	s.sessions.logOpened(ctx, result.opened)
	s.logAddressChange(ctx, result.userID, result.address)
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

// addressChange is what a sign-in did to the address of a Google identity.
type addressChange struct {
	// what is empty when nothing changed.
	what string
	// owner is the other user who holds the address that Google now gives.
	owner pgtype.UUID
}

// followAddress keeps the address of a known Google identity up to date
// (spec 02, "One address, one user"). address is verified, or empty, which
// changes nothing. It runs after the session is opened, so under the user's
// lock: two sign-ins of one user do not interleave.
func followAddress(
	ctx context.Context, q *sqlcgen.Queries, user pgtype.UUID, subject, address string,
) (addressChange, error) {
	var none, change addressChange
	if address == "" {
		return none, nil
	}
	current, err := q.IdentityAddress(ctx, sqlcgen.IdentityAddressParams{Issuer: googleIssuer, Subject: subject})
	if err != nil {
		return none, fmt.Errorf("read identity address: %w", err)
	}
	if current.String == address {
		return none, nil
	}
	next := pgtype.Text{String: address, Valid: true}
	owner, err := q.AddressOwner(ctx, address)
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		if err := q.InsertVerifiedAddress(ctx, sqlcgen.InsertVerifiedAddressParams{
			Address: address, UserID: user,
		}); err != nil {
			return none, fmt.Errorf("insert address: %w", err)
		}
		change.what = "address replaced"
	case err != nil:
		return none, fmt.Errorf("find address owner: %w", err)
	case owner.UserID != user:
		// Never stored: the identity keeps no address at all.
		next, change.owner = pgtype.Text{}, owner.UserID
		if current.Valid {
			change.what = "address released"
		}
	default:
		change.what = "address replaced"
	}
	if err := q.SetIdentityAddress(ctx, sqlcgen.SetIdentityAddressParams{
		VerifiedEmail: next, Issuer: googleIssuer, Subject: subject,
	}); err != nil {
		return none, fmt.Errorf("update identity address: %w", err)
	}
	if current.Valid {
		if err := q.DeleteUnusedAddress(ctx, current.String); err != nil {
			return none, fmt.Errorf("delete the old address: %w", err)
		}
	}
	return change, nil
}

// logAddressChange names users only, never an address.
func (s *SignIn) logAddressChange(ctx context.Context, user pgtype.UUID, change addressChange) {
	if change.what != "" {
		s.logger.InfoContext(ctx, "identity changed", "user_id", user.String(), "change", change.what)
	}
	if change.owner.Valid {
		s.logger.WarnContext(ctx, "the Google address of a user belongs to another user",
			"user_id", user.String(), "owner_user_id", change.owner.String())
	}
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
			UserID: identity.UserID, Issuer: googleIssuer, Subject: login.Subject,
			UserAgent: b.UserAgent, Previous: b.Session,
		})
		if errors.Is(err, ErrNoSession) {
			return proofResult{outcome: authv1.Outcome_OUTCOME_FAILED, userID: identity.UserID}, nil
		}
		if err != nil {
			return none, err
		}
		change, err := followAddress(ctx, q, identity.UserID, login.Subject, login.Address)
		if err != nil {
			return none, err
		}
		return proofResult{
			outcome: authv1.Outcome_OUTCOME_SIGNED_IN, userID: identity.UserID, opened: opened, address: change,
			cookies: []*http.Cookie{NewSessionCookie(opened.token, AbsoluteLifetime)},
		}, nil
	case owned && owner.DisabledAt.Valid:
		return proofResult{outcome: authv1.Outcome_OUTCOME_FAILED, userID: owner.UserID}, nil
	case owned:
		return s.ownedByAnother(ctx, q, owner.UserID, login)
	}

	_, pending, stale, err := s.invitation(ctx, q, b, s.inviteToken(b))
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
		Step: stepJoin, Issuer: googleIssuer, Subject: login.Subject, Address: login.Address, Name: login.Name,
	})
	return proofResult{outcome: authv1.Outcome_OUTCOME_JOIN, cookies: []*http.Cookie{cookie}}, nil
}

// ownedByAnother is rows 3 and 4: an unknown Google account whose verified
// address belongs to a user.
func (s *SignIn) ownedByAnother(
	ctx context.Context, q *sqlcgen.Queries, owner pgtype.UUID, login GoogleLogin,
) (proofResult, error) {
	hasGoogle, hasEmail, err := providersOf(ctx, q, owner)
	if err != nil {
		return proofResult{}, err
	}
	switch {
	case hasGoogle && hasEmail:
		return proofResult{outcome: authv1.Outcome_OUTCOME_ASK_OPERATOR_OR_CODE, userID: owner}, nil
	case hasGoogle:
		return proofResult{outcome: authv1.Outcome_OUTCOME_ASK_OPERATOR, userID: owner}, nil
	}
	cookie := s.proofCookie(proof{Step: stepLink, Issuer: googleIssuer, Subject: login.Subject, Address: login.Address})
	return proofResult{
		outcome: authv1.Outcome_OUTCOME_CONFIRM_LINK, userID: owner, cookies: []*http.Cookie{cookie},
	}, nil
}
