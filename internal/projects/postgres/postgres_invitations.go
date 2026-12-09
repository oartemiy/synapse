package postgres

import (
	"context"
	"errors"

	"github.com/jackc/pgx/v5"

	"github.com/oartemiy/synapse/internal/acl"
	"github.com/oartemiy/synapse/internal/database"
	db "github.com/oartemiy/synapse/internal/database/sqlc"
	"github.com/oartemiy/synapse/internal/projects"
)

func (r *postgresRepository) ListInvitations(ctx context.Context, userID string) ([]projects.Invitation, error) {
	rows, err := r.queries.ListProjectInvitations(ctx, database.ParseID(userID))
	if err != nil {
		return nil, err
	}
	invitations := make([]projects.Invitation, 0, len(rows))
	for _, row := range rows {
		invitations = append(invitations, projects.Invitation{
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
		return "", projects.ErrInvitationConflict
	}
	return database.FormatID(invitationID), err
}

func (r *postgresRepository) GrantMembershipFromInvitation(ctx context.Context, invitationID, userID string, permission acl.ProjectPermission) (string, error) {
	id, inviteeID := database.ParseID(invitationID), database.ParseID(userID)
	var projectID string
	err := r.withTransaction(ctx, func(tx *postgresTransaction) error {
		if _, err := tx.queries.LockProjectForInvitation(ctx, db.LockProjectForInvitationParams{
			ID: id, InviteeID: inviteeID,
		}); err != nil {
			return lookupError(err)
		}
		acceptedProjectID, err := tx.queries.AcceptProjectInvitation(ctx, db.AcceptProjectInvitationParams{
			ID: id, InviteeID: inviteeID, Permission: string(permission),
		})
		projectID = database.FormatID(acceptedProjectID)
		return lookupError(err)
	})
	if err != nil {
		return "", err
	}
	return projectID, nil
}

func (tx *postgresTransaction) deleteInvitation(ctx context.Context, projectID, userID string) error {
	return tx.queries.DeleteProjectInvitation(ctx, db.DeleteProjectInvitationParams{ProjectID: database.ParseID(projectID), InviteeID: database.ParseID(userID)})
}
