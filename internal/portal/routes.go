package portal

import (
	"net/http"
	"strings"

	"github.com/oartemiy/synapse/internal/config"
	"github.com/oartemiy/synapse/internal/gitlab"
	"github.com/oartemiy/synapse/internal/identity"
	"github.com/oartemiy/synapse/internal/projects"
	"github.com/oartemiy/synapse/internal/provider"
)

const (
	guestLinkBase      = "/projects/{project}/guest-links"
	guestHistoryAPI    = "GET /api" + guestLinkBase
	guestIssueAPI      = "POST /api" + guestLinkBase
	activityAPI        = "GET /api/projects/{project}/activity"
	searchAPI          = "GET /api/projects/{project}/search"
	largeFormLimit     = 512 * 1024
	createPageForm     = "POST /projects/{project}/pages"
	updatePageForm     = "POST /projects/{project}/pages/{page}/edit"
	newPageForm        = "GET /projects/{project}/pages/new"
	editPageForm       = "GET /projects/{project}/pages/{page}/edit"
	PageLinkScriptPath = "/assets/page-links.js"
)

func IsPageFormRoute(pattern string) bool {
	switch pattern {
	case newPageForm, editPageForm, createPageForm, updatePageForm:
		return true
	}
	return false
}

func Register(
	mux *http.ServeMux, mount func(string, http.Handler),
	cfg config.Config, ids *identity.Service,
	projectService *projects.Service, oidc browserAuthorization, integrations ...*gitlab.Service,
) {
	p := &handler{
		cfg: cfg, ids: ids, projects: projectService,
		oidc: oidc, secure: strings.HasPrefix(cfg.Issuer, "https://"), artifactWrites: make(chan struct{}, 4),
	}
	routes := portalRoutes{handler: p, mux: mux, mount: mount}
	if len(integrations) > 0 && integrations[0] != nil {
		p.gitlab = integrations[0]
		routes.handle("GET /projects/{project}/gitlab", p.openRepository)
		routes.handle("POST /projects/{project}/gitlab", p.requestRepository)
		routes.handle("POST /api/projects/{project}/gitlab", p.requestRepository)
		routes.handle("POST /api/projects/{project}/gitlab/retry", p.requestRepository)
		routes.handle("GET /api/projects/{project}/gitlab", p.repositoryStatus)
		mux.HandleFunc("POST /hooks/gitlab/{binding}", p.gitlab.Push)
	}
	if p.gitlab != nil || cfg.OverleafURL != "" {
		routes.handle("GET /logout/continue", p.continueLogout)
	}
	if p.gitlab != nil && cfg.OverleafURL != "" {
		routes.handle("GET /logout/gitlab", p.finishGitLabLogout)
	}
	routes.accountRoutes()
	routes.projectRoutes()
	routes.pageRoutes()
	routes.artifactRoutes()
	routes.publicationRoutes()
	routes.commentRoutes()
	routes.guestLinkRoutes()
}

type portalRoutes struct {
	*handler
	mux   *http.ServeMux
	mount func(string, http.Handler)
}

func (p portalRoutes) handle(pattern string, h http.HandlerFunc) {
	p.mount(pattern, h)
}

func (p portalRoutes) write(pattern string, h http.HandlerFunc, limit int64) {
	p.mux.Handle(pattern, http.MaxBytesHandler(h, limit))
}

func (p portalRoutes) accountRoutes() {
	p.handle("GET /{$}", p.home)
	p.handle("GET /login", p.loginPage)
	p.handle("POST /login", p.login)
	p.handle("GET /register", p.registrationPage)
	p.handle("POST /register", p.registerForm)
	p.handle("POST /api/register", p.registerAPI)
	p.handle("POST /logout", p.logout)
	p.handle("GET /api/me", p.me)
	p.handle("GET "+provider.LoginPath, p.authorize)
	p.handle("POST /oidc/consent", p.consent)
	p.handle("GET /authorize", p.startAuthorization)
	p.handle("GET "+provider.CallbackPath, p.authorizationCallback)
}

func (p portalRoutes) projectRoutes() {
	p.handle("GET /projects", p.projectsPage)
	p.handle("POST /projects", p.createProjectForm)
	p.handle("GET /projects/{project}", p.projectPage)
	p.handle(activityAPI, p.activity)
	p.handle(searchAPI, p.search)
	p.handle("GET /projects/{project}/search", p.search)
	p.handle("GET /projects/{project}/activity", p.activity)
	p.handle("POST /projects/{project}/invitations", p.inviteForm)
	p.handle("POST /project-invitations/{invitation}/accept", p.acceptInvitationForm)
	p.handle("GET /api/projects", p.listProjects)
	p.handle("POST /api/projects", p.createProject)
	p.handle("GET /api/projects/{project}", p.getProject)
	p.handle("POST /api/projects/{project}/invitations", p.inviteAPI)
	p.handle("GET /api/project-invitations", p.listInvitationsAPI)
	p.handle("POST /api/project-invitations/{invitation}/accept", p.acceptInvitationAPI)
	p.handle("PUT /api/projects/{project}/members/{user}", p.updateProjectMember)
	p.handle("DELETE /api/projects/{project}/members/{user}", p.revokeProjectMembership)
}

func (p portalRoutes) pageRoutes() {
	p.handle(newPageForm, p.newPage)
	p.handle("GET /projects/{project}/pages/{page}", p.readPage)
	p.handle(editPageForm, p.editPage)
	p.handle("GET "+PageLinkScriptPath, servePageLinkScript)
	p.write(createPageForm, p.createPageForm, largeFormLimit)
	p.write(updatePageForm, p.updatePageForm, largeFormLimit)
	p.handle("GET /api/projects/{project}/pages", p.listPagesAPI)
	p.handle("GET /api/projects/{project}/pages/{page}", p.getPageAPI)
	p.write("POST /api/projects/{project}/pages", p.createPageAPI, largeFormLimit)
	p.write("PUT /api/projects/{project}/pages/{page}", p.updatePageAPI, largeFormLimit)
}

func (p portalRoutes) artifactRoutes() {
	p.handle("DELETE /api/projects/{project}/artifacts/{artifact}", p.deleteArtifact)
	p.handle("POST /projects/{project}/artifacts/{artifact}/delete", p.deleteArtifact)
	p.handle("GET /projects/{project}/artifacts", p.artifactsPage)
	p.mux.Handle("POST /projects/{project}/artifacts", artifactTransfer(p.uploadArtifactForm, uploadBodyLimit))
	p.handle("POST /projects/{project}/pages/{page}/attachments", p.attachArtifactForm)
	p.handle("GET /api/projects/{project}/storages", p.listStorages)
	p.handle("GET /api/projects/{project}/artifacts", p.listArtifacts)
	p.mux.Handle("POST /api/projects/{project}/artifacts", artifactTransfer(p.uploadArtifactAPI, uploadBodyLimit))
	p.handle("GET /api/projects/{project}/pages/{page}/attachments", p.listArtifacts)
	p.handle("PUT /api/projects/{project}/pages/{page}/attachments/{artifact}", p.attachArtifactAPI)
	p.mux.Handle("GET /api/projects/{project}/artifacts/{artifact}/download", artifactTransfer(p.downloadArtifact, 0))
	p.handle("GET /projects/{project}/artifacts/{artifact}/versions", p.artifactVersionsPage)
	p.handle("GET /api/projects/{project}/artifacts/{artifact}/versions", p.listArtifactVersions)
	p.handle("GET /api/projects/{project}/artifacts/{artifact}/permissions", p.filePermissions)
	p.handle("PUT /api/projects/{project}/artifacts/{artifact}/permissions/{user}", p.changeFilePermission)
	p.handle("DELETE /api/projects/{project}/artifacts/{artifact}/permissions/{user}", p.changeFilePermission)
	p.handle("POST /projects/{project}/artifacts/{artifact}/permissions/{user}", p.changeFilePermission)
	p.write("PATCH /api/projects/{project}/artifacts/{artifact}", p.updateArtifact, largeFormLimit)
	p.write("POST /projects/{project}/artifacts/{artifact}/details", p.updateArtifact, largeFormLimit)
	p.mux.Handle("POST /projects/{project}/artifacts/{artifact}/versions", artifactTransfer(p.uploadArtifactForm, uploadBodyLimit))
	p.mux.Handle("POST /api/projects/{project}/artifacts/{artifact}/versions", artifactTransfer(p.uploadArtifactAPI, uploadBodyLimit))
	p.mux.Handle("GET /api/projects/{project}/artifacts/{artifact}/versions/{version}/download", artifactTransfer(p.downloadArtifact, 0))
	p.mux.Handle("POST /projects/{project}/artifacts/{artifact}/storage", artifactTransfer(p.moveArtifactForm, moveBodyLimit))
	p.mux.Handle("PUT /api/projects/{project}/artifacts/{artifact}/storage", artifactTransfer(p.moveArtifactAPI, moveBodyLimit))
}

func (p portalRoutes) publicationRoutes() {
	p.handle("GET /projects/{project}/publications/new", p.newPublication)
	p.handle("GET /projects/{project}/publications", p.projectPublications)
	p.write("POST /projects/{project}/publications/{publication}/revoke", p.revokePublicationForm, largeFormLimit)
	p.handle("DELETE /api/projects/{project}/publications/{publication}", p.revokePublicationAPI)
	p.write("POST /projects/{project}/publications", p.publishProjectForm, largeFormLimit)
	p.write("POST /api/projects/{project}/publications", p.publishProjectAPI, largeFormLimit)
	p.handle("GET /publications", p.publicationCatalog)
	p.handle("GET /publications/{publication}", p.readPublication)
	p.mux.Handle("GET /publications/{publication}/pages/{page}/files/{version}/download", artifactTransfer(p.downloadPublishedFile, 0))
}

func (p portalRoutes) guestLinkRoutes() {
	p.handle("GET "+guestLinkBase+"/new", p.guestLinkForm)
	p.handle("GET "+guestLinkBase, p.guestLinkList)
	p.handle(guestHistoryAPI, p.guestLinkList)
	p.handle("POST "+guestLinkBase, p.issueGuestLink)
	p.handle(guestIssueAPI, p.issueGuestLinkAPI)
	p.handle("POST "+guestLinkBase+"/{link}/revoke", p.revokeGuestLink)
	p.handle("DELETE /api"+guestLinkBase+"/{link}", p.revokeGuestLink)
	p.handle("GET /g/{secret}", p.guestPage)
	p.mux.Handle("GET /g/{secret}/files/{version}/download", artifactTransfer(p.downloadGuestFile, 0))
}

func (p portalRoutes) commentRoutes() {
	for _, path := range []string{"/projects/{project}/pages/{page}/comments", "/projects/{project}/artifacts/{artifact}/comments"} {
		p.handle("GET /api"+path, p.listComments)
		p.write("POST /api"+path, p.createComment, 64*1024)
		p.write("POST "+path, p.commentForm, 64*1024)
	}
}
