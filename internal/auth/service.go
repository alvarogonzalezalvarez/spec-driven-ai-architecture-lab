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
	"github.com/alvarogonzalezalvarez/spec-driven-ai-architecture-lab/internal/mail"
)

// Service implements giftlist.auth.v1.AuthService. Every method takes its
// scope from the context that the access interceptor filled, never from the
// request.
type Service struct {
	signIn   *SignIn
	sessions *Sessions
	logger   *slog.Logger
	now      func() time.Time
}

// NewService returns the handler of AuthService over sessions and signIn.
func NewService(sessions *Sessions, signIn *SignIn, logger *slog.Logger) *Service {
	return &Service{signIn: signIn, sessions: sessions, logger: logger, now: sessions.now}
}

// minCodeAnswer is the least time StartEmailCode and VerifyEmailCode take. A
// code that is stored or found costs a write that the other cases do not, and
// the response time must not tell them apart.
const minCodeAnswer = 250 * time.Millisecond

// holdAnswer waits until minCodeAnswer has passed since start, or ctx ends. It
// measures real time: the injected clock may not move.
func holdAnswer(ctx context.Context, start time.Time) {
	select {
	case <-time.After(minCodeAnswer - time.Since(start)):
	case <-ctx.Done():
	}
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
	req *connect.Request[authv1.GetViewerRequest],
) (*connect.Response[authv1.GetViewerResponse], error) {
	v, err := viewer(ctx)
	if err != nil {
		return nil, err
	}
	memberships, err := s.sessions.Memberships(ctx, v)
	if err != nil {
		return nil, s.fail(ctx, "list memberships", err)
	}
	identities, err := s.sessions.Identities(ctx, v)
	if err != nil {
		return nil, s.fail(ctx, "list identities", err)
	}
	res := &authv1.GetViewerResponse{ActiveFamilyId: v.FamilyID.String(), Address: freshAddress(identities)}
	for _, i := range identities {
		res.Identities = append(res.Identities, &authv1.Identity{Provider: provider(i.Provider), Email: i.Email})
	}
	for _, m := range memberships {
		res.Memberships = append(res.Memberships, &authv1.Membership{
			FamilyId:    m.FamilyID.String(),
			FamilyName:  m.FamilyName,
			MemberId:    m.MemberID.String(),
			Role:        RoleValue(m.Role),
			DisplayName: m.DisplayName,
		})
	}
	if until, fresh := v.FreshUntil(s.now()); fresh {
		res.FreshUntil = timestamppb.New(until)
	}
	purpose, address := s.signIn.PendingCode(v, browserOf(req.Header()))
	res.PendingCodePurpose, res.PendingCodeAddress = codePurpose(purpose), address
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
	return withCookies(&authv1.SignOutResponse{}, signedOutCookies()), nil
}

// signedOutCookies clears every sign-in cookie (spec 02, "Cookies").
func signedOutCookies() []*http.Cookie {
	return []*http.Cookie{
		ClearCookie(SessionCookie), ClearCookie(InviteCookie), ClearCookie(OTPCookie), ClearCookie(PendingCookie),
	}
}

// ListSessions returns the caller's own sessions.
func (s *Service) ListSessions(
	ctx context.Context,
	_ *connect.Request[authv1.ListSessionsRequest],
) (*connect.Response[authv1.ListSessionsResponse], error) {
	v, err := viewer(ctx)
	if err != nil {
		return nil, err
	}
	sessions, err := s.sessions.List(ctx, v)
	if err != nil {
		return nil, s.fail(ctx, "list sessions", err)
	}
	res := &authv1.ListSessionsResponse{}
	for _, session := range sessions {
		res.Sessions = append(res.Sessions, &authv1.Session{
			Id:         session.ID.String(),
			CreatedAt:  timestamppb.New(session.CreatedAt),
			LastUsedAt: timestamppb.New(session.LastUsedAt),
			UserAgent:  session.UserAgent,
			Current:    session.Current,
		})
	}
	return connect.NewResponse(res), nil
}

// EndSession ends one of the caller's sessions.
func (s *Service) EndSession(
	ctx context.Context,
	req *connect.Request[authv1.EndSessionRequest],
) (*connect.Response[authv1.EndSessionResponse], error) {
	v, err := viewer(ctx)
	if err != nil {
		return nil, err
	}
	current, err := s.sessions.EndOne(ctx, v, req.Msg.GetSessionId())
	if err != nil {
		return nil, s.endFailure(ctx, "end session", err)
	}
	if current {
		return withCookies(&authv1.EndSessionResponse{}, signedOutCookies()), nil
	}
	return connect.NewResponse(&authv1.EndSessionResponse{}), nil
}

// EndOtherSessions ends every session of the caller but this one.
func (s *Service) EndOtherSessions(
	ctx context.Context,
	_ *connect.Request[authv1.EndOtherSessionsRequest],
) (*connect.Response[authv1.EndOtherSessionsResponse], error) {
	v, err := viewer(ctx)
	if err != nil {
		return nil, err
	}
	if err := s.sessions.EndOthers(ctx, v); err != nil {
		return nil, s.endFailure(ctx, "end other sessions", err)
	}
	return connect.NewResponse(&authv1.EndOtherSessionsResponse{}), nil
}

// SignOutEverywhere ends every session of the caller, this one included.
func (s *Service) SignOutEverywhere(
	ctx context.Context,
	_ *connect.Request[authv1.SignOutEverywhereRequest],
) (*connect.Response[authv1.SignOutEverywhereResponse], error) {
	v, err := viewer(ctx)
	if err != nil {
		return nil, err
	}
	if err := s.sessions.EndAll(ctx, v); err != nil {
		return nil, s.endFailure(ctx, "sign out everywhere", err)
	}
	return withCookies(&authv1.SignOutEverywhereResponse{}, signedOutCookies()), nil
}

// endFailure is what a request that ends sessions answers when it cannot.
func (s *Service) endFailure(ctx context.Context, operation string, err error) error {
	switch {
	case errors.Is(err, ErrUnknownSession):
		return connect.NewError(connect.CodeNotFound, ErrUnknownSession)
	case errors.Is(err, ErrNoSession):
		return connect.NewError(connect.CodeUnauthenticated, errSignIn)
	default:
		return s.fail(ctx, operation, err)
	}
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

// StartFreshLogin emails a code to the viewer's own address.
func (s *Service) StartFreshLogin(
	ctx context.Context,
	req *connect.Request[authv1.StartFreshLoginRequest],
) (*connect.Response[authv1.StartFreshLoginResponse], error) {
	v, err := viewer(ctx)
	if err != nil {
		return nil, err
	}
	cookies, err := s.signIn.StartFresh(ctx, v, browserOf(req.Header()), language(req.Msg.GetLocale()))
	switch {
	case errors.Is(err, ErrNoAddress):
		return nil, connect.NewError(connect.CodeFailedPrecondition, ErrNoAddress)
	case errors.Is(err, ErrNoSession):
		return nil, connect.NewError(connect.CodeUnauthenticated, errSignIn)
	case err != nil:
		return nil, s.fail(ctx, "start fresh login", err)
	}
	return withCookies(&authv1.StartFreshLoginResponse{}, cookies), nil
}

// VerifyFreshLogin checks that code and makes the session fresh.
func (s *Service) VerifyFreshLogin(
	ctx context.Context,
	req *connect.Request[authv1.VerifyFreshLoginRequest],
) (*connect.Response[authv1.VerifyFreshLoginResponse], error) {
	v, err := viewer(ctx)
	if err != nil {
		return nil, err
	}
	cookies, err := s.signIn.VerifyFresh(ctx, v, browserOf(req.Header()), req.Msg.GetCode())
	switch {
	case errors.Is(err, ErrCode):
		return nil, connect.NewError(connect.CodeInvalidArgument, ErrCode)
	case errors.Is(err, ErrNoSession):
		return nil, connect.NewError(connect.CodeUnauthenticated, errSignIn)
	case err != nil:
		return nil, s.fail(ctx, "verify fresh login", err)
	}
	return withCookies(&authv1.VerifyFreshLoginResponse{}, cookies), nil
}

// StartAddEmail emails a code to the address that the caller wants to add.
func (s *Service) StartAddEmail(
	ctx context.Context,
	req *connect.Request[authv1.StartAddEmailRequest],
) (*connect.Response[authv1.StartAddEmailResponse], error) {
	v, err := viewer(ctx)
	if err != nil {
		return nil, err
	}
	cookies, err := s.signIn.StartAddEmail(ctx, v, browserOf(req.Header()),
		req.Msg.GetAddress(), language(req.Msg.GetLocale()))
	switch {
	case errors.Is(err, ErrAddress):
		return nil, connect.NewError(connect.CodeInvalidArgument, ErrAddress)
	case errors.Is(err, ErrNoSession):
		return nil, connect.NewError(connect.CodeUnauthenticated, errSignIn)
	case err != nil:
		return nil, s.fail(ctx, "start add email", err)
	}
	return withCookies(&authv1.StartAddEmailResponse{}, cookies), nil
}

// VerifyAddEmail checks that code and sets the caller's email identity.
func (s *Service) VerifyAddEmail(
	ctx context.Context,
	req *connect.Request[authv1.VerifyAddEmailRequest],
) (*connect.Response[authv1.VerifyAddEmailResponse], error) {
	v, err := viewer(ctx)
	if err != nil {
		return nil, err
	}
	cookies, err := s.signIn.VerifyAddEmail(ctx, v, browserOf(req.Header()), req.Msg.GetCode())
	switch {
	case errors.Is(err, ErrCode):
		return nil, connect.NewError(connect.CodeInvalidArgument, ErrCode)
	case errors.Is(err, ErrAddressTaken):
		// The code is spent.
		refused := connect.NewError(connect.CodeAlreadyExists, ErrAddressTaken)
		setCookie(refused.Meta(), ClearCookie(OTPCookie))
		return nil, refused
	case errors.Is(err, ErrNoSession):
		return nil, connect.NewError(connect.CodeUnauthenticated, errSignIn)
	case err != nil:
		return nil, s.fail(ctx, "verify add email", err)
	}
	return withCookies(&authv1.VerifyAddEmailResponse{}, cookies), nil
}

// UnlinkIdentity removes one of the caller's identities.
func (s *Service) UnlinkIdentity(
	ctx context.Context,
	req *connect.Request[authv1.UnlinkIdentityRequest],
) (*connect.Response[authv1.UnlinkIdentityResponse], error) {
	v, err := viewer(ctx)
	if err != nil {
		return nil, err
	}
	cookies, err := s.signIn.Unlink(ctx, v, providerName(req.Msg.GetProvider()))
	switch {
	case errors.Is(err, ErrNoIdentity):
		return nil, connect.NewError(connect.CodeNotFound, ErrNoIdentity)
	case errors.Is(err, ErrLastIdentity):
		return nil, connect.NewError(connect.CodeFailedPrecondition, ErrLastIdentity)
	case errors.Is(err, ErrNoSession):
		return nil, connect.NewError(connect.CodeUnauthenticated, errSignIn)
	case err != nil:
		return nil, s.fail(ctx, "unlink identity", err)
	}
	return withCookies(&authv1.UnlinkIdentityResponse{}, cookies), nil
}

// providerName is "" for a provider that no identity has.
func providerName(p authv1.Provider) string {
	switch p {
	case authv1.Provider_PROVIDER_EMAIL:
		return providerEmail
	case authv1.Provider_PROVIDER_GOOGLE:
		return providerGoogle
	default:
		return ""
	}
}

// GetSignInOptions says what the sign-in page can offer this browser.
func (s *Service) GetSignInOptions(
	ctx context.Context,
	req *connect.Request[authv1.GetSignInOptionsRequest],
) (*connect.Response[authv1.GetSignInOptionsResponse], error) {
	options, cookies, err := s.signIn.Options(ctx, browserOf(req.Header()))
	if err != nil {
		return nil, s.fail(ctx, "sign-in options", err)
	}
	return withCookies(&authv1.GetSignInOptionsResponse{
		InvitationPending:    options.InvitationPending,
		InvitationFamilyName: options.FamilyName,
		CodeAddress:          options.CodeAddress,
		GoogleEnabled:        options.GoogleEnabled,
		PendingStep:          options.PendingStep,
		EmbeddedWebview:      options.EmbeddedWebview,
		OpenInBrowserUrl:     options.OpenInBrowserURL,
		AndroidIntentUrl:     options.AndroidIntentURL,
		SuggestedName:        options.SuggestedName,
	}, cookies), nil
}

// StartGoogleLogin begins signing in with Google and sends the flow cookie.
func (s *Service) StartGoogleLogin(
	ctx context.Context,
	req *connect.Request[authv1.StartGoogleLoginRequest],
) (*connect.Response[authv1.StartGoogleLoginResponse], error) {
	location, cookie, err := s.signIn.StartGoogle(ctx, req.Msg.GetReturnTo())
	switch {
	case errors.Is(err, ErrGoogleOff):
		return nil, connect.NewError(connect.CodeFailedPrecondition, ErrGoogleOff)
	case errors.Is(err, ErrGoogleUnavailable):
		s.logger.WarnContext(ctx, "sign-in failed", "pathway", providerGoogle, "cause", err.Error())
		return nil, connect.NewError(connect.CodeUnavailable, ErrGoogleUnavailable)
	case err != nil:
		return nil, s.fail(ctx, "start google login", err)
	}
	return withCookies(&authv1.StartGoogleLoginResponse{AuthorizationUrl: location},
		[]*http.Cookie{cookie}), nil
}

// StartGoogleLink begins linking a Google account to the caller's user.
func (s *Service) StartGoogleLink(
	ctx context.Context,
	_ *connect.Request[authv1.StartGoogleLinkRequest],
) (*connect.Response[authv1.StartGoogleLinkResponse], error) {
	v, err := viewer(ctx)
	if err != nil {
		return nil, err
	}
	location, cookie, err := s.signIn.StartGoogleLink(ctx, v)
	switch {
	case errors.Is(err, ErrGoogleOff):
		return nil, connect.NewError(connect.CodeFailedPrecondition, ErrGoogleOff)
	case errors.Is(err, ErrGoogleUnavailable):
		s.logger.WarnContext(ctx, "link refused", "pathway", providerGoogle, "cause", err.Error())
		return nil, connect.NewError(connect.CodeUnavailable, ErrGoogleUnavailable)
	case err != nil:
		return nil, s.fail(ctx, "start google link", err)
	}
	return withCookies(&authv1.StartGoogleLinkResponse{AuthorizationUrl: location},
		[]*http.Cookie{cookie}), nil
}

// StartEmailCode emails a code if the address may get one. The answer does not
// say which.
func (s *Service) StartEmailCode(
	ctx context.Context,
	req *connect.Request[authv1.StartEmailCodeRequest],
) (*connect.Response[authv1.StartEmailCodeResponse], error) {
	defer holdAnswer(ctx, time.Now())
	cookies, err := s.signIn.StartCode(ctx, browserOf(req.Header()), req.Msg.GetAddress(), language(req.Msg.GetLocale()))
	switch {
	case errors.Is(err, ErrAddress):
		return nil, connect.NewError(connect.CodeInvalidArgument, ErrAddress)
	case err != nil:
		return nil, s.fail(ctx, "start email code", err)
	}
	return withCookies(&authv1.StartEmailCodeResponse{}, cookies), nil
}

// VerifyEmailCode checks the code of this browser and applies its outcome.
func (s *Service) VerifyEmailCode(
	ctx context.Context,
	req *connect.Request[authv1.VerifyEmailCodeRequest],
) (*connect.Response[authv1.VerifyEmailCodeResponse], error) {
	defer holdAnswer(ctx, time.Now())
	outcome, cookies, err := s.signIn.VerifyCode(ctx, browserOf(req.Header()), req.Msg.GetCode())
	switch {
	case errors.Is(err, ErrCode):
		return nil, connect.NewError(connect.CodeInvalidArgument, ErrCode)
	case err != nil:
		return nil, s.fail(ctx, "verify email code", err)
	}
	return withCookies(&authv1.VerifyEmailCodeResponse{Outcome: outcome}, cookies), nil
}

// AcceptInvitation joins the family of the browser's invitation.
func (s *Service) AcceptInvitation(
	ctx context.Context,
	req *connect.Request[authv1.AcceptInvitationRequest],
) (*connect.Response[authv1.AcceptInvitationResponse], error) {
	outcome, cookies, err := s.signIn.Accept(ctx, browserOf(req.Header()), req.Msg.GetDisplayName())
	switch {
	case errors.Is(err, ErrDisplayName):
		return nil, connect.NewError(connect.CodeInvalidArgument, ErrDisplayName)
	case errors.Is(err, ErrNoProof):
		return nil, connect.NewError(connect.CodeUnauthenticated, ErrNoProof)
	case errors.Is(err, ErrAlreadyMember):
		return nil, connect.NewError(connect.CodeAlreadyExists, ErrAlreadyMember)
	case err != nil:
		return nil, s.fail(ctx, "accept invitation", err)
	}
	return withCookies(&authv1.AcceptInvitationResponse{Outcome: outcome}, cookies), nil
}

// RejectInvitation only forgets the invitation and any proof waiting for it.
func (s *Service) RejectInvitation(
	context.Context,
	*connect.Request[authv1.RejectInvitationRequest],
) (*connect.Response[authv1.RejectInvitationResponse], error) {
	return withCookies(&authv1.RejectInvitationResponse{},
		[]*http.Cookie{ClearCookie(InviteCookie), ClearCookie(PendingCookie)}), nil
}

// CancelPendingStep drops the proof and the code of this browser, so that
// another account can be used. The invitation stays.
func (s *Service) CancelPendingStep(
	context.Context,
	*connect.Request[authv1.CancelPendingStepRequest],
) (*connect.Response[authv1.CancelPendingStepResponse], error) {
	return withCookies(&authv1.CancelPendingStepResponse{},
		[]*http.Cookie{ClearCookie(PendingCookie), ClearCookie(OTPCookie)}), nil
}

// language is the language of an email.
func language(l authv1.Locale) mail.Language {
	if l == authv1.Locale_LOCALE_EN {
		return mail.English
	}
	return mail.Spanish
}

func codePurpose(p string) authv1.CodePurpose {
	switch p {
	case purposeFresh:
		return authv1.CodePurpose_CODE_PURPOSE_FRESH_LOGIN
	case purposeAddEmail:
		return authv1.CodePurpose_CODE_PURPOSE_ADD_EMAIL
	default:
		return authv1.CodePurpose_CODE_PURPOSE_UNSPECIFIED
	}
}

func withCookies[T any](msg *T, cookies []*http.Cookie) *connect.Response[T] {
	res := connect.NewResponse(msg)
	for _, c := range cookies {
		setCookie(res.Header(), c)
	}
	return res
}

func provider(p string) authv1.Provider {
	switch p {
	case providerEmail:
		return authv1.Provider_PROVIDER_EMAIL
	case providerGoogle:
		return authv1.Provider_PROVIDER_GOOGLE
	default:
		return authv1.Provider_PROVIDER_UNSPECIFIED
	}
}

func (s *Service) fail(ctx context.Context, operation string, err error) error {
	return Unavailable(ctx, s.logger, operation, err)
}

// Unavailable is what a method answers when the database could not: a fixed
// message, with the failure of operation logged without its text.
func Unavailable(ctx context.Context, logger *slog.Logger, operation string, err error) error {
	logStoreError(ctx, logger, operation, err)
	return connect.NewError(connect.CodeUnavailable, errUnavailable)
}

func setCookie(h http.Header, c *http.Cookie) { h.Add("Set-Cookie", c.String()) }

// RoleValue is a stored role in the contract.
func RoleValue(r string) authv1.Role {
	switch r {
	case "admin":
		return authv1.Role_ROLE_ADMIN
	case "member":
		return authv1.Role_ROLE_MEMBER
	default:
		return authv1.Role_ROLE_UNSPECIFIED
	}
}
