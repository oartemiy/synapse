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
	ReadPage             ProjectAction = "read_page"
	EditPage             ProjectAction = "edit_page"
	ManageProjectMembers ProjectAction = "manage_project_members"
	RevokeProjectMember  ProjectAction = "revoke_project_member"
)

var projectActions = map[ProjectRole]map[ProjectAction]bool{
	Viewer: {ReadProject: true, ReadPage: true},
	Editor: {ReadProject: true, ReadPage: true, EditPage: true},
	owner: {
		ReadProject: true, ReadPage: true, EditPage: true,
		ManageProjectMembers: true, RevokeProjectMember: true,
	},
}

func ValidProjectRole(role ProjectRole) bool {
	return role == Viewer || role == Editor
}

func CanCreateProject(actor Principal) bool {
	return isPortalMember(actor)
}

func CanAccessProject(actor Principal, ownerID string, membership ProjectRole, action ProjectAction) bool {
	if !isPortalMember(actor) {
		return false
	}
	if action == RevokeProjectMember && CanRevokeAnyProjectMember(actor) {
		return true
	}
	if actor.ID == ownerID {
		return projectActions[owner][action]
	}
	return ValidProjectRole(membership) && projectActions[membership][action]
}

func CanRevokeAnyProjectMember(actor Principal) bool {
	return isAdmin(actor)
}

func CanConfirmLegacyProjectRead(actor Principal, userID string) bool {
	return isAdmin(actor) && actor.ID != userID
}
