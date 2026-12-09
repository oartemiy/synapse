package identity

import (
	"context"
	"errors"
	"regexp"

	"github.com/oartemiy/synapse/internal/acl"
)

var (
	ErrInput        = errors.New("username must contain 3–32 lowercase letters, digits or underscores, and password must contain 12–128 bytes")
	ErrDuplicate    = errors.New("username already exists")
	usernamePattern = regexp.MustCompile(`^[a-z][a-z0-9_]{2,31}$`)
)

type User struct {
	// ID is the public account identifier and OIDC subject.
	ID       string   `json:"id"`
	Username string   `json:"username"`
	Role     acl.Role `json:"role"`
}

func (u User) Principal() acl.Principal { return acl.Principal{ID: u.ID, Role: u.Role} }

func ValidUsername(username string) bool { return usernamePattern.MatchString(username) }

func (s *Service) Register(ctx context.Context, username, password string) (User, error) {
	return s.Create(ctx, username, password, acl.Member)
}

func (s *Service) Create(ctx context.Context, username, password string, role acl.Role) (User, error) {
	if !ValidUsername(username) || len(password) < 12 || len(password) > 128 ||
		(role != acl.Admin && role != acl.Member) {
		return User{}, ErrInput
	}
	return s.users.Create(ctx, username, hashPassword(password), role)
}
