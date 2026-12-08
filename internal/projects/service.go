package projects

import (
	"context"
	"crypto/rand"
	"errors"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/oartemiy/synapse/internal/acl"
	db "github.com/oartemiy/synapse/internal/database/sqlc"
)

var (
	ErrForbidden = errors.New("forbidden")
	ErrInvalid   = errors.New("invalid project data")
	ErrNotFound  = errors.New("project or account not found")
)

type Project struct {
	ID        string    `json:"id"`
	Name      string    `json:"name"`
	OwnerID   string    `json:"owner_id"`
	CreatedAt time.Time `json:"created_at"`
}

type Service struct {
	pool    *pgxpool.Pool
	queries *db.Queries
}

func New(pool *pgxpool.Pool) *Service {
	return &Service{pool: pool, queries: db.New(pool)}
}

func fromRow(row db.Project) Project {
	return Project{ID: row.ID, Name: row.Name, OwnerID: row.OwnerID, CreatedAt: row.CreatedAt.Time}
}

func (s *Service) Create(ctx context.Context, actor acl.Principal, name string) (Project, error) {
	if !acl.AllowedProject(actor, acl.CreateProject, acl.ProjectAccess{}) {
		return Project{}, ErrForbidden
	}
	name = strings.TrimSpace(name)
	if name == "" || utf8.RuneCountInString(name) > 120 || strings.ContainsRune(name, 0) {
		return Project{}, ErrInvalid
	}
	row, err := s.queries.CreateProject(ctx, db.CreateProjectParams{ID: rand.Text(), Name: name, OwnerID: actor.ID})
	return fromRow(row), err
}

func (s *Service) List(ctx context.Context, actor acl.Principal) ([]Project, error) {
	rows, err := s.queries.ListProjectRelationships(ctx, actor.ID)
	if err != nil {
		return nil, err
	}
	visible := make([]Project, 0, len(rows))
	for _, row := range rows {
		if canRead(actor, row.Project, row.Permission) {
			visible = append(visible, fromRow(row.Project))
		}
	}
	return visible, nil
}

func (s *Service) Get(ctx context.Context, actor acl.Principal, id string) (Project, error) {
	if strings.ContainsRune(id, 0) {
		return Project{}, ErrNotFound
	}
	row, err := s.queries.GetProjectRelationship(ctx, db.GetProjectRelationshipParams{ProjectID: id, UserID: actor.ID})
	if errors.Is(err, pgx.ErrNoRows) {
		return Project{}, ErrNotFound
	}
	if err != nil {
		return Project{}, err
	}
	if !canRead(actor, row.Project, row.Permission) {
		return Project{}, ErrNotFound
	}
	return fromRow(row.Project), nil
}

func canRead(actor acl.Principal, row db.Project, permission string) bool {
	return acl.AllowedProject(actor, acl.ReadProject, acl.ProjectAccess{
		OwnerID: row.OwnerID, Permission: acl.ProjectPermission(permission),
	})
}

func (s *Service) AssignPermission(ctx context.Context, actor acl.Principal, projectID, userID string, permission acl.ProjectPermission) error {
	if !acl.AllowedProject(actor, acl.AssignProjectPermission, acl.ProjectAccess{TargetUserID: userID}) {
		return ErrForbidden
	}
	if permission != acl.ProjectRead || strings.ContainsRune(projectID, 0) || strings.ContainsRune(userID, 0) {
		return ErrInvalid
	}
	count, err := s.queries.UpdateProjectPermission(ctx, db.UpdateProjectPermissionParams{
		ProjectID: projectID, UserID: userID, Permission: string(permission),
	})
	if err == nil && count == 0 {
		return ErrNotFound
	}
	return err
}

func (s *Service) RevokePermission(ctx context.Context, actor acl.Principal, projectID, userID string) error {
	if !acl.AllowedProject(actor, acl.RevokeProjectPermission, acl.ProjectAccess{TargetUserID: userID}) {
		return ErrForbidden
	}
	if strings.ContainsRune(projectID, 0) || strings.ContainsRune(userID, 0) {
		return ErrInvalid
	}
	return pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		q := s.queries.WithTx(tx)
		if _, err := q.LockProject(ctx, projectID); errors.Is(err, pgx.ErrNoRows) {
			return nil
		} else if err != nil {
			return err
		}
		if err := q.DeleteProjectInvitation(ctx, db.DeleteProjectInvitationParams{ProjectID: projectID, InviteeID: userID}); err != nil {
			return err
		}
		return q.DeleteProjectMembership(ctx, db.DeleteProjectMembershipParams{ProjectID: projectID, UserID: userID})
	})
}
