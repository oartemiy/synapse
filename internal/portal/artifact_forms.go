package portal

import (
	"net/http"

	"github.com/oartemiy/synapse/internal/acl"
	"github.com/oartemiy/synapse/internal/projects"
)

type artifactsView struct {
	Project   projects.Project
	Files     []artifactLink
	CanUpload bool
	Storages  []projects.StorageConnection
	CSRF      string
	UploadKey string
	Next      string
}

type pageAttachments struct {
	CSRF        string
	Attachments []artifactLink
	Choices     []projects.Artifact
	Next        string
	NextChoices string
}

type pageDetail struct {
	projects.PageAccess
	pageAttachments
}

func (p *handler) artifactsPage(w http.ResponseWriter, r *http.Request) {
	session, ok := p.require(w, r)
	if !ok {
		return
	}
	projectID := r.PathValue("project")
	actor := session.Principal()
	project, err := p.projects.Get(r.Context(), actor, projectID)
	if err != nil {
		projectError(w, err)
		return
	}
	list, err := p.projects.ListArtifacts(r.Context(), actor, projectID, "", "", r.URL.Query().Get("cursor"))
	if err != nil {
		artifactError(w, r, err)
		return
	}
	view := artifactsView{
		Project: project, Files: artifactLinks(list.Items), CanUpload: list.CanUpload,
		Next: artifactPageURL("/projects/"+project.ID+"/artifacts", "cursor", list.NextCursor),
	}
	if list.CanUpload {
		view.Storages, err = p.projects.ListStorages(r.Context(), actor, projectID)
		if err != nil {
			artifactError(w, r, err)
			return
		}
		view.CSRF, view.UploadKey = p.browser(w, r), newUploadKey()
	}
	page(w, http.StatusOK, "projectArtifacts", view)
}

func (p *handler) attachmentView(w http.ResponseWriter, r *http.Request, actor acl.Principal, result projects.PageAccess) (pageAttachments, error) {
	query := r.URL.Query()
	list, err := p.projects.ListArtifacts(r.Context(), actor, result.ProjectID, result.ID, "", query.Get("attachments"))
	if err != nil {
		return pageAttachments{}, err
	}
	path := "/projects/" + result.ProjectID + "/pages/" + result.ID
	view := pageAttachments{
		Attachments: artifactLinks(list.Items), Next: artifactPageURL(path, "attachments", list.NextCursor),
	}
	if list.CanAttach {
		options, err := p.projects.ListArtifacts(r.Context(), actor, result.ProjectID, "", "", query.Get("choices"))
		if err != nil {
			return pageAttachments{}, err
		}
		if options.CanAttach {
			view.Choices, view.CSRF = options.Items, p.browser(w, r)
			view.NextChoices = artifactPageURL(path, "choices", options.NextCursor)
		}
	}
	return view, nil
}

func (p *handler) attachArtifactForm(w http.ResponseWriter, r *http.Request) {
	session, ok := p.require(w, r)
	if !ok || !parseForm(w, r) || !p.checkCSRF(w, r, r.PostForm.Get("csrf")) {
		return
	}
	projectID, pageID := r.PathValue("project"), r.PathValue("page")
	if err := p.projects.AttachArtifact(r.Context(), session.Principal(), projectID, pageID, r.PostForm.Get("artifact_id")); err != nil {
		artifactError(w, r, err)
		return
	}
	redirectToPage(w, r, projectID, pageID)
}
