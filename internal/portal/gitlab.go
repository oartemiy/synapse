package portal

import (
	"net/http"
	"strings"

	"github.com/oartemiy/synapse/internal/acl"
	"github.com/oartemiy/synapse/internal/projects"
)

func (p *handler) requestRepository(w http.ResponseWriter, r *http.Request) {
	form := strings.HasPrefix(r.URL.Path, "/projects/")
	require := p.requireAPIWrite
	if form {
		require = p.requireFormWrite
	}
	session, ok := require(w, r)
	if !ok {
		return
	}
	actor := session.Principal()
	project, err := p.projects.Get(r.Context(), actor, r.PathValue("project"))
	if err != nil {
		projectError(w, err)
		return
	}
	if !acl.CanAccessProject(actor, project.OwnerID, "", acl.ManageRepository) {
		projectError(w, projects.ErrForbidden)
		return
	}
	if err = p.gitlab.Request(r.Context(), project.ID, actor.ID); err != nil {
		w.WriteHeader(503)
		return
	}
	if form {
		http.Redirect(w, r, "/projects/"+project.ID, http.StatusSeeOther)
		return
	}
	w.Header().Set("Location", "/api/projects/"+project.ID+"/gitlab")
	w.WriteHeader(http.StatusAccepted)
}

func (p *handler) repositoryStatus(w http.ResponseWriter, r *http.Request) {
	session, ok := p.require(w, r)
	if !ok {
		return
	}
	a := session.Principal()
	project, err := p.projects.Get(r.Context(), a, r.PathValue("project"))
	if err != nil {
		projectError(w, err)
		return
	}
	st, err := p.gitlab.Status(r.Context(), project.ID, acl.CanAccessProject(a, project.OwnerID, "", acl.ManageRepository))
	if err != nil {
		w.WriteHeader(503)
		return
	}
	if st == nil {
		w.WriteHeader(404)
		return
	}
	writeJSON(w, 200, st)
}

func (p *handler) openRepository(w http.ResponseWriter, r *http.Request) {
	session, ok := p.require(w, r)
	if !ok {
		return
	}
	project, err := p.projects.Get(r.Context(), session.Principal(), r.PathValue("project"))
	if err != nil {
		projectError(w, err)
		return
	}
	target, err := p.gitlab.Open(r.Context(), project.ID)
	if err != nil {
		http.Error(w, "Repository unavailable", http.StatusServiceUnavailable)
		return
	}
	http.Redirect(w, r, target, http.StatusSeeOther)
}

// A continuation is single-use and grants no portal or GitLab access.
