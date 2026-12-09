package provider

import (
	"slices"
	"time"

	"github.com/oartemiy/synapse/internal/identity"
	"github.com/zitadel/oidc/v3/pkg/oidc"
)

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
