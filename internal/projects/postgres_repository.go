package projects

import (
	"context"
	"errors"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/oartemiy/synapse/internal/acl"
	"github.com/oartemiy/synapse/internal/database"
	db "github.com/oartemiy/synapse/internal/database/sqlc"
)

func New(pool *pgxpool.Pool) *Service {
	return NewWithRepository(&postgresRepository{pool: pool, queries: db.New(pool)})
}

type postgresRepository struct {
	pool    *pgxpool.Pool
	queries *db.Queries
}

type postgresTransaction struct {
	queries *db.Queries
}

var (
	_ Repository         = (*postgresRepository)(nil)
	_ ProjectTransaction = (*postgresTransaction)(nil)
)

func (r *postgresRepository) WithinTransaction(ctx context.Context, run func(ProjectTransaction) error) error {
	return pgx.BeginFunc(ctx, r.pool, func(tx pgx.Tx) error {
		return run(&postgresTransaction{queries: r.queries.WithTx(tx)})
	})
}

func fromRow(row db.Project) Project {
	return Project{ID: database.FormatID(row.ID), Name: row.Name, OwnerID: database.FormatID(row.OwnerID), CreatedAt: row.CreatedAt.Time}
}

func (r *postgresRepository) Create(ctx context.Context, name, ownerID string) (Project, error) {
	row, err := r.queries.CreateProject(ctx, db.CreateProjectParams{Name: name, OwnerID: database.ParseID(ownerID)})
	return fromRow(row), err
}

func (r *postgresRepository) ListRelationships(ctx context.Context, userID string) ([]ProjectRelationship, error) {
	rows, err := r.queries.ListProjectRelationships(ctx, database.ParseID(userID))
	if err != nil {
		return nil, err
	}
	relationships := make([]ProjectRelationship, 0, len(rows))
	for _, row := range rows {
		relationships = append(relationships, ProjectRelationship{
			Project: fromRow(row.Project), Permission: acl.ProjectPermission(row.Permission),
		})
	}
	return relationships, nil
}

func (r *postgresRepository) GetRelationship(ctx context.Context, projectID, userID string) (ProjectRelationship, error) {
	row, err := r.queries.GetProjectRelationship(ctx, db.GetProjectRelationshipParams{ProjectID: database.ParseID(projectID), UserID: database.ParseID(userID)})
	if err != nil {
		return ProjectRelationship{}, lookupError(err)
	}
	return ProjectRelationship{
		Project: fromRow(row.Project), Permission: acl.ProjectPermission(row.Permission),
	}, nil
}

func (r *postgresRepository) UpdatePermission(ctx context.Context, projectID, userID string, permission acl.ProjectPermission) error {
	count, err := r.queries.UpdateProjectPermission(ctx, db.UpdateProjectPermissionParams{
		ProjectID: database.ParseID(projectID), UserID: database.ParseID(userID), Permission: string(permission),
	})
	if err == nil && count == 0 {
		return ErrNotFound
	}
	return err
}

func (tx *postgresTransaction) LockProject(ctx context.Context, projectID string) (LockedProject, error) {
	row, err := tx.queries.LockProject(ctx, database.ParseID(projectID))
	if err != nil {
		return LockedProject{}, lookupError(err)
	}
	return LockedProject{ID: database.FormatID(row.ID), Name: row.Name, OwnerID: database.FormatID(row.OwnerID)}, nil
}

func (tx *postgresTransaction) DeleteMembership(ctx context.Context, projectID, userID string) error {
	return tx.queries.DeleteProjectMembership(ctx, db.DeleteProjectMembershipParams{ProjectID: database.ParseID(projectID), UserID: database.ParseID(userID)})
}

func lookupError(err error) error {
	if errors.Is(err, pgx.ErrNoRows) {
		return ErrNotFound
	}
	return err
}
