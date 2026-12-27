package portal

import (
	"fmt"
	"html/template"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/oartemiy/synapse/internal/acl"
	"github.com/oartemiy/synapse/internal/identity"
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
type logoutTickets struct{ pending sync.Map }

func (p *handler) startLogout(w http.ResponseWriter) {
	ticket := identity.RandomToken()
	p.tickets.pending.Store(ticket, true)
	time.AfterFunc(2*time.Minute, func() { p.tickets.pending.Delete(ticket) })
	p.setCookie(w, "logout", ticket, 120)
}

func (p *handler) continueLogout(w http.ResponseWriter, r *http.Request) {
	_, ok := p.tickets.pending.LoadAndDelete(p.cookie(r, "logout"))
	p.setCookie(w, "logout", "", -1)
	if !ok || p.cookie(r, "session") != "" {
		http.Redirect(w, r, "/login", http.StatusSeeOther)
		return
	}
	nonce := identity.RandomToken()
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Referrer-Policy", "strict-origin")
	w.Header().Set("Content-Security-Policy", "default-src 'none'; frame-ancestors 'none'; base-uri 'none'; form-action "+p.cfg.GitLabURL+"; script-src 'nonce-"+nonce+"'")
	_, _ = fmt.Fprintf(w, `<!doctype html><title>Sign out</title><form method="post" action="%s/-/synapse-logout"><button>Continue GitLab sign out</button></form><script nonce="%s">document.forms[0].submit()</script>`, template.HTMLEscapeString(p.cfg.GitLabURL), nonce)
}
