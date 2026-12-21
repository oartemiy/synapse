package postgres

import (
	"cmp"
	"context"
	"errors"
	"math"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/oartemiy/synapse/internal/acl"
	"github.com/oartemiy/synapse/internal/database"
	db "github.com/oartemiy/synapse/internal/database/sqlc"
	"github.com/oartemiy/synapse/internal/projects"
)

func commentFromRow(c *db.Comment, username string) projects.Comment {
	return projects.Comment{ID: database.FormatID(c.ID), CreatedAt: c.CreatedAt.Time.UTC(), Author: projects.CommentAuthor{Username: username},
		CommentDraft: projects.CommentDraft{Text: c.Body, Revision: c.Revision.Int64, VersionNumber: c.VersionNumber.Int64}}
}

func (tx *projectTransaction) FindCommentRequest(ctx context.Context, userID, key string) (projects.CommentTarget, projects.Comment, error) {
	c, err := tx.queries.FindCommentRequest(ctx, db.FindCommentRequestParams{ProjectID: tx.projectID, AuthorID: database.ParseID(userID), RequestID: database.ParseID(key)})
	if err != nil {
		return projects.CommentTarget{}, projects.Comment{}, lookupError(err)
	}
	return projects.CommentTarget{ProjectID: database.FormatID(c.ProjectID), PageID: database.FormatID(c.PageID), ArtifactID: database.FormatID(c.ArtifactID)}, commentFromRow(&c, ""), nil
}

func (tx *projectTransaction) InsertComment(ctx context.Context, t projects.CommentTarget, userID, key string, d projects.CommentDraft) (projects.Comment, error) {
	c, err := tx.queries.InsertComment(ctx, db.InsertCommentParams{ProjectID: tx.projectID, PageID: database.ParseID(t.PageID), ArtifactID: database.ParseID(t.ArtifactID),
		AuthorID: database.ParseID(userID), RequestID: database.ParseID(key), Body: d.Text,
		Revision: pgtype.Int8{Int64: d.Revision, Valid: d.Revision > 0}, VersionNumber: pgtype.Int8{Int64: d.VersionNumber, Valid: d.VersionNumber > 0}})
	return commentFromRow(&c, ""), err
}

// Resolve the target and ACL before looking up even a single cursor in the same snapshot.
func discussionAccess(ctx context.Context, q *db.Queries, actor acl.Principal, t projects.CommentTarget) (projects.Discussion, error) {
	project := database.ParseID(t.ProjectID)
	if !project.Valid {
		return projects.Discussion{}, projects.ErrNotFound
	}
	if t.PageID != "" {
		row, err := q.GetPageRelationship(ctx, db.GetPageRelationshipParams{ProjectID: project, PageID: database.ParseID(t.PageID), UserID: database.ParseID(actor.ID)})
		if err != nil {
			return projects.Discussion{}, lookupError(err)
		}
		owner, role := database.FormatID(row.OwnerID), acl.ProjectRole(row.Role)
		if !acl.CanAccessProject(actor, owner, role, acl.ReadPage) {
			return projects.Discussion{}, projects.ErrNotFound
		}
		return projects.Discussion{Revision: row.Page.Revision, CanComment: acl.CanAccessProject(actor, owner, role, acl.CommentMaterial)}, nil
	}
	file, err := getArtifactRelationship(ctx, q, project, t.ArtifactID, "", actor.ID)
	if err != nil {
		return projects.Discussion{}, err
	}
	if !acl.ArtifactRights(actor, file.OwnerID, file.Role, file.Rule).Read {
		return projects.Discussion{}, projects.ErrNotFound
	}
	return projects.Discussion{VersionNumber: file.VersionNumber, CanComment: acl.CanAccessProject(actor, file.OwnerID, file.Role, acl.CommentMaterial)}, nil
}

func (r *postgresRepository) ReadDiscussion(ctx context.Context, actor acl.Principal, t projects.CommentTarget, w projects.CommentWindow) (projects.Discussion, error) {
	var result projects.Discussion
	err := r.readSnapshot(ctx, func(q *db.Queries) error {
		var err error
		result, err = discussionAccess(ctx, q, actor, t)
		if err != nil {
			return err
		}
		project, page, file := database.ParseID(t.ProjectID), database.ParseID(t.PageID), database.ParseID(t.ArtifactID)
		upper := int64(math.MaxInt64)
		if w.Before != "" || w.At != "" {
			upper, err = q.GetCommentPosition(ctx, db.GetCommentPositionParams{ProjectID: project, PageID: page, ArtifactID: file, ID: database.ParseID(cmp.Or(w.Before, w.At))})
			if errors.Is(err, pgx.ErrNoRows) {
				return projects.ErrInvalid
			}
			if err != nil {
				return err
			}
			if w.Before != "" {
				upper--
			}
		}
		result.Items = make([]projects.Comment, 0, w.Limit+1)
		if page.Valid {
			rows, err := q.ListPageComments(ctx, db.ListPageCommentsParams{ProjectID: project, PageID: page, UpperSeq: upper, PageLimit: w.Limit + 1})
			if err != nil {
				return err
			}
			for i := range rows {
				result.Items = append(result.Items, commentFromRow(&rows[i].Comment, rows[i].Username))
			}
		} else {
			rows, err := q.ListArtifactComments(ctx, db.ListArtifactCommentsParams{ProjectID: project, ArtifactID: file, UpperSeq: upper, PageLimit: w.Limit + 1})
			if err != nil {
				return err
			}
			for i := range rows {
				result.Items = append(result.Items, commentFromRow(&rows[i].Comment, rows[i].Username))
			}
		}
		return nil
	})
	return result, err
}
