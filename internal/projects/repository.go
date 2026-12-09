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
	ID      string
	Name    string
	OwnerID string
}

type Repository interface {
	Create(ctx context.Context, id, name, ownerID string) (Project, error)
	ListRelationships(ctx context.Context, userID string) ([]ProjectRelationship, error)
	GetRelationship(ctx context.Context, projectID, userID string) (ProjectRelationship, error)
	UpdatePermission(ctx context.Context, projectID, userID string, permission acl.ProjectPermission) error
	ListInvitations(ctx context.Context, userID string) ([]Invitation, error)
	WithinTransaction(ctx context.Context, run func(ProjectTransaction) error) error
}

// ProjectTransaction is available only during the repository's transaction callback.
type ProjectTransaction interface {
	LockProject(ctx context.Context, projectID string) (LockedProject, error)
	FindInviteeID(ctx context.Context, username string) (string, error)
	CreateInvitation(ctx context.Context, id, projectID, inviteeID string) (string, error)
	LockProjectForInvitation(ctx context.Context, invitationID, userID string) error
	AcceptInvitation(ctx context.Context, invitationID, userID string) (string, error)
	DeleteInvitation(ctx context.Context, projectID, userID string) error
	DeleteMembership(ctx context.Context, projectID, userID string) error
}
