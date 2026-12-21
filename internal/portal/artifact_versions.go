package portal

import (
	"net/http"

	"github.com/oartemiy/synapse/internal/projects"
)

type artifactVersionsView struct {
	Comments    discussionView
	Current     artifactLink
	CanEdit     bool
	CanManage   bool
	Permissions []projects.ArtifactPermission
	Items       []artifactLink
	Upload      artifactUploadFields
	Next        string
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
		view.Next = materialURL(r, view.Current.HistoryURL, "before", result.NextBefore)
	}
	view.CanEdit, view.CanManage = result.Rights.Edit, result.Rights.Manage
	if view.CanManage {
		view.Permissions, err = p.projects.ArtifactPermissions(ctx, actor, projectID, result.Current.ID)
		if err != nil {
			artifactError(w, r, err)
			return
		}
	}
	if result.Rights.ChooseStorage {
		view.Upload.Storages, err = p.projects.ListStorages(ctx, actor, projectID)
		if err != nil {
			artifactError(w, r, err)
			return
		}
		view.Upload.SelectedStorageID = result.Current.StorageID
	}
	if view.CanEdit {
		view.Upload.CSRF, view.Upload.UploadKey = p.browser(w, r), newRequestKey()
	}
	view.Comments, ok = p.discussion(w, r, actor, 0, result.Current.VersionNumber)
	if !ok {
		return
	}
	page(w, http.StatusOK, "artifactVersions", view)
}
