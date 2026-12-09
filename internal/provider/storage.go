package provider

import (
	"context"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"slices"
	"time"

	jose "github.com/go-jose/go-jose/v4"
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
	if browserID(ctx) == "" {
		return nil, oidc.ErrInvalidRequest()
	}
	id := identity.RandomToken()
	request := &AuthRequest{AuthRequest: *data, id: id, Resource: resource}
	payload, err := json.Marshal(request)
	if err != nil {
		return nil, err
	}
	err = s.repository.CreateRequest(ctx, id, browserID(ctx), payload, time.Now().Add(10*time.Minute))
	return request, err
}

func loadRequest(id, subject string, authTime time.Time, payload []byte) (*AuthRequest, error) {
	r := &AuthRequest{id: id, subject: subject, authTime: authTime}
	return r, json.Unmarshal(payload, r)
}

func (s *storage) AuthRequestByID(ctx context.Context, id string) (op.AuthRequest, error) {
	request, err := s.pending(ctx, id)
	if err != nil {
		return nil, err
	}
	return request, nil
}

func (s *storage) pending(ctx context.Context, id string) (*AuthRequest, error) {
	row, err := s.repository.RequestByID(ctx, id)
	if err != nil {
		return nil, err
	}
	if row.BrowserID != browserID(ctx) {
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

func (s *storage) DeleteAuthRequest(ctx context.Context, id string) error {
	return s.repository.DeleteRequest(ctx, id)
}

func (s *storage) CreateAccessToken(ctx context.Context, token op.TokenRequest) (string, time.Time, error) {
	r, ok := token.(*AuthRequest)
	if !ok {
		return "", time.Time{}, oidc.ErrUnsupportedGrantType()
	}
	id, expiry := identity.RandomToken(), time.Now().Add(5*time.Minute)
	err := s.repository.IssueAccessToken(ctx, TokenIssuance{
		RequestID: r.GetID(), TokenID: id, ClientID: r.GetClientID(),
		Scopes: r.GetScopes(), ExpiresAt: expiry, Resource: r.Resource,
	})
	if errors.Is(err, ErrNotFound) {
		return "", time.Time{}, oidc.ErrInvalidGrant()
	}
	return id, expiry, err
}

func (s *storage) SetUserinfoFromToken(ctx context.Context, info *oidc.UserInfo, id, subject, _ string) error {
	token, err := s.repository.AccessToken(ctx, id)
	if err != nil || token.Subject != subject || token.Resource != "" {
		return errors.New("invalid access token")
	}
	return s.SetUserinfoFromScopes(ctx, info, subject, token.ClientID, token.Scopes)
}

func (s *storage) SetUserinfoFromScopes(ctx context.Context, info *oidc.UserInfo, subject, _ string, scopes []string) error {
	info.Subject = subject
	if slices.Contains(scopes, oidc.ScopeProfile) {
		username, err := s.repository.UsernameBySubject(ctx, subject)
		if err != nil {
			return err
		}
		info.PreferredUsername = username
	}
	return nil
}

func (s *storage) SetUserinfoFromRequest(ctx context.Context, info *oidc.UserInfo, r op.IDTokenRequest, scopes []string) error {
	return s.SetUserinfoFromScopes(ctx, info, r.GetSubject(), "", scopes)
}

func (s *storage) SetIntrospectionFromToken(ctx context.Context, info *oidc.IntrospectionResponse, id, subject, clientID string) error {
	token, err := s.repository.AccessToken(ctx, id)
	if err != nil || token.Subject != subject || token.ClientID != clientID {
		return errors.New("invalid access token")
	}
	info.Subject = subject
	info.ClientID = clientID
	audience := clientID
	if token.Resource != "" {
		audience = token.Resource
	}
	info.Audience = []string{audience}
	info.Scope = token.Scopes
	return nil
}

func (s *storage) RevokeToken(ctx context.Context, id, _, clientID string) *oidc.Error {
	if err := s.repository.RevokeToken(ctx, id, clientID); err != nil {
		return oidc.ErrServerError()
	}
	return nil
}

func (*storage) TerminateSession(context.Context, string, string) error {
	return errors.New("use the portal logout form")
}
func (*storage) CreateAccessAndRefreshTokens(context.Context, op.TokenRequest, string) (accessTokenID, refreshToken string, expiration time.Time, err error) {
	return "", "", time.Time{}, oidc.ErrUnsupportedGrantType()
}
func (*storage) TokenRequestByRefreshToken(context.Context, string) (op.RefreshTokenRequest, error) {
	return nil, op.ErrInvalidRefreshToken
}
func (*storage) GetRefreshTokenInfo(context.Context, string, string) (userID, tokenID string, err error) {
	return "", "", op.ErrInvalidRefreshToken
}
func (*storage) GetPrivateClaimsFromScopes(context.Context, string, string, []string) (map[string]any, error) {
	return nil, nil
}
func (*storage) GetKeyByIDAndClientID(context.Context, string, string) (*jose.JSONWebKey, error) {
	return nil, oidc.ErrInvalidClient()
}
func (*storage) ValidateJWTProfileScopes(context.Context, string, []string) ([]string, error) {
	return nil, oidc.ErrUnsupportedGrantType()
}
