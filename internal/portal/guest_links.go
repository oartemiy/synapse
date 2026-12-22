package portal

import (
	"errors"
	"html/template"
	"net/http"
	"net/url"
	"strconv"

	"github.com/oartemiy/synapse/internal/projects"
)

// The two owner GET routes accept at most one nonempty query value.
func guestQueryValue(r *http.Request, name string) (string, error) {
	q, err := url.ParseQuery(r.URL.RawQuery)
	if err == nil && len(q) == 0 {
		return "", nil
	}
	if err != nil || len(q) != 1 || len(q[name]) != 1 || q.Get(name) == "" {
		return "", projects.ErrInvalid
	}
	return q.Get(name), nil
}

func (p *handler) guestLinkForm(w http.ResponseWriter, r *http.Request) {
	session, ok := p.require(w, r)
	if !ok {
		return
	}
	pageID, err := guestQueryValue(r, "page")
	if err != nil || pageID == "" {
		projectError(w, projects.ErrInvalid)
		return
	}
	projectID := r.PathValue("project")
	option, err := p.projects.GuestOptions(r.Context(), session.Principal(), projectID, pageID)
	if err != nil {
		projectError(w, err)
		return
	}
	rendered, err := renderMarkdown(guestMarkdown, option.Content)
	if err != nil {
		projectError(w, err)
		return
	}
	page(w, http.StatusOK, "guestLinkForm", struct {
		ProjectID, PageID, CSRF, Key string
		Title                        string
		Revision                     int64
		Rendered                     template.HTML
		Files                        []projects.PublishedFile
		MaxFiles, MaxDays, Days      int
	}{
		ProjectID: projectID, PageID: pageID, CSRF: p.browser(w, r), Key: newRequestKey(),
		Title: option.Title, Revision: option.Revision, Rendered: rendered, Files: option.Files,
		MaxFiles: projects.MaxGuestFiles, MaxDays: projects.MaxGuestDays, Days: projects.DefaultGuestDays,
	})
}

func (p *handler) guestLinkList(w http.ResponseWriter, r *http.Request) {
	session, ok := p.require(w, r)
	if !ok {
		return
	}
	before, err := guestQueryValue(r, "before")
	if err != nil {
		projectError(w, projects.ErrInvalid)
		return
	}
	projectID := r.PathValue("project")
	history, err := p.projects.GuestLinks(r.Context(), session.Principal(), projectID, before)
	if err != nil {
		projectError(w, err)
		return
	}
	if r.Pattern == guestHistoryAPI {
		writeJSON(w, http.StatusOK, history)
		return
	}
	page(w, http.StatusOK, "guestLinkList", struct {
		projects.GuestHistory
		ProjectID, CSRF string
	}{history, projectID, p.browser(w, r)})
}

func guestFormSelection(form url.Values) (projects.GuestSelection, error) {
	for _, k := range []string{"csrf", "request_id", "page_id", "revision", "ttl_days"} {
		if len(form[k]) != 1 {
			return projects.GuestSelection{}, projects.ErrInvalid
		}
	}
	rev, err := strconv.ParseInt(form.Get("revision"), 10, 64)
	if err != nil {
		return projects.GuestSelection{}, projects.ErrInvalid
	}
	days, err := strconv.ParseInt(form.Get("ttl_days"), 10, 32)
	if err != nil {
		return projects.GuestSelection{}, projects.ErrInvalid
	}
	return projects.GuestSelection{PageID: form.Get("page_id"), Revision: rev, VersionIDs: append([]string{}, form["version_id"]...), TTLDays: int32(days)}, nil
}

func guestAPISelection(w http.ResponseWriter, r *http.Request) (projects.GuestSelection, bool) {
	days := int32(projects.DefaultGuestDays)
	input := struct {
		PageID     string   `json:"page_id"`
		Revision   int64    `json:"revision"`
		VersionIDs []string `json:"version_ids"`
		Days       *int32   `json:"ttl_days"`
	}{Days: &days}
	if !readJSON(w, r, &input) {
		return projects.GuestSelection{}, false
	}
	if input.Days == nil {
		projectError(w, projects.ErrInvalid)
		return projects.GuestSelection{}, false
	}
	return projects.GuestSelection{
		PageID: input.PageID, Revision: input.Revision, VersionIDs: input.VersionIDs, TTLDays: *input.Days,
	}, true
}

func (p *handler) issueGuestLink(w http.ResponseWriter, r *http.Request) {
	session, ok := p.requireFormWrite(w, r)
	if !ok {
		return
	}
	selection, err := guestFormSelection(r.PostForm)
	if err != nil {
		projectError(w, err)
		return
	}
	issued, err := p.projects.IssueGuestLink(r.Context(), session.Principal(), r.PathValue("project"), r.PostForm.Get("request_id"), selection)
	p.guestIssueResult(w, r, issued, err)
}

func (p *handler) issueGuestLinkAPI(w http.ResponseWriter, r *http.Request) {
	session, ok := p.requireAPIWrite(w, r)
	if !ok {
		return
	}
	keys := r.Header.Values("Idempotency-Key")
	if len(keys) != 1 {
		projectError(w, projects.ErrInvalid)
		return
	}
	selection, ok := guestAPISelection(w, r)
	if !ok {
		return
	}
	issued, err := p.projects.IssueGuestLink(r.Context(), session.Principal(), r.PathValue("project"), keys[0], selection)
	p.guestIssueResult(w, r, issued, err)
}

func (p *handler) guestIssueResult(w http.ResponseWriter, r *http.Request, issued projects.IssuedGuestLink, err error) {
	api := r.Pattern == guestIssueAPI
	switch {
	case errors.Is(err, projects.ErrGuestLinkExists):
		if api {
			writeJSON(w, http.StatusConflict, map[string]string{"error": "already_issued", "id": issued.ID})
		} else {
			page(w, http.StatusConflict, "guestDuplicate", struct{ ProjectID, ID string }{r.PathValue("project"), issued.ID})
		}
		return
	case errors.Is(err, projects.ErrPageConflict), errors.Is(err, projects.ErrMaterialChanged):
		http.Error(w, "The page or a selected version changed. Reopen the form and review the selection.", http.StatusConflict)
		return
	case err != nil:
		projectError(w, err)
		return
	}
	ProtectGuestResponse(w)
	result := struct {
		projects.IssuedGuestLink
		URL       string `json:"url"`
		ProjectID string `json:"-"`
	}{issued, p.cfg.Issuer + "/g/" + issued.Secret, r.PathValue("project")}
	if api {
		writeJSON(w, http.StatusCreated, result)
		return
	}
	page(w, http.StatusCreated, "guestIssued", result)
}

func (p *handler) revokeGuestLink(w http.ResponseWriter, r *http.Request) {
	api := r.Method == http.MethodDelete
	require := p.requireFormWrite
	if api {
		require = p.requireAPIWrite
	}
	session, ok := require(w, r)
	if !ok {
		return
	}
	id := r.PathValue("project")
	if err := p.projects.RevokeGuestLink(r.Context(), session.Principal(), id, r.PathValue("link")); err != nil {
		projectError(w, err)
		return
	}
	if api {
		w.WriteHeader(http.StatusNoContent)
		return
	}
	http.Redirect(w, r, "/projects/"+url.PathEscape(id)+"/guest-links", http.StatusSeeOther)
}
