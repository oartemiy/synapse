package provider

import (
	"errors"
	"testing"

	"github.com/zitadel/oidc/v3/pkg/oidc"

	"github.com/oartemiy/synapse/internal/config"
)

func TestValidateAuthRequestUnsupportedParameters(t *testing.T) {
	const mcpResource = "https://portal.example/mcp"
	maxAge := uint(60)
	tests := []struct {
		name         string
		request      oidc.AuthRequest
		registration config.Client
		resource     string
		description  string
	}{
		{
			name: "MCP max_age",
			request: oidc.AuthRequest{
				Scopes: oidc.SpaceDelimitedArray{config.ProjectsReadScope},
				MaxAge: &maxAge,
			},
			registration: config.Client{MCP: true},
			resource:     mcpResource,
			description:  "max_age is unavailable for this OAuth client",
		},
		{
			name: "unsupported prompt",
			request: oidc.AuthRequest{
				Scopes: oidc.SpaceDelimitedArray{oidc.ScopeOpenID},
				Prompt: oidc.SpaceDelimitedArray{"consent"},
			},
			description: "unsupported prompt",
		},
		{
			name: "unsupported response mode",
			request: oidc.AuthRequest{
				Scopes:       oidc.SpaceDelimitedArray{oidc.ScopeOpenID},
				ResponseMode: "fragment",
			},
			description: "unsupported authorization parameters",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := validateAuthRequest(&tt.request, tt.registration, tt.resource, mcpResource)
			var protocolError *oidc.Error
			if !errors.As(err, &protocolError) ||
				protocolError.ErrorType != oidc.ErrInvalidRequest().ErrorType ||
				protocolError.Description != tt.description {
				t.Fatalf("expected invalid_request with description %q, got %v", tt.description, err)
			}
		})
	}
}
