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
			ID: database.FormatID(row.ID), ProjectID: database.FormatID(row.ProjectID), ProjectName: row.ProjectName, Role: acl.ProjectRole(row.Role),
		})
	}
	return invitations, nil
}

func (tx *projectTransaction) FindInviteeID(ctx context.Context, username string) (string, error) {
	id, err := tx.queries.ProjectInviteeID(ctx, username)
	return database.FormatID(id), lookupError(err)
}

func (tx *projectTransaction) CreateInvitation(ctx context.Context, inviteeID string, role acl.ProjectRole) (string, error) {
	invitationID, err := tx.queries.CreateProjectInvitation(ctx, db.CreateProjectInvitationParams{
		ProjectID: tx.projectID, InviteeID: database.ParseID(inviteeID), Role: string(role),
	})
	if errors.Is(err, pgx.ErrNoRows) {
		return "", projects.ErrInvitationConflict
	}
	return database.FormatID(invitationID), err
}

func (r *postgresRepository) GrantMembershipFromInvitation(ctx context.Context, invitationID, userID string) (string, error) {
	id, inviteeID := database.ParseID(invitationID), database.ParseID(userID)
	var projectID string
	err := withProjectTransaction(ctx, r.pool, func(queries *db.Queries) error {
		if _, err := queries.LockProjectForInvitation(ctx, db.LockProjectForInvitationParams{
			ID: id, InviteeID: inviteeID,
		}); err != nil {
			return lookupError(err)
		}
		// Use a fresh snapshot after acquiring the project lock. A concurrent
		// revocation may have deleted the invitation while acceptance waited.
		accepted, err := queries.AcceptProjectInvitation(ctx, db.AcceptProjectInvitationParams{
			ID: id, InviteeID: inviteeID,
		})
		if err != nil {
			return lookupError(err)
		}
		projectID = database.FormatID(accepted.ProjectID)
		tx := projectTransaction{queries: queries, projectID: accepted.ProjectID}
		return tx.AppendEvent(ctx, projects.Event{Kind: acl.MemberJoined, ActorID: userID, SubjectUserID: database.FormatID(accepted.UserID), RoleAfter: acl.ProjectRole(accepted.Role)})
	})
	if err != nil {
		return "", err
	}
	return projectID, nil
}
