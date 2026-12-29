package auth

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"math/big"
	"net/http"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	sqlcgen "github.com/alvarogonzalezalvarez/spec-driven-ai-architecture-lab/internal/gen/sqlc"
	"github.com/alvarogonzalezalvarez/spec-driven-ai-architecture-lab/internal/mail"
)

// Codes (spec 02, "Codes").
const (
	// CodeValidity is how long an emailed code can be used.
	CodeValidity = 10 * time.Minute

	maxCodeAttempts = 5
	codeSpace       = 100_000_000 // 8 digits

	purposeSignIn = "sign_in"
	purposeLink   = "link"
	// The codes of a session, bound to it.
	purposeFresh    = "fresh"
	purposeAddEmail = "add_email"
	flowIDBytes     = 16
)

// ErrCode is every way a verification can fail: it never says which.
var ErrCode = errors.New("invalid or expired code")

// codeFlow is the content of __Host-otp: it binds a code to the browser that
// asked for it.
type codeFlow struct {
	// ID is 16 bytes. A slice, so that its encoding, and with it the cookie,
	// does not vary in length.
	ID      []byte `json:"f"`
	Purpose string `json:"p"`
	Address string `json:"a"`
	// Session is the row ID of the session the code is bound to, which a new
	// cookie ID keeps; empty for a code that signs in.
	Session []byte `json:"s,omitempty"`
}

func (s *SignIn) openFlow(value string) (codeFlow, bool) {
	var flow codeFlow
	data, err := s.sealer.Open(OTPCookie, value)
	if err != nil || json.Unmarshal(data, &flow) != nil || len(flow.ID) != flowIDBytes ||
		len(flow.Session) != 0 && len(flow.Session) != flowIDBytes {
		return codeFlow{}, false
	}
	return flow, true
}

func (s *SignIn) flowCookie(flow codeFlow) *http.Cookie {
	// Strings and bytes always marshal.
	data, _ := json.Marshal(flow)
	return hostCookie(OTPCookie, s.sealer.Seal(OTPCookie, data, CodeValidity), int(CodeValidity.Seconds()))
}

func (f codeFlow) id() pgtype.UUID { return pgtype.UUID{Bytes: [flowIDBytes]byte(f.ID), Valid: true} }

// session is NULL for a code that is bound to none.
func (f codeFlow) session() pgtype.UUID {
	if len(f.Session) == 0 {
		return pgtype.UUID{}
	}
	return pgtype.UUID{Bytes: [flowIDBytes]byte(f.Session), Valid: true}
}

// newCode returns 8 random digits.
func newCode() (string, error) {
	n, err := rand.Int(rand.Reader, big.NewInt(codeSpace))
	if err != nil {
		return "", fmt.Errorf("draw a code: %w", err)
	}
	return fmt.Sprintf("%08d", n.Int64()), nil
}

// mac is what is stored of a code. The flow ID has a fixed length and no
// purpose holds a zero byte, so the three cannot run into each other.
func (s *SignIn) mac(flow codeFlow, code string) []byte {
	h := hmac.New(sha256.New, s.key)
	h.Write(flow.ID)
	h.Write([]byte(flow.Purpose))
	h.Write([]byte{0})
	h.Write([]byte(code))
	return h.Sum(nil)
}

// signsIn reports whether a code of this purpose belongs to signing in.
func signsIn(purpose string) bool { return purpose == purposeSignIn || purpose == purposeLink }

// replaces reports whether asking for the code of next ends the code of
// previous: both sign in, or both have the same purpose and session.
func replaces(previous, next codeFlow) bool {
	if signsIn(next.Purpose) {
		return signsIn(previous.Purpose)
	}
	return previous.Purpose == next.Purpose && bytes.Equal(previous.Session, next.Session)
}

// StartCode emails a sign-in code to address if it may get one: an address with
// an email identity, or any address when the browser holds a pending
// invitation. With a link waiting to be confirmed, address is ignored and the
// code goes to the address of the proof. The cookie it returns, and everything else the caller can see, is
// the same either way (spec 02, AC-20).
func (s *SignIn) StartCode(ctx context.Context, b Browser, address string, language mail.Language) ([]*http.Cookie, error) {
	link, linking, err := s.linkProof(ctx, b)
	if err != nil {
		return nil, fmt.Errorf("start code: %w", err)
	}
	purpose := purposeSignIn
	if linking {
		purpose, address = purposeLink, link.Address
	} else if address, err = normalizeAddress(address); err != nil {
		return nil, err
	}
	invitation := s.inviteToken(b)
	client := clientFrom(ctx)

	cookie, err := s.issueCode(ctx, b, codeFlow{Purpose: purpose, Address: address}, language,
		func(q *sqlcgen.Queries, now time.Time) (sendDecision, error) {
			none := sendDecision{}
			decision := sendDecision{kind: sendSignIn}
			// Set when the code would be sent because of the invitation.
			var invited pgtype.UUID
			if linking {
				owner, err := q.AddressOwner(ctx, address)
				if err != nil && !errors.Is(err, pgx.ErrNoRows) {
					return none, fmt.Errorf("find address owner: %w", err)
				}
				decision.send, decision.userID = err == nil && !owner.DisabledAt.Valid, owner.UserID
			} else {
				identity, err := q.IdentityUser(ctx, sqlcgen.IdentityUserParams{Issuer: emailIssuer, Subject: address})
				switch {
				case err == nil:
					decision.send, decision.userID = true, identity.UserID
				case !errors.Is(err, pgx.ErrNoRows):
					return none, fmt.Errorf("find identity: %w", err)
				case invitation != "":
					row, err := q.PendingInvitation(ctx, sqlcgen.PendingInvitationParams{
						TokenHash: hashToken(invitation), Now: timestamp(now),
					})
					if err != nil && !errors.Is(err, pgx.ErrNoRows) {
						return none, fmt.Errorf("find invitation: %w", err)
					}
					decision.send, invited = err == nil, row.ID
				}
			}

			// Only a code that would be sent is checked against the limits, so a
			// request that gets none counts against nothing.
			if !decision.send {
				return decision, nil
			}
			var err error
			if decision.limit, err = reachedLimit(ctx, q, address, client, now); err != nil {
				return none, err
			}
			// Last, because it counts the code as it checks.
			if decision.limit == "" && invited.Valid {
				counted, err := q.CountInvitationCode(ctx, sqlcgen.CountInvitationCodeParams{
					ID: invited, MaxCodes: maxPerInvitation,
				})
				if err != nil {
					return none, fmt.Errorf("count the invitation's codes: %w", err)
				}
				if counted == 0 {
					decision.limit = limitInvitation
				}
			}
			decision.send = decision.limit == ""
			return decision, nil
		})
	if err != nil {
		return nil, fmt.Errorf("start code: %w", err)
	}
	return []*http.Cookie{cookie}, nil
}

// sendDecision is whether a code is sent, and on which budget.
type sendDecision struct {
	send bool
	// kind is the budget that the send counts against.
	kind   string
	userID pgtype.UUID
	// limit names the limit that stopped the send, if one did.
	limit string
}

// issueCode emails the code of flow, which lacks its ID, if decide says so, and
// returns the cookie of the browser. decide runs under the lock of
// LockCodeSends, in the transaction that records the send and stores the code.
func (s *SignIn) issueCode(
	ctx context.Context, b Browser, flow codeFlow, language mail.Language,
	decide func(q *sqlcgen.Queries, now time.Time) (sendDecision, error),
) (*http.Cookie, error) {
	code, err := newCode()
	if err != nil {
		return nil, err
	}
	flow.ID = make([]byte, flowIDBytes)
	_, _ = rand.Read(flow.ID) // never fails
	previous, hasPrevious := s.openFlow(b.OTP)
	hasPrevious = hasPrevious && replaces(previous, flow)
	now := s.now()
	client := clientFrom(ctx)

	var decision sendDecision
	var kept codeFlow
	err = pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		q := sqlcgen.New(tx)
		if err := q.LockCodeSends(ctx); err != nil {
			return fmt.Errorf("lock code sends: %w", err)
		}
		var err error
		if decision, err = decide(q, now); err != nil {
			return err
		}
		kept = flow
		switch {
		case decision.send:
			// Stored before the earlier one is deleted: for a code bound to a
			// session this locks the session row, and ending a session takes that
			// row before the codes. The other order could deadlock.
			if err := q.InsertLoginCode(ctx, sqlcgen.InsertLoginCodeParams{
				FlowID: flow.id(), Purpose: flow.Purpose, Address: flow.Address, SessionID: flow.session(),
				Mac: s.mac(flow, code), ExpiresAt: timestamp(now.Add(CodeValidity)),
			}); err != nil {
				return fmt.Errorf("store code: %w", err)
			}
			if err := q.InsertCodeSend(ctx, sqlcgen.InsertCodeSendParams{
				Kind: decision.kind, Address: flow.Address, Client: client,
				UserID: decision.userID, SessionID: flow.session(), SentAt: timestamp(now),
			}); err != nil {
				return fmt.Errorf("record send: %w", err)
			}
			// Only the earlier code of this browser stops working.
			if hasPrevious {
				if _, err := q.DeleteLoginCode(ctx, previous.id()); err != nil {
					return fmt.Errorf("delete the earlier code: %w", err)
				}
			}
		// A live code of this browser for the same address stays usable, with
		// its own purpose: a sign-in code asked for before a link came to wait
		// still only signs in.
		case hasPrevious && previous.Address == flow.Address:
			_, err := q.LiveLoginCodeAddress(ctx, sqlcgen.LiveLoginCodeAddressParams{
				FlowID: previous.id(), Purpose: previous.Purpose, SessionID: previous.session(),
				Now: timestamp(now), MaxAttempts: maxCodeAttempts,
			})
			if err == nil {
				kept = previous
			} else if !errors.Is(err, pgx.ErrNoRows) {
				return fmt.Errorf("find code: %w", err)
			}
		}
		// Last, so that nothing is waited for while these rows are held.
		if err := q.DeleteExpiredLoginCodes(ctx, timestamp(now)); err != nil {
			return fmt.Errorf("delete expired codes: %w", err)
		}
		if err := q.DeleteOldCodeSends(ctx, timestamp(now.Add(-day))); err != nil {
			return fmt.Errorf("delete old sends: %w", err)
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	if decision.limit != "" {
		s.logLimit(ctx, decision.kind, decision.limit, decision.userID)
	}
	// After the commit, in the background: the response does not wait.
	if decision.send {
		message := mail.Code{To: flow.Address, Code: code, Validity: CodeValidity, Language: language}
		if decision.userID.Valid {
			message.UserID = decision.userID.String()
		}
		s.mailer.SendCode(message)
	}
	return s.flowCookie(kept), nil
}

// checkCode counts an attempt on the code of this browser's flow and compares.
// It returns the address the code would prove; the caller still has to consume
// it. ErrCode for every refusal.
func (s *SignIn) checkCode(ctx context.Context, flow codeFlow, code string) (string, error) {
	// Committed on its own, before the comparison: concurrent guesses cannot
	// all read the same count.
	row, err := sqlcgen.New(s.pool).CountLoginCodeAttempt(ctx, sqlcgen.CountLoginCodeAttemptParams{
		FlowID: flow.id(), Purpose: flow.Purpose, SessionID: flow.session(),
		Now: timestamp(s.now()), MaxAttempts: maxCodeAttempts,
	})
	if errors.Is(err, pgx.ErrNoRows) {
		return "", ErrCode
	}
	if err != nil {
		return "", fmt.Errorf("count attempt: %w", err)
	}
	if !hmac.Equal(row.Mac, s.mac(flow, code)) {
		return "", ErrCode
	}
	return row.Address, nil
}

// consumeCode ends the flow's code, in the transaction of what it leads to: if
// that fails, the code is still there to try again. Of concurrent requests only
// one deletes it; the others get ErrCode.
func consumeCode(ctx context.Context, q *sqlcgen.Queries, flow codeFlow) error {
	deleted, err := q.DeleteLoginCode(ctx, flow.id())
	if err != nil {
		return fmt.Errorf("consume code: %w", err)
	}
	if deleted != 1 {
		return ErrCode
	}
	return nil
}
