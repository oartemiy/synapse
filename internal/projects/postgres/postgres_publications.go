package postgres

import (
	"context"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/oartemiy/synapse/internal/database"
	db "github.com/oartemiy/synapse/internal/database/sqlc"
	"github.com/oartemiy/synapse/internal/projects"
)

func snapshotFile(id pgtype.UUID, filename string, number, size int64) projects.PublishedFile {
	return projects.PublishedFile{VersionID: database.FormatID(id), Filename: filename, VersionNumber: number, SizeBytes: size}
}

func (r *postgresRepository) ListPublicationOptions(ctx context.Context, projectID string) ([]projects.PublicationOption, error) {
	rows, err := r.queries.ListPublicationOptions(ctx, database.ParseID(projectID))
	if err != nil {
		return nil, err
	}
	var pages []projects.PublicationOption
	for _, row := range rows {
		id := database.FormatID(row.PageID)
		if len(pages) == 0 || pages[len(pages)-1].ID != id {
			pages = append(pages, projects.PublicationOption{
				PageSummary: projects.PageSummary{ID: id, Title: row.Title}, Revision: row.Revision,
			})
		}
		if row.VersionID.Valid {
			page := &pages[len(pages)-1]
			page.Files = append(page.Files, snapshotFile(row.VersionID, row.Filename, row.VersionNumber, row.SizeBytes))
		}
	}
	return pages, nil
}

func (tx *projectTransaction) CreatePublication(ctx context.Context, publisherID string, pages []projects.PublicationSelection) (projects.Publication, error) {
	row, err := tx.queries.CreatePublication(ctx, db.CreatePublicationParams{
		ProjectID: tx.projectID, PublishedBy: database.ParseID(publisherID),
	})
	if err != nil {
		return projects.Publication{}, err
	}
	if err := tx.snapshotPublicationPages(ctx, row.ID, pages); err != nil {
		return projects.Publication{}, err
	}
	if err := tx.snapshotPublicationFiles(ctx, row.ID, pages); err != nil {
		return projects.Publication{}, err
	}
	return projects.Publication{ID: database.FormatID(row.ID), Title: row.Title, PublishedAt: row.PublishedAt.Time}, nil
}

func (tx *projectTransaction) snapshotPublicationPages(ctx context.Context, publicationID pgtype.UUID, pages []projects.PublicationSelection) error {
	pageIDs := make([]pgtype.UUID, len(pages))
	revisions := make([]int64, len(pages))
	for i, page := range pages {
		pageIDs[i] = database.ParseID(page.PageID)
		revisions[i] = page.Revision
	}
	statuses, err := tx.queries.SnapshotPublicationPages(ctx, db.SnapshotPublicationPagesParams{
		ProjectID: tx.projectID, PublicationID: publicationID, PageIds: pageIDs, Revisions: revisions,
	})
	if err != nil {
		return err
	}
	for _, status := range statuses {
		switch status {
		case "missing":
			return projects.ErrNotFound
		case "stale":
			return projects.ErrPageConflict
		}
	}
	return nil
}

func (tx *projectTransaction) snapshotPublicationFiles(ctx context.Context, publicationID pgtype.UUID, pages []projects.PublicationSelection) error {
	var pageIDs, versionIDs []pgtype.UUID
	for _, page := range pages {
		id := database.ParseID(page.PageID)
		for _, versionID := range page.VersionIDs {
			pageIDs = append(pageIDs, id)
			versionIDs = append(versionIDs, database.ParseID(versionID))
		}
	}
	if len(versionIDs) == 0 {
		return nil
	}
	count, err := tx.queries.SnapshotPublicationFiles(ctx, db.SnapshotPublicationFilesParams{
		ProjectID: tx.projectID, PublicationID: publicationID, SourcePageIds: pageIDs, VersionIds: versionIDs,
	})
	if err == nil && count != int64(len(versionIDs)) {
		return projects.ErrNotFound
	}
	return err
}

func (r *postgresRepository) ListPublications(ctx context.Context, beforeID string, limit int32) ([]projects.Publication, error) {
	rows, err := r.queries.ListPublications(ctx, db.ListPublicationsParams{BeforeID: database.ParseID(beforeID), PageLimit: limit})
	if err != nil {
		return nil, err
	}
	items := make([]projects.Publication, len(rows))
	for i, row := range rows {
		items[i] = projects.Publication{ID: database.FormatID(row.ID), Title: row.Title, PublishedAt: row.PublishedAt.Time}
	}
	return items, nil
}

func (r *postgresRepository) GetPublication(ctx context.Context, publicationID string) (projects.PublicationSnapshot, error) {
	id := database.ParseID(publicationID)
	publication, err := r.queries.GetPublication(ctx, id)
	if err != nil {
		return projects.PublicationSnapshot{}, lookupError(err)
	}
	pages, err := r.queries.ListPublishedPages(ctx, id)
	if err != nil {
		return projects.PublicationSnapshot{}, err
	}
	files, err := r.queries.ListPublishedFiles(ctx, id)
	if err != nil {
		return projects.PublicationSnapshot{}, err
	}
	filesByPage := make(map[pgtype.UUID][]projects.PublishedFile)
	for _, row := range files {
		filesByPage[row.PageID] = append(filesByPage[row.PageID], snapshotFile(row.VersionID, row.Filename, row.VersionNumber, row.SizeBytes))
	}
	snapshot := projects.PublicationSnapshot{
		Publication: projects.Publication{ID: database.FormatID(id), Title: publication.Title, PublishedAt: publication.PublishedAt.Time},
		Pages:       make([]projects.PublishedPage, len(pages)),
	}
	for i, row := range pages {
		snapshot.Pages[i] = projects.PublishedPage{
			PageSummary: projects.PageSummary{ID: database.FormatID(row.ID), Title: row.Title},
			Content:     row.Content, Files: filesByPage[row.ID],
		}
	}
	return snapshot, nil
}

func (r *postgresRepository) GetPublishedFile(ctx context.Context, publicationID, pageID, versionID string) (projects.PublishedFileLocation, error) {
	row, err := r.queries.GetPublishedFile(ctx, db.GetPublishedFileParams{
		PublicationID: database.ParseID(publicationID), PageID: database.ParseID(pageID), VersionID: database.ParseID(versionID),
	})
	if err != nil {
		return projects.PublishedFileLocation{}, lookupError(err)
	}
	return projects.PublishedFileLocation{
		PublishedFile: projects.PublishedFile{
			VersionID: database.FormatID(row.VersionID), Filename: row.Filename, SizeBytes: row.SizeBytes,
		},
		BackendKey: row.BackendKey, ObjectKey: row.ObjectKey,
	}, nil
}

func (r *postgresRepository) ListProjectPublications(ctx context.Context, projectID, beforeID string, limit int32) ([]projects.ManagedPublication, error) {
	rows, err := r.queries.ListProjectPublications(ctx, db.ListProjectPublicationsParams{
		ProjectID: database.ParseID(projectID), BeforeID: database.ParseID(beforeID), PageLimit: limit,
	})
	if err != nil {
		return nil, err
	}
	items := make([]projects.ManagedPublication, len(rows))
	for i, row := range rows {
		items[i].Publication = projects.Publication{ID: database.FormatID(row.ID), Title: row.Title, PublishedAt: row.PublishedAt.Time}
		if row.RevokedAt.Valid {
			items[i].RevokedAt = &row.RevokedAt.Time
		}
	}
	return items, nil
}

func (tx *projectTransaction) RevokePublication(ctx context.Context, publicationID string) (bool, error) {
	row, err := tx.queries.RevokePublication(ctx, db.RevokePublicationParams{
		ProjectID: tx.projectID, PublicationID: database.ParseID(publicationID),
	})
	if err == nil && !row.Found {
		return false, projects.ErrNotFound
	}
	return row.Changed, err
}
