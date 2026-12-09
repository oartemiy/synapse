package projects

import (
	"context"
	"errors"

	"github.com/jackc/pgx/v5"

	"github.com/oartemiy/synapse/internal/database"
	db "github.com/oartemiy/synapse/internal/database/sqlc"
)

func (r *postgresRepository) ListInvitations(ctx context.Context, userID string) ([]Invitation, error) {
	rows, err := r.queries.ListProjectInvitations(ctx, database.ParseID(userID))
	if err != nil {
		return nil, err
	}
	invitations := make([]Invitation, 0, len(rows))
	for _, row := range rows {
		invitations = append(invitations, Invitation{
			ID: database.FormatID(row.ID), ProjectID: database.FormatID(row.ProjectID), ProjectName: row.ProjectName,
		})
	}
	return invitations, nil
}

func (tx *postgresTransaction) FindInviteeID(ctx context.Context, username string) (string, error) {
	id, err := tx.queries.ProjectInviteeID(ctx, username)
	return database.FormatID(id), lookupError(err)
}

func (tx *postgresTransaction) CreateInvitation(ctx context.Context, projectID, inviteeID string) (string, error) {
	invitationID, err := tx.queries.CreateProjectInvitation(ctx, db.CreateProjectInvitationParams{
		ProjectID: database.ParseID(projectID), InviteeID: database.ParseID(inviteeID),
	})
	if errors.Is(err, pgx.ErrNoRows) {
		return "", ErrInvitationConflict
	}
	return database.FormatID(invitationID), err
}

func (r *postgresRepository) AcceptInvitation(ctx context.Context, invitationID, userID string) (string, error) {
	id, inviteeID := database.ParseID(invitationID), database.ParseID(userID)
	var projectID string
	err := pgx.BeginFunc(ctx, r.pool, func(tx pgx.Tx) error {
		queries := r.queries.WithTx(tx)
		if _, err := queries.LockProjectForInvitation(ctx, db.LockProjectForInvitationParams{
			ID: id, InviteeID: inviteeID,
		}); err != nil {
			return lookupError(err)
		}
		acceptedProjectID, err := queries.AcceptProjectInvitation(ctx, db.AcceptProjectInvitationParams{
			ID: id, InviteeID: inviteeID,
		})
		projectID = database.FormatID(acceptedProjectID)
		return lookupError(err)
	})
	return projectID, err
}

func (tx *postgresTransaction) DeleteInvitation(ctx context.Context, projectID, userID string) error {
	return tx.queries.DeleteProjectInvitation(ctx, db.DeleteProjectInvitationParams{ProjectID: database.ParseID(projectID), InviteeID: database.ParseID(userID)})
}
