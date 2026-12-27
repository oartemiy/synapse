package acl

type EventKind string

const (
	GitLabPush             EventKind = "gitlab.push"
	PageCreated            EventKind = "page.created"
	PageUpdated            EventKind = "page.updated"
	ArtifactAdded          EventKind = "artifact.added"
	ArtifactVersionAdded   EventKind = "artifact.version_added"
	ArtifactDetailsUpdated EventKind = "artifact.details_updated"
	ArtifactDeleted        EventKind = "artifact.deleted"
	PermissionGranted      EventKind = "permission.granted"
	PermissionChanged      EventKind = "permission.changed"
	PermissionRevoked      EventKind = "permission.revoked"
	PermissionReset        EventKind = "permission.reset"
	MemberJoined           EventKind = "member.joined"
	MemberRoleChanged      EventKind = "member.role_changed"
	MemberRevoked          EventKind = "member.revoked"
	PublicationCreated     EventKind = "publication.created"
	PublicationRevoked     EventKind = "publication.revoked"
)

// CanReadEvent mirrors ListProjectEvents. Current rights apply even to the author's own history.
func CanReadEvent(actor Principal, ownerID string, role ProjectRole, kind EventKind, rule FileAccess, deleted bool) bool {
	switch kind {
	case PageCreated, PageUpdated:
		return CanAccessProject(actor, ownerID, role, ReadPage)
	case GitLabPush, PublicationCreated, PublicationRevoked:
		return CanAccessProject(actor, ownerID, role, ReadProject)
	case MemberJoined, MemberRoleChanged, MemberRevoked:
		return CanAccessProject(actor, ownerID, role, ManageProjectMembers)
	case PermissionGranted, PermissionChanged, PermissionRevoked, PermissionReset, ArtifactDeleted:
		return ArtifactRights(actor, ownerID, role, rule).Manage
	case ArtifactAdded, ArtifactVersionAdded, ArtifactDetailsUpdated:
		rights := ArtifactRights(actor, ownerID, role, rule)
		return rights.Read && (!deleted || rights.Manage)
	default:
		return false
	}
}
