package auth

import (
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
	flowIDBytes   = 16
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
}

func (s *SignIn) openFlow(value string) (codeFlow, bool) {
	var flow codeFlow
	data, err := s.sealer.Open(OTPCookie, value)
	if err != nil || json.Unmarshal(data, &flow) != nil || len(flow.ID) != flowIDBytes {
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

// signsIn reports whether a code of this purpose belongs to signing in, so that
// asking for another one replaces it.
func signsIn(purpose string) bool { return purpose == purposeSignIn || purpose == purposeLink }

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
	code, err := newCode()
	if err != nil {
		return nil, err
	}
	flow := codeFlow{ID: make([]byte, flowIDBytes), Purpose: purpose, Address: address}
	_, _ = rand.Read(flow.ID) // never fails
	previous, hasPrevious := s.openFlow(b.OTP)
	invitation := s.inviteToken(b)
	now := s.now()

	client := clientFrom(ctx)

	var send bool
	var userID pgtype.UUID
	var limit string
	err = pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		q := sqlcgen.New(tx)
		if err := q.LockCodeSends(ctx); err != nil {
			return fmt.Errorf("lock code sends: %w", err)
		}
		if err := q.DeleteExpiredLoginCodes(ctx, timestamp(now)); err != nil {
			return fmt.Errorf("delete expired codes: %w", err)
		}
		if err := q.DeleteOldCodeSends(ctx, timestamp(now.Add(-day))); err != nil {
			return fmt.Errorf("delete old sends: %w", err)
		}
		// Set when the code would be sent because of the invitation.
		var invited pgtype.UUID
		if linking {
			owner, err := q.AddressOwner(ctx, address)
			if err != nil && !errors.Is(err, pgx.ErrNoRows) {
				return fmt.Errorf("find address owner: %w", err)
			}
			send, userID = err == nil && !owner.DisabledAt.Valid, owner.UserID
		} else {
			identity, err := q.IdentityUser(ctx, sqlcgen.IdentityUserParams{Issuer: emailIssuer, Subject: address})
			switch {
			case err == nil:
				send, userID = true, identity.UserID
			case !errors.Is(err, pgx.ErrNoRows):
				return fmt.Errorf("find identity: %w", err)
			case invitation != "":
				row, err := q.PendingInvitation(ctx, sqlcgen.PendingInvitationParams{
					TokenHash: hashToken(invitation), Now: timestamp(now),
				})
				if err != nil && !errors.Is(err, pgx.ErrNoRows) {
					return fmt.Errorf("find invitation: %w", err)
				}
				send, invited = err == nil, row.ID
			}
		}

		// Only a code that would be sent is checked against the limits, so a
		// request that gets none counts against nothing.
		if send {
			if limit, err = reachedLimit(ctx, q, address, client, now); err != nil {
				return err
			}
			// Last, because it counts the code as it checks.
			if limit == "" && invited.Valid {
				counted, err := q.CountInvitationCode(ctx, sqlcgen.CountInvitationCodeParams{
					ID: invited, MaxCodes: maxPerInvitation,
				})
				if err != nil {
					return fmt.Errorf("count the invitation's codes: %w", err)
				}
				if counted == 0 {
					limit = limitInvitation
				}
			}
			send = limit == ""
		}

		if !send {
			// A live code of this browser for the same address stays usable, with
			// its own purpose: a sign-in code asked for before a link came to
			// wait still only signs in.
			if hasPrevious && signsIn(previous.Purpose) && previous.Address == address {
				_, err := q.LiveLoginCodeAddress(ctx, sqlcgen.LiveLoginCodeAddressParams{
					FlowID: previous.id(), Purpose: previous.Purpose, Now: timestamp(now), MaxAttempts: maxCodeAttempts,
				})
				if err == nil {
					flow = previous
				} else if !errors.Is(err, pgx.ErrNoRows) {
					return fmt.Errorf("find code: %w", err)
				}
			}
			return nil
		}
		// Only the earlier code of this browser stops working.
		if hasPrevious && signsIn(previous.Purpose) {
			if _, err := q.DeleteLoginCode(ctx, previous.id()); err != nil {
				return fmt.Errorf("delete the earlier code: %w", err)
			}
		}
		if err := q.InsertLoginCode(ctx, sqlcgen.InsertLoginCodeParams{
			FlowID: flow.id(), Purpose: flow.Purpose, Address: address,
			Mac: s.mac(flow, code), ExpiresAt: timestamp(now.Add(CodeValidity)),
		}); err != nil {
			return fmt.Errorf("store code: %w", err)
		}
		if err := q.InsertCodeSend(ctx, sqlcgen.InsertCodeSendParams{
			Kind: sendSignIn, Address: address, Client: client, UserID: userID, SentAt: timestamp(now),
		}); err != nil {
			return fmt.Errorf("record send: %w", err)
		}
		return nil
	})
	if err != nil {
		return nil, fmt.Errorf("start code: %w", err)
	}
	if limit != "" {
		s.logLimit(ctx, limit, userID)
	}
	// After the commit, in the background: the response does not wait.
	if send {
		message := mail.Code{To: address, Code: code, Validity: CodeValidity, Language: language}
		if userID.Valid {
			message.UserID = userID.String()
		}
		s.mailer.SendCode(message)
	}
	return []*http.Cookie{s.flowCookie(flow)}, nil
}

// checkCode counts an attempt on the code of this browser's flow and compares.
// It returns the address the code would prove; the caller still has to consume
// it. ErrCode for every refusal.
func (s *SignIn) checkCode(ctx context.Context, flow codeFlow, code string) (string, error) {
	// Committed on its own, before the comparison: concurrent guesses cannot
	// all read the same count.
	row, err := sqlcgen.New(s.pool).CountLoginCodeAttempt(ctx, sqlcgen.CountLoginCodeAttemptParams{
		FlowID: flow.id(), Purpose: flow.Purpose, Now: timestamp(s.now()), MaxAttempts: maxCodeAttempts,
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
