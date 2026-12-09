package projects

import (
	"context"
	"crypto/rand"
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
	if !acl.AllowedProject(actor, acl.CreateProject, acl.ProjectAccess{}) {
		return Project{}, ErrForbidden
	}
	name = strings.TrimSpace(name)
	if name == "" || utf8.RuneCountInString(name) > 120 || strings.ContainsRune(name, 0) {
		return Project{}, ErrInvalid
	}
	return s.repository.Create(ctx, rand.Text(), name, actor.ID)
}

func (s *Service) List(ctx context.Context, actor acl.Principal) ([]Project, error) {
	rows, err := s.repository.ListRelationships(ctx, actor.ID)
	if err != nil {
		return nil, err
	}
	visible := make([]Project, 0, len(rows))
	for _, row := range rows {
		if canRead(actor, row.OwnerID, row.Permission) {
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
	if !canRead(actor, row.OwnerID, row.Permission) {
		return Project{}, ErrNotFound
	}
	return row.Project, nil
}

func canRead(actor acl.Principal, ownerSubject string, permission acl.ProjectPermission) bool {
	return acl.AllowedProject(actor, acl.ReadProject, acl.ProjectAccess{
		OwnerID: ownerSubject, Permission: permission,
	})
}

func (s *Service) AssignPermission(ctx context.Context, actor acl.Principal, projectID, userID string, permission acl.ProjectPermission) error {
	if !acl.AllowedProject(actor, acl.AssignProjectPermission, acl.ProjectAccess{TargetUserID: userID}) {
		return ErrForbidden
	}
	if permission != acl.ProjectRead || strings.ContainsRune(projectID, 0) || strings.ContainsRune(userID, 0) {
		return ErrInvalid
	}
	return s.repository.UpdatePermission(ctx, projectID, userID, permission)
}

func (s *Service) RevokePermission(ctx context.Context, actor acl.Principal, projectID, userID string) error {
	if !acl.AllowedProject(actor, acl.RevokeProjectPermission, acl.ProjectAccess{TargetUserID: userID}) {
		return ErrForbidden
	}
	if strings.ContainsRune(projectID, 0) || strings.ContainsRune(userID, 0) {
		return ErrInvalid
	}
	return s.repository.WithinTransaction(ctx, func(tx ProjectTransaction) error {
		if _, err := tx.LockProject(ctx, projectID); errors.Is(err, ErrNotFound) {
			return nil
		} else if err != nil {
			return err
		}
		if err := tx.DeleteInvitation(ctx, projectID, userID); err != nil {
			return err
		}
		return tx.DeleteMembership(ctx, projectID, userID)
	})
}
