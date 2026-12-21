package portal

import (
	"net/http"
	"net/url"

	"github.com/oartemiy/synapse/internal/acl"
	"github.com/oartemiy/synapse/internal/identity"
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

// POST is reserved for browser forms. API writes use the CSRF header.
func (p *handler) requireArtifactWrite(w http.ResponseWriter, r *http.Request) (identity.Session, bool) {
	if r.Method == http.MethodPost {
		return p.requireFormWrite(w, r)
	}
	return p.requireAPIWrite(w, r)
}

func readPermission(w http.ResponseWriter, r *http.Request) (acl.FileAccess, bool) {
	switch r.Method {
	case http.MethodPost:
		return acl.FileAccess(r.PostForm.Get("access")), true
	case http.MethodDelete:
		return acl.Inherit, true
	case http.MethodPut:
		var input struct {
			Access acl.FileAccess `json:"access"`
		}
		if !readJSON(w, r, &input) {
			return "", false
		}
		if input.Access != acl.Inherit {
			return input.Access, true
		}
	}
	artifactError(w, r, projects.ErrInvalidArtifact)
	return "", false
}

func (p *handler) changeFilePermission(w http.ResponseWriter, r *http.Request) {
	session, ok := p.requireArtifactWrite(w, r)
	if !ok {
		return
	}
	access, ok := readPermission(w, r)
	if !ok {
		return
	}
	projectID, fileID := r.PathValue("project"), r.PathValue("artifact")
	if err := p.projects.SetArtifactPermission(r.Context(), session.Principal(), projectID, fileID, r.PathValue("user"), access); err != nil {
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
	session, ok := p.requireArtifactWrite(w, r)
	if !ok {
		return
	}
	var patch projects.ArtifactPatch
	if r.Method == http.MethodPost {
		name, description := r.PostForm.Get("display_name"), r.PostForm.Get("description")
		patch.DisplayName, patch.Description = &name, &description
	} else if !readJSON(w, r, &patch) {
		return
	}
	file, err := p.projects.UpdateArtifact(r.Context(), session.Principal(), r.PathValue("project"), r.PathValue("artifact"), patch)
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
