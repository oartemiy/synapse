package identity

import (
	"context"
	"errors"
	"time"
)

var ErrSessionNotFound = errors.New("session not found")

type SessionRepository interface {
	// Rotate removes the previous session and creates its replacement atomically.
	Rotate(ctx context.Context, previousDigest, newDigest string, userID int32, expiresAt time.Time) error
	Find(ctx context.Context, digest string) (Session, error)
	Delete(ctx context.Context, digest string) error
	Purge(ctx context.Context) error
}
