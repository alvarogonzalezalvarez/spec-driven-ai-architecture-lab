package auth

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"

	authv1 "github.com/alvarogonzalezalvarez/spec-driven-ai-architecture-lab/internal/gen/proto/giftlist/auth/v1"
	sqlcgen "github.com/alvarogonzalezalvarez/spec-driven-ai-architecture-lab/internal/gen/sqlc"
	"github.com/alvarogonzalezalvarez/spec-driven-ai-architecture-lab/internal/mail"
)

const (
	providerEmail = "email"
	// emailIssuer is the issuer of email identities (ADR-003).
	emailIssuer = "urn:giftlist:email-otp"

	// pendingLifetime is how long a verified proof waits for the next step.
	pendingLifetime = 30 * time.Minute
)

// CodeSender sends a code in the background (mail.Sender).
type CodeSender interface {
	SendCode(mail.Code)
}

// SignIn is the sign-in pathways of spec 02: the emailed code for now.
type SignIn struct {
	pool     *pgxpool.Pool
	sealer   *Sealer
	key      []byte
	mailer   CodeSender
	sessions *Sessions
	invites  *Invites
	logger   *slog.Logger
	now      func() time.Time
}

// NewSignIn returns the pathways. key is CODE_HMAC_KEY.
func NewSignIn(
	pool *pgxpool.Pool, sealer *Sealer, key []byte, mailer CodeSender,
	sessions *Sessions, invites *Invites, logger *slog.Logger, now func() time.Time,
) *SignIn {
	return &SignIn{
		pool: pool, sealer: sealer, key: key, mailer: mailer,
		sessions: sessions, invites: invites, logger: logger, now: now,
	}
}

// Browser is what a request brings: the values of its sign-in cookies, empty
// when absent, and its User-Agent.
type Browser struct {
	Session, Invite, OTP, Pending string
	UserAgent                     string
}

func browserOf(h http.Header) Browser {
	r := &http.Request{Header: h}
	value := func(name string) string {
		c, err := r.Cookie(name)
		if err != nil {
			return ""
		}
		return c.Value
	}
	return Browser{
		Session: value(SessionCookie), Invite: value(InviteCookie), OTP: value(OTPCookie),
		Pending: value(PendingCookie), UserAgent: r.UserAgent(),
	}
}

// proof is the content of __Host-pending: a verified proof that waits for the
// next step.
type proof struct {
	Issuer  string `json:"i"`
	Subject string `json:"s"`
	Address string `json:"a"`
	Name    string `json:"n,omitempty"`
	// VerifiedAt is when the code was verified, in Unix seconds.
	VerifiedAt int64 `json:"t"`
}

func (p proof) verifiedAt() time.Time { return time.Unix(p.VerifiedAt, 0) }

func (s *SignIn) openProof(value string) (proof, bool) {
	var p proof
	data, err := s.sealer.Open(PendingCookie, value)
	if err != nil || json.Unmarshal(data, &p) != nil {
		return proof{}, false
	}
	return p, true
}

func (s *SignIn) proofCookie(p proof) *http.Cookie {
	data, _ := json.Marshal(p)
	return hostCookie(PendingCookie, s.sealer.Seal(PendingCookie, data, pendingLifetime), int(pendingLifetime.Seconds()))
}

// inviteToken returns the token in __Host-invite, empty if there is none that
// opens. It does not say whether the invitation is still pending.
func (s *SignIn) inviteToken(b Browser) string {
	data, err := s.sealer.Open(InviteCookie, b.Invite)
	if err != nil {
		return ""
	}
	return string(data)
}

// invitation returns the pending invitation of this browser. stale lists the
// cookie to clear when the browser holds one that is of no use.
func (s *SignIn) invitation(ctx context.Context, b Browser) (row sqlcgen.PendingInvitationRow, ok bool, stale []*http.Cookie, err error) {
	if b.Invite == "" {
		return row, false, nil, nil
	}
	if token := s.inviteToken(b); token != "" {
		row, ok, err = s.invites.pending(ctx, token)
		if err != nil || ok {
			return row, ok, nil, err
		}
	}
	return row, false, []*http.Cookie{ClearCookie(InviteCookie)}, nil
}

// session returns the viewer of the browser's session, if it has a valid one.
func (s *SignIn) session(ctx context.Context, b Browser) (Viewer, bool, error) {
	if b.Session == "" {
		return Viewer{}, false, nil
	}
	v, err := s.sessions.Authenticate(ctx, b.Session)
	if errors.Is(err, ErrNoSession) {
		return Viewer{}, false, nil
	}
	if err != nil {
		return Viewer{}, false, err
	}
	return v, true, nil
}

// Options is what the sign-in page can offer a browser.
type Options struct {
	InvitationPending bool
	// FamilyName is only set with a session or a verified proof.
	FamilyName  string
	CodeAddress string
	PendingStep authv1.PendingStep
}

// Options answers GetSignInOptions.
func (s *SignIn) Options(ctx context.Context, b Browser) (Options, []*http.Cookie, error) {
	var out Options
	_, signedIn, err := s.session(ctx, b)
	if err != nil {
		return out, nil, err
	}
	_, proved := s.openProof(b.Pending)
	row, pending, cookies, err := s.invitation(ctx, b)
	if err != nil {
		return out, nil, err
	}
	out.InvitationPending = pending
	if pending && (signedIn || proved) {
		out.FamilyName = row.FamilyName
	}
	// From the cookie alone, so that it says nothing about whether a code was
	// sent.
	if flow, ok := s.openFlow(b.OTP); ok {
		out.CodeAddress = flow.Address
	}
	// A session takes precedence over a pending proof.
	// Without an invitation that can still be accepted there is no next step.
	if proved && pending && !signedIn {
		out.PendingStep = authv1.PendingStep_PENDING_STEP_JOIN
	}
	return out, cookies, nil
}

// VerifyCode checks the code that this browser asked for and applies the
// outcome of the proof. The cookies it returns are what that outcome sets and
// clears.
func (s *SignIn) VerifyCode(ctx context.Context, b Browser, code string) (authv1.Outcome, []*http.Cookie, error) {
	var none authv1.Outcome
	flow, ok := s.openFlow(b.OTP)
	if !ok || flow.Purpose != purposeSignIn {
		s.refusedCode(ctx)
		return none, nil, ErrCode
	}
	address, err := s.consumeCode(ctx, flow, code)
	if errors.Is(err, ErrCode) {
		s.refusedCode(ctx)
	}
	if err != nil {
		return none, nil, err
	}
	verifiedAt := s.now()
	outcome, userID, cookies, err := s.emailProof(ctx, b, address, verifiedAt)
	if err != nil {
		return none, nil, err
	}
	attrs := []any{"pathway", providerEmail, "outcome", outcome.String()}
	if userID.Valid {
		attrs = append(attrs, "user_id", userID.String())
	}
	s.logger.InfoContext(ctx, "sign-in", attrs...)
	return outcome, append([]*http.Cookie{ClearCookie(OTPCookie)}, cookies...), nil
}

// refusedCode records a failed verification: with no user ID, since a code that
// was not verified proves nothing about who asked.
func (s *SignIn) refusedCode(ctx context.Context) {
	s.logger.InfoContext(ctx, "sign-in failed", "pathway", providerEmail)
}

// emailProof is the outcome table of spec 02 for a verified code: rows 1, 2, 5,
// 6 and 8, the first that matches.
func (s *SignIn) emailProof(
	ctx context.Context, b Browser, address string, verifiedAt time.Time,
) (authv1.Outcome, pgtype.UUID, []*http.Cookie, error) {
	var none pgtype.UUID
	q := sqlcgen.New(s.pool)
	identity, err := q.IdentityUser(ctx, sqlcgen.IdentityUserParams{Issuer: emailIssuer, Subject: address})
	known := err == nil
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return 0, none, nil, fmt.Errorf("find identity: %w", err)
	}
	owner, err := q.AddressOwner(ctx, address)
	owned := err == nil
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return 0, none, nil, fmt.Errorf("find address owner: %w", err)
	}

	switch {
	case known && identity.DisabledAt.Valid:
		return authv1.Outcome_OUTCOME_FAILED, identity.UserID, nil, nil
	case owned && owner.DisabledAt.Valid:
		return authv1.Outcome_OUTCOME_FAILED, owner.UserID, nil, nil
	case known:
		token, left, err := s.sessions.Create(ctx, NewSession{
			UserID: identity.UserID, FreshAt: verifiedAt, UserAgent: b.UserAgent, Previous: b.Session,
		})
		if errors.Is(err, ErrNoSession) {
			return authv1.Outcome_OUTCOME_FAILED, identity.UserID, nil, nil
		}
		if err != nil {
			return 0, none, nil, err
		}
		return authv1.Outcome_OUTCOME_SIGNED_IN, identity.UserID,
			[]*http.Cookie{NewSessionCookie(token, left), ClearCookie(PendingCookie)}, nil
	case owned:
		return authv1.Outcome_OUTCOME_USE_GOOGLE, owner.UserID, nil, nil
	}

	_, pending, stale, err := s.invitation(ctx, b)
	if err != nil {
		return 0, none, nil, err
	}
	if !pending {
		return authv1.Outcome_OUTCOME_NEEDS_INVITATION, none, stale, nil
	}
	cookie := s.proofCookie(proof{
		Issuer: emailIssuer, Subject: address, Address: address, VerifiedAt: verifiedAt.Unix(),
	})
	return authv1.Outcome_OUTCOME_JOIN, none, []*http.Cookie{cookie}, nil
}
