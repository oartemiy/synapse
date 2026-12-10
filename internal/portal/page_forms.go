package portal

import (
	"errors"
	"net/http"
	"net/url"
	"strconv"

	"github.com/oartemiy/synapse/internal/projects"
)

type pageFormView struct {
	ProjectID string
	PageID    string
	CSRF      string
	Revision  int64
	Draft     projects.PageDraft
	Error     string
	Current   *projects.Page
}

func (p *handler) readPage(w http.ResponseWriter, r *http.Request) {
	session, ok := p.require(w, r)
	if !ok {
		return
	}
	result, err := p.projects.GetPageAccess(r.Context(), session.Principal(), r.PathValue("page"), r.PathValue("project"))
	if err != nil {
		projectError(w, err)
		return
	}
	attachments, err := p.attachmentView(w, r, session.Principal(), result)
	if err != nil {
		artifactError(w, r, err)
		return
	}
	page(w, http.StatusOK, "projectPage", pageDetail{PageAccess: result, pageAttachments: attachments})
}

func (p *handler) newPage(w http.ResponseWriter, r *http.Request) {
	session, ok := p.require(w, r)
	if !ok {
		return
	}
	project, err := p.projects.PageCreationProject(r.Context(), session.Principal(), r.PathValue("project"))
	if err != nil {
		projectError(w, err)
		return
	}
	page(w, http.StatusOK, "projectPageForm", pageFormView{ProjectID: project.ID, CSRF: p.browser(w, r)})
}

func (p *handler) editPage(w http.ResponseWriter, r *http.Request) {
	session, ok := p.require(w, r)
	if !ok {
		return
	}
	current, err := p.projects.GetPageForEdit(r.Context(), session.Principal(), r.PathValue("page"), r.PathValue("project"))
	if err != nil {
		projectError(w, err)
		return
	}
	page(w, http.StatusOK, "projectPageForm", pageFormView{
		ProjectID: current.ProjectID, PageID: current.ID, Revision: current.Revision, CSRF: p.browser(w, r),
		Draft: projects.PageDraft{Title: current.Title, Content: current.Content},
	})
}

func (p *handler) createPageForm(w http.ResponseWriter, r *http.Request) {
	session, ok := p.require(w, r)
	if !ok {
		return
	}
	form, ok := p.readPageForm(w, r)
	if !ok {
		return
	}
	created, err := p.projects.CreatePage(r.Context(), session.Principal(), form.ProjectID, form.Draft)
	if errors.Is(err, projects.ErrInvalidPage) {
		form.Error = err.Error()
		page(w, http.StatusBadRequest, "projectPageForm", form)
		return
	}
	if err != nil {
		projectError(w, err)
		return
	}
	redirectToPage(w, r, created.ProjectID, created.ID)
}

func (p *handler) updatePageForm(w http.ResponseWriter, r *http.Request) {
	session, ok := p.require(w, r)
	if !ok {
		return
	}
	form, ok := p.readPageForm(w, r)
	if !ok {
		return
	}
	expected := projects.PageVersion{PageID: form.PageID, Revision: form.Revision}
	actor := session.Principal()
	err := p.projects.UpdatePage(r.Context(), actor, form.ProjectID, form.PageID, form.Draft, &expected)
	switch {
	case errors.Is(err, projects.ErrInvalidPage):
		form.Error = err.Error()
		page(w, http.StatusBadRequest, "projectPageForm", form)
	case errors.Is(err, projects.ErrPageConflict):
		current, err := p.projects.GetPageForEdit(r.Context(), actor, form.PageID, form.ProjectID)
		if err != nil {
			projectError(w, err)
			return
		}
		form.Current = &current
		page(w, http.StatusConflict, "projectPageForm", form)
	case err != nil:
		projectError(w, err)
	default:
		redirectToPage(w, r, form.ProjectID, form.PageID)
	}
}

func (p *handler) readPageForm(w http.ResponseWriter, r *http.Request) (pageFormView, bool) {
	if err := r.ParseForm(); err != nil {
		pageBodyError(w, err)
		return pageFormView{}, false
	}
	csrf := r.PostForm.Get("csrf")
	if !p.checkCSRF(w, r, csrf) {
		return pageFormView{}, false
	}
	if !r.PostForm.Has("title") || !r.PostForm.Has("content") {
		http.Error(w, "Title and content are required", http.StatusBadRequest)
		return pageFormView{}, false
	}
	form := pageFormView{
		CSRF: csrf, ProjectID: r.PathValue("project"), PageID: r.PathValue("page"),
		Draft: projects.PageDraft{Title: r.PostForm.Get("title"), Content: r.PostForm.Get("content")},
	}
	if form.PageID != "" {
		revision, err := strconv.ParseInt(r.PostForm.Get("revision"), 10, 64)
		if err != nil || revision <= 0 {
			http.Error(w, "Invalid page revision", http.StatusBadRequest)
			return pageFormView{}, false
		}
		form.Revision = revision
	}
	return form, true
}

func redirectToPage(w http.ResponseWriter, r *http.Request, projectID, pageID string) {
	http.Redirect(w, r, "/projects/"+url.PathEscape(projectID)+"/pages/"+url.PathEscape(pageID), http.StatusSeeOther)
}
