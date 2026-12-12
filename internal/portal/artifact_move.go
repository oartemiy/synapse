package portal

import (
	"net/http"
	"net/url"

	"github.com/oartemiy/synapse/internal/identity"
	"github.com/oartemiy/synapse/internal/projects"
)

const moveBodyLimit = 4 * 1024

func (p *handler) moveArtifactAPI(w http.ResponseWriter, r *http.Request) {
	session, ok := p.requireAPIWrite(w, r)
	if !ok {
		return
	}
	var input struct {
		StorageID string `json:"storage_id"`
	}
	if !readJSON(w, r, &input) {
		return
	}
	artifact, ok := p.moveArtifact(w, r, session, input.StorageID)
	if ok {
		writeJSON(w, http.StatusOK, linkToArtifact(artifact))
	}
}

func (p *handler) moveArtifactForm(w http.ResponseWriter, r *http.Request) {
	session, ok := p.requireFormWrite(w, r)
	if !ok {
		return
	}
	artifact, ok := p.moveArtifact(w, r, session, r.PostForm.Get("storage_id"))
	if ok {
		http.Redirect(w, r, "/projects/"+url.PathEscape(artifact.ProjectID)+"/artifacts", http.StatusSeeOther)
	}
}

func (p *handler) moveArtifact(w http.ResponseWriter, r *http.Request, session identity.Session, storageID string) (projects.Artifact, bool) {
	if !p.acquireArtifactWrite(w) {
		return projects.Artifact{}, false
	}
	defer func() { <-p.artifactWrites }()
	artifact, err := p.projects.MoveArtifact(r.Context(), session.Principal(), r.PathValue("project"), r.PathValue("artifact"), storageID)
	if err != nil {
		artifactError(w, r, err)
	}
	return artifact, err == nil
}
