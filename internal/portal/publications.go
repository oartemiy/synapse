package portal

import (
	"errors"
	"net/http"
	"net/url"
	"strconv"

	"github.com/oartemiy/synapse/internal/projects"
)

type publicationFormView struct {
	Project  projects.Project
	Pages    []projects.PublicationOption
	CSRF     string
	MaxPages int
	MaxFiles int
}

func (p *handler) newPublication(w http.ResponseWriter, r *http.Request) {
	session, ok := p.require(w, r)
	if !ok {
		return
	}
	project, options, err := p.projects.PublicationOptions(r.Context(), session.Principal(), r.PathValue("project"))
	if err != nil {
		projectError(w, err)
		return
	}
	page(w, http.StatusOK, "publicationForm", publicationFormView{
		Project: project, Pages: options, CSRF: p.browser(w, r),
		MaxPages: projects.MaxPublicationPages, MaxFiles: projects.MaxPublicationFiles,
	})
}

func (p *handler) publishProjectForm(w http.ResponseWriter, r *http.Request) {
	session, ok := p.requireFormWrite(w, r)
	if !ok {
		return
	}
	if r.PostForm.Get("confirm_public") != "yes" {
		http.Error(w, "Confirm that the snapshot will be public", http.StatusBadRequest)
		return
	}
	var pages []projects.PublicationSelection
	for _, id := range r.PostForm["page_id"] {
		revision, err := strconv.ParseInt(r.PostForm.Get("revision_"+id), 10, 64)
		if err != nil {
			publicationWriteError(w, projects.ErrPublicationSelection)
			return
		}
		pages = append(pages, projects.PublicationSelection{
			PageID: id, Revision: revision, VersionIDs: r.PostForm["version_"+id],
		})
	}
	publication, err := p.projects.PublishProject(r.Context(), session.Principal(), r.PathValue("project"), pages)
	if err != nil {
		publicationWriteError(w, err)
		return
	}
	http.Redirect(w, r, publicationURL(publication.ID), http.StatusSeeOther)
}

func (p *handler) publishProjectAPI(w http.ResponseWriter, r *http.Request) {
	session, ok := p.requireAPIWrite(w, r)
	if !ok {
		return
	}
	var input struct {
		Pages []projects.PublicationSelection `json:"pages"`
	}
	if !readJSON(w, r, &input) {
		return
	}
	publication, err := p.projects.PublishProject(r.Context(), session.Principal(), r.PathValue("project"), input.Pages)
	if err != nil {
		publicationWriteError(w, err)
		return
	}
	w.Header().Set("Location", publicationURL(publication.ID))
	writeJSON(w, http.StatusCreated, publication)
}

func (p *handler) projectPublications(w http.ResponseWriter, r *http.Request) {
	session, ok := p.require(w, r)
	if !ok {
		return
	}
	history, err := p.projects.ProjectPublicationHistory(r.Context(), session.Principal(),
		r.PathValue("project"), r.URL.Query().Get("before"))
	if err != nil {
		projectError(w, err)
		return
	}
	page(w, http.StatusOK, "projectPublications", struct {
		projects.ProjectPublicationHistory
		CSRF    string
		Revoked bool
	}{
		ProjectPublicationHistory: history,
		CSRF:                      p.browser(w, r), Revoked: r.URL.Query().Get("revoked") == "1",
	})
}

func (p *handler) revokePublicationForm(w http.ResponseWriter, r *http.Request) {
	session, ok := p.requireFormWrite(w, r)
	if !ok {
		return
	}
	projectID := r.PathValue("project")
	if err := p.projects.RevokePublication(r.Context(), session.Principal(), projectID, r.PathValue("publication")); err != nil {
		projectError(w, err)
		return
	}
	http.Redirect(w, r, "/projects/"+url.PathEscape(projectID)+"/publications?revoked=1", http.StatusSeeOther)
}

func (p *handler) revokePublicationAPI(w http.ResponseWriter, r *http.Request) {
	session, ok := p.requireAPIWrite(w, r)
	if !ok {
		return
	}
	err := p.projects.RevokePublication(r.Context(), session.Principal(), r.PathValue("project"), r.PathValue("publication"))
	if err != nil {
		projectError(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func publicationWriteError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, projects.ErrPublicationSelection):
		http.Error(w, err.Error(), http.StatusBadRequest)
	case errors.Is(err, projects.ErrPageConflict):
		http.Error(w, "A selected page changed. Reopen the publication form and review the current revision.", http.StatusConflict)
	default:
		projectError(w, err)
	}
}

func publicationURL(id string) string {
	return "/publications/" + id
}

func (p *handler) publicationCatalog(w http.ResponseWriter, r *http.Request) {
	catalog, err := p.projects.ListPublications(r.Context(), r.URL.Query().Get("before"))
	if err != nil {
		projectError(w, err)
		return
	}
	page(w, http.StatusOK, "publicationCatalog", catalog)
}

func (p *handler) readPublication(w http.ResponseWriter, r *http.Request) {
	snapshot, err := p.projects.GetPublication(r.Context(), r.PathValue("publication"))
	if err != nil {
		projectError(w, err)
		return
	}
	page(w, http.StatusOK, "publication", snapshot)
}

func (p *handler) downloadPublishedFile(w http.ResponseWriter, r *http.Request) {
	file, body, err := p.projects.OpenPublishedFile(r.Context(), r.PathValue("publication"), r.PathValue("page"), r.PathValue("version"))
	if err != nil {
		artifactError(w, r, err)
		return
	}
	writeArtifactDownload(w, r, file.Filename, file.SizeBytes, file.VersionID, body)
}
