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

func artifactMetadata(row *db.ArtifactVersion, createdAt pgtype.Timestamptz) projects.Artifact {
	return projects.Artifact{
		ID: database.FormatID(row.ArtifactID), ProjectID: database.FormatID(row.ProjectID),
		VersionID: database.FormatID(row.ID), VersionNumber: row.VersionNumber, VersionCreatedAt: row.CreatedAt.Time,
		StorageID: database.FormatID(row.StorageID), Filename: row.Filename, SizeBytes: row.SizeBytes,
		CreatedAt: createdAt.Time,
	}
}

func fromArtifactVersion(row *db.ArtifactVersion, createdAt pgtype.Timestamptz) projects.ArtifactRecord {
	return projects.ArtifactRecord{
		Artifact: artifactMetadata(row, createdAt), ObjectKey: row.ObjectKey,
		Checksum: row.Sha256, Fingerprint: row.RequestFingerprint,
	}
}

func (r *postgresRepository) readArtifactSnapshot(ctx context.Context, read func(*db.Queries) error) error {
	return pgx.BeginTxFunc(ctx, r.pool, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly}, func(tx pgx.Tx) error {
		return read(r.queries.WithTx(tx))
	})
}

func (r *postgresRepository) readArtifactProject(
	ctx context.Context, projectID, pageID, userID string,
	read func(*db.Queries) error,
) (projects.ProjectRelationship, error) {
	var relationship projects.ProjectRelationship
	err := r.readArtifactSnapshot(ctx, func(queries *db.Queries) error {
		project, err := getProjectRelationship(ctx, queries, projectID, userID)
		if err != nil {
			return err
		}
		relationship = project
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
				a := artifactMetadata(&row.ArtifactVersion, row.ArtifactCreatedAt)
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
			row := &rows[i]
			a := artifactMetadata(&row.ArtifactVersion, row.ArtifactCreatedAt)
			items = append(items, projects.ArtifactItem{Artifact: a, Cursor: projects.Cursor{ID: a.ID, Time: a.CreatedAt}})
		}
		return nil
	})
	return rel, items, err
}

func (r *postgresRepository) ArtifactRelationship(ctx context.Context, projectID, artifactID, versionID, userID string) (projects.ArtifactRelationship, error) {
	return getArtifactRelationship(ctx, r.queries, projectID, artifactID, versionID, userID)
}

func getArtifactRelationship(ctx context.Context, queries *db.Queries, projectID, artifactID, versionID, userID string) (projects.ArtifactRelationship, error) {
	version := database.ParseID(versionID)
	if versionID != "" && !version.Valid {
		return projects.ArtifactRelationship{}, projects.ErrNotFound
	}
	row, err := queries.GetArtifactRelationship(ctx, db.GetArtifactRelationshipParams{
		ProjectID: database.ParseID(projectID), ArtifactID: database.ParseID(artifactID), VersionID: version, UserID: database.ParseID(userID),
	})
	if err != nil {
		return projects.ArtifactRelationship{}, lookupError(err)
	}
	return projects.ArtifactRelationship{
		ArtifactRecord: fromArtifactVersion(&row.ArtifactVersion, row.ArtifactCreatedAt),
		OwnerID:        database.FormatID(row.OwnerID), Role: acl.ProjectRole(row.Role), BackendKey: row.BackendKey,
	}, nil
}

func (r *postgresRepository) ListArtifactVersions(
	ctx context.Context, projectID, artifactID, userID string, before int64, limit int32,
) (projects.ArtifactRelationship, []projects.Artifact, error) {
	var current projects.ArtifactRelationship
	var items []projects.Artifact
	err := r.readArtifactSnapshot(ctx, func(queries *db.Queries) error {
		var err error
		current, err = getArtifactRelationship(ctx, queries, projectID, artifactID, "", userID)
		if err != nil {
			return err
		}
		rows, err := queries.ListArtifactVersions(ctx, db.ListArtifactVersionsParams{
			ProjectID: database.ParseID(projectID), ArtifactID: database.ParseID(artifactID),
			BeforeVersion: pgtype.Int8{Int64: before, Valid: before > 0}, PageLimit: limit,
		})
		if err != nil {
			return err
		}
		items = make([]projects.Artifact, len(rows))
		for i := range rows {
			items[i] = artifactMetadata(&rows[i].ArtifactVersion, rows[i].ArtifactCreatedAt)
		}
		return nil
	})
	return current, items, err
}

func findUpload(ctx context.Context, q *db.Queries, projectID pgtype.UUID, userID, key string) (projects.ArtifactRecord, error) {
	row, err := q.GetUpload(ctx, db.GetUploadParams{ProjectID: projectID, CreatedBy: database.ParseID(userID), UploadKey: database.ParseID(key)})
	return fromArtifactVersion(&row.ArtifactVersion, row.ArtifactCreatedAt), lookupError(err)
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

func (tx *projectTransaction) PublishArtifactVersion(ctx context.Context, draft projects.ArtifactVersionDraft) (projects.Artifact, error) {
	artifactID := database.ParseID(draft.ArtifactID)
	if draft.ArtifactID == "" {
		created, err := tx.queries.CreateArtifact(ctx, tx.projectID)
		if err != nil {
			return projects.Artifact{}, err
		}
		artifactID = created.ID
	}
	row, err := tx.queries.CreateArtifactVersion(ctx, db.CreateArtifactVersionParams{
		ProjectID: tx.projectID, ArtifactID: artifactID, StorageID: database.ParseID(draft.StorageID), ObjectKey: draft.ObjectKey,
		Filename: draft.Filename, SizeBytes: draft.SizeBytes, Sha256: draft.Checksum, CreatedBy: database.ParseID(draft.CreatedBy),
		UploadKey: database.ParseID(draft.UploadKey), RequestFingerprint: draft.Fingerprint,
	})
	if err != nil {
		return projects.Artifact{}, lookupError(err)
	}
	return artifactMetadata(&row.ArtifactVersion, row.ArtifactCreatedAt), nil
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

func (tx *projectTransaction) MoveArtifact(ctx context.Context, previous projects.ArtifactRecord, storageID, objectKey string) (projects.Artifact, error) {
	row, err := tx.queries.MoveArtifact(ctx, db.MoveArtifactParams{
		ProjectID: tx.projectID, ArtifactID: database.ParseID(previous.ID), VersionID: database.ParseID(previous.VersionID),
		Source: database.ParseID(previous.StorageID), SourceKey: previous.ObjectKey,
		Destination: database.ParseID(storageID), DestinationKey: objectKey,
	})
	if errors.Is(err, pgx.ErrNoRows) {
		return projects.Artifact{}, projects.ErrMoveConflict
	}
	return artifactMetadata(&row, database.Timestamp(previous.CreatedAt)), err
}
