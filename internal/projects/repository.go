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
	Create(ctx context.Context, name, ownerID string) (Project, error)
	ListRelationships(ctx context.Context, userID string) ([]ProjectRelationship, error)
	GetRelationship(ctx context.Context, projectID, userID string) (ProjectRelationship, error)
	UpdateMemberPermission(ctx context.Context, projectID, userID string, permission acl.ProjectPermission) error
	ListInvitations(ctx context.Context, userID string) ([]Invitation, error)
	// GrantMembershipFromInvitation consumes a pending invitation for inviteeID
	// and grants membership in the same transaction.
	GrantMembershipFromInvitation(ctx context.Context, invitationID, inviteeID string, permission acl.ProjectPermission) (string, error)
	// RevokeAccess removes a pending invitation and membership atomically.
	// Revoking an absent project or relationship succeeds.
	RevokeAccess(ctx context.Context, projectID, userID string) error
	WithInvitationTransaction(ctx context.Context, run func(InvitationTransaction) error) error
}

// InvitationTransaction holds the project lock through authorization and insertion.
type InvitationTransaction interface {
	LockProject(ctx context.Context, projectID string) (LockedProject, error)
	FindInviteeID(ctx context.Context, username string) (string, error)
	CreateInvitation(ctx context.Context, projectID, inviteeID string) (string, error)
}
