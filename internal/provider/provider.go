package provider

import (
	"context"
	"crypto/rand"
	"crypto/rsa"
	"crypto/subtle"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"

	jose "github.com/go-jose/go-jose/v4"
	"github.com/zitadel/oidc/v3/pkg/oidc"
	"github.com/zitadel/oidc/v3/pkg/op"

	"github.com/oartemiy/synapse/internal/config"
	"github.com/oartemiy/synapse/internal/identity"
)

const (
	LoginPath    = "/oidc/login"
	CallbackPath = "/authorize/callback"
)

type browserKey struct{}

func WithBrowser(r *http.Request, token string) *http.Request {
	return r.WithContext(context.WithValue(r.Context(), browserKey{}, identity.Digest(token)))
}

func browserID(ctx context.Context) string {
	browser, _ := ctx.Value(browserKey{}).(string)
	return browser
}

type Provider struct {
	*op.Provider
	store  *storage
	issuer string
}

func NewWithRepository(ctx context.Context, repository Repository, cfg config.Config) (*Provider, error) {
	store := &storage{repository: repository, clients: make(map[string]client), mcpResource: cfg.MCPResource()}
	insecure := strings.HasPrefix(cfg.Issuer, "http://")
	for _, registration := range cfg.Clients {
		store.clients[registration.ID] = client{registration, insecure}
	}
	cryptoKey, err := store.initKeys(ctx)
	if err != nil {
		return nil, err
	}
	options := []op.Option{op.WithCORSOptions(nil)}
	if insecure {
		options = append(options, op.WithAllowInsecure())
	}
	scopes := []string{oidc.ScopeOpenID, oidc.ScopeProfile}
	if store.mcpResource != "" {
		scopes = append(scopes, config.ProjectsReadScope)
	}
	p, err := op.NewProvider(&op.Config{
		CryptoKey: cryptoKey, CryptoKeyId: store.signing.ID(), CodeMethodS256: true,
		AuthMethodPost: true, SupportedScopes: scopes,
		SupportedClaims:          []string{"sub", "iss", "aud", "exp", "iat", "auth_time", "nonce", "amr", "preferred_username"},
		DefaultLogoutRedirectURI: "/",
	}, store, op.StaticIssuer(cfg.Issuer), options...)
	if err != nil {
		return nil, err
	}
	return &Provider{Provider: p, store: store, issuer: cfg.Issuer}, nil
}

func (p *Provider) Purge(ctx context.Context) error {
	return p.store.repository.Purge(ctx)
}

func (p *Provider) Discover(w http.ResponseWriter, r *http.Request) {
	ctx := op.ContextWithIssuer(r.Context(), p.issuer)
	document := op.CreateDiscoveryConfig(ctx, p.Provider, p.store)
	document.GrantTypesSupported = []oidc.GrantType{oidc.GrantTypeCode}
	document.ResponseTypesSupported = []string{string(oidc.ResponseTypeCode)}
	document.CodeChallengeMethodsSupported = []oidc.CodeChallengeMethod{oidc.CodeChallengeMethodS256}
	document.DeviceAuthorizationEndpoint = ""
	document.EndSessionEndpoint = ""
	op.Discover(w, document)
}

func (p *Provider) Pending(ctx context.Context, id string) (*AuthRequest, error) {
	r, err := p.store.AuthRequestByID(ctx, id)
	if err != nil {
		return nil, err
	}
	return r.(*AuthRequest), nil
}

func (p *Provider) LoginRequired(w http.ResponseWriter, r *http.Request, pending *AuthRequest) {
	op.AuthRequestError(w, r, pending, oidc.ErrLoginRequired(), p.Provider)
}

func (p *Provider) Complete(ctx context.Context, id string, session identity.Session) (string, error) {
	if err := p.store.repository.CompleteRequest(ctx, id, browserID(ctx), session.ID); err != nil {
		return "", err
	}
	return op.AuthCallbackURL(p.Provider)(op.ContextWithIssuer(ctx, p.issuer), id), nil
}

type client struct {
	config.Client
	dev bool
}

func (c client) GetID() string                  { return c.ID }
func (c client) RedirectURIs() []string         { return c.Client.RedirectURIs }
func (client) PostLogoutRedirectURIs() []string { return nil }
func (c client) AuthMethod() oidc.AuthMethod {
	if c.Secret == "" {
		return oidc.AuthMethodNone
	}
	return oidc.AuthMethodPost
}
func (c client) ApplicationType() op.ApplicationType {
	if c.Secret == "" {
		return op.ApplicationTypeUserAgent
	}
	return op.ApplicationTypeWeb
}
func (client) ResponseTypes() []oidc.ResponseType  { return []oidc.ResponseType{oidc.ResponseTypeCode} }
func (client) GrantTypes() []oidc.GrantType        { return []oidc.GrantType{oidc.GrantTypeCode} }
func (client) LoginURL(id string) string           { return LoginPath + "?id=" + url.QueryEscape(id) }
func (client) AccessTokenType() op.AccessTokenType { return op.AccessTokenTypeBearer }
func (client) IDTokenLifetime() time.Duration      { return 5 * time.Minute }
func (c client) DevMode() bool                     { return c.dev }

//nolint:revive // Required by op.Client.
func (client) RestrictAdditionalIdTokenScopes() func([]string) []string     { return keepScopes }
func (client) RestrictAdditionalAccessTokenScopes() func([]string) []string { return keepScopes }
func keepScopes(scopes []string) []string                                   { return scopes }
func (c client) IsScopeAllowed(scope string) bool                           { return c.MCP && scope == config.ProjectsReadScope }
func (client) IDTokenUserinfoClaimsAssertion() bool                         { return false }
func (client) ClockSkew() time.Duration                                     { return 0 }

type AuthRequest struct {
	oidc.AuthRequest
	id       string
	subject  string
	authTime time.Time
	Resource string `json:"resource,omitempty"`
}

func (r *AuthRequest) GetID() string                      { return r.id }
func (r *AuthRequest) GetSubject() string                 { return r.subject }
func (r *AuthRequest) Done() bool                         { return r.subject != "" }
func (r *AuthRequest) GetACR() string                     { return "" }
func (r *AuthRequest) GetAMR() []string                   { return []string{"pwd"} }
func (r *AuthRequest) GetAudience() []string              { return []string{r.ClientID} }
func (r *AuthRequest) GetAuthTime() time.Time             { return r.authTime }
func (r *AuthRequest) GetClientID() string                { return r.ClientID }
func (r *AuthRequest) GetResponseMode() oidc.ResponseMode { return r.ResponseMode }
func (r *AuthRequest) GetScopes() []string                { return r.Scopes }
func (r *AuthRequest) GetNonce() string                   { return r.Nonce }
func (r *AuthRequest) GetState() string                   { return r.State }
func (r *AuthRequest) GetCodeChallenge() *oidc.CodeChallenge {
	if r.CodeChallenge == "" {
		return nil
	}
	return &oidc.CodeChallenge{Challenge: r.CodeChallenge, Method: r.CodeChallengeMethod}
}

func (r *AuthRequest) AcceptsSession(session identity.Session) bool {
	if session.ID == "" {
		return false
	}
	return r.MaxAge == nil ||
		(*r.MaxAge != 0 && time.Since(session.AuthenticatedAt).Seconds() <= float64(*r.MaxAge))
}

func (r *AuthRequest) Silent() bool { return slices.Contains(r.Prompt, oidc.PromptNone) }

type signingKey struct {
	id  string
	key any
}

func (s signingKey) ID() string                                { return s.id }
func (signingKey) Algorithm() jose.SignatureAlgorithm          { return jose.RS256 }
func (signingKey) SignatureAlgorithm() jose.SignatureAlgorithm { return jose.RS256 }
func (signingKey) Use() string                                 { return "sig" }
func (s signingKey) Key() any                                  { return s.key }

type storage struct {
	mcpResource string
	repository  Repository
	clients     map[string]client
	signing     signingKey
	public      signingKey
}

var _ op.Storage = (*storage)(nil)

func (s *storage) initKeys(ctx context.Context) ([32]byte, error) {
	var tokenKey [32]byte
	keys, err := s.repository.Keys(ctx)
	if errors.Is(err, ErrNotFound) {
		key, genErr := rsa.GenerateKey(rand.Reader, 2048)
		if genErr != nil {
			return tokenKey, genErr
		}
		rand.Read(tokenKey[:])
		if err := s.repository.StoreKeys(ctx, KeyMaterial{SigningKey: x509.MarshalPKCS1PrivateKey(key), TokenKey: tokenKey[:]}); err != nil {
			return tokenKey, err
		}
		keys, err = s.repository.Keys(ctx)
	}
	if err != nil {
		return tokenKey, err
	}
	key, err := x509.ParsePKCS1PrivateKey(keys.SigningKey)
	if err != nil {
		return tokenKey, err
	}
	copy(tokenKey[:], keys.TokenKey)
	id := identity.Digest(string(x509.MarshalPKCS1PublicKey(&key.PublicKey)))[:32]
	s.signing = signingKey{id: id, key: key}
	s.public = signingKey{id: id, key: &key.PublicKey}
	return tokenKey, nil
}

func (s *storage) SigningKey(context.Context) (op.SigningKey, error) { return s.signing, nil }
func (s *storage) SignatureAlgorithms(context.Context) ([]jose.SignatureAlgorithm, error) {
	return []jose.SignatureAlgorithm{jose.RS256}, nil
}
func (s *storage) KeySet(context.Context) ([]op.Key, error) { return []op.Key{s.public}, nil }
func (s *storage) Health(ctx context.Context) error         { return s.repository.Health(ctx) }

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
	registration := s.clients[data.ClientID]
	if registration.MCP {
		if resource == "" || resource != s.mcpResource {
			return nil, oidc.ErrInvalidTarget()
		}
		if len(data.Scopes) != 1 || data.Scopes[0] != config.ProjectsReadScope {
			return nil, oidc.ErrInvalidScope()
		}
		if data.MaxAge != nil {
			return nil, oidc.ErrInvalidRequest().WithDescription("max_age is unavailable for this OAuth client")
		}
	} else {
		if resource != "" {
			return nil, oidc.ErrInvalidTarget()
		}
		if !slices.Contains(data.Scopes, oidc.ScopeOpenID) ||
			slices.ContainsFunc(data.Scopes, func(scope string) bool { return scope != oidc.ScopeOpenID && scope != oidc.ScopeProfile }) {
			return nil, oidc.ErrInvalidScope()
		}
	}
	for _, prompt := range data.Prompt {
		if prompt != oidc.PromptNone && prompt != oidc.PromptLogin {
			return nil, oidc.ErrInvalidRequest().WithDescription("unsupported prompt")
		}
	}
	if data.IDTokenHint != "" || (data.ResponseMode != "" && data.ResponseMode != oidc.ResponseModeQuery) {
		return nil, oidc.ErrInvalidRequest().WithDescription("unsupported authorization parameters")
	}
	if data.CodeChallenge != "" || data.CodeChallengeMethod != "" || (registration.MCP || registration.Secret == "") {
		decoded, err := base64.RawURLEncoding.Strict().DecodeString(data.CodeChallenge)
		if err != nil || len(decoded) != 32 || data.CodeChallengeMethod != oidc.CodeChallengeMethodS256 {
			return nil, oidc.ErrInvalidRequest().WithDescription("a valid PKCE S256 challenge is required")
		}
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
