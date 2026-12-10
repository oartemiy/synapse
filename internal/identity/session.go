package identity

import (
	"context"
	"time"
)

type Session struct {
	User
	ID              string
	AuthenticatedAt time.Time
}

func (s *Service) Login(ctx context.Context, username, password, old string) (string, error) {
	userID, err := s.verifyCredentials(ctx, username, password)
	if err != nil {
		return "", err
	}
	raw := RandomToken()
	var previousDigest string
	if old != "" {
		previousDigest = Digest(old)
	}
	if err := s.sessions.Rotate(ctx, previousDigest, Digest(raw), userID, time.Now().Add(s.ttl)); err != nil {
		return "", err
	}
	return raw, nil
}

func (s *Service) Session(ctx context.Context, raw string) (Session, error) {
	if raw == "" {
		return Session{}, ErrSessionNotFound
	}
	return s.sessions.Find(ctx, Digest(raw))
}

func (s *Service) Logout(ctx context.Context, raw string) error {
	if raw == "" {
		return nil
	}
	return s.sessions.Delete(ctx, Digest(raw))
}
