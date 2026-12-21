package postgres

import (
	"cmp"
	"context"
	"strings"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/oartemiy/synapse/internal/acl"
	"github.com/oartemiy/synapse/internal/database"
	db "github.com/oartemiy/synapse/internal/database/sqlc"
	"github.com/oartemiy/synapse/internal/projects"
)

// PostgreSQL LIKE uses backslash as its default escape character.
var escapeLike = strings.NewReplacer(`\`, `\\`, "%", `\%`, "_", `\_`)

func (r *postgresRepository) SearchMaterials(ctx context.Context, projectID, userID string, query projects.SearchQuery) (projects.ProjectRelationship, []projects.SearchItem, error) {
	project := database.ParseID(projectID)
	pattern := "%" + escapeLike.Replace(query.Text) + "%"
	remaining := query.Limit + 1
	items := make([]projects.SearchItem, 0, remaining)
	rel, err := r.readProjectSnapshot(ctx, projectID, "", userID, func(q *db.Queries) error {
		before := database.ParseID(query.BeforeID)
		if query.BeforeKind != projects.SearchArtifact {
			pages, err := q.SearchPages(ctx, db.SearchPagesParams{
				ProjectID: project, Needle: query.Text, Pattern: pattern, BeforeID: before, PageLimit: remaining,
			})
			if err != nil {
				return err
			}
			for _, p := range pages {
				remaining--
				items = append(items, projects.SearchItem{Kind: projects.SearchPage, ID: database.FormatID(p.ID), Title: p.Title, Snippet: p.Snippet})
			}
			// A page cursor cannot constrain the subsequent file group.
			before = pgtype.UUID{}
		}
		if remaining == 0 {
			return nil
		}
		files, err := q.SearchArtifacts(ctx, db.SearchArtifactsParams{
			ProjectID: project, UserID: database.ParseID(userID), Pattern: pattern, BeforeID: before, PageLimit: remaining,
		})
		if err != nil {
			return err
		}
		for _, file := range files {
			items = append(items, projects.SearchItem{
				Kind: projects.SearchArtifact, ID: database.FormatID(file.ID),
				Title: cmp.Or(file.DisplayName, file.Filename), Filename: file.Filename, Rule: acl.FileAccess(file.Permission),
			})
		}
		return nil
	})
	return rel, items, err
}
