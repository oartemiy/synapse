package provider

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"time"

	oidchttp "github.com/zitadel/oidc/v3/pkg/http"
	"github.com/zitadel/oidc/v3/pkg/oidc"
	"github.com/zitadel/oidc/v3/pkg/op"

	"github.com/oartemiy/synapse/internal/acl"
)

type resourceKey struct{}

func requestedResource(ctx context.Context) string {
	resource, _ := ctx.Value(resourceKey{}).(string)
	return resource
}

func (p *Provider) Authorize(w http.ResponseWriter, r *http.Request) {
	ctx, err := p.resourceContext(r.Context(), r.URL.Query()["resource"])
	if err != nil {
		op.RequestError(w, r, err, nil)
		return
	}
	p.ServeHTTP(w, r.WithContext(ctx))
}

func (p *Provider) resourceContext(ctx context.Context, values []string) (context.Context, error) {
	if len(values) == 0 {
		return ctx, nil
	}
	if len(values) != 1 || values[0] == "" || values[0] != p.store.mcpResource {
		return ctx, oidc.ErrInvalidTarget()
	}
	return context.WithValue(ctx, resourceKey{}, values[0]), nil
}

func (p *Provider) Exchange(w http.ResponseWriter, r *http.Request) {
	if err := r.ParseForm(); err != nil || r.URL.Query().Has("resource") {
		op.RequestError(w, r, oidc.ErrInvalidRequest(), nil)
		return
	}
	ctx, err := p.resourceContext(r.Context(), r.PostForm["resource"])
	if err != nil {
		op.RequestError(w, r, err, nil)
		return
	}
	if requestedResource(ctx) == "" {
		p.ServeHTTP(w, r)
		return
	}
	p.exchangeResourceCode(w, r.WithContext(ctx))
}

func (p *Provider) exchangeResourceCode(w http.ResponseWriter, r *http.Request) {
	ctx := op.ContextWithIssuer(r.Context(), p.issuer)
	if r.PostForm.Get("grant_type") != string(oidc.GrantTypeCode) {
		op.RequestError(w, r, oidc.ErrUnsupportedGrantType(), nil)
		return
	}
	tokenRequest, err := op.ParseAccessTokenRequest(r, p.protocol.Decoder())
	if err != nil {
		op.RequestError(w, r, err, nil)
		return
	}
	request, client, err := op.ValidateAccessTokenRequest(ctx, tokenRequest, p.protocol)
	if err != nil {
		op.RequestError(w, r, err, nil)
		return
	}
	access, _, validity, err := op.CreateAccessToken(ctx, request, client.AccessTokenType(), p.protocol, client, "")
	if err != nil {
		op.RequestError(w, r, err, nil)
		return
	}
	if err := p.store.DeleteAuthRequest(ctx, request.GetID()); err != nil {
		op.RequestError(w, r, oidc.ErrServerError(), nil)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Pragma", "no-cache")
	oidchttp.MarshalJSON(w, &oidc.AccessTokenResponse{
		AccessToken: access, TokenType: oidc.BearerToken,
		ExpiresIn: uint64(validity.Seconds()), Scope: request.GetScopes(),
	})
}

func (p *Provider) ConsentRequired(w http.ResponseWriter, r *http.Request, pending *AuthRequest) {
	op.AuthRequestError(w, r, pending, oidc.ErrInteractionRequired(), p.protocol)
}

func (p *Provider) Deny(w http.ResponseWriter, r *http.Request, pending *AuthRequest) {
	err := p.store.repository.DeclineRequest(r.Context(), pending.GetID(), browserID(r.Context()))
	if errors.Is(err, ErrNotFound) {
		http.Error(w, "Authorization request unavailable", http.StatusBadRequest)
		return
	}
	if err != nil {
		op.AuthRequestError(w, r, pending, oidc.ErrServerError(), p.protocol)
		return
	}
	op.AuthRequestError(w, r, pending, oidc.ErrAccessDenied(), p.protocol)
}

var ErrInvalidResourceToken = errors.New("invalid resource access token")

type ResourceGrant struct {
	Actor      acl.Principal
	ClientID   string
	Scopes     []string
	Expiration time.Time
}

func (p *Provider) ResourceGrant(ctx context.Context, bearer, resource string) (ResourceGrant, error) {
	if resource == "" || resource != p.store.mcpResource {
		return ResourceGrant{}, ErrInvalidResourceToken
	}
	plain, err := p.protocol.Crypto().Decrypt(bearer)
	if err != nil {
		return ResourceGrant{}, ErrInvalidResourceToken
	}
	id, subject, ok := strings.Cut(plain, ":")
	if !ok || id == "" || subject == "" {
		return ResourceGrant{}, ErrInvalidResourceToken
	}
	grant, err := p.store.repository.ResourceToken(ctx, id, resource)
	if errors.Is(err, ErrNotFound) {
		return ResourceGrant{}, ErrInvalidResourceToken
	}
	if err != nil {
		return ResourceGrant{}, err
	}
	if grant.Actor.ID != subject || !p.store.clients[grant.ClientID].MCP {
		return ResourceGrant{}, ErrInvalidResourceToken
	}
	return grant, nil
}
