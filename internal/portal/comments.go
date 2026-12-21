package portal

import (
	"errors"
	"net/http"
	"net/url"
	"strconv"

	"github.com/oartemiy/synapse/internal/projects"
)

func commentTarget(r *http.Request) projects.CommentTarget {
	return projects.CommentTarget{ProjectID: r.PathValue("project"), PageID: r.PathValue("page"), ArtifactID: r.PathValue("artifact")}
}

func commentWindow(r *http.Request, html bool) (projects.CommentWindow, error) {
	q, err := url.ParseQuery(r.URL.RawQuery)
	if err != nil {
		return projects.CommentWindow{}, projects.ErrInvalid
	}
	before, at := "before", "at"
	if html {
		before, at = "comment_before", "comment_at"
	}
	for _, name := range []string{before, at} {
		if q.Has(name) && (len(q[name]) != 1 || q.Get(name) == "") {
			return projects.CommentWindow{}, projects.ErrInvalid
		}
	}
	w := projects.CommentWindow{Before: q.Get(before), At: q.Get(at), Limit: 20}
	if !html && q.Has("limit") {
		n, err := strconv.ParseInt(q.Get("limit"), 10, 32)
		if err != nil || len(q["limit"]) != 1 {
			return w, projects.ErrInvalid
		}
		w.Limit = int32(n)
	}
	return w, nil
}

func (p *handler) listComments(w http.ResponseWriter, r *http.Request) {
	session, ok := p.require(w, r)
	if !ok {
		return
	}
	window, err := commentWindow(r, false)
	if err != nil {
		projectError(w, err)
		return
	}
	result, err := p.projects.ListComments(r.Context(), session.Principal(), commentTarget(r), window)
	if err != nil {
		projectError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, result)
}

func (p *handler) createComment(w http.ResponseWriter, r *http.Request) {
	session, ok := p.requireAPIWrite(w, r)
	if !ok {
		return
	}
	target := commentTarget(r)
	var draft projects.CommentDraft
	if target.PageID != "" {
		var input struct {
			Text     string `json:"text"`
			Revision int64  `json:"revision"`
		}
		if !readJSON(w, r, &input) {
			return
		}
		draft.Text, draft.Revision = input.Text, input.Revision
	} else {
		var input struct {
			Text    string `json:"text"`
			Version int64  `json:"version_number"`
		}
		if !readJSON(w, r, &input) {
			return
		}
		draft.Text, draft.VersionNumber = input.Text, input.Version
	}
	keys := r.Header.Values("Idempotency-Key")
	if len(keys) != 1 {
		projectError(w, projects.ErrInvalid)
		return
	}
	item, created, err := p.projects.CreateComment(r.Context(), session.Principal(), target, keys[0], draft)
	if errors.Is(err, projects.ErrCommentKey) || errors.Is(err, projects.ErrMaterialChanged) {
		http.Error(w, err.Error(), http.StatusConflict)
		return
	}
	if err != nil {
		projectError(w, err)
		return
	}
	item.Author.Username = session.Username
	code := http.StatusOK
	if created {
		code = http.StatusCreated
	}
	writeJSON(w, code, item)
}
