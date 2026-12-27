package postgres

import (
	"context"
	"errors"
	"math"
	"strconv"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/oartemiy/synapse/internal/acl"
	"github.com/oartemiy/synapse/internal/database"
	db "github.com/oartemiy/synapse/internal/database/sqlc"
	"github.com/oartemiy/synapse/internal/projects"
)

func (tx *projectTransaction) AppendEvent(ctx context.Context, e projects.Event) error {
	text := func(s string) pgtype.Text { return pgtype.Text{String: s, Valid: s != ""} }
	return tx.queries.InsertProjectEvent(ctx, db.InsertProjectEventParams{
		ProjectID: tx.projectID, Kind: string(e.Kind), ActorID: database.ParseID(e.ActorID),
		SubjectUserID: database.ParseID(e.SubjectUserID), PageID: database.ParseID(e.PageID),
		ArtifactID: database.ParseID(e.ArtifactID), PublicationID: database.ParseID(e.PublicationID),
		Revision:      pgtype.Int8{Int64: e.Revision, Valid: e.Revision != 0},
		VersionNumber: pgtype.Int8{Int64: e.VersionNumber, Valid: e.VersionNumber != 0},
		RuleBefore:    text(string(e.RuleBefore)), RuleAfter: text(string(e.RuleAfter)),
		RoleBefore: text(string(e.RoleBefore)), RoleAfter: text(string(e.RoleAfter)),
	})
}

func (r *postgresRepository) ListProjectEvents(ctx context.Context, projectID, userID, cursor string, limit int32) (projects.ProjectRelationship, []projects.ActivityItem, error) {
	var items []projects.ActivityItem
	project := database.ParseID(projectID)
	rel, err := r.readProjectSnapshot(ctx, projectID, userID, func(q *db.Queries) error {
		upper := int64(math.MaxInt64)
		if cursor != "" {
			// The anchor is only a position. It may have become invisible since the previous request.
			seq, err := q.GetEventPosition(ctx, db.GetEventPositionParams{ProjectID: project, EventID: database.ParseID(cursor)})
			if errors.Is(err, pgx.ErrNoRows) {
				return projects.ErrInvalid
			}
			if err != nil {
				return err
			}
			upper = seq - 1
		}
		rows, err := q.ListProjectEvents(ctx, db.ListProjectEventsParams{
			ProjectID: project, UserID: database.ParseID(userID), UpperSeq: upper, PageLimit: limit,
		})
		if err != nil {
			return err
		}
		items = make([]projects.ActivityItem, len(rows))
		for i := range rows {
			row := &rows[i]
			items[i] = projects.ActivityItem{
				Event: projects.Event{
					Kind: acl.EventKind(row.Kind), ActorID: database.FormatID(row.ActorID), PageID: database.FormatID(row.PageID),
					ArtifactID: database.FormatID(row.ArtifactID), PublicationID: database.FormatID(row.PublicationID),
					SubjectUserID: database.FormatID(row.SubjectUserID), Revision: row.Revision.Int64, VersionNumber: row.VersionNumber.Int64,
					RuleBefore: acl.FileAccess(row.RuleBefore.String), RuleAfter: acl.FileAccess(row.RuleAfter.String),
					RoleBefore: acl.ProjectRole(row.RoleBefore.String), RoleAfter: acl.ProjectRole(row.RoleAfter.String),
				},
				ActorName: row.ActorName, SubjectName: row.SubjectName, Cursor: database.FormatID(row.EventID),
				RecordedAt: row.RecordedAt.Time.UTC(), Rule: acl.FileAccess(row.FileRule), Deleted: row.DeletedAt.Valid,
			}
			switch {
			case row.GitlabID.Valid:
				items[i].Label = "GitLab #" + strconv.FormatInt(row.GitlabID.Int64, 10) + " " + row.GitlabRef.String
			case row.PageID.Valid:
				items[i].Label = row.PageTitle
			case row.ArtifactID.Valid:
				items[i].Label = row.FileLabel
			case row.SubjectUserID.Valid:
				items[i].Label = row.SubjectName
			}
		}
		return nil
	})
	return rel, items, err
}
