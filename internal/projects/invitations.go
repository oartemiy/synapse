package projects

import (
	"context"
	"crypto/rand"
	"errors"
	"strings"

	"github.com/jackc/pgx/v5"

	"github.com/oartemiy/synapse/internal/acl"
	db "github.com/oartemiy/synapse/internal/database/sqlc"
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
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		q := s.queries.WithTx(tx)
		// Serialize invitation creation, acceptance and revocation for this project.
		project, err := q.LockProject(ctx, projectID)
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrNotFound
		}
		if err != nil {
			return err
		}
		if !acl.AllowedProject(actor, acl.InviteProjectMember, acl.ProjectAccess{OwnerID: project.OwnerID}) {
			return ErrNotFound
		}
		if !identity.ValidUsername(username) {
			return ErrInvalid
		}
		recipient, err := q.ProjectInviteeID(ctx, username)
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrNotFound
		}
		if err != nil {
			return err
		}
		if recipient == project.OwnerID {
			return ErrInvitationConflict
		}
		id, err := q.CreateProjectInvitation(ctx, db.CreateProjectInvitationParams{
			ID: rand.Text(), ProjectID: project.ID, InviteeID: recipient,
		})
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrInvitationConflict
		}
		if err != nil {
			return err
		}
		invitation = Invitation{ID: id, ProjectID: project.ID, ProjectName: project.Name}
		return nil
	})
	return invitation, err
}

func (s *Service) ListInvitations(ctx context.Context, actor acl.Principal) ([]Invitation, error) {
	items, err := s.queries.ListProjectInvitations(ctx, actor.ID)
	if err != nil {
		return nil, err
	}
	invitations := make([]Invitation, 0, len(items))
	for _, item := range items {
		invitations = append(invitations, Invitation(item))
	}
	return invitations, nil
}

func (s *Service) AcceptInvitation(ctx context.Context, actor acl.Principal, id string) (string, error) {
	if strings.ContainsRune(id, 0) {
		return "", ErrNotFound
	}

	var projectID string
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		q := s.queries.WithTx(tx)
		_, err := q.LockProjectForInvitation(ctx, db.LockProjectForInvitationParams{ID: id, InviteeID: actor.ID})
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrNotFound
		}
		if err != nil {
			return err
		}
		projectID, err = q.AcceptProjectInvitation(ctx, db.AcceptProjectInvitationParams{ID: id, InviteeID: actor.ID})
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrNotFound
		}
		return err
	})
	return projectID, err
}
