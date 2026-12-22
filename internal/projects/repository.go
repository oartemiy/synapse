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

// ArtifactVersionDraft contains the metadata for publishing one stored object.
type ArtifactVersionDraft struct {
	ArtifactID  string // Empty when publishing the first version of a new artifact.
	StorageID   string
	ObjectKey   string
	Filename    string
	SizeBytes   int64
	Checksum    []byte
	CreatedBy   string
	UploadKey   string
	Fingerprint []byte
}

type ArtifactRelationship struct {
	Rule acl.FileAccess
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
	GuestOptions(ctx context.Context, actor acl.Principal, projectID, pageID string) (GuestLinkOption, error)
	GuestLinks(ctx context.Context, actor acl.Principal, projectID, before string) (GuestHistory, error)
	GuestPage(ctx context.Context, hash string) (PublishedPage, error)
	GuestFile(ctx context.Context, hash, versionID string) (PublishedFileLocation, error)

	SearchMaterials(ctx context.Context, projectID, userID string, query SearchQuery) (ProjectRelationship, []SearchItem, error)
	ReadDiscussion(ctx context.Context, actor acl.Principal, target CommentTarget, window CommentWindow) (Discussion, error)
	ListProjectEvents(ctx context.Context, projectID, userID, cursor string, limit int32) (ProjectRelationship, []ActivityItem, error)
	ListPublicationOptions(ctx context.Context, projectID string) ([]PublicationOption, error)
	ListPublications(ctx context.Context, beforeID string, limit int32) ([]Publication, error)
	ListProjectPublications(ctx context.Context, projectID, beforeID string, limit int32) ([]ManagedPublication, error)
	GetPublication(ctx context.Context, publicationID string) (PublicationSnapshot, error)
	GetPublishedFile(ctx context.Context, publicationID, pageID, versionID string) (PublishedFileLocation, error)

	StorageConnections(ctx context.Context, projectID, userID string) (ProjectRelationship, []StorageConnection, error)
	ListFilePermissions(ctx context.Context, projectID, artifactID string) ([]ArtifactPermission, error)
	ListArtifactRecords(ctx context.Context, projectID, pageID, userID string, before Cursor, limit int32) (ProjectRelationship, []ArtifactItem, error)
	ArtifactRelationship(ctx context.Context, projectID, artifactID, versionID, userID string) (ArtifactRelationship, error)
	ListArtifactVersions(ctx context.Context, projectID, artifactID, userID string, before int64, limit int32) (ArtifactRelationship, []Artifact, error)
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
	CreateGuestLink(ctx context.Context, owner, key, hash string, selection GuestSelection) (IssuedGuestLink, error)
	RevokeGuestLink(ctx context.Context, id string) error
	CommentWriter
	AppendEvent(ctx context.Context, event Event) error
	MemberFileRule(ctx context.Context, artifactID, userID string) (acl.ProjectRole, acl.FileAccess, error)
	MarkArtifactDeleted(ctx context.Context, artifactID string) error
	CurrentArtifact(ctx context.Context, artifactID, userID string) (ArtifactRelationship, error)
	SetFilePermission(ctx context.Context, artifactID, userID string, access acl.FileAccess) error
	UpdateArtifactDetails(ctx context.Context, artifactID, name, description string) error
	CreatePublication(ctx context.Context, publisherID string, pages []PublicationSelection) (Publication, error)
	RevokePublication(ctx context.Context, publicationID string) (bool, error)

	FindUpload(ctx context.Context, userID, key string) (ArtifactRecord, error)
	SelectStorage(ctx context.Context, storageID string) (StorageConnection, error)
	PublishArtifactVersion(ctx context.Context, draft ArtifactVersionDraft) (Artifact, error)
	MoveArtifact(ctx context.Context, previous ArtifactRecord, storageID, objectKey string) error
	AttachArtifact(ctx context.Context, pageID, artifactID string) error

	MemberRole(ctx context.Context, userID string) (acl.ProjectRole, error)
	CreatePage(ctx context.Context, draft PageDraft) (Page, error)
	PageEditState(ctx context.Context, pageID string, draft PageDraft) (revision int64, changed bool, err error)
	PageRevision(ctx context.Context, pageID string) (int64, error)
	UpdatePage(ctx context.Context, pageID string, draft PageDraft, revision int64) (int64, error)
	FindInviteeID(ctx context.Context, username string) (string, error)
	CreateInvitation(ctx context.Context, inviteeID string, role acl.ProjectRole) (string, error)
	UpdateMemberRole(ctx context.Context, userID string, role acl.ProjectRole) error
	RevokeAccess(ctx context.Context, userID string) (acl.ProjectRole, error)
}
