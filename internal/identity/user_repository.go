package identity

import (
	"context"
	"errors"
)

var ErrUserNotFound = errors.New("user not found")

type Credentials struct {
	UserID       string
	PasswordHash string
}

type UserRepository interface {
	Create(ctx context.Context, username, passwordHash string) (User, error)
	Credentials(ctx context.Context, username string) (Credentials, error)
}
