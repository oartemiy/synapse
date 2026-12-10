package portal

import (
	"net/http"
	"strings"

	"github.com/oartemiy/synapse/internal/config"
	"github.com/oartemiy/synapse/internal/identity"
	"github.com/oartemiy/synapse/internal/members"
	"github.com/oartemiy/synapse/internal/projects"
	"github.com/oartemiy/synapse/internal/provider"
)

const (
	createPageAPI  = "POST /api/projects/{project}/pages"
	updatePageAPI  = "PUT /api/projects/{project}/pages/{page}"
	createPageForm = "POST /projects/{project}/pages"
	updatePageForm = "POST /projects/{project}/pages/{page}/edit"
)

func IsPageWriteRoute(pattern string) bool {
	switch pattern {
	case createPageAPI, updatePageAPI, createPageForm, updatePageForm:
		return true
	}
	return false
}

func Register(m *http.ServeMux, cfg config.Config, ids *identity.Service, memberCreator members.Creator, projectService *projects.Service, oidc browserAuthorization) {
	p := &handler{cfg: cfg, ids: ids, members: memberCreator, projects: projectService, oidc: oidc, secure: strings.HasPrefix(cfg.Issuer, "https://")}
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
	m.HandleFunc("GET /projects/{project}/pages/new", p.newPage)
	m.HandleFunc("GET /projects/{project}/pages/{page}", p.readPage)
	m.HandleFunc("GET /projects/{project}/pages/{page}/edit", p.editPage)
	m.HandleFunc(createPageForm, p.createPageForm)
	m.HandleFunc(updatePageForm, p.updatePageForm)
	m.HandleFunc("POST /projects/{project}/invitations", p.inviteForm)
	m.HandleFunc("POST /project-invitations/{invitation}/accept", p.acceptInvitationForm)
	m.HandleFunc("GET /api/me", p.me)
	m.HandleFunc("POST /api/users", p.createUserAPI)
	m.HandleFunc("GET /api/projects", p.listProjects)
	m.HandleFunc("POST /api/projects", p.createProject)
	m.HandleFunc("GET /api/projects/{project}", p.getProject)
	m.HandleFunc("GET /api/projects/{project}/pages", p.listPagesAPI)
	m.HandleFunc("GET /api/projects/{project}/pages/{page}", p.getPageAPI)
	m.HandleFunc(createPageAPI, p.createPageAPI)
	m.HandleFunc(updatePageAPI, p.updatePageAPI)
	m.HandleFunc("POST /api/projects/{project}/invitations", p.inviteAPI)
	m.HandleFunc("GET /api/project-invitations", p.listInvitationsAPI)
	m.HandleFunc("POST /api/project-invitations/{invitation}/accept", p.acceptInvitationAPI)
	m.HandleFunc("PUT /api/projects/{project}/members/{user}", p.updateProjectMember)
	m.HandleFunc("DELETE /api/projects/{project}/members/{user}", p.revokeProjectMembership)
	m.HandleFunc("GET "+provider.LoginPath, p.authorize)
	m.HandleFunc("POST /oidc/consent", p.consent)
	m.HandleFunc("GET /authorize", p.startAuthorization)
	m.HandleFunc("GET "+provider.CallbackPath, p.authorizationCallback)
}
