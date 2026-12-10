package portal

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"net/http"
	"regexp"
	"strconv"
	"unicode/utf8"

	"github.com/oartemiy/synapse/internal/projects"
)

var pageETagPattern = regexp.MustCompile(`^"page-v1-([0-9a-f]{32})-([1-9]\d*)"$`)

func (p *handler) listPagesAPI(w http.ResponseWriter, r *http.Request) {
	session, ok := p.require(w, r)
	if !ok {
		return
	}
	listing, err := p.projects.ListPages(r.Context(), session.Principal(), r.PathValue("project"))
	if err != nil {
		projectError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, listing.Pages)
}

func (p *handler) getPageAPI(w http.ResponseWriter, r *http.Request) {
	session, ok := p.require(w, r)
	if !ok {
		return
	}
	result, err := p.projects.GetPage(r.Context(), session.Principal(), r.PathValue("page"), r.PathValue("project"))
	if err != nil {
		projectError(w, err)
		return
	}
	w.Header().Set("ETag", fmt.Sprintf(`"page-v1-%s-%d"`, result.ID, result.Revision))
	writeJSON(w, http.StatusOK, result)
}

func (p *handler) createPageAPI(w http.ResponseWriter, r *http.Request) {
	session, ok := p.require(w, r)
	if !ok || !p.checkCSRF(w, r, r.Header.Get("X-CSRF-Token")) {
		return
	}
	draft, ok := readPageJSON(w, r)
	if !ok {
		return
	}
	created, err := p.projects.CreatePage(r.Context(), session.Principal(), r.PathValue("project"), draft)
	if err != nil {
		pageAPIError(w, err)
		return
	}
	w.Header().Set("Location", "/api/projects/"+created.ProjectID+"/pages/"+created.ID)
	writeJSON(w, http.StatusCreated, created)
}

func (p *handler) updatePageAPI(w http.ResponseWriter, r *http.Request) {
	session, ok := p.require(w, r)
	if !ok || !p.checkCSRF(w, r, r.Header.Get("X-CSRF-Token")) {
		return
	}
	draft, ok := readPageJSON(w, r)
	if !ok {
		return
	}
	version, ok := readPageIfMatch(w, r)
	if !ok {
		return
	}
	err := p.projects.UpdatePage(r.Context(), session.Principal(), r.PathValue("project"), r.PathValue("page"), draft, version)
	if err != nil {
		pageAPIError(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func readPageJSON(w http.ResponseWriter, r *http.Request) (projects.PageDraft, bool) {
	var input struct {
		Title   *string `json:"title"`
		Content *string `json:"content"`
	}
	body, err := io.ReadAll(r.Body)
	if err != nil {
		pageBodyError(w, err)
		return projects.PageDraft{}, false
	}
	if !utf8.Valid(body) {
		http.Error(w, "Invalid request", http.StatusBadRequest)
		return projects.PageDraft{}, false
	}
	if err := decodeJSON(bytes.NewReader(body), &input); err != nil {
		pageBodyError(w, err)
		return projects.PageDraft{}, false
	}
	if input.Title == nil || input.Content == nil {
		http.Error(w, "Title and content are required", http.StatusBadRequest)
		return projects.PageDraft{}, false
	}
	return projects.PageDraft{Title: *input.Title, Content: *input.Content}, true
}

func readPageIfMatch(w http.ResponseWriter, r *http.Request) (*projects.PageVersion, bool) {
	values := r.Header.Values("If-Match")
	if len(values) == 0 {
		return nil, true
	}
	if len(values) == 1 {
		match := pageETagPattern.FindStringSubmatch(values[0])
		if match != nil {
			if revision, err := strconv.ParseInt(match[2], 10, 64); err == nil {
				return &projects.PageVersion{PageID: match[1], Revision: revision}, true
			}
		}
	}
	http.Error(w, "If-Match must contain one strong page ETag", http.StatusBadRequest)
	return nil, false
}

func pageAPIError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, projects.ErrInvalidPage):
		http.Error(w, err.Error(), http.StatusBadRequest)
	case errors.Is(err, projects.ErrPagePrecondition):
		http.Error(w, err.Error(), http.StatusPreconditionRequired)
	case errors.Is(err, projects.ErrPageConflict):
		http.Error(w, err.Error(), http.StatusPreconditionFailed)
	default:
		projectError(w, err)
	}
}

func pageBodyError(w http.ResponseWriter, err error) {
	var tooLarge *http.MaxBytesError
	if errors.As(err, &tooLarge) {
		http.Error(w, "Request too large", http.StatusRequestEntityTooLarge)
		return
	}
	http.Error(w, "Invalid request", http.StatusBadRequest)
}
