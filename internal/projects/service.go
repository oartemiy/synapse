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
	ErrNotFound  = errors.New("project or account not found")
)

type Project struct {
	ID        string    `json:"id"`
	Name      string    `json:"name"`
	OwnerID   string    `json:"owner_id"`
	CreatedAt time.Time `json:"created_at"`
}

type Service struct {
	repository Repository
}

func NewWithRepository(repository Repository) *Service {
	return &Service{repository: repository}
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
		if acl.CanReadProject(actor, row.OwnerID, row.Permission) {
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
	if !acl.CanReadProject(actor, row.OwnerID, row.Permission) {
		return Project{}, ErrNotFound
	}
	return row.Project, nil
}

func (s *Service) UpdateMemberPermission(ctx context.Context, actor acl.Principal, projectID, userID string, permission acl.ProjectPermission) error {
	if !acl.CanUpdateProjectPermission(actor, userID) {
		return ErrForbidden
	}
	if permission != acl.ProjectRead || strings.ContainsRune(projectID, 0) || strings.ContainsRune(userID, 0) {
		return ErrInvalid
	}
	return s.repository.UpdateMemberPermission(ctx, projectID, userID, permission)
}

func (s *Service) RevokePermission(ctx context.Context, actor acl.Principal, projectID, userID string) error {
	if !acl.CanRevokeProjectAccess(actor) {
		return ErrForbidden
	}
	if strings.ContainsRune(projectID, 0) || strings.ContainsRune(userID, 0) {
		return ErrInvalid
	}
	return s.repository.RevokeAccess(ctx, projectID, userID)
}
