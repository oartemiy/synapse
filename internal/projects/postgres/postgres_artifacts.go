package postgres

import (
	"context"
	"errors"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/oartemiy/synapse/internal/acl"
	"github.com/oartemiy/synapse/internal/database"
	db "github.com/oartemiy/synapse/internal/database/sqlc"
	"github.com/oartemiy/synapse/internal/projects"
)

func fromStorage(row db.ProjectStorageConnection) projects.StorageConnection {
	return projects.StorageConnection{
		ID: database.FormatID(row.ID), BackendKey: row.BackendKey, Label: row.Label, Class: row.Class, IsDefault: row.IsDefault,
	}
}

func fromArtifact(row *db.Artifact) projects.ArtifactRecord {
	artifact := projects.Artifact{
		ID: database.FormatID(row.ID), ProjectID: database.FormatID(row.ProjectID),
		StorageID: database.FormatID(row.StorageID), Filename: row.Filename, SizeBytes: row.SizeBytes,
		CreatedAt: row.CreatedAt.Time,
	}
	return projects.ArtifactRecord{
		Artifact: artifact, ObjectKey: row.ObjectKey, Checksum: row.Sha256,
		CreatedBy: database.FormatID(row.CreatedBy), UploadKey: database.FormatID(row.UploadKey),
		Fingerprint: row.RequestFingerprint,
	}
}

func (r *postgresRepository) readArtifactProject(
	ctx context.Context, projectID, pageID, userID string,
	read func(*db.Queries) error,
) (projects.ProjectRelationship, error) {
	var relationship projects.ProjectRelationship
	err := pgx.BeginTxFunc(ctx, r.pool, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly}, func(tx pgx.Tx) error {
		queries := r.queries.WithTx(tx)
		project, err := queries.GetProjectRelationship(ctx, db.GetProjectRelationshipParams{
			ProjectID: database.ParseID(projectID), UserID: database.ParseID(userID),
		})
		if err != nil {
			return lookupError(err)
		}
		relationship = projects.ProjectRelationship{Project: fromRow(project.Project), Role: acl.ProjectRole(project.Role)}
		if relationship.OwnerID != userID && relationship.Role == "" {
			return projects.ErrNotFound
		}
		if pageID != "" {
			_, err := queries.GetPageRevision(ctx, db.GetPageRevisionParams{
				PageID: database.ParseID(pageID), ProjectID: database.ParseID(projectID),
			})
			if err != nil {
				return lookupError(err)
			}
		}
		return read(queries)
	})
	return relationship, err
}

func (r *postgresRepository) StorageConnections(ctx context.Context, projectID, userID string) (projects.ProjectRelationship, []projects.StorageConnection, error) {
	var items []projects.StorageConnection
	rel, err := r.readArtifactProject(ctx, projectID, "", userID, func(q *db.Queries) error {
		rows, err := q.ListStorageConnections(ctx, database.ParseID(projectID))
		if err != nil {
			return err
		}
		items = make([]projects.StorageConnection, 0, len(rows))
		for _, row := range rows {
			items = append(items, fromStorage(row))
		}
		return nil
	})
	return rel, items, err
}

func (r *postgresRepository) ListArtifactRecords(
	ctx context.Context, projectID, pageID, userID string, before projects.Cursor, limit int32,
) (projects.ProjectRelationship, []projects.ArtifactItem, error) {
	var items []projects.ArtifactItem
	project := database.ParseID(projectID)
	beforeID := database.ParseID(before.ID)
	beforeTime := pgtype.Timestamptz{Time: before.Time, Valid: beforeID.Valid}
	rel, err := r.readArtifactProject(ctx, projectID, pageID, userID, func(q *db.Queries) error {
		if pageID != "" {
			rows, err := q.ListPageArtifacts(ctx, db.ListPageArtifactsParams{
				ProjectID: project, PageID: database.ParseID(pageID), BeforeID: beforeID, BeforeTime: beforeTime, PageLimit: limit,
			})
			if err != nil {
				return err
			}
			for i := range rows {
				row := &rows[i]
				a := fromArtifact(&row.Artifact).Artifact
				items = append(items, projects.ArtifactItem{Artifact: a, Cursor: projects.Cursor{ID: a.ID, Time: row.AttachedAt.Time}})
			}
			return nil
		}
		rows, err := q.ListArtifacts(ctx, db.ListArtifactsParams{
			ProjectID: project, BeforeID: beforeID, BeforeTime: beforeTime, PageLimit: limit,
		})
		if err != nil {
			return err
		}
		for i := range rows {
			a := fromArtifact(&rows[i]).Artifact
			items = append(items, projects.ArtifactItem{Artifact: a, Cursor: projects.Cursor{ID: a.ID, Time: a.CreatedAt}})
		}
		return nil
	})
	return rel, items, err
}

func (r *postgresRepository) ArtifactRelationship(ctx context.Context, projectID, artifactID, userID string) (projects.ArtifactRecord, projects.ProjectRelationship, string, error) {
	row, err := r.queries.GetArtifactRelationship(ctx, db.GetArtifactRelationshipParams{
		ProjectID: database.ParseID(projectID), ArtifactID: database.ParseID(artifactID), UserID: database.ParseID(userID),
	})
	rel := projects.ProjectRelationship{Project: projects.Project{OwnerID: database.FormatID(row.OwnerID)}, Role: acl.ProjectRole(row.Role)}
	return fromArtifact(&row.Artifact), rel, row.BackendKey, lookupError(err)
}

func findUpload(ctx context.Context, q *db.Queries, projectID pgtype.UUID, userID, key string) (projects.ArtifactRecord, error) {
	row, err := q.GetUpload(ctx, db.GetUploadParams{ProjectID: projectID, CreatedBy: database.ParseID(userID), UploadKey: database.ParseID(key)})
	return fromArtifact(&row), lookupError(err)
}

func (r *postgresRepository) FindUpload(ctx context.Context, projectID, userID, key string) (projects.ArtifactRecord, error) {
	return findUpload(ctx, r.queries, database.ParseID(projectID), userID, key)
}

func (tx *projectTransaction) FindUpload(ctx context.Context, userID, key string) (projects.ArtifactRecord, error) {
	return findUpload(ctx, tx.queries, tx.projectID, userID, key)
}

func selectStorage(ctx context.Context, q *db.Queries, projectID pgtype.UUID, id string) (projects.StorageConnection, error) {
	row, err := q.GetStorageConnection(ctx, db.GetStorageConnectionParams{ProjectID: projectID, ID: database.ParseID(id), UseDefault: id == ""})
	if id == "" && errors.Is(err, pgx.ErrNoRows) {
		return projects.StorageConnection{}, projects.ErrStorageSelection
	}
	return fromStorage(row), lookupError(err)
}

func (r *postgresRepository) SelectStorage(ctx context.Context, projectID, storageID string) (projects.StorageConnection, error) {
	return selectStorage(ctx, r.queries, database.ParseID(projectID), storageID)
}

func (tx *projectTransaction) SelectStorage(ctx context.Context, storageID string) (projects.StorageConnection, error) {
	return selectStorage(ctx, tx.queries, tx.projectID, storageID)
}

func (tx *projectTransaction) CreateArtifact(ctx context.Context, draft projects.ArtifactRecord) (projects.Artifact, error) {
	row, err := tx.queries.CreateArtifact(ctx, db.CreateArtifactParams{
		ProjectID: tx.projectID, StorageID: database.ParseID(draft.StorageID), ObjectKey: draft.ObjectKey,
		Filename: draft.Filename, SizeBytes: draft.SizeBytes, Sha256: draft.Checksum, CreatedBy: database.ParseID(draft.CreatedBy),
		UploadKey: database.ParseID(draft.UploadKey), RequestFingerprint: draft.Fingerprint,
	})
	return fromArtifact(&row).Artifact, err
}

func (tx *projectTransaction) AttachmentTargetsExist(ctx context.Context, pageID, artifactID string) (bool, error) {
	return tx.queries.AttachmentTargetsExist(ctx, db.AttachmentTargetsExistParams{
		ProjectID: tx.projectID, PageID: database.ParseID(pageID), ArtifactID: database.ParseID(artifactID),
	})
}

func (tx *projectTransaction) AttachArtifact(ctx context.Context, pageID, artifactID string) error {
	return tx.queries.AttachArtifact(ctx, db.AttachArtifactParams{
		ProjectID: tx.projectID, PageID: database.ParseID(pageID), ArtifactID: database.ParseID(artifactID),
	})
}
