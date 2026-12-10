package projects

import (
	"context"
	"errors"

	"github.com/oartemiy/synapse/internal/acl"
)

type ProjectRelationship struct {
	Project
	Role acl.ProjectRole
}

type PageRelationship struct {
	Page
	OwnerID string
	Role    acl.ProjectRole
}

// ErrProjectNotFound means WithLockedProject could not acquire a lock because the project does not exist.
var ErrProjectNotFound = errors.New("project not found")

type LockedProject struct {
	ID      string
	Name    string
	OwnerID string
}

type Repository interface {
	Create(ctx context.Context, name, ownerID string) (Project, error)
	ListRelationships(ctx context.Context, userID string) ([]ProjectRelationship, error)
	GetRelationship(ctx context.Context, projectID, userID string) (ProjectRelationship, error)
	GetPageRelationship(ctx context.Context, pageID, userID string) (PageRelationship, error)
	ListInvitations(ctx context.Context, userID string) ([]Invitation, error)
	// GrantMembershipFromInvitation consumes a pending invitation for inviteeID
	// and grants its role in the same transaction.
	GrantMembershipFromInvitation(ctx context.Context, invitationID, inviteeID string) (string, error)
	// WithLockedProject calls run only after locking projectID.
	WithLockedProject(ctx context.Context, projectID string, run func(LockedProject, MembershipTransaction) error) error
}

// MembershipTransaction operates on the project locked by WithLockedProject.
type MembershipTransaction interface {
	FindInviteeID(ctx context.Context, username string) (string, error)
	CreateInvitation(ctx context.Context, inviteeID string, role acl.ProjectRole) (string, error)
	UpdateMemberRole(ctx context.Context, userID string, role acl.ProjectRole) error
	RevokeAccess(ctx context.Context, userID string) error
}
