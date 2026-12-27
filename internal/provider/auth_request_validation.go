package provider

import (
	"encoding/base64"
	"slices"

	"github.com/zitadel/oidc/v3/pkg/oidc"

	"github.com/oartemiy/synapse/internal/config"
)

func validateAuthRequest(data *oidc.AuthRequest, registration config.Client, resource, mcpResource string) error {
	if registration.MCP {
		if resource == "" || resource != mcpResource {
			return oidc.ErrInvalidTarget()
		}
		supported := config.MCPScopes()
		if len(data.Scopes) == 0 || slices.ContainsFunc(data.Scopes, func(scope string) bool {
			return !slices.Contains(supported, scope)
		}) {
			return oidc.ErrInvalidScope()
		}
		if data.MaxAge != nil {
			return oidc.ErrInvalidRequest().WithDescription("max_age is unavailable for this OAuth client")
		}
	} else {
		if resource != "" {
			return oidc.ErrInvalidTarget()
		}
		if !slices.Contains(data.Scopes, oidc.ScopeOpenID) ||
			slices.ContainsFunc(data.Scopes, func(scope string) bool {
				return scope != oidc.ScopeOpenID && scope != oidc.ScopeProfile && (registration.ID != "gitlab" || scope != oidc.ScopeEmail)
			}) {
			return oidc.ErrInvalidScope()
		}
	}
	for _, prompt := range data.Prompt {
		if prompt != oidc.PromptNone && prompt != oidc.PromptLogin {
			return oidc.ErrInvalidRequest().WithDescription("unsupported prompt")
		}
	}
	if data.IDTokenHint != "" || (data.ResponseMode != "" && data.ResponseMode != oidc.ResponseModeQuery) {
		return oidc.ErrInvalidRequest().WithDescription("unsupported authorization parameters")
	}
	if data.CodeChallenge != "" || data.CodeChallengeMethod != "" || (registration.MCP || registration.ID == "gitlab" || registration.ID == "overleaf" || registration.Secret == "") {
		decoded, err := base64.RawURLEncoding.Strict().DecodeString(data.CodeChallenge)
		if err != nil || len(decoded) != 32 || data.CodeChallengeMethod != oidc.CodeChallengeMethodS256 {
			return oidc.ErrInvalidRequest().WithDescription("a valid PKCE S256 challenge is required")
		}
	}
	return nil
}
