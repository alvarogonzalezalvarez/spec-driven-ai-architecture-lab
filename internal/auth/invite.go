package auth

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	sqlcgen "github.com/alvarogonzalezalvarez/spec-driven-ai-architecture-lab/internal/gen/sqlc"
)

// inviteCookieLifetime is how long a browser remembers the invitation it opened
// (spec 02, "Cookies").
const inviteCookieLifetime = 30 * time.Minute

// Invites reads invitations as giftlist_app.
type Invites struct {
	pool   *pgxpool.Pool
	sealer *Sealer
	logger *slog.Logger
	now    func() time.Time
}

// NewInvites returns the invitations of pool.
func NewInvites(pool *pgxpool.Pool, sealer *Sealer, logger *slog.Logger, now func() time.Time) *Invites {
	return &Invites{pool: pool, sealer: sealer, logger: logger, now: now}
}

// pending returns the invitation of token if it can still be accepted.
func (i *Invites) pending(ctx context.Context, q *sqlcgen.Queries, token string) (sqlcgen.PendingInvitationRow, bool, error) {
	row, err := q.PendingInvitation(ctx, sqlcgen.PendingInvitationParams{
		TokenHash: hashToken(token), Now: timestamp(i.now()),
	})
	if errors.Is(err, pgx.ErrNoRows) {
		return row, false, nil
	}
	if err != nil {
		return row, false, fmt.Errorf("look up invitation: %w", err)
	}
	return row, true, nil
}

// Cookie returns the __Host-invite cookie for token, or nil when the token is
// not that of a pending invitation. It changes nothing in the database. An
// error means the database could not answer; it is already logged, without the
// token.
func (i *Invites) Cookie(ctx context.Context, token string) (*http.Cookie, error) {
	ctx, cancel := context.WithTimeout(ctx, requestTimeout)
	defer cancel()
	_, ok, err := i.pending(ctx, sqlcgen.New(i.pool), token)
	if err != nil {
		logStoreError(ctx, i.logger, "invitation lookup", err)
		return nil, err
	}
	if !ok {
		return nil, nil
	}
	value := i.sealer.Seal(InviteCookie, []byte(token), inviteCookieLifetime)
	return hostCookie(InviteCookie, value, int(inviteCookieLifetime.Seconds())), nil
}
