package postgres

import (
	"context"
	"errors"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/oartemiy/synapse/internal/acl"
	"github.com/oartemiy/synapse/internal/database"
	db "github.com/oartemiy/synapse/internal/database/sqlc"
	"github.com/oartemiy/synapse/internal/projects"
)

func NewRepository(pool *pgxpool.Pool) projects.Repository {
	return &postgresRepository{pool: pool, queries: db.New(pool)}
}

type postgresRepository struct {
	pool    *pgxpool.Pool
	queries *db.Queries
}

type postgresTransaction struct {
	queries *db.Queries
}

var (
	_ projects.Repository            = (*postgresRepository)(nil)
	_ projects.InvitationTransaction = (*postgresTransaction)(nil)
)

func (r *postgresRepository) WithInvitationTransaction(ctx context.Context, run func(projects.InvitationTransaction) error) error {
	return r.withTransaction(ctx, func(tx *postgresTransaction) error {
		return run(tx)
	})
}

func (r *postgresRepository) withTransaction(ctx context.Context, run func(*postgresTransaction) error) error {
	return pgx.BeginFunc(ctx, r.pool, func(tx pgx.Tx) error {
		return run(&postgresTransaction{queries: r.queries.WithTx(tx)})
	})
}

func fromRow(row db.Project) projects.Project {
	return projects.Project{ID: database.FormatID(row.ID), Name: row.Name, OwnerID: database.FormatID(row.OwnerID), CreatedAt: row.CreatedAt.Time}
}

func (r *postgresRepository) Create(ctx context.Context, name, ownerID string) (projects.Project, error) {
	row, err := r.queries.CreateProject(ctx, db.CreateProjectParams{Name: name, OwnerID: database.ParseID(ownerID)})
	return fromRow(row), err
}

func (r *postgresRepository) ListRelationships(ctx context.Context, userID string) ([]projects.ProjectRelationship, error) {
	rows, err := r.queries.ListProjectRelationships(ctx, database.ParseID(userID))
	if err != nil {
		return nil, err
	}
	relationships := make([]projects.ProjectRelationship, 0, len(rows))
	for _, row := range rows {
		relationships = append(relationships, projects.ProjectRelationship{
			Project: fromRow(row.Project), Permission: acl.ProjectPermission(row.Permission),
		})
	}
	return relationships, nil
}

func (r *postgresRepository) GetRelationship(ctx context.Context, projectID, userID string) (projects.ProjectRelationship, error) {
	row, err := r.queries.GetProjectRelationship(ctx, db.GetProjectRelationshipParams{ProjectID: database.ParseID(projectID), UserID: database.ParseID(userID)})
	if err != nil {
		return projects.ProjectRelationship{}, lookupError(err)
	}
	return projects.ProjectRelationship{
		Project: fromRow(row.Project), Permission: acl.ProjectPermission(row.Permission),
	}, nil
}

func (r *postgresRepository) UpdateMemberPermission(ctx context.Context, projectID, userID string, permission acl.ProjectPermission) error {
	count, err := r.queries.UpdateProjectPermission(ctx, db.UpdateProjectPermissionParams{
		ProjectID: database.ParseID(projectID), UserID: database.ParseID(userID), Permission: string(permission),
	})
	if err == nil && count == 0 {
		return projects.ErrNotFound
	}
	return err
}

func (tx *postgresTransaction) LockProject(ctx context.Context, projectID string) (projects.LockedProject, error) {
	row, err := tx.queries.LockProject(ctx, database.ParseID(projectID))
	if err != nil {
		return projects.LockedProject{}, lookupError(err)
	}
	return projects.LockedProject{ID: database.FormatID(row.ID), Name: row.Name, OwnerID: database.FormatID(row.OwnerID)}, nil
}

func (r *postgresRepository) RevokeAccess(ctx context.Context, projectID, userID string) error {
	return r.withTransaction(ctx, func(tx *postgresTransaction) error {
		if _, err := tx.LockProject(ctx, projectID); errors.Is(err, projects.ErrNotFound) {
			return nil
		} else if err != nil {
			return err
		}
		if err := tx.deleteInvitation(ctx, projectID, userID); err != nil {
			return err
		}
		return tx.deleteMembership(ctx, projectID, userID)
	})
}

func (tx *postgresTransaction) deleteMembership(ctx context.Context, projectID, userID string) error {
	return tx.queries.DeleteProjectMembership(ctx, db.DeleteProjectMembershipParams{ProjectID: database.ParseID(projectID), UserID: database.ParseID(userID)})
}

func lookupError(err error) error {
	if errors.Is(err, pgx.ErrNoRows) {
		return projects.ErrNotFound
	}
	return err
}
