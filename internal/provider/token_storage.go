package provider

import (
	"context"
	"errors"
	"slices"
	"time"

	jose "github.com/go-jose/go-jose/v4"
	"github.com/zitadel/oidc/v3/pkg/oidc"
	"github.com/zitadel/oidc/v3/pkg/op"

	"github.com/oartemiy/synapse/internal/identity"
)

// DeleteAuthRequest is Zitadel's post-issuance hook. The code flow already
// deletes the request atomically with token issuance in IssueAccessToken.
func (*storage) DeleteAuthRequest(context.Context, string) error {
	return nil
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

var errInvalidAccessToken = errors.New("invalid access token")

func (s *storage) accessToken(ctx context.Context, id, subject string) (AccessToken, error) {
	token, err := s.repository.AccessToken(ctx, id)
	if err != nil {
		return AccessToken{}, err
	}
	if token.User.ID != subject {
		return AccessToken{}, ErrNotFound
	}
	return token, nil
}

func (s *storage) SetUserinfoFromToken(ctx context.Context, info *oidc.UserInfo, id, subject, _ string) error {
	token, err := s.accessToken(ctx, id, subject)
	if err != nil || token.Resource != "" {
		return errInvalidAccessToken
	}
	info.Subject = token.User.ID
	if slices.Contains(token.Scopes, oidc.ScopeProfile) {
		info.PreferredUsername = token.User.Username
		if token.ClientID == "gitlab" {
			info.Name = token.User.Username
			info.PreferredUsername = "s_" + subject
		}
	}
	if token.ClientID == "gitlab" && slices.Contains(token.Scopes, oidc.ScopeEmail) {
		info.Email = "s_" + subject + "@synapse.example.org"
	}
	return nil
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
	token, err := s.accessToken(ctx, id, subject)
	if err != nil || token.ClientID != clientID {
		return errInvalidAccessToken
	}
	info.Subject = token.User.ID
	info.ClientID = token.ClientID
	audience := token.ClientID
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
