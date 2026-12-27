package app

import (
	"context"
	"errors"
	"net/http"

	"github.com/oartemiy/synapse/internal/config"
	"github.com/oartemiy/synapse/internal/gitlab"
	"github.com/oartemiy/synapse/internal/identity"
	"github.com/oartemiy/synapse/internal/portal"
	"github.com/oartemiy/synapse/internal/projectmcp"
	"github.com/oartemiy/synapse/internal/projects"
	"github.com/oartemiy/synapse/internal/provider"
)

const defaultBodyLimit = 16 * 1024

func NewHandler(cfg config.Config, accounts *identity.Service, projectService *projects.Service, oidc *provider.Provider, integrations ...*gitlab.Service) http.Handler {
	mux := http.NewServeMux()
	mount := func(pattern string, handler http.Handler) {
		mux.Handle(pattern, http.MaxBytesHandler(handler, defaultBodyLimit))
	}
	portal.Register(mux, mount, cfg, accounts, projectService, oidc, integrations...)
	oidc.Register(mount)
	projectmcp.Register(mount, cfg, projectService, mcpTokenVerifier(oidc), http.HandlerFunc(oidc.Discover))
	return applyHTTPPolicy(cfg, mux)
}

func mcpTokenVerifier(oidc *provider.Provider) projectmcp.TokenVerifier {
	return func(ctx context.Context, token, resource string) (projectmcp.ResourceGrant, error) {
		grant, err := oidc.ResourceGrant(ctx, token, resource)
		if errors.Is(err, provider.ErrInvalidResourceToken) {
			return projectmcp.ResourceGrant{}, projectmcp.ErrInvalidToken
		}
		if err != nil {
			return projectmcp.ResourceGrant{}, err
		}
		return projectmcp.ResourceGrant{
			Actor: grant.Actor, ClientID: grant.ClientID, Scopes: grant.Scopes, Expiration: grant.Expiration,
		}, nil
	}
}
