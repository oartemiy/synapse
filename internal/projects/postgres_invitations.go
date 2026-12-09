package projects

import (
	"context"
	"errors"

	"github.com/jackc/pgx/v5"

	db "github.com/oartemiy/synapse/internal/database/sqlc"
)

func (r *postgresRepository) ListInvitations(ctx context.Context, subject string) ([]Invitation, error) {
	rows, err := r.queries.ListProjectInvitations(ctx, subject)
	if err != nil {
		return nil, err
	}
	invitations := make([]Invitation, 0, len(rows))
	for _, row := range rows {
		invitations = append(invitations, Invitation(row))
	}
	return invitations, nil
}

func (tx *postgresTransaction) FindInviteeID(ctx context.Context, username string) (int32, error) {
	id, err := tx.queries.ProjectInviteeID(ctx, username)
	return id, lookupError(err)
}

func (tx *postgresTransaction) CreateInvitation(ctx context.Context, id, projectID string, inviteeID int32) (string, error) {
	invitationID, err := tx.queries.CreateProjectInvitation(ctx, db.CreateProjectInvitationParams{
		ID: id, ProjectID: projectID, InviteeID: inviteeID,
	})
	if errors.Is(err, pgx.ErrNoRows) {
		return "", ErrInvitationConflict
	}
	return invitationID, err
}

func (tx *postgresTransaction) LockProjectForInvitation(ctx context.Context, invitationID, subject string) error {
	_, err := tx.queries.LockProjectForInvitation(ctx, db.LockProjectForInvitationParams{ID: invitationID, Subject: subject})
	return lookupError(err)
}

func (tx *postgresTransaction) AcceptInvitation(ctx context.Context, invitationID, subject string) (string, error) {
	projectID, err := tx.queries.AcceptProjectInvitation(ctx, db.AcceptProjectInvitationParams{ID: invitationID, Subject: subject})
	return projectID, lookupError(err)
}

func (tx *postgresTransaction) DeleteInvitation(ctx context.Context, projectID, subject string) error {
	return tx.queries.DeleteProjectInvitation(ctx, db.DeleteProjectInvitationParams{ProjectID: projectID, Subject: subject})
}
