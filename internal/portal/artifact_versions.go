package portal

import (
	"net/http"
)

type artifactVersionsView struct {
	Current artifactLink
	Items   []artifactLink
	Upload  artifactUploadFields
	Next    string
}

func (p *handler) listArtifactVersions(w http.ResponseWriter, r *http.Request) {
	session, ok := p.require(w, r)
	if !ok {
		return
	}
	query := r.URL.Query()
	result, err := p.projects.ListArtifactVersions(r.Context(), session.Principal(),
		r.PathValue("project"), r.PathValue("artifact"), query.Get("limit"), query.Get("before"))
	if err != nil {
		artifactError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, struct {
		Items      []artifactLink `json:"items"`
		NextBefore string         `json:"next_before,omitempty"`
	}{Items: artifactLinks(result.Items), NextBefore: result.NextBefore})
}

func (p *handler) artifactVersionsPage(w http.ResponseWriter, r *http.Request) {
	session, ok := p.require(w, r)
	if !ok {
		return
	}
	ctx, actor := r.Context(), session.Principal()
	projectID := r.PathValue("project")
	result, err := p.projects.ListArtifactVersions(ctx, actor, projectID, r.PathValue("artifact"), "", r.URL.Query().Get("before"))
	if err != nil {
		artifactError(w, r, err)
		return
	}
	view := artifactVersionsView{Current: linkToArtifact(result.Current), Items: artifactLinks(result.Items)}
	if result.NextBefore != "" {
		view.Next = artifactPageURL(view.Current.HistoryURL, "before", &result.NextBefore)
	}
	if result.CanUpload {
		view.Upload.Storages, err = p.projects.ListStorages(ctx, actor, projectID)
		if err != nil {
			artifactError(w, r, err)
			return
		}
		view.Upload.CSRF, view.Upload.UploadKey = p.browser(w, r), newUploadKey()
		view.Upload.SelectedStorageID = result.Current.StorageID
	}
	page(w, http.StatusOK, "artifactVersions", view)
}
