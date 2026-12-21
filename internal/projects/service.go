package projects

import (
	"context"
	"errors"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/oartemiy/synapse/internal/acl"
)

var (
	ErrForbidden = errors.New("forbidden")
	ErrInvalid   = errors.New("invalid project data")
	ErrNotFound  = errors.New("project, page or account not found")
)

type Project struct {
	ID        string    `json:"id"`
	Name      string    `json:"name"`
	OwnerID   string    `json:"owner_id"`
	CreatedAt time.Time `json:"created_at"`
}

func (r ProjectRelationship) can(actor acl.Principal, action acl.ProjectAction) bool {
	return acl.CanAccessProject(actor, r.OwnerID, r.Role, action)
}

// Hide inaccessible resources and distinguish read-only access from absence.
func (r ProjectRelationship) require(actor acl.Principal, read, action acl.ProjectAction) error {
	if !r.can(actor, read) {
		return ErrNotFound
	}
	if !r.can(actor, action) {
		return ErrForbidden
	}
	return nil
}

type Service struct {
	repository Repository
	storage    map[string]BlobStore
}

func NewWithRepository(repository Repository) *Service {
	return NewWithStorage(repository, nil)
}

func NewWithStorage(repository Repository, storage map[string]BlobStore) *Service {
	return &Service{repository: repository, storage: storage}
}

func (s *Service) Create(ctx context.Context, actor acl.Principal, name string) (Project, error) {
	if !acl.CanCreateProject(actor) {
		return Project{}, ErrForbidden
	}
	name = strings.TrimSpace(name)
	if name == "" || utf8.RuneCountInString(name) > 120 || strings.ContainsRune(name, 0) {
		return Project{}, ErrInvalid
	}
	return s.repository.Create(ctx, name, actor.ID)
}

func (s *Service) List(ctx context.Context, actor acl.Principal) ([]Project, error) {
	rows, err := s.repository.ListRelationships(ctx, actor.ID)
	if err != nil {
		return nil, err
	}
	visible := make([]Project, 0, len(rows))
	for _, row := range rows {
		if row.can(actor, acl.ReadProject) {
			visible = append(visible, row.Project)
		}
	}
	return visible, nil
}

func (s *Service) Get(ctx context.Context, actor acl.Principal, id string) (Project, error) {
	if strings.ContainsRune(id, 0) {
		return Project{}, ErrNotFound
	}
	row, err := s.repository.GetRelationship(ctx, id, actor.ID)
	if err != nil {
		return Project{}, err
	}
	if !row.can(actor, acl.ReadProject) {
		return Project{}, ErrNotFound
	}
	return row.Project, nil
}

// withLockedProjectAccess reads membership after taking the lock used by membership changes.
func (s *Service) withLockedProjectAccess(ctx context.Context, actor acl.Principal, projectID string, read, write acl.ProjectAction, run func(ProjectTransaction, bool) error) error {
	err := s.repository.WithLockedProject(ctx, projectID, func(project LockedProject, tx ProjectTransaction) error {
		role, err := tx.MemberRole(ctx, actor.ID)
		if err != nil {
			return err
		}
		if !acl.CanAccessProject(actor, project.OwnerID, role, read) {
			return ErrNotFound
		}
		return run(tx, acl.CanAccessProject(actor, project.OwnerID, role, write))
	})
	if errors.Is(err, ErrProjectNotFound) {
		return ErrNotFound
	}
	return err
}
