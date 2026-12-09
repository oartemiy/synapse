package projectmcp

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"strings"

	"github.com/modelcontextprotocol/go-sdk/auth"
	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/modelcontextprotocol/go-sdk/oauthex"

	"github.com/oartemiy/synapse/internal/acl"
	"github.com/oartemiy/synapse/internal/config"
	"github.com/oartemiy/synapse/internal/projects"
	"github.com/oartemiy/synapse/internal/provider"
)

type ProjectLister interface {
	List(ctx context.Context, actor acl.Principal) ([]projects.Project, error)
}

type projectList struct {
	Projects []projects.Project `json:"projects"`
}

func Register(
	mux *http.ServeMux,
	cfg config.Config,
	projectLister ProjectLister,
	verifyResourceToken func(context.Context, string, string) (provider.ResourceGrant, error),
	discovery http.Handler,
) {
	resource := cfg.MCPResource()
	if resource == "" {
		return
	}
	metadata := &oauthex.ProtectedResourceMetadata{
		Resource: resource, AuthorizationServers: []string{cfg.Issuer},
		ScopesSupported: []string{config.ProjectsReadScope}, BearerMethodsSupported: []string{"header"},
		ResourceName: "Synapse projects",
	}
	mux.Handle(config.MCPMetadataPath, auth.ProtectedResourceMetadataHandler(metadata))
	mux.Handle("GET /.well-known/oauth-authorization-server", discovery)

	server := mcp.NewServer(&mcp.Implementation{Name: "synapse", Version: "0.1.0"}, nil)
	mcp.AddTool(server, &mcp.Tool{
		Name: "list_projects", Description: "List the projects visible to the signed-in Synapse user.",
		Annotations: &mcp.ToolAnnotations{ReadOnlyHint: true},
	}, func(ctx context.Context, req *mcp.CallToolRequest, _ struct{}) (*mcp.CallToolResult, projectList, error) {
		if req.Extra == nil || req.Extra.TokenInfo == nil {
			return nil, projectList{}, errors.New("authentication required")
		}
		actor, ok := req.Extra.TokenInfo.Extra["actor"].(acl.Principal)
		if !ok {
			return nil, projectList{}, errors.New("authentication required")
		}
		items, err := projectLister.List(ctx, actor)
		if err != nil {
			slog.ErrorContext(ctx, "MCP project list unavailable")
			return nil, projectList{}, errors.New("projects unavailable")
		}
		slog.InfoContext(ctx, "project list read", "source", "mcp", "actor_id", actor.ID, "client_id", req.Extra.TokenInfo.Extra["client_id"])
		return nil, projectList{Projects: items}, nil
	})

	handler := mcp.NewStreamableHTTPHandler(func(*http.Request) *mcp.Server { return server },
		&mcp.StreamableHTTPOptions{
			Stateless: true, JSONResponse: true,
			// The exact issuer host check below also handles loopback reverse proxies and *.localhost.
			DisableLocalhostProtection: true,
		})
	verify := func(ctx context.Context, bearer string, _ *http.Request) (*auth.TokenInfo, error) {
		grant, err := verifyResourceToken(ctx, bearer, resource)
		if errors.Is(err, provider.ErrInvalidResourceToken) {
			return nil, auth.ErrInvalidToken
		}
		if err != nil {
			slog.ErrorContext(ctx, "MCP token validation unavailable")
			return nil, errors.New("token validation unavailable")
		}
		return &auth.TokenInfo{
			UserID: grant.Actor.ID, Scopes: grant.Scopes, Expiration: grant.Expiration,
			Extra: map[string]any{"actor": grant.Actor, "client_id": grant.ClientID},
		}, nil
	}
	protected := auth.RequireBearerToken(verify, &auth.RequireBearerTokenOptions{
		ResourceMetadataURL: cfg.Issuer + config.MCPMetadataPath, Scopes: metadata.ScopesSupported,
	})(handler)
	_, host, _ := strings.Cut(cfg.Issuer, "://")
	mux.HandleFunc(config.MCPPath, func(w http.ResponseWriter, r *http.Request) {
		if !strings.EqualFold(r.Host, host) {
			http.Error(w, "Unrecognized host", http.StatusMisdirectedRequest)
			return
		}
		if origin := r.Header.Get("Origin"); origin != "" && origin != cfg.Issuer {
			http.Error(w, "Forbidden origin", http.StatusForbidden)
			return
		}
		protected.ServeHTTP(w, r)
	})
}
