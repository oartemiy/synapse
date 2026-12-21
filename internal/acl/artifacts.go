package acl

type FileAccess string

const (
	Inherit FileAccess = "inherit"
	View    FileAccess = "view"
	Edit    FileAccess = "edit"
	Deny    FileAccess = "deny"
)

// MemberFileAccess only applies to active memberships. The owner has no membership row.
func MemberFileAccess(role ProjectRole, rule FileAccess) FileAccess {
	if !ValidProjectRole(role) {
		return Deny
	}
	switch rule {
	case Inherit:
		if role == Editor {
			return Edit
		}
		return View
	case View, Edit:
		return rule
	default:
		return Deny
	}
}

type FileRights struct {
	Read, Comment, Edit, Manage, ChooseStorage, Move, Attach bool
}

// A member with an individual edit grant can upload to the default storage.
func (rights FileRights) CanUploadVersion(explicitStorage bool) bool {
	return rights.Edit && (!explicitStorage || rights.ChooseStorage)
}

func ArtifactRights(actor Principal, ownerID string, role ProjectRole, rule FileAccess) FileRights {
	if !CanAccessProject(actor, ownerID, role, ReadArtifact) {
		return FileRights{}
	}
	access := MemberFileAccess(role, rule)
	owner := actor.ID == ownerID
	if owner {
		access = Edit
	}
	if access == Deny {
		return FileRights{}
	}
	return FileRights{
		Read: true, Edit: access == Edit, Manage: owner,
		Comment:       CanAccessProject(actor, ownerID, role, CommentMaterial),
		ChooseStorage: access == Edit && CanAccessProject(actor, ownerID, role, UploadArtifact),
		Move:          access == Edit && CanAccessProject(actor, ownerID, role, MoveArtifact),
		Attach:        CanAccessProject(actor, ownerID, role, AttachArtifact),
	}
}
