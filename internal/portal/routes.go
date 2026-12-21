package portal

import (
	"net/http"
	"strings"

	"github.com/oartemiy/synapse/internal/config"
	"github.com/oartemiy/synapse/internal/identity"
	"github.com/oartemiy/synapse/internal/projects"
	"github.com/oartemiy/synapse/internal/provider"
)

const (
	activityAPI        = "GET /api/projects/{project}/activity"
	searchAPI          = "GET /api/projects/{project}/search"
	pageBodyLimit      = 512 * 1024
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
	projectService *projects.Service, oidc browserAuthorization,
) {
	p := &handler{
		cfg: cfg, ids: ids, projects: projectService,
		oidc: oidc, secure: strings.HasPrefix(cfg.Issuer, "https://"), artifactWrites: make(chan struct{}, 4),
	}
	handle := func(pattern string, handler http.HandlerFunc) {
		mount(pattern, handler)
	}
	pageWrite := func(pattern string, handler http.HandlerFunc) {
		mux.Handle(pattern, http.MaxBytesHandler(handler, pageBodyLimit))
	}
	for _, path := range []string{"/projects/{project}/pages/{page}/comments", "/projects/{project}/artifacts/{artifact}/comments"} {
		handle("GET /api"+path, p.listComments)
		mux.Handle("POST /api"+path, http.MaxBytesHandler(http.HandlerFunc(p.createComment), 64*1024))
		mux.Handle("POST "+path, http.MaxBytesHandler(http.HandlerFunc(p.commentForm), 64*1024))
	}
	handle("GET /{$}", p.home)
	handle("GET /login", p.loginPage)
	handle("POST /login", p.login)
	handle("GET /register", p.registrationPage)
	handle("POST /register", p.registerForm)
	handle("POST /api/register", p.registerAPI)
	handle("POST /logout", p.logout)
	handle("GET /projects", p.projectsPage)
	handle("POST /projects", p.createProjectForm)
	handle("GET /projects/{project}", p.projectPage)
	handle(activityAPI, p.activity)
	handle(searchAPI, p.search)
	handle("GET /projects/{project}/search", p.search)
	handle("GET /projects/{project}/activity", p.activity)
	handle("DELETE /api/projects/{project}/artifacts/{artifact}", p.deleteArtifact)
	handle("POST /projects/{project}/artifacts/{artifact}/delete", p.deleteArtifact)
	handle("GET /projects/{project}/publications/new", p.newPublication)
	handle("GET /projects/{project}/publications", p.projectPublications)
	pageWrite("POST /projects/{project}/publications/{publication}/revoke", p.revokePublicationForm)
	handle("DELETE /api/projects/{project}/publications/{publication}", p.revokePublicationAPI)
	pageWrite("POST /projects/{project}/publications", p.publishProjectForm)
	pageWrite("POST /api/projects/{project}/publications", p.publishProjectAPI)
	handle("GET /publications", p.publicationCatalog)
	handle("GET /publications/{publication}", p.readPublication)
	mux.Handle("GET /publications/{publication}/pages/{page}/files/{version}/download", artifactTransfer(p.downloadPublishedFile, 0))
	handle(newPageForm, p.newPage)
	handle("GET /projects/{project}/pages/{page}", p.readPage)
	handle(editPageForm, p.editPage)
	handle("GET "+PageLinkScriptPath, servePageLinkScript)
	handle("GET /projects/{project}/artifacts", p.artifactsPage)
	mux.Handle("POST /projects/{project}/artifacts", artifactTransfer(p.uploadArtifactForm, uploadBodyLimit))
	handle("POST /projects/{project}/pages/{page}/attachments", p.attachArtifactForm)
	handle("GET /api/projects/{project}/storages", p.listStorages)
	handle("GET /api/projects/{project}/artifacts", p.listArtifacts)
	mux.Handle("POST /api/projects/{project}/artifacts", artifactTransfer(p.uploadArtifactAPI, uploadBodyLimit))
	handle("GET /api/projects/{project}/pages/{page}/attachments", p.listArtifacts)
	handle("PUT /api/projects/{project}/pages/{page}/attachments/{artifact}", p.attachArtifactAPI)
	mux.Handle("GET /api/projects/{project}/artifacts/{artifact}/download", artifactTransfer(p.downloadArtifact, 0))
	handle("GET /projects/{project}/artifacts/{artifact}/versions", p.artifactVersionsPage)
	handle("GET /api/projects/{project}/artifacts/{artifact}/versions", p.listArtifactVersions)
	handle("GET /api/projects/{project}/artifacts/{artifact}/permissions", p.filePermissions)
	handle("PUT /api/projects/{project}/artifacts/{artifact}/permissions/{user}", p.changeFilePermission)
	handle("DELETE /api/projects/{project}/artifacts/{artifact}/permissions/{user}", p.changeFilePermission)
	handle("POST /projects/{project}/artifacts/{artifact}/permissions/{user}", p.changeFilePermission)
	pageWrite("PATCH /api/projects/{project}/artifacts/{artifact}", p.updateArtifact)
	pageWrite("POST /projects/{project}/artifacts/{artifact}/details", p.updateArtifact)
	mux.Handle("POST /projects/{project}/artifacts/{artifact}/versions", artifactTransfer(p.uploadArtifactForm, uploadBodyLimit))
	mux.Handle("POST /api/projects/{project}/artifacts/{artifact}/versions", artifactTransfer(p.uploadArtifactAPI, uploadBodyLimit))
	mux.Handle("GET /api/projects/{project}/artifacts/{artifact}/versions/{version}/download", artifactTransfer(p.downloadArtifact, 0))
	mux.Handle("POST /projects/{project}/artifacts/{artifact}/storage", artifactTransfer(p.moveArtifactForm, moveBodyLimit))
	mux.Handle("PUT /api/projects/{project}/artifacts/{artifact}/storage", artifactTransfer(p.moveArtifactAPI, moveBodyLimit))
	pageWrite(createPageForm, p.createPageForm)
	pageWrite(updatePageForm, p.updatePageForm)
	handle("POST /projects/{project}/invitations", p.inviteForm)
	handle("POST /project-invitations/{invitation}/accept", p.acceptInvitationForm)
	handle("GET /api/me", p.me)
	handle("GET /api/projects", p.listProjects)
	handle("POST /api/projects", p.createProject)
	handle("GET /api/projects/{project}", p.getProject)
	handle("GET /api/projects/{project}/pages", p.listPagesAPI)
	handle("GET /api/projects/{project}/pages/{page}", p.getPageAPI)
	pageWrite("POST /api/projects/{project}/pages", p.createPageAPI)
	pageWrite("PUT /api/projects/{project}/pages/{page}", p.updatePageAPI)
	handle("POST /api/projects/{project}/invitations", p.inviteAPI)
	handle("GET /api/project-invitations", p.listInvitationsAPI)
	handle("POST /api/project-invitations/{invitation}/accept", p.acceptInvitationAPI)
	handle("PUT /api/projects/{project}/members/{user}", p.updateProjectMember)
	handle("DELETE /api/projects/{project}/members/{user}", p.revokeProjectMembership)
	handle("GET "+provider.LoginPath, p.authorize)
	handle("POST /oidc/consent", p.consent)
	handle("GET /authorize", p.startAuthorization)
	handle("GET "+provider.CallbackPath, p.authorizationCallback)
}
