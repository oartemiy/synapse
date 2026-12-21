package postgres

import (
	"context"

	"github.com/jackc/pgx/v5"

	db "github.com/oartemiy/synapse/internal/database/sqlc"
	"github.com/oartemiy/synapse/internal/projects"
)

// Read permissions, cursors and results against one consistent database snapshot.
func (r *postgresRepository) readSnapshot(ctx context.Context, read func(*db.Queries) error) error {
	return pgx.BeginTxFunc(ctx, r.pool, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly}, func(tx pgx.Tx) error {
		return read(r.queries.WithTx(tx))
	})
}

func (r *postgresRepository) readProjectSnapshot(
	ctx context.Context, projectID, userID string,
	read func(*db.Queries) error,
) (projects.ProjectRelationship, error) {
	var relationship projects.ProjectRelationship
	err := r.readSnapshot(ctx, func(queries *db.Queries) error {
		project, err := getProjectRelationship(ctx, queries, projectID, userID)
		if err != nil {
			return err
		}
		relationship = project
		return read(queries)
	})
	return relationship, err
}
