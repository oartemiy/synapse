package portal

import (
	"errors"
	"html/template"
	"net/http"
	"net/url"
	"slices"
	"strconv"

	"github.com/oartemiy/synapse/internal/acl"
	"github.com/oartemiy/synapse/internal/projects"
)

type pageDetail struct {
	Comments discussionView
	projects.PageAccess
	pageAttachments
	RenderedContent template.HTML
}

type pageFormView struct {
	ProjectID string
	PageID    string
	CSRF      string
	Revision  int64
	Draft     projects.PageDraft
	Error     string
	Current   *projects.Page
	LinkPages []projects.PageSummary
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
	rendered, err := renderPageMarkdown(result.Content)
	if err != nil {
		http.Error(w, "Could not render page", http.StatusInternalServerError)
		return
	}
	comments, ok := p.discussion(w, r, session.Principal(), result.Revision, 0)
	if !ok {
		return
	}
	page(w, http.StatusOK, "projectPage", pageDetail{Comments: comments, PageAccess: result, pageAttachments: attachments, RenderedContent: rendered})
}

func (p *handler) newPage(w http.ResponseWriter, r *http.Request) {
	session, ok := p.require(w, r)
	if !ok {
		return
	}
	p.renderPageForm(w, r, session.Principal(), http.StatusOK, pageFormView{
		ProjectID: r.PathValue("project"),
	})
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
	p.renderPageForm(w, r, session.Principal(), http.StatusOK, pageFormView{
		ProjectID: current.ProjectID, PageID: current.ID, Revision: current.Revision,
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
		p.renderPageForm(w, r, session.Principal(), http.StatusBadRequest, form)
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
		p.renderPageForm(w, r, actor, http.StatusBadRequest, form)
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

func (p *handler) renderPageForm(w http.ResponseWriter, r *http.Request, actor acl.Principal, status int, form pageFormView) {
	list, err := p.projects.ListPages(r.Context(), actor, form.ProjectID)
	if err != nil {
		projectError(w, err)
		return
	}
	if !list.CanEdit {
		projectError(w, projects.ErrForbidden)
		return
	}
	form.ProjectID = list.ID
	if form.CSRF == "" {
		form.CSRF = p.browser(w, r)
	}
	form.LinkPages = slices.DeleteFunc(list.Pages, func(choice projects.PageSummary) bool { return choice.ID == form.PageID })
	page(w, status, "projectPageForm", form)
}

func (p *handler) readPageForm(w http.ResponseWriter, r *http.Request) (pageFormView, bool) {
	if !parseForm(w, r) {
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
	http.Redirect(w, r, projectPagePath(projectID, pageID), http.StatusSeeOther) //nolint:gosec // projectPagePath starts at /projects/ and escapes both IDs.
}

func projectPagePath(projectID, pageID string) string {
	return "/projects/" + url.PathEscape(projectID) + "/pages/" + url.PathEscape(pageID)
}
