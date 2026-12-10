package postgres

import (
	"context"
	"errors"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/oartemiy/synapse/internal/database"
	db "github.com/oartemiy/synapse/internal/database/sqlc"
	"github.com/oartemiy/synapse/internal/projects"
)

var ErrStorageConflict = errors.New("storage connection or project default already exists with different settings")

// AttachStorage is an operator operation. It uses the same project lock as artifact publication.
func AttachStorage(ctx context.Context, pool *pgxpool.Pool, projectID string, connection projects.StorageConnection) (projects.StorageConnection, error) {
	q := db.New(pool)
	var attached projects.StorageConnection
	err := pgx.BeginFunc(ctx, pool, func(tx pgx.Tx) error {
		queries := q.WithTx(tx)
		project, err := queries.LockProject(ctx, database.ParseID(projectID))
		if err != nil {
			return lookupError(err)
		}
		existing, err := queries.GetStorageByBackend(ctx, db.GetStorageByBackendParams{ProjectID: project.ID, BackendKey: connection.BackendKey})
		if err == nil {
			attached = fromStorage(existing)
			if attached.Label != connection.Label || attached.Class != connection.Class || attached.IsDefault != connection.IsDefault {
				return ErrStorageConflict
			}
			return nil
		}
		if !errors.Is(err, pgx.ErrNoRows) {
			return err
		}
		created, err := queries.CreateStorageConnection(ctx, db.CreateStorageConnectionParams{
			ProjectID: project.ID, BackendKey: connection.BackendKey, Label: connection.Label, Class: connection.Class, IsDefault: connection.IsDefault,
		})
		var pgErr *pgconn.PgError
		if errors.As(err, &pgErr) && pgErr.Code == "23505" {
			return ErrStorageConflict
		}
		attached = fromStorage(created)
		return err
	})
	return attached, err
}

func ListStoredObjectKeys(ctx context.Context, pool *pgxpool.Pool, backendKey string) ([]string, error) {
	return db.New(pool).ListStoredObjectKeys(ctx, backendKey)
}
