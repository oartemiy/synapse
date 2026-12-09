package projects

import (
	"context"
	"errors"

	"github.com/jackc/pgx/v5"

	"github.com/oartemiy/synapse/internal/database"
	db "github.com/oartemiy/synapse/internal/database/sqlc"
)

func (r *postgresRepository) ListInvitations(ctx context.Context, userID string) ([]Invitation, error) {
	rows, err := r.queries.ListProjectInvitations(ctx, database.ParseUserID(userID))
	if err != nil {
		return nil, err
	}
	invitations := make([]Invitation, 0, len(rows))
	for _, row := range rows {
		invitations = append(invitations, Invitation(row))
	}
	return invitations, nil
}

func (tx *postgresTransaction) FindInviteeID(ctx context.Context, username string) (string, error) {
	id, err := tx.queries.ProjectInviteeID(ctx, username)
	return database.FormatUserID(id), lookupError(err)
}

func (tx *postgresTransaction) CreateInvitation(ctx context.Context, id, projectID, inviteeID string) (string, error) {
	invitationID, err := tx.queries.CreateProjectInvitation(ctx, db.CreateProjectInvitationParams{
		ID: id, ProjectID: projectID, InviteeID: database.ParseUserID(inviteeID),
	})
	if errors.Is(err, pgx.ErrNoRows) {
		return "", ErrInvitationConflict
	}
	return invitationID, err
}

func (tx *postgresTransaction) LockProjectForInvitation(ctx context.Context, invitationID, userID string) error {
	_, err := tx.queries.LockProjectForInvitation(ctx, db.LockProjectForInvitationParams{ID: invitationID, InviteeID: database.ParseUserID(userID)})
	return lookupError(err)
}

func (tx *postgresTransaction) AcceptInvitation(ctx context.Context, invitationID, userID string) (string, error) {
	projectID, err := tx.queries.AcceptProjectInvitation(ctx, db.AcceptProjectInvitationParams{ID: invitationID, InviteeID: database.ParseUserID(userID)})
	return projectID, lookupError(err)
}

func (tx *postgresTransaction) DeleteInvitation(ctx context.Context, projectID, userID string) error {
	return tx.queries.DeleteProjectInvitation(ctx, db.DeleteProjectInvitationParams{ProjectID: projectID, InviteeID: database.ParseUserID(userID)})
}
