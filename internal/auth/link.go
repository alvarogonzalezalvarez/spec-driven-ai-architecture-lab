package auth

import (
	"context"
	"errors"
	"fmt"
	"net/http"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgtype"

	authv1 "github.com/alvarogonzalezalvarez/spec-driven-ai-architecture-lab/internal/gen/proto/giftlist/auth/v1"
	sqlcgen "github.com/alvarogonzalezalvarez/spec-driven-ai-architecture-lab/internal/gen/sqlc"
)

// Linking at sign-in (spec 02, row 4): Google proved an address that belongs to
// a user without a Google identity, who confirms with a code sent to it.

// linkProof is the pending proof that waits for that code. A session takes
// precedence over it.
func (s *SignIn) linkProof(ctx context.Context, b Browser) (proof, bool, error) {
	p, ok := s.openProof(b.Pending)
	if !ok || p.Step != stepLink {
		return proof{}, false, nil
	}
	_, signedIn, err := s.session(ctx, b)
	if err != nil || signedIn {
		return proof{}, false, err
	}
	return p, true, nil
}

// confirmLink verifies the code of a link flow: it adds the Google identity of
// the pending proof to the owner of the address and signs them in. The proof,
// the flow and the code must be of the same address.
func (s *SignIn) confirmLink(
	ctx context.Context, b Browser, flow codeFlow, code string,
) (authv1.Outcome, []*http.Cookie, error) {
	var none authv1.Outcome
	pending, linking, err := s.linkProof(ctx, b)
	if err != nil {
		return none, nil, err
	}
	if !linking || pending.Address != flow.Address {
		s.refusedCode(ctx)
		return none, nil, ErrCode
	}
	address, err := s.checkCode(ctx, flow, code)
	var userID pgtype.UUID
	var opened openedSession
	var refused *refusal
	link := func(tx pgx.Tx) error {
		if err := consumeCode(ctx, sqlcgen.New(tx), flow); err != nil {
			return err
		}
		refused = nil
		// In a savepoint: a refusal undoes what linking wrote, and still ends
		// the code.
		err := pgx.BeginFunc(ctx, tx, func(nested pgx.Tx) error {
			userID, opened, err = s.link(ctx, sqlcgen.New(nested), b, pending, address)
			return err
		})
		var r refusal
		if errors.As(err, &r) {
			refused = &r
			return nil
		}
		return err
	}
	if err == nil {
		err = pgx.BeginFunc(ctx, s.pool, link)
		// A concurrent write took the identity: a second try finds it.
		if pgErr := (*pgconn.PgError)(nil); errors.As(err, &pgErr) && pgErr.Code == uniqueViolation {
			err = pgx.BeginFunc(ctx, s.pool, link)
		}
	}
	done := []*http.Cookie{ClearCookie(OTPCookie), ClearCookie(PendingCookie)}
	outcome := authv1.Outcome_OUTCOME_SIGNED_IN
	switch {
	case errors.Is(err, ErrCode):
		s.refusedCode(ctx)
		return none, nil, ErrCode
	case err != nil:
		return none, nil, fmt.Errorf("confirm link: %w", err)
	case refused != nil:
		outcome, userID = refused.outcome, refused.userID
	default:
		s.sessions.logOpened(ctx, opened)
		s.logger.InfoContext(ctx, "identity changed", "user_id", userID.String(), "change", "google linked")
		done = append(done, NewSessionCookie(opened.token, AbsoluteLifetime))
	}
	attrs := []any{"pathway", providerEmail, "outcome", outcome.String()}
	if userID.Valid {
		attrs = append(attrs, "user_id", userID.String())
	}
	s.logger.InfoContext(ctx, "sign-in", attrs...)
	return outcome, done, nil
}

// link looks again at what the proof found, since it may have changed, and
// writes the identity. A refusal is rolled back by the caller.
func (s *SignIn) link(
	ctx context.Context, q *sqlcgen.Queries, b Browser, p proof, address string,
) (pgtype.UUID, openedSession, error) {
	var none pgtype.UUID
	var noSession openedSession
	failed := func(userID pgtype.UUID) (pgtype.UUID, openedSession, error) {
		return none, noSession, refusal{authv1.Outcome_OUTCOME_FAILED, userID}
	}
	owner, err := q.AddressOwner(ctx, address)
	if errors.Is(err, pgx.ErrNoRows) {
		return failed(none)
	}
	if err != nil {
		return none, noSession, fmt.Errorf("find address owner: %w", err)
	}
	if owner.DisabledAt.Valid {
		return failed(owner.UserID)
	}
	// The session first: it takes the user's lock, under which their identities
	// are read and written.
	opened, err := s.sessions.open(ctx, q, NewSession{
		UserID: owner.UserID, FreshAt: s.now(), UserAgent: b.UserAgent, Previous: b.Session,
	})
	if errors.Is(err, ErrNoSession) {
		return failed(owner.UserID)
	}
	if err != nil {
		return none, noSession, err
	}
	// Again, now under the lock.
	current, err := q.AddressOwner(ctx, address)
	if errors.Is(err, pgx.ErrNoRows) || err == nil && current.UserID != owner.UserID {
		return failed(owner.UserID)
	}
	if err != nil {
		return none, noSession, fmt.Errorf("find address owner: %w", err)
	}
	hasGoogle, _, err := providersOf(ctx, q, owner.UserID)
	if err != nil {
		return none, noSession, err
	}
	if hasGoogle {
		return failed(owner.UserID)
	}
	_, err = q.IdentityUser(ctx, sqlcgen.IdentityUserParams{Issuer: p.Issuer, Subject: p.Subject})
	if err == nil {
		return failed(owner.UserID)
	}
	if !errors.Is(err, pgx.ErrNoRows) {
		return none, noSession, fmt.Errorf("find identity: %w", err)
	}
	if err := q.InsertIdentity(ctx, sqlcgen.InsertIdentityParams{
		UserID: owner.UserID, Provider: providerGoogle, Issuer: p.Issuer, Subject: p.Subject,
		VerifiedEmail: pgtype.Text{String: address, Valid: true},
	}); err != nil {
		return none, noSession, fmt.Errorf("store identity: %w", err)
	}
	return owner.UserID, opened, nil
}

// providersOf reports which identities a user has.
func providersOf(ctx context.Context, q *sqlcgen.Queries, user pgtype.UUID) (google, email bool, err error) {
	identities, err := q.ListIdentities(ctx, user)
	if err != nil {
		return false, false, fmt.Errorf("list identities: %w", err)
	}
	for _, i := range identities {
		google = google || i.Provider == providerGoogle
		email = email || i.Provider == providerEmail
	}
	return google, email, nil
}
