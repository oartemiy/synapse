package identity

import (
	"context"
	"errors"

	"github.com/oartemiy/synapse/internal/acl"
)

var ErrUserNotFound = errors.New("user not found")

type Credentials struct {
	UserID       string
	PasswordHash string
}

type UserRepository interface {
	Create(ctx context.Context, username, passwordHash string, role acl.Role) (User, error)
	Credentials(ctx context.Context, username string) (Credentials, error)
}
