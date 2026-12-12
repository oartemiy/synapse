package projects

import (
	"context"
	"errors"
	"strings"

	"github.com/oartemiy/synapse/internal/acl"
	"github.com/oartemiy/synapse/internal/identity"
)

var ErrInvitationConflict = errors.New("user already has access or a pending invitation")

type Invitation struct {
	ID          string          `json:"id"`
	ProjectID   string          `json:"project_id"`
	ProjectName string          `json:"project_name"`
	Role        acl.ProjectRole `json:"role"`
}

func (s *Service) Invite(ctx context.Context, actor acl.Principal, projectID, username string, role acl.ProjectRole) (Invitation, error) {
	if strings.ContainsRune(projectID, 0) {
		return Invitation{}, ErrNotFound
	}

	if role == "" {
		role = acl.Viewer
	}

	var invitation Invitation
	err := s.repository.WithLockedProject(ctx, projectID, func(project LockedProject, tx ProjectTransaction) error {
		if !acl.CanAccessProject(actor, project.OwnerID, "", acl.ManageProjectMembers) {
			return ErrNotFound
		}
		if !acl.ValidProjectRole(role) || !identity.ValidUsername(username) {
			return ErrInvalid
		}
		recipient, err := tx.FindInviteeID(ctx, username)
		if err != nil {
			return err
		}
		if recipient == project.OwnerID {
			return ErrInvitationConflict
		}
		id, err := tx.CreateInvitation(ctx, recipient, role)
		if err != nil {
			return err
		}
		invitation = Invitation{ID: id, ProjectID: project.ID, ProjectName: project.Name, Role: role}
		return nil
	})
	if errors.Is(err, ErrProjectNotFound) {
		return Invitation{}, ErrNotFound
	}
	if err != nil {
		return Invitation{}, err
	}
	return invitation, nil
}

func (s *Service) ListInvitations(ctx context.Context, actor acl.Principal) ([]Invitation, error) {
	if !acl.CanManageOwnProjectInvitations(actor) {
		return nil, ErrForbidden
	}
	return s.repository.ListInvitations(ctx, actor.ID)
}

func (s *Service) AcceptInvitation(ctx context.Context, actor acl.Principal, id string) (string, error) {
	if !acl.CanManageOwnProjectInvitations(actor) || strings.ContainsRune(id, 0) {
		return "", ErrNotFound
	}

	return s.repository.GrantMembershipFromInvitation(ctx, id, actor.ID)
}
