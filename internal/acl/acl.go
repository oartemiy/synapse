package acl

type Role string

const (
	Admin  Role = "admin"
	Member Role = "member"
)

type Action string

const (
	ReadProfile Action = "profile:read"
	CreateUser  Action = "user:create"
)

type Principal struct {
	ID   string
	Role Role
}

func Allowed(actor Principal, action Action, resourceID string) bool {
	if actor.ID == "" {
		return false
	}
	switch action {
	case ReadProfile:
		return actor.ID == resourceID && (actor.Role == Admin || actor.Role == Member)
	case CreateUser:
		return actor.Role == Admin
	default:
		return false
	}
}
