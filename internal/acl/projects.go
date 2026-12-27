package acl

type ProjectRole string

const (
	Viewer ProjectRole = "viewer"
	Editor ProjectRole = "editor"
	owner  ProjectRole = "owner"
)

type ProjectAction string

const (
	ReadProject          ProjectAction = "read_project"
	CommentMaterial      ProjectAction = "comment_material"
	ReadPage             ProjectAction = "read_page"
	EditPage             ProjectAction = "edit_page"
	ReadArtifact         ProjectAction = "read_artifact"
	UploadArtifact       ProjectAction = "upload_artifact"
	MoveArtifact         ProjectAction = "move_artifact"
	AttachArtifact       ProjectAction = "attach_artifact"
	PublishProject       ProjectAction = "publish_project"
	RevokePublication    ProjectAction = "revoke_publication"
	ManageGuestLinks     ProjectAction = "manage_guest_links"
	ManageRepository     ProjectAction = "manage_repository"
	ManageProjectMembers ProjectAction = "manage_project_members"
)

var projectActions = map[ProjectRole]map[ProjectAction]bool{
	Viewer: {ReadProject: true, ReadPage: true, ReadArtifact: true},
	Editor: {ReadProject: true, ReadPage: true, EditPage: true, CommentMaterial: true, ReadArtifact: true, UploadArtifact: true, MoveArtifact: true, AttachArtifact: true},
	owner: {
		ReadProject: true, ReadPage: true, EditPage: true, CommentMaterial: true,
		ReadArtifact: true, UploadArtifact: true, MoveArtifact: true, AttachArtifact: true,
		PublishProject: true, RevokePublication: true, ManageRepository: true, ManageProjectMembers: true, ManageGuestLinks: true,
	},
}

func ValidProjectRole(role ProjectRole) bool {
	return role == Viewer || role == Editor
}

func CanCreateProject(actor Principal) bool {
	return actor.ID != ""
}

func CanManageOwnProjectInvitations(actor Principal) bool {
	return actor.ID != ""
}

func CanAccessProject(actor Principal, ownerID string, membership ProjectRole, action ProjectAction) bool {
	if actor.ID == "" {
		return false
	}
	if actor.ID == ownerID {
		return projectActions[owner][action]
	}
	return ValidProjectRole(membership) && projectActions[membership][action]
}
