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

type ProjectPagesRelationship struct {
	ProjectRelationship
	Pages []PageSummary
}

type PageRelationship struct {
	Page
	OwnerID string
	Role    acl.ProjectRole
}

type ArtifactRelationship struct {
	ArtifactRecord
	OwnerID    string
	Role       acl.ProjectRole
	BackendKey string
}

// ErrProjectNotFound means WithLockedProject could not acquire a lock because the project does not exist.
var ErrProjectNotFound = errors.New("project not found")

type LockedProject struct {
	ID      string
	Name    string
	OwnerID string
}

type Repository interface {
	StorageConnections(ctx context.Context, projectID, userID string) (ProjectRelationship, []StorageConnection, error)
	ListArtifactRecords(ctx context.Context, projectID, pageID, userID string, before Cursor, limit int32) (ProjectRelationship, []ArtifactItem, error)
	ArtifactRelationship(ctx context.Context, projectID, artifactID, userID string) (ArtifactRelationship, error)
	FindUpload(ctx context.Context, projectID, userID, key string) (ArtifactRecord, error)
	SelectStorage(ctx context.Context, projectID, storageID string) (StorageConnection, error)

	Create(ctx context.Context, name, ownerID string) (Project, error)
	ListRelationships(ctx context.Context, userID string) ([]ProjectRelationship, error)
	// GetRelationship returns a project only if the user owns it or has a membership.
	GetRelationship(ctx context.Context, projectID, userID string) (ProjectRelationship, error)
	ListProjectPages(ctx context.Context, projectID, userID string) (ProjectPagesRelationship, error)
	// GetPageRelationship scopes the lookup to expectedProjectID when it is supplied.
	GetPageRelationship(ctx context.Context, pageID, expectedProjectID, userID string) (PageRelationship, error)
	ListInvitations(ctx context.Context, userID string) ([]Invitation, error)
	// GrantMembershipFromInvitation consumes a pending invitation for inviteeID
	// and grants its role in the same transaction.
	GrantMembershipFromInvitation(ctx context.Context, invitationID, inviteeID string) (string, error)
	// WithLockedProject calls run only after locking projectID.
	WithLockedProject(ctx context.Context, projectID string, run func(LockedProject, ProjectTransaction) error) error
}

// ProjectTransaction operates on the project locked by WithLockedProject.
type ProjectTransaction interface {
	FindUpload(ctx context.Context, userID, key string) (ArtifactRecord, error)
	SelectStorage(ctx context.Context, storageID string) (StorageConnection, error)
	CreateArtifact(ctx context.Context, draft ArtifactRecord) (Artifact, error)
	AttachmentTargetsExist(ctx context.Context, pageID, artifactID string) (bool, error)
	AttachArtifact(ctx context.Context, pageID, artifactID string) error

	MemberRole(ctx context.Context, userID string) (acl.ProjectRole, error)
	CreatePage(ctx context.Context, draft PageDraft) (Page, error)
	PageRevision(ctx context.Context, pageID string) (int64, error)
	UpdatePage(ctx context.Context, pageID string, draft PageDraft, revision int64) error
	FindInviteeID(ctx context.Context, username string) (string, error)
	CreateInvitation(ctx context.Context, inviteeID string, role acl.ProjectRole) (string, error)
	UpdateMemberRole(ctx context.Context, userID string, role acl.ProjectRole) error
	RevokeAccess(ctx context.Context, userID string) error
}
