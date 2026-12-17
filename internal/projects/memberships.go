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
		before, err := tx.MemberRole(ctx, userID)
		if err != nil {
			return err
		}
		if before == "" {
			return ErrNotFound
		}
		if before == role {
			return nil
		}
		if err := tx.UpdateMemberRole(ctx, userID, role); err != nil {
			return err
		}
		return tx.AppendEvent(ctx, Event{Kind: acl.MemberRoleChanged, ActorID: actor.ID, SubjectUserID: userID, RoleBefore: before, RoleAfter: role})
	})
}

func (s *Service) RevokeMembership(ctx context.Context, actor acl.Principal, projectID, userID string) error {
	if strings.ContainsRune(projectID, 0) || strings.ContainsRune(userID, 0) {
		return ErrInvalid
	}
	return s.withMembershipManager(ctx, actor, projectID, func(_ LockedProject, tx ProjectTransaction) error {
		before, err := tx.RevokeAccess(ctx, userID)
		if err != nil || before == "" {
			return err
		}
		return tx.AppendEvent(ctx, Event{Kind: acl.MemberRevoked, ActorID: actor.ID, SubjectUserID: userID, RoleBefore: before})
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
