package projects

import (
	"context"

	"github.com/oartemiy/synapse/internal/acl"
)

type ProjectRelationship struct {
	Project
	Permission acl.ProjectPermission
}

type LockedProject struct {
	ID           string
	Name         string
	OwnerID      int32
	OwnerSubject string
}

type Repository interface {
	Create(ctx context.Context, id, name, ownerSubject string) (Project, error)
	ListRelationships(ctx context.Context, subject string) ([]ProjectRelationship, error)
	GetRelationship(ctx context.Context, projectID, subject string) (ProjectRelationship, error)
	UpdatePermission(ctx context.Context, projectID, subject string, permission acl.ProjectPermission) error
	ListInvitations(ctx context.Context, subject string) ([]Invitation, error)
	WithinTransaction(ctx context.Context, run func(ProjectTransaction) error) error
}

// ProjectTransaction is available only during the repository's transaction callback.
type ProjectTransaction interface {
	LockProject(ctx context.Context, projectID string) (LockedProject, error)
	FindInviteeID(ctx context.Context, username string) (int32, error)
	CreateInvitation(ctx context.Context, id, projectID string, inviteeID int32) (string, error)
	LockProjectForInvitation(ctx context.Context, invitationID, subject string) error
	AcceptInvitation(ctx context.Context, invitationID, subject string) (string, error)
	DeleteInvitation(ctx context.Context, projectID, subject string) error
	DeleteMembership(ctx context.Context, projectID, subject string) error
}
