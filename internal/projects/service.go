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
		if acl.CanAccessProject(actor, row.OwnerID, row.Role, acl.ReadProject) {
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
	if !acl.CanAccessProject(actor, row.OwnerID, row.Role, acl.ReadProject) {
		return Project{}, ErrNotFound
	}
	return row.Project, nil
}

// ConfirmLegacyMemberRead preserves the old administrative permission=read
// request for existing members. A membership already grants reading.
func (s *Service) ConfirmLegacyMemberRead(ctx context.Context, actor acl.Principal, projectID, userID, permission string) error {
	if !acl.CanConfirmLegacyProjectRead(actor, userID) {
		return ErrForbidden
	}
	if permission != "read" || strings.ContainsRune(projectID, 0) || strings.ContainsRune(userID, 0) {
		return ErrInvalid
	}
	row, err := s.repository.GetRelationship(ctx, projectID, userID)
	if err != nil {
		return err
	}
	if !acl.ValidProjectRole(row.Role) {
		return ErrNotFound
	}
	return nil
}

func (s *Service) UpdateMemberRole(ctx context.Context, actor acl.Principal, projectID, userID string, role acl.ProjectRole) error {
	err := s.repository.WithLockedProject(ctx, projectID, func(project LockedProject, tx ProjectTransaction) error {
		if !acl.CanAccessProject(actor, project.OwnerID, "", acl.ManageProjectMembers) {
			return ErrForbidden
		}
		if !acl.ValidProjectRole(role) || userID == project.OwnerID {
			return ErrInvalid
		}
		return tx.UpdateMemberRole(ctx, userID, role)
	})
	if errors.Is(err, ErrProjectNotFound) {
		return ErrForbidden
	}
	return err
}

func (s *Service) RevokeMembership(ctx context.Context, actor acl.Principal, projectID, userID string) error {
	if strings.ContainsRune(projectID, 0) || strings.ContainsRune(userID, 0) {
		return ErrInvalid
	}
	err := s.repository.WithLockedProject(ctx, projectID, func(project LockedProject, tx ProjectTransaction) error {
		if !acl.CanAccessProject(actor, project.OwnerID, "", acl.RevokeProjectMember) {
			return ErrForbidden
		}
		return tx.RevokeAccess(ctx, userID)
	})
	if errors.Is(err, ErrProjectNotFound) {
		if acl.CanRevokeAnyProjectMember(actor) {
			return nil
		}
		return ErrForbidden
	}
	return err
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
