package postgres

import (
	"context"
	"errors"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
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

type projectTransaction struct {
	queries   *db.Queries
	projectID pgtype.UUID
}

var (
	_ projects.Repository         = (*postgresRepository)(nil)
	_ projects.ProjectTransaction = (*projectTransaction)(nil)
)

func (r *postgresRepository) WithLockedProject(
	ctx context.Context, projectID string, run func(projects.LockedProject, projects.ProjectTransaction) error,
) error {
	return withProjectTransaction(ctx, r.pool, func(queries *db.Queries) error {
		row, err := queries.LockProject(ctx, database.ParseID(projectID))
		if errors.Is(err, pgx.ErrNoRows) {
			return projects.ErrProjectNotFound
		}
		if err != nil {
			return err
		}

		project := projects.LockedProject{ID: database.FormatID(row.ID), Name: row.Name, OwnerID: database.FormatID(row.OwnerID)}
		return run(project, &projectTransaction{queries: queries, projectID: row.ID})
	})
}

func withProjectTransaction(ctx context.Context, pool *pgxpool.Pool, run func(*db.Queries) error) error {
	// The statement after acquiring the project lock must see changes committed by the prior holder.
	return pgx.BeginTxFunc(ctx, pool, pgx.TxOptions{IsoLevel: pgx.ReadCommitted}, func(tx pgx.Tx) error {
		return run(db.New(tx))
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
			Project: fromRow(row.Project), Role: acl.ProjectRole(row.Role),
		})
	}
	return relationships, nil
}

func (r *postgresRepository) GetRelationship(ctx context.Context, projectID, userID string) (projects.ProjectRelationship, error) {
	return getProjectRelationship(ctx, r.queries, projectID, userID)
}

func getProjectRelationship(ctx context.Context, queries *db.Queries, projectID, userID string) (projects.ProjectRelationship, error) {
	row, err := queries.GetProjectRelationship(ctx, db.GetProjectRelationshipParams{ProjectID: database.ParseID(projectID), UserID: database.ParseID(userID)})
	if err != nil {
		return projects.ProjectRelationship{}, lookupError(err)
	}
	return projects.ProjectRelationship{
		Project: fromRow(row.Project), Role: acl.ProjectRole(row.Role),
	}, nil
}

func (tx *projectTransaction) UpdateMemberRole(ctx context.Context, userID string, role acl.ProjectRole) error {
	count, err := tx.queries.UpdateProjectMemberRole(ctx, db.UpdateProjectMemberRoleParams{
		ProjectID: tx.projectID, UserID: database.ParseID(userID), Role: string(role),
	})
	if err == nil && count == 0 {
		return projects.ErrNotFound
	}
	return err
}

func (tx *projectTransaction) RevokeAccess(ctx context.Context, userID string) (acl.ProjectRole, error) {
	id := database.ParseID(userID)
	if err := tx.queries.DeleteProjectInvitation(ctx, db.DeleteProjectInvitationParams{
		ProjectID: tx.projectID, InviteeID: id,
	}); err != nil {
		return "", err
	}
	role, err := tx.queries.DeleteProjectMembership(ctx, db.DeleteProjectMembershipParams{
		ProjectID: tx.projectID, UserID: id,
	})
	if errors.Is(err, pgx.ErrNoRows) {
		return "", nil
	}
	return acl.ProjectRole(role), err
}

func lookupError(err error) error {
	if errors.Is(err, pgx.ErrNoRows) {
		return projects.ErrNotFound
	}
	return err
}
