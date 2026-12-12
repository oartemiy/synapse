package acl

type Principal struct {
	ID string
}

func CanReadProfile(actor Principal, userID string) bool {
	return actor.ID != "" && actor.ID == userID
}
