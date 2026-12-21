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

func (r *postgresRepository) ListProjectPages(ctx context.Context, projectID, userID string) (projects.ProjectPagesRelationship, error) {
	rows, err := r.queries.ListProjectPages(ctx, db.ListProjectPagesParams{
		ProjectID: database.ParseID(projectID), UserID: database.ParseID(userID),
	})
	if err != nil {
		return projects.ProjectPagesRelationship{}, err
	}
	if len(rows) == 0 {
		return projects.ProjectPagesRelationship{}, projects.ErrNotFound
	}
	return projects.ProjectPagesRelationship{
		ProjectRelationship: projects.ProjectRelationship{
			Project: fromRow(rows[0].Project), Role: acl.ProjectRole(rows[0].Role),
		},
		Pages: pageSummaries(rows),
	}, nil
}

func pageSummaries(rows []db.ListProjectPagesRow) []projects.PageSummary {
	pages := make([]projects.PageSummary, 0, len(rows))
	for i := range rows {
		row := &rows[i]
		if row.PageID.Valid {
			pages = append(pages, projects.PageSummary{ID: database.FormatID(row.PageID), Title: row.PageTitle})
		}
	}
	return pages
}

func (r *postgresRepository) GetPageRelationship(ctx context.Context, pageID, expectedProjectID, userID string) (projects.PageRelationship, error) {
	projectID := database.ParseID(expectedProjectID)
	if expectedProjectID != "" && !projectID.Valid {
		return projects.PageRelationship{}, projects.ErrNotFound
	}
	row, err := r.queries.GetPageRelationship(ctx, db.GetPageRelationshipParams{
		PageID: database.ParseID(pageID), ProjectID: projectID, UserID: database.ParseID(userID),
	})
	if err != nil {
		return projects.PageRelationship{}, lookupError(err)
	}
	return projects.PageRelationship{
		Page: fromPageRow(row.Page), OwnerID: database.FormatID(row.OwnerID), Role: acl.ProjectRole(row.Role),
	}, nil
}

func (tx *projectTransaction) MemberRole(ctx context.Context, userID string) (acl.ProjectRole, error) {
	role, err := tx.queries.GetProjectMemberRole(ctx, db.GetProjectMemberRoleParams{
		ProjectID: tx.projectID, UserID: database.ParseID(userID),
	})
	if errors.Is(err, pgx.ErrNoRows) {
		return "", nil
	}
	return acl.ProjectRole(role), err
}

func (tx *projectTransaction) CreatePage(ctx context.Context, draft projects.PageDraft) (projects.Page, error) {
	row, err := tx.queries.CreatePage(ctx, db.CreatePageParams{
		ProjectID: tx.projectID, Title: draft.Title, Content: draft.Content,
	})
	return fromPageRow(row), err
}

func (tx *projectTransaction) PageRevision(ctx context.Context, pageID string) (int64, error) {
	revision, err := tx.queries.GetPageRevision(ctx, db.GetPageRevisionParams{
		ProjectID: tx.projectID, PageID: database.ParseID(pageID),
	})
	return revision, lookupError(err)
}

func (tx *projectTransaction) PageEditState(ctx context.Context, pageID string, draft projects.PageDraft) (revision int64, changed bool, err error) {
	row, err := tx.queries.PageEditState(ctx, db.PageEditStateParams{ProjectID: tx.projectID, PageID: database.ParseID(pageID), Title: draft.Title, Content: draft.Content})
	return row.Revision, row.Changed, lookupError(err)
}

func (tx *projectTransaction) UpdatePage(ctx context.Context, pageID string, draft projects.PageDraft, revision int64) (int64, error) {
	next, err := tx.queries.UpdatePage(ctx, db.UpdatePageParams{
		ProjectID: tx.projectID, PageID: database.ParseID(pageID),
		Title: draft.Title, Content: draft.Content, Revision: revision,
	})
	if errors.Is(err, pgx.ErrNoRows) {
		return 0, projects.ErrPageConflict
	}
	return next, err
}

func fromPageRow(row db.Page) projects.Page {
	return projects.Page{
		ID: database.FormatID(row.ID), ProjectID: database.FormatID(row.ProjectID),
		Title: row.Title, Content: row.Content, Revision: row.Revision,
	}
}
