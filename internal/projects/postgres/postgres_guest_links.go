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

func (tx *projectTransaction) CreateGuestLink(ctx context.Context, owner, key, hash string, selection projects.GuestSelection) (projects.IssuedGuestLink, error) {
	by, request := database.ParseID(owner), database.ParseID(key)
	id, err := tx.queries.FindGuestLinkRequest(ctx, db.FindGuestLinkRequestParams{ProjectID: tx.projectID, CreatedBy: by, RequestID: request})
	if err == nil {
		return projects.IssuedGuestLink{ID: database.FormatID(id)}, projects.ErrGuestLinkExists
	}
	if !errors.Is(err, pgx.ErrNoRows) {
		return projects.IssuedGuestLink{}, err
	}
	revision, err := tx.PageRevision(ctx, selection.PageID)
	if err != nil {
		return projects.IssuedGuestLink{}, err
	}
	if revision != selection.Revision {
		return projects.IssuedGuestLink{}, projects.ErrPageConflict
	}
	pageID := database.ParseID(selection.PageID)
	row, err := tx.queries.CreateGuestLink(ctx, db.CreateGuestLinkParams{
		ProjectID: tx.projectID, PageID: pageID, Revision: revision, CreatedBy: by, RequestID: request,
		SecretHash: hash, TtlDays: selection.TTLDays,
	})
	if err != nil {
		return projects.IssuedGuestLink{}, err
	}
	if len(selection.VersionIDs) > 0 {
		if err := tx.captureGuestFiles(ctx, row.ID, pageID, selection.VersionIDs); err != nil {
			return projects.IssuedGuestLink{}, err
		}
	}
	return projects.IssuedGuestLink{ID: database.FormatID(row.ID), ExpiresAt: row.ExpiresAt.Time.UTC()}, nil
}

func (tx *projectTransaction) captureGuestFiles(ctx context.Context, link, page pgtype.UUID, versions []string) error {
	ids := make([]pgtype.UUID, len(versions))
	for i, v := range versions {
		ids[i] = database.ParseID(v)
	}
	counts, err := tx.queries.CaptureGuestFiles(ctx, db.CaptureGuestFilesParams{ProjectID: tx.projectID, PageID: page, LinkID: link, VersionIds: ids})
	if err != nil {
		return err
	}
	if counts.Matched != int64(len(ids)) {
		return projects.ErrNotFound
	}
	if counts.Inserted != counts.Matched {
		return projects.ErrMaterialChanged
	}
	return nil
}

func (tx *projectTransaction) RevokeGuestLink(ctx context.Context, id string) error {
	found, err := tx.queries.RevokeGuestLink(ctx, db.RevokeGuestLinkParams{ProjectID: tx.projectID, LinkID: database.ParseID(id)})
	if err == nil && !found {
		return projects.ErrNotFound
	}
	return err
}

func (r *postgresRepository) readGuestManagement(ctx context.Context, actor acl.Principal, projectID string, read func(*db.Queries) error) error {
	return r.readSnapshot(ctx, func(q *db.Queries) error {
		rel, err := getProjectRelationship(ctx, q, projectID, actor.ID)
		if err != nil {
			return err
		}
		if !acl.CanAccessProject(actor, rel.OwnerID, rel.Role, acl.ManageGuestLinks) {
			return projects.ErrForbidden
		}
		return read(q)
	})
}

func (r *postgresRepository) GuestOptions(ctx context.Context, actor acl.Principal, projectID, pageID string) (projects.GuestLinkOption, error) {
	var out projects.GuestLinkOption
	err := r.readGuestManagement(ctx, actor, projectID, func(q *db.Queries) error {
		p, id := database.ParseID(projectID), database.ParseID(pageID)
		row, err := q.GuestLinkPage(ctx, db.GuestLinkPageParams{ProjectID: p, ID: id})
		if err != nil {
			return lookupError(err)
		}
		files, err := q.GuestLinkOptions(ctx, db.GuestLinkOptionsParams{ProjectID: p, PageID: id})
		if err != nil {
			return err
		}
		out = projects.GuestLinkOption{Title: row.Title, Content: row.Content, Revision: row.Revision}
		for _, f := range files {
			out.Files = append(out.Files, snapshotFile(f.ID, f.Filename, f.VersionNumber, f.SizeBytes))
		}
		return nil
	})
	return out, err
}

func (r *postgresRepository) GuestLinks(ctx context.Context, actor acl.Principal, projectID, before string) (projects.GuestHistory, error) {
	var out projects.GuestHistory
	err := r.readGuestManagement(ctx, actor, projectID, func(q *db.Queries) error {
		p := database.ParseID(projectID)
		rows, err := q.ListGuestLinks(ctx, db.ListGuestLinksParams{ProjectID: p, BeforeID: database.ParseID(before), PageLimit: projects.GuestHistorySize + 1})
		if err != nil {
			return err
		}
		out = guestHistoryPage(rows)
		if len(out.Items) == 0 {
			return nil
		}
		ids := make([]pgtype.UUID, len(out.Items))
		byID := make(map[pgtype.UUID]*projects.ManagedGuestLink, len(ids))
		for i := range ids {
			ids[i] = rows[i].ID
			byID[ids[i]] = &out.Items[i]
		}
		files, err := q.ListManagedGuestFiles(ctx, db.ListManagedGuestFilesParams{ProjectID: p, LinkIds: ids})
		if err != nil {
			return err
		}
		for _, f := range files {
			link := byID[f.LinkID]
			link.Files = append(link.Files, projects.GuestFileInfo{
				Filename: f.Filename, VersionNumber: f.VersionNumber, Deleted: f.Deleted,
			})
		}
		return nil
	})
	return out, err
}

func guestHistoryPage(rows []db.ListGuestLinksRow) projects.GuestHistory {
	var history projects.GuestHistory
	if len(rows) > projects.GuestHistorySize {
		rows = rows[:projects.GuestHistorySize]
		history.NextBefore = database.FormatID(rows[len(rows)-1].ID)
	}
	history.Items = make([]projects.ManagedGuestLink, len(rows))
	for i := range rows {
		row := &rows[i]
		item := &history.Items[i]
		item.ID = database.FormatID(row.ID)
		item.Title = row.Title
		item.Revision = row.SourceRevision
		item.CreatedAt = row.CreatedAt.Time.UTC()
		item.ExpiresAt = row.ExpiresAt.Time.UTC()
		item.Status = row.Status
		item.Files = []projects.GuestFileInfo{}
		if row.RevokedAt.Valid {
			at := row.RevokedAt.Time.UTC()
			item.RevokedAt = &at
		}
	}
	return history
}

// Authorization and the entire selection observe the same snapshot. Never open storage here.
func (r *postgresRepository) readGuest(ctx context.Context, hash string, read func(*db.Queries, db.GuestLinkAccessRow) error) error {
	return r.readSnapshot(ctx, func(q *db.Queries) error {
		g, err := q.GuestLinkAccess(ctx, hash)
		if err != nil {
			return lookupError(err)
		}
		if !projects.GuestLinkActive(g.CheckedAt.Time, g.ExpiresAt.Time, g.RevokedAt.Valid) {
			return projects.ErrNotFound
		}
		return read(q, g)
	})
}

func (r *postgresRepository) GuestPage(ctx context.Context, hash string) (projects.PublishedPage, error) {
	var out projects.PublishedPage
	err := r.readGuest(ctx, hash, func(q *db.Queries, g db.GuestLinkAccessRow) error {
		page, err := q.GuestLinkSnapshot(ctx, db.GuestLinkSnapshotParams{ProjectID: g.ProjectID, ID: g.ID, PageID: g.PageID})
		if err != nil {
			return lookupError(err)
		}
		files, err := q.ListGuestFiles(ctx, db.ListGuestFilesParams{ProjectID: g.ProjectID, LinkID: g.ID, PageID: g.PageID})
		if err != nil {
			return err
		}
		out.Title, out.Content = page.Title, page.Content
		for _, f := range files {
			out.Files = append(out.Files, snapshotFile(f.ID, f.Filename, f.VersionNumber, f.SizeBytes))
		}
		return nil
	})
	return out, err
}

func (r *postgresRepository) GuestFile(ctx context.Context, hash, versionID string) (projects.PublishedFileLocation, error) {
	var out projects.PublishedFileLocation
	err := r.readGuest(ctx, hash, func(q *db.Queries, g db.GuestLinkAccessRow) error {
		v, err := q.GuestFileLocation(ctx, db.GuestFileLocationParams{ProjectID: g.ProjectID, LinkID: g.ID, PageID: g.PageID, VersionID: database.ParseID(versionID)})
		if err != nil {
			return lookupError(err)
		}
		out = projects.PublishedFileLocation{
			PublishedFile: snapshotFile(v.ID, v.Filename, v.VersionNumber, v.SizeBytes),
			BackendKey:    v.BackendKey, ObjectKey: v.ObjectKey,
		}
		return nil
	})
	return out, err
}
