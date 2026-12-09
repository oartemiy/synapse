package projects

import (
	"context"
	"crypto/rand"
	"errors"
	"strings"

	"github.com/oartemiy/synapse/internal/acl"
	"github.com/oartemiy/synapse/internal/identity"
)

var ErrInvitationConflict = errors.New("user already has access or a pending invitation")

type Invitation struct {
	ID          string `json:"id"`
	ProjectID   string `json:"project_id"`
	ProjectName string `json:"project_name"`
}

func (s *Service) Invite(ctx context.Context, actor acl.Principal, projectID, username string) (Invitation, error) {
	if strings.ContainsRune(projectID, 0) {
		return Invitation{}, ErrNotFound
	}

	var invitation Invitation
	err := s.repository.WithinTransaction(ctx, func(tx ProjectTransaction) error {
		// Serialize invitation creation, acceptance and revocation for this project.
		project, err := tx.LockProject(ctx, projectID)
		if err != nil {
			return err
		}
		if !acl.AllowedProject(actor, acl.InviteProjectMember, acl.ProjectAccess{OwnerID: project.OwnerSubject}) {
			return ErrNotFound
		}
		if !identity.ValidUsername(username) {
			return ErrInvalid
		}
		recipient, err := tx.FindInviteeID(ctx, username)
		if err != nil {
			return err
		}
		if recipient == project.OwnerID {
			return ErrInvitationConflict
		}
		id, err := tx.CreateInvitation(ctx, rand.Text(), project.ID, recipient)
		if err != nil {
			return err
		}
		invitation = Invitation{ID: id, ProjectID: project.ID, ProjectName: project.Name}
		return nil
	})
	return invitation, err
}

func (s *Service) ListInvitations(ctx context.Context, actor acl.Principal) ([]Invitation, error) {
	return s.repository.ListInvitations(ctx, actor.ID)
}

func (s *Service) AcceptInvitation(ctx context.Context, actor acl.Principal, id string) (string, error) {
	if strings.ContainsRune(id, 0) {
		return "", ErrNotFound
	}

	var projectID string
	err := s.repository.WithinTransaction(ctx, func(tx ProjectTransaction) error {
		if err := tx.LockProjectForInvitation(ctx, id, actor.ID); err != nil {
			return err
		}
		var err error
		projectID, err = tx.AcceptInvitation(ctx, id, actor.ID)
		return err
	})
	return projectID, err
}
