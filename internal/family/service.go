// Package family serves giftlist.family.v1.FamilyService (spec 02).
package family

import (
	"context"
	"errors"
	"log/slog"

	"connectrpc.com/connect"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/alvarogonzalezalvarez/spec-driven-ai-architecture-lab/internal/auth"
	familyv1 "github.com/alvarogonzalezalvarez/spec-driven-ai-architecture-lab/internal/gen/proto/giftlist/family/v1"
	sqlcgen "github.com/alvarogonzalezalvarez/spec-driven-ai-architecture-lab/internal/gen/sqlc"
)

// Service implements FamilyService. The family of every method is that of the
// viewer's session, never one that the request names.
type Service struct {
	pool     *pgxpool.Pool
	sessions *auth.Sessions
	invites  *auth.Invites
	// appURL is the public base URL, for the invitation links.
	appURL string
	logger *slog.Logger
}

var errSignIn = errors.New("sign in required")

// NewService returns the handler over pool, as giftlist_app.
func NewService(
	pool *pgxpool.Pool, sessions *auth.Sessions, invites *auth.Invites, appURL string, logger *slog.Logger,
) *Service {
	return &Service{pool: pool, sessions: sessions, invites: invites, appURL: appURL, logger: logger}
}

// viewer fails closed if a method is ever reached without the interceptor.
func viewer(ctx context.Context) (auth.Viewer, error) {
	v, ok := auth.ViewerFrom(ctx)
	if !ok {
		return auth.Viewer{}, connect.NewError(connect.CodeUnauthenticated, errSignIn)
	}
	return v, nil
}

// ListMembers returns the members of the active family.
func (s *Service) ListMembers(
	ctx context.Context,
	_ *connect.Request[familyv1.ListMembersRequest],
) (*connect.Response[familyv1.ListMembersResponse], error) {
	v, err := viewer(ctx)
	if err != nil {
		return nil, err
	}
	rows, err := sqlcgen.New(s.pool).ListFamilyMembers(ctx, v.FamilyID)
	if err != nil {
		return nil, auth.Unavailable(ctx, s.logger, "list members", err)
	}
	out := &familyv1.ListMembersResponse{Members: make([]*familyv1.Member, len(rows))}
	for i, r := range rows {
		out.Members[i] = &familyv1.Member{
			MemberId: r.ID.String(), DisplayName: r.DisplayName, Role: auth.RoleValue(r.Role),
		}
	}
	return connect.NewResponse(out), nil
}

// EndMemberSessions ends every session of a member of the active family. The
// interceptor lets only a fresh admin of it reach this.
func (s *Service) EndMemberSessions(
	ctx context.Context,
	req *connect.Request[familyv1.EndMemberSessionsRequest],
) (*connect.Response[familyv1.EndMemberSessionsResponse], error) {
	v, err := viewer(ctx)
	if err != nil {
		return nil, err
	}
	self, err := s.sessions.EndMember(ctx, v, req.Msg.GetMemberId())
	switch {
	case errors.Is(err, auth.ErrUnknownMember):
		return nil, connect.NewError(connect.CodeNotFound, auth.ErrUnknownMember)
	case errors.Is(err, auth.ErrNoSession):
		return nil, connect.NewError(connect.CodeUnauthenticated, errSignIn)
	case err != nil:
		return nil, auth.Unavailable(ctx, s.logger, "end member sessions", err)
	}
	res := connect.NewResponse(&familyv1.EndMemberSessionsResponse{})
	if self {
		for _, c := range auth.SignedOutCookies() {
			res.Header().Add("Set-Cookie", c.String())
		}
	}
	return res, nil
}
