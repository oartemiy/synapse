package portal

import (
	"net/http"
	"net/url"

	"github.com/oartemiy/synapse/internal/projects"
)

type searchHit struct {
	projects.SearchItem
	Href string `json:"href"`
}

type searchView struct {
	Project    projects.Project `json:"-"`
	Query      string           `json:"-"`
	Next       string           `json:"-"`
	Items      []searchHit      `json:"items"`
	NextCursor string           `json:"next_cursor,omitempty"`
}

func (p *handler) search(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Referrer-Policy", "no-referrer")
	session, ok := p.require(w, r)
	if !ok {
		return
	}
	actor, projectID := session.Principal(), r.PathValue("project")
	values, err := url.ParseQuery(r.URL.RawQuery)
	if err != nil || !validQueryValues(values, "q", "cursor", "limit") {
		projectError(w, projects.ErrInvalid)
		return
	}
	if r.Pattern != searchAPI && len(values) == 0 {
		project, err := p.projects.Get(r.Context(), actor, projectID)
		if err != nil {
			projectError(w, err)
			return
		}
		page(w, http.StatusOK, "search", searchView{Project: project})
		return
	}
	for name := range values {
		if name != "q" && name != "limit" && name != "cursor" {
			projectError(w, projects.ErrInvalid)
			return
		}
	}
	result, err := p.projects.Search(r.Context(), actor, projectID, values.Get("q"), values.Get("limit"), values.Get("cursor"))
	if err != nil {
		projectError(w, err)
		return
	}
	view := searchView{Project: result.Project, Query: values.Get("q"), NextCursor: result.NextCursor, Items: make([]searchHit, 0, len(result.Items))}
	base := "/projects/" + result.Project.ID
	for i := range result.Items {
		item := &result.Items[i]
		path := projectPagePath(result.Project.ID, item.ID)
		if item.Kind == projects.SearchArtifact {
			path = artifactPath(result.Project.ID, item.ID) + "/versions"
		}
		view.Items = append(view.Items, searchHit{SearchItem: *item, Href: path})
	}
	if r.Pattern == searchAPI {
		writeJSON(w, http.StatusOK, view)
		return
	}
	if result.NextCursor != "" {
		values.Set("cursor", result.NextCursor)
		view.Next = base + "/search?" + values.Encode()
	}
	page(w, http.StatusOK, "search", view)
}
