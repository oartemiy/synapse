package provider

import (
	"context"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"time"

	"github.com/oartemiy/synapse/internal/identity"
	"github.com/zitadel/oidc/v3/pkg/oidc"
	"github.com/zitadel/oidc/v3/pkg/op"
)

type storage struct {
	mcpResource string
	repository  Repository
	clients     map[string]client
	signing     signingKey
	public      signingKey
}

var _ op.Storage = (*storage)(nil)

func (s *storage) Health(ctx context.Context) error { return s.repository.Health(ctx) }

func (s *storage) GetClientByClientID(_ context.Context, id string) (op.Client, error) {
	c, ok := s.clients[id]
	if !ok {
		return nil, oidc.ErrInvalidClient()
	}
	return c, nil
}

func (s *storage) AuthorizeClientIDSecret(_ context.Context, id, secret string) error {
	c, ok := s.clients[id]
	if !ok || c.Secret == "" || subtle.ConstantTimeCompare([]byte(c.Secret), []byte(secret)) != 1 {
		return oidc.ErrInvalidClient()
	}
	return nil
}

func (s *storage) CreateAuthRequest(ctx context.Context, data *oidc.AuthRequest, _ string) (op.AuthRequest, error) {
	resource := requestedResource(ctx)
	if err := validateAuthRequest(data, s.clients[data.ClientID].Client, resource, s.mcpResource); err != nil {
		return nil, err
	}
	browser := browserID(ctx)
	if browser == "" {
		return nil, oidc.ErrInvalidRequest()
	}
	id := identity.RandomToken()
	request := &AuthRequest{AuthRequest: *data, id: id, Resource: resource}
	payload, err := json.Marshal(request)
	if err != nil {
		return nil, err
	}
	if err := s.repository.CreateRequest(ctx, id, browser, payload, time.Now().Add(10*time.Minute)); err != nil {
		return nil, err
	}
	return request, nil
}

func loadRequest(id, subject string, authTime time.Time, payload []byte) (*AuthRequest, error) {
	r := &AuthRequest{id: id, subject: subject, authTime: authTime}
	if err := json.Unmarshal(payload, r); err != nil {
		return nil, err
	}
	return r, nil
}

func (s *storage) AuthRequestByID(ctx context.Context, id string) (op.AuthRequest, error) {
	request, err := s.pending(ctx, id)
	if err != nil {
		return nil, err
	}
	return request, nil
}

func (s *storage) pending(ctx context.Context, id string) (*AuthRequest, error) {
	browser := browserID(ctx)
	if browser == "" {
		return nil, ErrNotFound
	}
	row, err := s.repository.RequestByID(ctx, id)
	if err != nil {
		return nil, err
	}
	if row.BrowserID != browser {
		return nil, ErrNotFound
	}
	return loadRequest(row.ID, row.Subject, row.AuthenticatedAt, row.Payload)
}

func (s *storage) AuthRequestByCode(ctx context.Context, code string) (op.AuthRequest, error) {
	row, err := s.repository.RequestByCode(ctx, identity.Digest(code))
	if err != nil {
		return nil, err
	}
	request, err := loadRequest(row.ID, row.Subject, row.AuthenticatedAt, row.Payload)
	if err != nil {
		return nil, err
	}
	if request.Resource != requestedResource(ctx) {
		return nil, oidc.ErrInvalidTarget()
	}
	return request, nil
}

func (s *storage) SaveAuthCode(ctx context.Context, id, code string) error {
	err := s.repository.SaveCode(ctx, id, browserID(ctx), identity.Digest(code))
	if errors.Is(err, ErrNotFound) {
		return oidc.ErrInvalidGrant()
	}
	return err
}
