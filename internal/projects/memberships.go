package projects

import (
	"context"
	"errors"
	"strings"

	"github.com/oartemiy/synapse/internal/acl"
)

func (s *Service) UpdateMemberRole(ctx context.Context, actor acl.Principal, projectID, userID string, role acl.ProjectRole) error {
	return s.withMembershipManager(ctx, actor, projectID, func(project LockedProject, tx ProjectTransaction) error {
		if !acl.ValidProjectRole(role) || userID == project.OwnerID {
			return ErrInvalid
		}
		return tx.UpdateMemberRole(ctx, userID, role)
	})
}

func (s *Service) RevokeMembership(ctx context.Context, actor acl.Principal, projectID, userID string) error {
	if strings.ContainsRune(projectID, 0) || strings.ContainsRune(userID, 0) {
		return ErrInvalid
	}
	return s.withMembershipManager(ctx, actor, projectID, func(_ LockedProject, tx ProjectTransaction) error {
		return tx.RevokeAccess(ctx, userID)
	})
}

func (s *Service) withMembershipManager(ctx context.Context, actor acl.Principal, projectID string, run func(LockedProject, ProjectTransaction) error) error {
	err := s.repository.WithLockedProject(ctx, projectID, func(project LockedProject, tx ProjectTransaction) error {
		if !acl.CanAccessProject(actor, project.OwnerID, "", acl.ManageProjectMembers) {
			return ErrForbidden
		}
		return run(project, tx)
	})
	if errors.Is(err, ErrProjectNotFound) {
		return ErrForbidden
	}
	return err
}
