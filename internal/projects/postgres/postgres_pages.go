package postgres

import (
	"context"

	"github.com/oartemiy/synapse/internal/acl"
	"github.com/oartemiy/synapse/internal/database"
	db "github.com/oartemiy/synapse/internal/database/sqlc"
	"github.com/oartemiy/synapse/internal/projects"
)

func (r *postgresRepository) GetPageRelationship(ctx context.Context, pageID, userID string) (projects.PageRelationship, error) {
	row, err := r.queries.GetPageRelationship(ctx, db.GetPageRelationshipParams{
		PageID: database.ParseID(pageID), UserID: database.ParseID(userID),
	})
	if err != nil {
		return projects.PageRelationship{}, lookupError(err)
	}
	return projects.PageRelationship{
		Page: projects.Page{
			ID: database.FormatID(row.Page.ID), ProjectID: database.FormatID(row.Page.ProjectID),
			Title: row.Page.Title, Content: row.Page.Content,
		},
		OwnerID: database.FormatID(row.OwnerID), Role: acl.ProjectRole(row.Role),
	}, nil
}
