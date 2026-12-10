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

type projectMemberships struct {
	queries   *db.Queries
	projectID pgtype.UUID
}

var (
	_ projects.Repository            = (*postgresRepository)(nil)
	_ projects.MembershipTransaction = (*projectMemberships)(nil)
)

func (r *postgresRepository) WithLockedProject(
	ctx context.Context, projectID string, run func(projects.LockedProject, projects.MembershipTransaction) error,
) error {
	return r.withMembershipTransaction(ctx, func(queries *db.Queries) error {
		row, err := queries.LockProject(ctx, database.ParseID(projectID))
		if errors.Is(err, pgx.ErrNoRows) {
			return projects.ErrProjectNotFound
		}
		if err != nil {
			return err
		}

		project := projects.LockedProject{ID: database.FormatID(row.ID), Name: row.Name, OwnerID: database.FormatID(row.OwnerID)}
		return run(project, &projectMemberships{queries: queries, projectID: row.ID})
	})
}

func (r *postgresRepository) withMembershipTransaction(ctx context.Context, run func(*db.Queries) error) error {
	// The statement after acquiring the project lock must see changes committed by the prior holder.
	return pgx.BeginTxFunc(ctx, r.pool, pgx.TxOptions{IsoLevel: pgx.ReadCommitted}, func(tx pgx.Tx) error {
		return run(r.queries.WithTx(tx))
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
	row, err := r.queries.GetProjectRelationship(ctx, db.GetProjectRelationshipParams{ProjectID: database.ParseID(projectID), UserID: database.ParseID(userID)})
	if err != nil {
		return projects.ProjectRelationship{}, lookupError(err)
	}
	return projects.ProjectRelationship{
		Project: fromRow(row.Project), Role: acl.ProjectRole(row.Role),
	}, nil
}

func (tx *projectMemberships) UpdateMemberRole(ctx context.Context, userID string, role acl.ProjectRole) error {
	count, err := tx.queries.UpdateProjectMemberRole(ctx, db.UpdateProjectMemberRoleParams{
		ProjectID: tx.projectID, UserID: database.ParseID(userID), Role: string(role),
	})
	if err == nil && count == 0 {
		return projects.ErrNotFound
	}
	return err
}

func (tx *projectMemberships) RevokeAccess(ctx context.Context, userID string) error {
	id := database.ParseID(userID)
	if err := tx.queries.DeleteProjectInvitation(ctx, db.DeleteProjectInvitationParams{
		ProjectID: tx.projectID, InviteeID: id,
	}); err != nil {
		return err
	}
	return tx.queries.DeleteProjectMembership(ctx, db.DeleteProjectMembershipParams{
		ProjectID: tx.projectID, UserID: id,
	})
}

func lookupError(err error) error {
	if errors.Is(err, pgx.ErrNoRows) {
		return projects.ErrNotFound
	}
	return err
}
