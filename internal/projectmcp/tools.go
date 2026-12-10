package projectmcp

import (
	"context"
	"errors"
	"log/slog"
	"slices"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/oartemiy/synapse/internal/acl"
	"github.com/oartemiy/synapse/internal/config"
	"github.com/oartemiy/synapse/internal/projects"
)

type ProjectReader interface {
	List(ctx context.Context, actor acl.Principal) ([]projects.Project, error)
	GetPage(ctx context.Context, actor acl.Principal, pageID, expectedProjectID string) (projects.Page, error)
}

type projectList struct {
	Projects []projects.Project `json:"projects"`
}

type pageInput struct {
	PageID string `json:"page_id" jsonschema:"Compact UUID of the page"`
}

const identityKey = "identity"

type callerIdentity struct {
	actor    acl.Principal
	clientID string
}

func newServer(projectReader ProjectReader) *mcp.Server {
	server := mcp.NewServer(&mcp.Implementation{Name: "synapse", Version: "0.1.0"}, nil)
	mcp.AddTool(server, &mcp.Tool{
		Name: "list_projects", Description: "List the projects visible to the signed-in Synapse user.",
		Annotations: &mcp.ToolAnnotations{ReadOnlyHint: true},
	}, func(ctx context.Context, req *mcp.CallToolRequest, _ struct{}) (*mcp.CallToolResult, projectList, error) {
		caller, err := authorizeTool(req, config.ProjectsReadScope)
		if err != nil {
			return nil, projectList{}, err
		}
		items, err := projectReader.List(ctx, caller.actor)
		if err != nil {
			slog.ErrorContext(ctx, "MCP project list unavailable")
			return nil, projectList{}, errors.New("projects unavailable")
		}
		slog.InfoContext(ctx, "project list read", "source", "mcp", "actor_id", caller.actor.ID, "client_id", caller.clientID)
		return nil, projectList{Projects: items}, nil
	})

	mcp.AddTool(server, &mcp.Tool{
		Name: "get_page", Description: "Read a page by ID in a project visible to the signed-in Synapse user.",
		Annotations: &mcp.ToolAnnotations{ReadOnlyHint: true},
	}, func(ctx context.Context, req *mcp.CallToolRequest, input pageInput) (*mcp.CallToolResult, projects.Page, error) {
		caller, err := authorizeTool(req, config.PagesReadScope)
		if err != nil {
			return nil, projects.Page{}, err
		}
		result, err := projectReader.GetPage(ctx, caller.actor, input.PageID, "")
		if errors.Is(err, projects.ErrNotFound) {
			return nil, projects.Page{}, errors.New("page not found")
		}
		if err != nil {
			slog.ErrorContext(ctx, "MCP page unavailable")
			return nil, projects.Page{}, errors.New("page unavailable")
		}
		return nil, result, nil
	})

	return server
}

func authorizeTool(req *mcp.CallToolRequest, scope string) (callerIdentity, error) {
	if req.Extra == nil || req.Extra.TokenInfo == nil {
		return callerIdentity{}, errors.New("authentication required")
	}
	token := req.Extra.TokenInfo
	if !slices.Contains(token.Scopes, scope) {
		return callerIdentity{}, errors.New("insufficient scope: " + scope)
	}
	caller, ok := token.Extra[identityKey].(callerIdentity)
	if !ok {
		return callerIdentity{}, errors.New("authentication required")
	}
	return caller, nil
}
