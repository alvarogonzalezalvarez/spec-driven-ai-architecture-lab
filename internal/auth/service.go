package auth

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"time"

	"connectrpc.com/connect"
	"google.golang.org/protobuf/types/known/timestamppb"

	authv1 "github.com/alvarogonzalezalvarez/spec-driven-ai-architecture-lab/internal/gen/proto/giftlist/auth/v1"
)

// Service implements giftlist.auth.v1.AuthService. Every method takes its
// scope from the context that the access interceptor filled, never from the
// request.
type Service struct {
	sessions *Sessions
	logger   *slog.Logger
	now      func() time.Time
}

// NewService returns the handler of AuthService over sessions.
func NewService(sessions *Sessions, logger *slog.Logger) *Service {
	return &Service{sessions: sessions, logger: logger, now: sessions.now}
}

// viewer fails closed if a method is ever reached without the interceptor.
func viewer(ctx context.Context) (Viewer, error) {
	v, ok := ViewerFrom(ctx)
	if !ok {
		return Viewer{}, connect.NewError(connect.CodeUnauthenticated, errSignIn)
	}
	return v, nil
}

// GetViewer returns the caller's families and the freshness of the session.
func (s *Service) GetViewer(
	ctx context.Context,
	_ *connect.Request[authv1.GetViewerRequest],
) (*connect.Response[authv1.GetViewerResponse], error) {
	v, err := viewer(ctx)
	if err != nil {
		return nil, err
	}
	memberships, err := s.sessions.Memberships(ctx, v)
	if err != nil {
		return nil, s.fail(ctx, "list memberships", err)
	}
	res := &authv1.GetViewerResponse{ActiveFamilyId: v.FamilyID.String()}
	for _, m := range memberships {
		res.Memberships = append(res.Memberships, &authv1.Membership{
			FamilyId:    m.FamilyID.String(),
			FamilyName:  m.FamilyName,
			MemberId:    m.MemberID.String(),
			Role:        role(m.Role),
			DisplayName: m.DisplayName,
		})
	}
	if until, fresh := v.FreshUntil(s.now()); fresh {
		res.FreshUntil = timestamppb.New(until)
	}
	return connect.NewResponse(res), nil
}

// SignOut ends the session and clears every sign-in cookie (spec 02,
// "Cookies").
func (s *Service) SignOut(
	ctx context.Context,
	_ *connect.Request[authv1.SignOutRequest],
) (*connect.Response[authv1.SignOutResponse], error) {
	v, err := viewer(ctx)
	if err != nil {
		return nil, err
	}
	if err := s.sessions.End(ctx, v); err != nil {
		return nil, s.fail(ctx, "sign out", err)
	}
	res := connect.NewResponse(&authv1.SignOutResponse{})
	for _, name := range []string{SessionCookie, InviteCookie, OTPCookie, PendingCookie} {
		setCookie(res.Header(), ClearCookie(name))
	}
	return res, nil
}

// SwitchFamily changes the active family and sends the new session cookie.
func (s *Service) SwitchFamily(
	ctx context.Context,
	req *connect.Request[authv1.SwitchFamilyRequest],
) (*connect.Response[authv1.SwitchFamilyResponse], error) {
	v, err := viewer(ctx)
	if err != nil {
		return nil, err
	}
	token, left, err := s.sessions.SwitchFamily(ctx, v, req.Msg.GetFamilyId())
	switch {
	case errors.Is(err, ErrNoFamily):
		return nil, connect.NewError(connect.CodeNotFound, ErrNoFamily)
	case errors.Is(err, ErrNoSession):
		return nil, connect.NewError(connect.CodeUnauthenticated, errSignIn)
	case err != nil:
		return nil, s.fail(ctx, "switch family", err)
	}
	res := connect.NewResponse(&authv1.SwitchFamilyResponse{})
	setCookie(res.Header(), NewSessionCookie(token, left))
	return res, nil
}

func (s *Service) fail(ctx context.Context, operation string, err error) error {
	logStoreError(ctx, s.logger, operation, err)
	return connect.NewError(connect.CodeUnavailable, errUnavailable)
}

func setCookie(h http.Header, c *http.Cookie) { h.Add("Set-Cookie", c.String()) }

func role(r string) authv1.Role {
	switch r {
	case "admin":
		return authv1.Role_ROLE_ADMIN
	case "member":
		return authv1.Role_ROLE_MEMBER
	default:
		return authv1.Role_ROLE_UNSPECIFIED
	}
}
