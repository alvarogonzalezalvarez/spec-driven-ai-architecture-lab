package auth

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/url"
	"strings"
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

	// The next step that a pending proof waits for.
	stepJoin = "join" // accepting the invitation
	stepLink = "link" // confirming a link with an emailed code
)

// CodeSender sends a code in the background (mail.Sender).
type CodeSender interface {
	SendCode(mail.Code)
}

// SignIn is the sign-in pathways of spec 02: the emailed code and Google.
type SignIn struct {
	pool   *pgxpool.Pool
	sealer *Sealer
	key    []byte
	mailer CodeSender
	// google is nil when Google sign-in is off.
	google   *Google
	sessions *Sessions
	invites  *Invites
	logger   *slog.Logger
	now      func() time.Time
	// baseURL is PUBLIC_BASE_URL, without a trailing slash.
	baseURL string
}

// NewSignIn returns the pathways. key is CODE_HMAC_KEY; google is nil when
// Google sign-in is off; baseURL is PUBLIC_BASE_URL.
func NewSignIn(
	baseURL string, pool *pgxpool.Pool, sealer *Sealer, key []byte, mailer CodeSender, google *Google,
	sessions *Sessions, invites *Invites, logger *slog.Logger, now func() time.Time,
) *SignIn {
	return &SignIn{
		baseURL: baseURL, pool: pool, sealer: sealer, key: key, mailer: mailer, google: google,
		sessions: sessions, invites: invites, logger: logger, now: now,
	}
}

// Browser is what a request brings: the values of its sign-in cookies, empty
// when absent, and its User-Agent.
type Browser struct {
	Session, Invite, OTP, Pending, OIDC string
	UserAgent                           string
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
		Pending: value(PendingCookie), OIDC: value(OIDCCookie), UserAgent: r.UserAgent(),
	}
}

// proof is the content of __Host-pending: a verified proof that waits for the
// next step.
type proof struct {
	Step    string `json:"k"`
	Issuer  string `json:"i"`
	Subject string `json:"s"`
	Address string `json:"a"`
	Name    string `json:"n,omitempty"`
	// VerifiedAt is when a code was verified, in Unix seconds; zero for Google.
	VerifiedAt int64 `json:"t,omitempty"`
}

// verifiedAt is zero when no code was verified, so that the session is not
// fresh.
func (p proof) verifiedAt() time.Time {
	if p.VerifiedAt == 0 {
		return time.Time{}
	}
	return time.Unix(p.VerifiedAt, 0)
}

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
func (s *SignIn) invitation(ctx context.Context, q *sqlcgen.Queries, b Browser, token string) (row sqlcgen.PendingInvitationRow, ok bool, stale []*http.Cookie, err error) {
	if b.Invite == "" {
		return row, false, nil, nil
	}
	if token != "" {
		row, ok, err = s.invites.pending(ctx, q, token)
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
	GoogleEnabled     bool
	InvitationPending bool
	// FamilyName is only set with a session or a verified proof.
	FamilyName  string
	CodeAddress string
	PendingStep authv1.PendingStep
	// The links out of a webview; both empty for a real browser.
	EmbeddedWebview  bool
	OpenInBrowserURL string
	AndroidIntentURL string
	// SuggestedName is only set while the pending step is JOIN.
	SuggestedName string
}

// Options answers GetSignInOptions.
func (s *SignIn) Options(ctx context.Context, b Browser) (Options, []*http.Cookie, error) {
	out := Options{GoogleEnabled: s.google != nil}
	_, signedIn, err := s.session(ctx, b)
	if err != nil {
		return out, nil, err
	}
	pendingProof, proved := s.openProof(b.Pending)
	// Read once: the cookie can expire while the database answers, and the
	// link below needs the token that the lookup accepted.
	token := s.inviteToken(b)
	row, pending, cookies, err := s.invitation(ctx, sqlcgen.New(s.pool), b, token)
	if err != nil {
		return out, nil, err
	}
	out.InvitationPending = pending
	if pending && (signedIn || proved) {
		out.FamilyName = row.FamilyName
	}
	// From the cookie alone, so that it says nothing about whether a code was
	// sent.
	if flow, ok := s.openFlow(b.OTP); ok && signsIn(flow.Purpose) {
		out.CodeAddress = flow.Address
	}
	// A session takes precedence over a pending proof.
	switch {
	case !proved || signedIn:
	case pendingProof.Step == stepLink:
		out.PendingStep = authv1.PendingStep_PENDING_STEP_CONFIRM_LINK
	// Without an invitation that can still be accepted there is no next step.
	case pendingProof.Step == stepJoin && pending:
		out.PendingStep = authv1.PendingStep_PENDING_STEP_JOIN
		out.SuggestedName = pendingProof.Name
	}
	if embeddedWebview(b.UserAgent) {
		out.EmbeddedWebview = true
		// The token leaves its cookie only for this link (ADR-003).
		out.OpenInBrowserURL = s.baseURL + "/"
		if pending {
			out.OpenInBrowserURL += "invite/" + url.PathEscape(token)
		}
		if strings.Contains(b.UserAgent, "Android") {
			out.AndroidIntentURL = androidIntent(out.OpenInBrowserURL)
		}
	}
	return out, cookies, nil
}

// VerifyCode checks the code that this browser asked for and applies the
// outcome of the proof. The cookies it returns are what that outcome sets and
// clears.
func (s *SignIn) VerifyCode(ctx context.Context, b Browser, code string) (authv1.Outcome, []*http.Cookie, error) {
	var none authv1.Outcome
	flow, ok := s.openFlow(b.OTP)
	if ok && flow.Purpose == purposeLink {
		return s.confirmLink(ctx, b, flow, code)
	}
	if !ok || flow.Purpose != purposeSignIn {
		s.refusedCode(ctx)
		return none, nil, ErrCode
	}
	address, err := s.checkCode(ctx, flow, code)
	var result proofResult
	if err == nil {
		// One transaction: a failure after the code is consumed gives it back.
		err = pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
			q := sqlcgen.New(tx)
			if err := consumeCode(ctx, q, flow); err != nil {
				return err
			}
			result, err = s.emailProof(ctx, q, b, address, s.now())
			return err
		})
	}
	if errors.Is(err, ErrCode) {
		s.refusedCode(ctx)
		return none, nil, ErrCode
	}
	if err != nil {
		return none, nil, fmt.Errorf("verify code: %w", err)
	}
	s.sessions.logOpened(ctx, result.opened)
	attrs := []any{"pathway", providerEmail, "outcome", result.outcome.String()}
	if result.userID.Valid {
		attrs = append(attrs, "user_id", result.userID.String())
	}
	s.logger.InfoContext(ctx, "sign-in", attrs...)
	return result.outcome, append([]*http.Cookie{ClearCookie(OTPCookie)}, result.cookies...), nil
}

// refusedCode records a failed verification: with no user ID, since a code that
// was not verified proves nothing about who asked.
func (s *SignIn) refusedCode(ctx context.Context) {
	s.logger.InfoContext(ctx, "sign-in failed", "pathway", providerEmail)
}

// proofResult is what a proof led to.
type proofResult struct {
	outcome authv1.Outcome
	userID  pgtype.UUID
	cookies []*http.Cookie
	opened  openedSession
	address addressChange
}

// emailProof is the outcome table of spec 02 for a verified code: rows 1, 2, 5,
// 6 and 8, the first that matches.
func (s *SignIn) emailProof(
	ctx context.Context, q *sqlcgen.Queries, b Browser, address string, verifiedAt time.Time,
) (proofResult, error) {
	var none proofResult
	identity, err := q.IdentityUser(ctx, sqlcgen.IdentityUserParams{Issuer: emailIssuer, Subject: address})
	known := err == nil
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return none, fmt.Errorf("find identity: %w", err)
	}
	owner, err := q.AddressOwner(ctx, address)
	owned := err == nil
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return none, fmt.Errorf("find address owner: %w", err)
	}

	failed := func(userID pgtype.UUID) proofResult {
		return proofResult{outcome: authv1.Outcome_OUTCOME_FAILED, userID: userID}
	}
	switch {
	case known && identity.DisabledAt.Valid:
		return failed(identity.UserID), nil
	case owned && owner.DisabledAt.Valid:
		return failed(owner.UserID), nil
	case known:
		opened, err := s.sessions.open(ctx, q, NewSession{
			UserID: identity.UserID, Issuer: emailIssuer, Subject: address,
			FreshAt: verifiedAt, UserAgent: b.UserAgent, Previous: b.Session,
		})
		if errors.Is(err, ErrNoSession) {
			return failed(identity.UserID), nil
		}
		if err != nil {
			return none, err
		}
		return proofResult{
			outcome: authv1.Outcome_OUTCOME_SIGNED_IN, userID: identity.UserID, opened: opened,
			cookies: []*http.Cookie{NewSessionCookie(opened.token, AbsoluteLifetime), ClearCookie(PendingCookie)},
		}, nil
	case owned:
		return proofResult{outcome: authv1.Outcome_OUTCOME_USE_GOOGLE, userID: owner.UserID}, nil
	}

	_, pending, stale, err := s.invitation(ctx, q, b, s.inviteToken(b))
	if err != nil {
		return none, err
	}
	if !pending {
		return proofResult{outcome: authv1.Outcome_OUTCOME_NEEDS_INVITATION, cookies: stale}, nil
	}
	cookie := s.proofCookie(proof{
		Step: stepJoin, Issuer: emailIssuer, Subject: address, Address: address, VerifiedAt: verifiedAt.Unix(),
	})
	return proofResult{outcome: authv1.Outcome_OUTCOME_JOIN, cookies: []*http.Cookie{cookie}}, nil
}
