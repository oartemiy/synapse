package acl

type ProjectPermission string

const ProjectRead ProjectPermission = "read"

func CanCreateProject(actor Principal) bool {
	return isPortalMember(actor)
}

func CanReadProject(actor Principal, ownerID string, membership ProjectPermission) bool {
	return isPortalMember(actor) && (actor.ID == ownerID || membership == ProjectRead)
}

func CanInviteProjectMember(actor Principal, ownerID string) bool {
	return isPortalMember(actor) && actor.ID == ownerID
}

func CanUpdateProjectPermission(actor Principal, userID string) bool {
	return isAdmin(actor) && actor.ID != userID
}

func CanRevokeProjectAccess(actor Principal) bool {
	return isAdmin(actor)
}
