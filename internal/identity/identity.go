package identity

import (
	"context"
	"time"
)

type Service struct {
	users    UserRepository
	sessions SessionRepository
	ttl      time.Duration
}

func NewWithRepositories(users UserRepository, sessions SessionRepository, ttl time.Duration) *Service {
	return &Service{users: users, sessions: sessions, ttl: ttl}
}

func (s *Service) Purge(ctx context.Context) error {
	return s.sessions.Purge(ctx)
}
