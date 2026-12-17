package portal

import (
	"net/http"
	"net/url"
)

func (p *handler) deleteArtifact(w http.ResponseWriter, r *http.Request) {
	session, ok := p.requireArtifactWrite(w, r)
	if !ok {
		return
	}
	confirmed := r.Header.Get("X-Confirm-Delete")
	if r.Method == http.MethodPost {
		confirmed = r.PostForm.Get("confirm_delete")
	}
	if confirmed != "yes" {
		http.Error(w, "Confirm file deletion", http.StatusBadRequest)
		return
	}
	projectID := r.PathValue("project")
	if err := p.projects.DeleteArtifact(r.Context(), session.Principal(), projectID, r.PathValue("artifact")); err != nil {
		artifactError(w, r, err)
		return
	}
	if r.Method == http.MethodPost {
		http.Redirect(w, r, "/projects/"+url.PathEscape(projectID)+"/artifacts", http.StatusSeeOther)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
