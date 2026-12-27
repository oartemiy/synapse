package provider

import (
	"context"
	"net/http"
	"strings"

	"github.com/oartemiy/synapse/internal/config"
	"github.com/oartemiy/synapse/internal/identity"
	"github.com/zitadel/oidc/v3/pkg/oidc"
	"github.com/zitadel/oidc/v3/pkg/op"
)

const (
	LoginPath    = "/oidc/login"
	CallbackPath = "/authorize/callback"
)

type browserKey struct{}

func WithBrowser(r *http.Request, token string) *http.Request {
	var id string
	if token != "" {
		id = identity.Digest(token)
	}
	return r.WithContext(context.WithValue(r.Context(), browserKey{}, id))
}

func browserID(ctx context.Context) string {
	browser, _ := ctx.Value(browserKey{}).(string)
	return browser
}

type Provider struct {
	protocol *op.Provider
	store    *storage
	issuer   string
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
	if _, ok := store.clients["gitlab"]; ok {
		scopes = append(scopes, oidc.ScopeEmail)
	}
	if store.mcpResource != "" {
		scopes = append(scopes, config.MCPScopes()...)
	}
	p, err := op.NewProvider(&op.Config{
		CryptoKey: cryptoKey, CryptoKeyId: store.signing.ID(), CodeMethodS256: true,
		AuthMethodPost: true, SupportedScopes: scopes,
		SupportedClaims:          []string{"sub", "iss", "aud", "exp", "iat", "auth_time", "nonce", "amr", "preferred_username", "name", "email"},
		DefaultLogoutRedirectURI: "/",
	}, store, op.StaticIssuer(cfg.Issuer), options...)
	if err != nil {
		return nil, err
	}
	return &Provider{protocol: p, store: store, issuer: cfg.Issuer}, nil
}

func (p *Provider) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	p.protocol.ServeHTTP(w, r)
}

func (p *Provider) Purge(ctx context.Context) error {
	return p.store.repository.Purge(ctx)
}

func (p *Provider) Discover(w http.ResponseWriter, r *http.Request) {
	ctx := op.ContextWithIssuer(r.Context(), p.issuer)
	document := op.CreateDiscoveryConfig(ctx, p.protocol, p.store)
	document.GrantTypesSupported = []oidc.GrantType{oidc.GrantTypeCode}
	document.ResponseTypesSupported = []string{string(oidc.ResponseTypeCode)}
	document.CodeChallengeMethodsSupported = []oidc.CodeChallengeMethod{oidc.CodeChallengeMethodS256}
	document.DeviceAuthorizationEndpoint = ""
	document.EndSessionEndpoint = ""
	op.Discover(w, document)
}

func (p *Provider) Pending(ctx context.Context, id string) (*AuthRequest, error) {
	return p.store.pending(ctx, id)
}

func (p *Provider) LoginRequired(w http.ResponseWriter, r *http.Request, pending *AuthRequest) {
	op.AuthRequestError(w, r, pending, oidc.ErrLoginRequired(), p.protocol)
}

func (p *Provider) Complete(ctx context.Context, id string, session identity.Session) (string, error) {
	if err := p.store.repository.CompleteRequest(ctx, id, browserID(ctx), session.ID); err != nil {
		return "", err
	}
	return op.AuthCallbackURL(p.protocol)(op.ContextWithIssuer(ctx, p.issuer), id), nil
}
