package acl

type ProjectAction string

const (
	CreateProject           ProjectAction = "project:create"
	ReadProject             ProjectAction = "project:read"
	InviteProjectMember     ProjectAction = "project:invite"
	AssignProjectPermission ProjectAction = "project:permission:assign"
	RevokeProjectPermission ProjectAction = "project:permission:revoke"
)

type ProjectPermission string

const ProjectRead ProjectPermission = "read"

type ProjectAccess struct {
	OwnerID      string
	Permission   ProjectPermission
	TargetUserID string
}

func AllowedProject(actor Principal, action ProjectAction, access ProjectAccess) bool {
	if actor.ID == "" || (actor.Role != Admin && actor.Role != Member) {
		return false
	}
	switch action {
	case CreateProject:
		return true
	case ReadProject:
		return actor.ID == access.OwnerID || access.Permission == ProjectRead
	case InviteProjectMember:
		return actor.ID == access.OwnerID
	case AssignProjectPermission:
		return actor.Role == Admin && actor.ID != access.TargetUserID
	case RevokeProjectPermission:
		return actor.Role == Admin
	default:
		return false
	}
}
