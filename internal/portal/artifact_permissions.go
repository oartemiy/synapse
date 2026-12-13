package portal

import (
	"net/http"
	"net/url"

	"github.com/oartemiy/synapse/internal/acl"
	"github.com/oartemiy/synapse/internal/projects"
)

func (p *handler) filePermissions(w http.ResponseWriter, r *http.Request) {
	session, ok := p.require(w, r)
	if !ok {
		return
	}
	items, err := p.projects.ArtifactPermissions(r.Context(), session.Principal(), r.PathValue("project"), r.PathValue("artifact"))
	if err != nil {
		artifactError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, items)
}

func (p *handler) changeFilePermission(w http.ResponseWriter, r *http.Request) {
	var input struct {
		Access acl.FileAccess `json:"access"`
	}
	var actor acl.Principal
	if r.Method == http.MethodPost {
		session, ok := p.requireFormWrite(w, r)
		if !ok {
			return
		}
		actor = session.Principal()
		input.Access = acl.FileAccess(r.PostForm.Get("access"))
	} else {
		session, ok := p.requireAPIWrite(w, r)
		if !ok {
			return
		}
		actor = session.Principal()
		if r.Method == http.MethodDelete {
			input.Access = acl.Inherit
		} else {
			if !readJSON(w, r, &input) {
				return
			}
			if input.Access == acl.Inherit {
				artifactError(w, r, projects.ErrInvalidArtifact)
				return
			}
		}
	}
	projectID, fileID := r.PathValue("project"), r.PathValue("artifact")
	if err := p.projects.SetArtifactPermission(r.Context(), actor, projectID, fileID, r.PathValue("user"), input.Access); err != nil {
		artifactError(w, r, err)
		return
	}
	if r.Method == http.MethodPost {
		http.Redirect(w, r, "/projects/"+url.PathEscape(projectID)+"/artifacts/"+url.PathEscape(fileID)+"/versions", http.StatusSeeOther)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (p *handler) updateArtifact(w http.ResponseWriter, r *http.Request) {
	var patch projects.ArtifactPatch
	var actor acl.Principal
	if r.Method == http.MethodPost {
		session, ok := p.requireFormWrite(w, r)
		if !ok {
			return
		}
		actor = session.Principal()
		name, description := r.PostForm.Get("display_name"), r.PostForm.Get("description")
		patch.DisplayName, patch.Description = &name, &description
	} else {
		session, ok := p.requireAPIWrite(w, r)
		if !ok || !readJSON(w, r, &patch) {
			return
		}
		actor = session.Principal()
	}
	file, err := p.projects.UpdateArtifact(r.Context(), actor, r.PathValue("project"), r.PathValue("artifact"), patch)
	if err != nil {
		artifactError(w, r, err)
		return
	}
	link := linkToArtifact(file)
	if r.Method == http.MethodPost {
		http.Redirect(w, r, link.HistoryURL, http.StatusSeeOther)
		return
	}
	writeJSON(w, http.StatusOK, link)
}
