package portal

import (
	"errors"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/oartemiy/synapse/internal/acl"
	"github.com/oartemiy/synapse/internal/projects"
)

type discussionView struct {
	projects.Discussion
	Path, Action, CSRF, Key, Next, Latest string
	Message                               string
	Previous                              projects.CommentDraft
}

func discussionPaths(t projects.CommentTarget) (path, action string) {
	if t.PageID != "" {
		path = projectPagePath(t.ProjectID, t.PageID)
		return path, path + "/comments"
	}
	base := "/projects/" + t.ProjectID + "/artifacts/" + t.ArtifactID
	return base + "/versions", base + "/comments"
}

// Keep independent material and comment windows when following a navigation link.
func materialURL(r *http.Request, path, param, value string) string {
	q := url.Values{}
	current := r.URL.Query()
	names := []string{"comment_before", "comment_at"}
	if r.PathValue("page") != "" {
		names = append(names, "attachments", "choices")
	} else {
		names = append(names, "before")
	}
	for _, name := range names {
		if v := current.Get(name); v != "" {
			q.Set(name, v)
		}
	}
	if param == "comment_before" {
		q.Del("comment_at")
	}
	if value == "" {
		q.Del(param)
	} else {
		q.Set(param, value)
	}
	if len(q) == 0 {
		return path
	}
	return path + "?" + q.Encode()
}

func (p *handler) discussion(w http.ResponseWriter, r *http.Request, actor acl.Principal, revision, version int64) (discussionView, bool) {
	window, err := commentWindow(r, true)
	if err != nil {
		projectError(w, err)
		return discussionView{}, false
	}
	target := commentTarget(r)
	result, err := p.projects.ListComments(r.Context(), actor, target, window)
	if err != nil {
		projectError(w, err)
		return discussionView{}, false
	}
	if result.Revision != revision || result.VersionNumber != version {
		http.Error(w, "Material changed. Reload to see the latest version.", http.StatusConflict)
		return discussionView{}, false
	}
	view := discussionView{Discussion: result}
	view.Path, view.Action = discussionPaths(target)
	if view.CanComment {
		view.CSRF, view.Key = p.browser(w, r), newUploadKey()
	}
	if view.NextBefore != "" {
		view.Next = materialURL(r, view.Path, "comment_before", view.NextBefore) + "#discussion"
	}
	if window.At != "" || window.Before != "" {
		view.Latest = materialURL(r, view.Path, "comment_before", "") + "#discussion"
	}
	return view, true
}

func (p *handler) commentForm(w http.ResponseWriter, r *http.Request) {
	session, ok := p.requireFormWrite(w, r)
	if !ok {
		return
	}
	target := commentTarget(r)
	path, action := discussionPaths(target)
	draft := projects.CommentDraft{Text: r.PostForm.Get("text")}
	if !utf8.ValidString(draft.Text) {
		projectError(w, projects.ErrInvalid)
		return
	}
	field, number := "revision", &draft.Revision
	if target.ArtifactID != "" {
		field, number = "version_number", &draft.VersionNumber
	}
	if n, parseErr := strconv.ParseInt(r.PostForm.Get(field), 10, 64); parseErr == nil && len(r.PostForm[field]) == 1 {
		*number = n
	}
	item, _, err := p.projects.CreateComment(r.Context(), session.Principal(), target, r.PostForm.Get("request_id"), draft)
	if err == nil {
		//nolint:gosec // The service verified all path components as compact UUIDs.
		http.Redirect(w, r, path+"?comment_at="+item.ID+"#comment-"+item.ID, http.StatusSeeOther)
		return
	}
	code := http.StatusConflict
	var message string
	switch {
	case errors.Is(err, projects.ErrMaterialChanged):
		message = "The material changed. Review it before posting on the current version."
	case errors.Is(err, projects.ErrCommentKey):
		message = "This form was already used. Post again only to add a separate comment."
	case errors.Is(err, projects.ErrInvalid):
		code = http.StatusBadRequest
		message = "Check the form. Enter 1–4000 characters of visible text without control characters."
	default:
		projectError(w, err)
		return
	}
	// Recheck visibility before reflecting any draft, even on a conflict.
	current, err := p.projects.ListComments(r.Context(), session.Principal(), target, projects.CommentWindow{Limit: 1})
	if err != nil {
		projectError(w, err)
		return
	}
	if !current.CanComment {
		projectError(w, projects.ErrForbidden)
		return
	}
	page(w, code, "commentRetry", discussionView{Discussion: current, Path: path, Action: action, CSRF: p.browser(w, r), Key: newUploadKey(), Previous: draft, Message: message})
}

func commentLines(s string) []string { return strings.Split(s, "\n") }
