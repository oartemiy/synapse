package acl

type Role string

const (
	Admin  Role = "admin"
	Member Role = "member"
)

type Principal struct {
	ID   string
	Role Role
}

func isPortalMember(actor Principal) bool {
	return actor.ID != "" && (actor.Role == Admin || actor.Role == Member)
}

func CanReadProfile(actor Principal, userID string) bool {
	return isPortalMember(actor) && actor.ID == userID
}

func isAdmin(actor Principal) bool {
	return actor.ID != "" && actor.Role == Admin
}

func CanCreateUser(actor Principal) bool {
	return isAdmin(actor)
}
