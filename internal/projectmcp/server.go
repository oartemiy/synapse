package projectmcp

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"slices"
	"time"

	"github.com/modelcontextprotocol/go-sdk/auth"
	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/modelcontextprotocol/go-sdk/oauthex"

	"github.com/oartemiy/synapse/internal/acl"
	"github.com/oartemiy/synapse/internal/config"
)

var ErrInvalidToken = errors.New("invalid resource access token")

type ResourceGrant struct {
	Actor      acl.Principal
	ClientID   string
	Scopes     []string
	Expiration time.Time
}

type TokenVerifier func(context.Context, string, string) (ResourceGrant, error)

func Register(
	mount func(string, http.Handler),
	cfg config.Config,
	projectReader ProjectReader,
	verifyResourceToken TokenVerifier,
	discovery http.Handler,
) {
	resource := cfg.MCPResource()
	if resource == "" {
		return
	}
	metadata := &oauthex.ProtectedResourceMetadata{
		Resource: resource, AuthorizationServers: []string{cfg.Issuer},
		ScopesSupported: config.MCPScopes(), BearerMethodsSupported: []string{"header"},
		ResourceName: "Synapse projects and pages",
	}
	mount(config.MCPMetadataPath, auth.ProtectedResourceMetadataHandler(metadata))
	mount("GET /.well-known/oauth-authorization-server", discovery)

	server := newServer(projectReader)

	handler := mcp.NewStreamableHTTPHandler(func(*http.Request) *mcp.Server { return server },
		&mcp.StreamableHTTPOptions{
			Stateless: true, JSONResponse: true,
			// The application HTTP policy validates the issuer host, including for *.localhost.
			DisableLocalhostProtection: true,
		})
	verify := func(ctx context.Context, bearer string, _ *http.Request) (*auth.TokenInfo, error) {
		grant, err := verifyResourceToken(ctx, bearer, resource)
		if errors.Is(err, ErrInvalidToken) {
			return nil, auth.ErrInvalidToken
		}
		if err != nil {
			slog.ErrorContext(ctx, "MCP token validation unavailable")
			return nil, errors.New("token validation unavailable")
		}
		return &auth.TokenInfo{
			UserID: grant.Actor.ID, Scopes: grant.Scopes, Expiration: grant.Expiration,
			Extra: map[string]any{identityKey: callerIdentity{actor: grant.Actor, clientID: grant.ClientID}},
		}, nil
	}
	protected := auth.RequireBearerToken(verify, &auth.RequireBearerTokenOptions{
		ResourceMetadataURL: cfg.Issuer + config.MCPMetadataPath,
	})(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		scopes := auth.TokenInfoFromContext(r.Context()).Scopes
		if !slices.ContainsFunc(metadata.ScopesSupported, func(scope string) bool { return slices.Contains(scopes, scope) }) {
			http.Error(w, "insufficient scope", http.StatusForbidden)
			return
		}
		handler.ServeHTTP(w, r)
	}))
	mount(config.MCPPath, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if origin := r.Header.Get("Origin"); origin != "" && origin != cfg.Issuer {
			http.Error(w, "Forbidden origin", http.StatusForbidden)
			return
		}
		protected.ServeHTTP(w, r)
	}))
}
