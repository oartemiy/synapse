package portal

import (
	"net/http"

	"github.com/oartemiy/synapse/internal/acl"
	"github.com/oartemiy/synapse/internal/projects"
)

type artifactsView struct {
	Project   projects.Project
	Files     []artifactStorageView
	CanUpload bool
	Upload    artifactUploadFields
	Next      string
}

type artifactUploadFields struct {
	Storages          []projects.StorageConnection
	CSRF              string
	UploadKey         string
	SelectedStorageID string
}

type artifactStorageView struct {
	artifactLink
	StorageLabel string
	MoveTargets  []projects.StorageConnection
}

type pageAttachments struct {
	CSRF        string
	Attachments []artifactLink
	Choices     []projects.Artifact
	Next        string
	NextChoices string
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
		Project: project, CanUpload: list.CanUpload,
		Next: artifactPageURL("/projects/"+project.ID+"/artifacts", "cursor", list.NextCursor),
	}
	if list.CanUpload {
		view.Upload.Storages, err = p.projects.ListStorages(r.Context(), actor, projectID)
		if err != nil {
			artifactError(w, r, err)
			return
		}
		view.Upload.CSRF, view.Upload.UploadKey = p.browser(w, r), newRequestKey()
	}
	for i := range list.Items {
		item := &list.Items[i]
		file := artifactStorageView{artifactLink: linkToArtifact(*item)}
		for _, storage := range view.Upload.Storages {
			if storage.ID == item.StorageID {
				file.StorageLabel = storage.Label
			} else if item.CanMove {
				file.MoveTargets = append(file.MoveTargets, storage)
			}
		}
		view.Files = append(view.Files, file)
	}
	page(w, http.StatusOK, "projectArtifacts", view)
}

func (p *handler) attachmentView(w http.ResponseWriter, r *http.Request, actor acl.Principal, result projects.PageAccess) (pageAttachments, error) {
	query := r.URL.Query()
	list, err := p.projects.ListArtifacts(r.Context(), actor, result.ProjectID, result.ID, "", query.Get("attachments"))
	if err != nil {
		return pageAttachments{}, err
	}
	path := projectPagePath(result.ProjectID, result.ID)
	view := pageAttachments{
		Attachments: artifactLinks(list.Items),
	}
	if list.NextCursor != nil {
		view.Next = materialURL(r, path, "attachments", *list.NextCursor)
	}
	if list.CanAttach {
		options, err := p.projects.ListArtifacts(r.Context(), actor, result.ProjectID, "", "", query.Get("choices"))
		if err != nil {
			return pageAttachments{}, err
		}
		if options.CanAttach {
			view.Choices, view.CSRF = options.Items, p.browser(w, r)
			if options.NextCursor != nil {
				view.NextChoices = materialURL(r, path, "choices", *options.NextCursor)
			}
		}
	}
	return view, nil
}

func (p *handler) attachArtifactForm(w http.ResponseWriter, r *http.Request) {
	session, ok := p.requireFormWrite(w, r)
	if !ok {
		return
	}
	projectID, pageID := r.PathValue("project"), r.PathValue("page")
	if err := p.projects.AttachArtifact(r.Context(), session.Principal(), projectID, pageID, r.PostForm.Get("artifact_id")); err != nil {
		artifactError(w, r, err)
		return
	}
	redirectToPage(w, r, projectID, pageID)
}
