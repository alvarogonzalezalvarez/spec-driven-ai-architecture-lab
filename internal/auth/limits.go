package auth

import (
	"context"
	"fmt"
	"log/slog"
	"time"

	"github.com/jackc/pgx/v5/pgtype"

	sqlcgen "github.com/alvarogonzalezalvarez/spec-driven-ai-architecture-lab/internal/gen/sqlc"
)

// Send limits of sign-in codes (ADR-003, "Send limits"), over rolling windows.
const (
	quarterHour = 15 * time.Minute
	day         = 24 * time.Hour

	maxPerPairQuarter  = 3  // one address from one client
	maxPerPairDay      = 5  // one address from one client
	maxPerAddressDay   = 20 // one address
	maxPerClientHour   = 10 // one client
	maxPerClientDay    = 20 // one client
	maxPerInvitation   = 5  // in its lifetime
	maxSignInCodesADay = 100

	// Fresh-login codes have their own limits (spec 02, "Codes").
	maxFreshPerSession = 5
	maxFreshPerUser    = 20
	maxFreshCodesADay  = 50

	// So do add-email codes.
	maxAddEmailPerUser    = 5
	maxAddEmailPerAddress = 3
	maxAddEmailCodesADay  = 20

	sendSignIn   = "sign_in"
	sendFresh    = "fresh"
	sendAddEmail = "add_email"

	limitGlobal     = "global per day"
	limitInvitation = "per invitation"
)

type clientKey struct{}

// WithClient records who is asking, as the limits count clients: an IP
// address, or the /64 prefix of an IPv6 one.
func WithClient(ctx context.Context, client string) context.Context {
	return context.WithValue(ctx, clientKey{}, client)
}

// clientFrom returns what WithClient recorded. Without it, every caller counts
// as the same client.
func clientFrom(ctx context.Context) string {
	if client, ok := ctx.Value(clientKey{}).(string); ok {
		return client
	}
	return "unknown"
}

// reachedLimit returns the name of the sign-in limit that leaves no room for
// one more code, or "". It runs under the lock of LockCodeSends.
func reachedLimit(ctx context.Context, q *sqlcgen.Queries, address, client string, now time.Time) (string, error) {
	sent, err := q.CountSignInSends(ctx, sqlcgen.CountSignInSendsParams{
		Address: address, Client: client,
		SinceQuarter: timestamp(now.Add(-quarterHour)),
		SinceHour:    timestamp(now.Add(-time.Hour)),
		SinceDay:     timestamp(now.Add(-day)),
	})
	if err != nil {
		return "", fmt.Errorf("count sends: %w", err)
	}
	// The global one first: its event is the one the operator must not miss.
	for _, l := range []struct {
		name       string
		count, max int64
	}{
		{limitGlobal, sent.TotalDay, maxSignInCodesADay},
		{"per address and client, 15 min", sent.PairQuarter, maxPerPairQuarter},
		{"per address and client, day", sent.PairDay, maxPerPairDay},
		{"per address, day", sent.AddressDay, maxPerAddressDay},
		{"per client, hour", sent.ClientHour, maxPerClientHour},
		{"per client, day", sent.ClientDay, maxPerClientDay},
	} {
		if l.count >= l.max {
			return l.name, nil
		}
	}
	return "", nil
}

// reachedFreshLimit is reachedLimit for a fresh-login code of the viewer.
func reachedFreshLimit(ctx context.Context, q *sqlcgen.Queries, v Viewer, now time.Time) (string, error) {
	sent, err := q.CountFreshSends(ctx, sqlcgen.CountFreshSendsParams{
		UserID: v.UserID, SessionID: v.SessionID, SinceDay: timestamp(now.Add(-day)),
	})
	if err != nil {
		return "", fmt.Errorf("count sends: %w", err)
	}
	switch {
	case sent.TotalDay >= maxFreshCodesADay:
		return limitGlobal, nil
	case sent.UserDay >= maxFreshPerUser:
		return "per user, day", nil
	case sent.SessionDay >= maxFreshPerSession:
		return "per session, day", nil
	}
	return "", nil
}

// reachedAddEmailLimit is reachedLimit for an add-email code.
func reachedAddEmailLimit(
	ctx context.Context, q *sqlcgen.Queries, user pgtype.UUID, address string, now time.Time,
) (string, error) {
	sent, err := q.CountAddEmailSends(ctx, sqlcgen.CountAddEmailSendsParams{
		UserID: user, Address: address, SinceDay: timestamp(now.Add(-day)),
	})
	if err != nil {
		return "", fmt.Errorf("count sends: %w", err)
	}
	switch {
	case sent.TotalDay >= maxAddEmailCodesADay:
		return limitGlobal, nil
	case sent.UserDay >= maxAddEmailPerUser:
		return "per user, day", nil
	case sent.AddressDay >= maxAddEmailPerAddress:
		return "per address, day", nil
	}
	return "", nil
}

// logLimit is the security event of a code that was not sent. It names the
// budget, the limit and, if the address has one, the user; never the address or
// the client.
func (s *SignIn) logLimit(ctx context.Context, budget, limit string, userID pgtype.UUID) {
	level, message := slog.LevelWarn, "send limit reached"
	if limit == limitGlobal {
		level, message = slog.LevelError, "global send breaker open"
	}
	attrs := []any{"budget", budget, "limit", limit}
	if userID.Valid {
		attrs = append(attrs, "user_id", userID.String())
	}
	s.logger.Log(ctx, level, message, attrs...)
}
