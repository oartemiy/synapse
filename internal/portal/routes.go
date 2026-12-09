package portal

import (
	"net/http"
	"strings"

	"github.com/oartemiy/synapse/internal/config"
	"github.com/oartemiy/synapse/internal/identity"
	"github.com/oartemiy/synapse/internal/members"
	"github.com/oartemiy/synapse/internal/projectmcp"
	"github.com/oartemiy/synapse/internal/projects"
	"github.com/oartemiy/synapse/internal/provider"
)

func New(cfg config.Config, ids *identity.Service, memberCreator members.Creator, projectService *projects.Service, oidc *provider.Provider) http.Handler {
	p := &Portal{cfg: cfg, ids: ids, members: memberCreator, projects: projectService, oidc: oidc, secure: strings.HasPrefix(cfg.Issuer, "https://")}
	m := http.NewServeMux()
	m.HandleFunc("GET /{$}", p.home)
	m.HandleFunc("GET /login", p.loginPage)
	m.HandleFunc("POST /login", p.login)
	m.HandleFunc("GET /register", p.registrationPage)
	m.HandleFunc("POST /register", p.registerForm)
	m.HandleFunc("POST /api/register", p.registerAPI)
	m.HandleFunc("POST /logout", p.logout)
	m.HandleFunc("POST /users", p.createUserForm)
	m.HandleFunc("GET /projects", p.projectsPage)
	m.HandleFunc("POST /projects", p.createProjectForm)
	m.HandleFunc("GET /projects/{project}", p.projectPage)
	m.HandleFunc("POST /projects/{project}/invitations", p.inviteForm)
	m.HandleFunc("POST /project-invitations/{invitation}/accept", p.acceptInvitationForm)
	m.HandleFunc("GET /api/me", p.me)
	m.HandleFunc("POST /api/users", p.createUserAPI)
	m.HandleFunc("GET /api/projects", p.listProjects)
	m.HandleFunc("POST /api/projects", p.createProject)
	m.HandleFunc("GET /api/projects/{project}", p.getProject)
	m.HandleFunc("POST /api/projects/{project}/invitations", p.inviteAPI)
	m.HandleFunc("GET /api/project-invitations", p.listInvitationsAPI)
	m.HandleFunc("POST /api/project-invitations/{invitation}/accept", p.acceptInvitationAPI)
	m.HandleFunc("PUT /api/projects/{project}/members/{user}", p.assignProjectPermission)
	m.HandleFunc("DELETE /api/projects/{project}/members/{user}", p.revokeProjectPermission)
	m.HandleFunc("GET "+provider.LoginPath, p.authorize)
	m.HandleFunc("POST /oidc/consent", p.consent)
	m.HandleFunc("GET /authorize", p.protocolBrowser)
	m.HandleFunc("GET "+provider.CallbackPath, p.protocolBrowser)
	m.HandleFunc("GET /.well-known/openid-configuration", oidc.Discover)
	m.Handle("GET /keys", oidc)
	m.HandleFunc("POST /oauth/token", oidc.Exchange)
	m.Handle("GET /userinfo", oidc)
	m.Handle("POST /userinfo", oidc)
	m.Handle("POST /revoke", oidc)
	m.Handle("POST /oauth/introspect", oidc)
	m.Handle("GET /ready", oidc)
	projectmcp.Register(m, cfg, projectService, oidc.ResourceGrant, http.HandlerFunc(oidc.Discover))
	return applyHTTPPolicy(cfg, m)
}
