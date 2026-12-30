package family

import (
	"context"
	"errors"

	"connectrpc.com/connect"
	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/alvarogonzalezalvarez/spec-driven-ai-architecture-lab/internal/auth"
	authv1 "github.com/alvarogonzalezalvarez/spec-driven-ai-architecture-lab/internal/gen/proto/giftlist/auth/v1"
	familyv1 "github.com/alvarogonzalezalvarez/spec-driven-ai-architecture-lab/internal/gen/proto/giftlist/family/v1"
)

// The interceptor lets only a fresh admin of the active family reach these.

// CreateInvitation makes an invitation and returns its link, only this once.
func (s *Service) CreateInvitation(
	ctx context.Context,
	req *connect.Request[familyv1.CreateInvitationRequest],
) (*connect.Response[familyv1.CreateInvitationResponse], error) {
	v, err := viewer(ctx)
	if err != nil {
		return nil, err
	}
	// Any other value is refused with the unspecified one.
	role := map[authv1.Role]string{
		authv1.Role_ROLE_ADMIN:  "admin",
		authv1.Role_ROLE_MEMBER: "member",
	}[req.Msg.GetRole()]
	inv, err := s.invites.Create(ctx, v, role, req.Msg.GetLabel())
	if err != nil {
		return nil, s.invitationFailure(ctx, "create invitation", err)
	}
	return connect.NewResponse(&familyv1.CreateInvitationResponse{
		Link: s.appURL + "/invite/" + inv.Token, FamilyName: inv.FamilyName,
	}), nil
}

// ListInvitations returns the pending invitations of the active family.
func (s *Service) ListInvitations(
	ctx context.Context,
	_ *connect.Request[familyv1.ListInvitationsRequest],
) (*connect.Response[familyv1.ListInvitationsResponse], error) {
	v, err := viewer(ctx)
	if err != nil {
		return nil, err
	}
	pending, err := s.invites.List(ctx, v)
	if err != nil {
		return nil, s.invitationFailure(ctx, "list invitations", err)
	}
	out := &familyv1.ListInvitationsResponse{
		// The one that scoped the query.
		FamilyId:    v.FamilyID.String(),
		Invitations: make([]*familyv1.Invitation, len(pending)),
	}
	for i, p := range pending {
		out.Invitations[i] = &familyv1.Invitation{
			InvitationId: p.ID.String(), Role: auth.RoleValue(p.Role), Label: p.Label,
			CreatedAt: timestamppb.New(p.CreatedAt), ExpiresAt: timestamppb.New(p.Expires),
		}
	}
	return connect.NewResponse(out), nil
}

// RevokeInvitation stops a pending invitation of the active family.
func (s *Service) RevokeInvitation(
	ctx context.Context,
	req *connect.Request[familyv1.RevokeInvitationRequest],
) (*connect.Response[familyv1.RevokeInvitationResponse], error) {
	v, err := viewer(ctx)
	if err != nil {
		return nil, err
	}
	if err := s.invites.Revoke(ctx, v, req.Msg.GetInvitationId()); err != nil {
		return nil, s.invitationFailure(ctx, "revoke invitation", err)
	}
	return connect.NewResponse(&familyv1.RevokeInvitationResponse{}), nil
}

func (s *Service) invitationFailure(ctx context.Context, operation string, err error) error {
	switch {
	case errors.Is(err, auth.ErrInvitationRole):
		return connect.NewError(connect.CodeInvalidArgument, auth.ErrInvitationRole)
	case errors.Is(err, auth.ErrInvitationLabel):
		return connect.NewError(connect.CodeInvalidArgument, auth.ErrInvitationLabel)
	case errors.Is(err, auth.ErrUnknownInvitation):
		return connect.NewError(connect.CodeNotFound, auth.ErrUnknownInvitation)
	case errors.Is(err, auth.ErrNoSession):
		return connect.NewError(connect.CodeUnauthenticated, errSignIn)
	default:
		return auth.Unavailable(ctx, s.logger, operation, err)
	}
}
