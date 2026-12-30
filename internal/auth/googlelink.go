package auth

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"net/http"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgtype"

	sqlcgen "github.com/alvarogonzalezalvarez/spec-driven-ai-architecture-lab/internal/gen/sqlc"
)

// Linking Google to the account of a signed-in user (spec 02, "How an outcome
// reaches the SPA" and "One address, one user").

const (
	// Where the SPA shows how a link ended.
	linkedLocation      = "/account?outcome=linked"
	linkRefusedLocation = "/account?outcome=link_refused"
)

// linkRefused means a link that changes nothing. It holds a fixed cause.
type linkRefused string

func (r linkRefused) Error() string { return "link refused: " + string(r) }

// StartGoogleLink begins a Google flow that links the account to the viewer's
// user: the URL to go to and the cookie to set.
func (s *SignIn) StartGoogleLink(ctx context.Context, v Viewer) (string, *http.Cookie, error) {
	if s.google == nil {
		return "", nil, ErrGoogleOff
	}
	return s.google.StartLink(ctx, v.SessionID.Bytes[:])
}

// linkCallback ends a link flow, which failed already if flowErr is set. It
// returns where to send the browser and the new session cookie, if linked.
func (s *SignIn) linkCallback(
	ctx context.Context, b Browser, session []byte, login GoogleLogin, flowErr error,
) (string, []*http.Cookie) {
	var user pgtype.UUID
	var cookie *http.Cookie
	err := flowErr
	if err == nil {
		user, cookie, err = s.linkGoogle(ctx, b, session, login)
	} else if v, authErr := s.sessions.Authenticate(ctx, b.Session); authErr == nil &&
		bytes.Equal(session, v.SessionID.Bytes[:]) {
		user = v.UserID // only to name who it was
	}
	attrs := []any{"pathway", providerGoogle}
	if user.Valid {
		attrs = append(attrs, "user_id", user.String())
	}
	var refusal linkRefused
	switch {
	case err == nil:
		s.logIdentityChange(ctx, user, providerGoogle+" linked")
		return linkedLocation, []*http.Cookie{cookie}
	// Without what the transaction added to it.
	case errors.As(err, &refusal):
		s.logger.InfoContext(ctx, "link refused", append(attrs, "cause", refusal.Error())...)
	// The text of both is one of a few fixed causes.
	case errors.Is(err, ErrGoogleFlow), errors.Is(err, ErrGoogleUnavailable):
		s.logger.InfoContext(ctx, "link refused", append(attrs, "cause", err.Error())...)
	default:
		logStoreError(ctx, s.logger, "google link", err)
	}
	return linkRefusedLocation, nil
}

// linkGoogle links the Google account of login, if the browser still holds the
// session that started the flow, by its row ID, and it is still fresh.
func (s *SignIn) linkGoogle(
	ctx context.Context, b Browser, session []byte, login GoogleLogin,
) (pgtype.UUID, *http.Cookie, error) {
	var none pgtype.UUID
	v, err := s.sessions.Authenticate(ctx, b.Session)
	if errors.Is(err, ErrNoSession) {
		return none, nil, linkRefused("no session")
	}
	if err != nil {
		return none, nil, err
	}
	if !bytes.Equal(session, v.SessionID.Bytes[:]) {
		return v.UserID, nil, linkRefused("another session")
	}
	if _, fresh := v.FreshUntil(s.now()); !fresh {
		return v.UserID, nil, linkRefused("session not fresh")
	}
	link := func() (string, time.Duration, error) {
		return s.sessions.change(ctx, v, time.Time{}, func(q *sqlcgen.Queries) error {
			return addGoogleIdentity(ctx, q, v.UserID, login)
		})
	}
	token, left, err := link()
	// Someone else took the address or the account meanwhile: a second try
	// finds its owner.
	if pgErr := (*pgconn.PgError)(nil); errors.As(err, &pgErr) && pgErr.Code == uniqueViolation {
		token, left, err = link()
	}
	if errors.Is(err, ErrNoSession) {
		return v.UserID, nil, linkRefused("session ended")
	}
	if err != nil {
		return v.UserID, nil, err
	}
	return v.UserID, NewSessionCookie(token, left), nil
}

// addGoogleIdentity links the account of login to user, unless the user has one
// already, or the account or its verified address is someone else's. It runs
// under the user's lock.
func addGoogleIdentity(ctx context.Context, q *sqlcgen.Queries, user pgtype.UUID, login GoogleLogin) error {
	_, err := q.IdentityUser(ctx, sqlcgen.IdentityUserParams{Issuer: googleIssuer, Subject: login.Subject})
	if err == nil {
		return linkRefused("the Google account is linked")
	}
	if !errors.Is(err, pgx.ErrNoRows) {
		return fmt.Errorf("find identity: %w", err)
	}
	hasGoogle, _, err := providersOf(ctx, q, user)
	if err != nil {
		return err
	}
	if hasGoogle {
		return linkRefused("the user has a Google identity")
	}
	if login.Address != "" {
		owner, err := q.AddressOwner(ctx, login.Address)
		switch {
		case errors.Is(err, pgx.ErrNoRows):
			if err := q.InsertVerifiedAddress(ctx, sqlcgen.InsertVerifiedAddressParams{
				Address: login.Address, UserID: user,
			}); err != nil {
				return fmt.Errorf("store address: %w", err)
			}
		case err != nil:
			return fmt.Errorf("find address owner: %w", err)
		case owner.UserID != user:
			return linkRefused("the address belongs to another user")
		}
	}
	if err := q.InsertIdentity(ctx, sqlcgen.InsertIdentityParams{
		UserID: user, Provider: providerGoogle, Issuer: googleIssuer, Subject: login.Subject,
		VerifiedEmail: pgtype.Text{String: login.Address, Valid: login.Address != ""},
	}); err != nil {
		return fmt.Errorf("store identity: %w", err)
	}
	return nil
}
