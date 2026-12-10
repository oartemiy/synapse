package portal

import (
	"net/http"
	"net/url"

	"github.com/oartemiy/synapse/internal/acl"
)

func (p *handler) inviteAPI(w http.ResponseWriter, r *http.Request) {
	session, ok := p.require(w, r)
	if !ok || !p.checkCSRF(w, r, r.Header.Get("X-CSRF-Token")) {
		return
	}
	var input struct {
		Username string          `json:"username"`
		Role     acl.ProjectRole `json:"role"`
	}
	if !readJSON(w, r, &input) {
		return
	}
	invitation, err := p.projects.Invite(r.Context(), session.Principal(), r.PathValue("project"), input.Username, input.Role)
	if err != nil {
		projectError(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, invitation)
}

func (p *handler) listInvitationsAPI(w http.ResponseWriter, r *http.Request) {
	session, ok := p.require(w, r)
	if !ok {
		return
	}
	invitations, err := p.projects.ListInvitations(r.Context(), session.Principal())
	if err != nil {
		projectError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, invitations)
}

func (p *handler) acceptInvitationAPI(w http.ResponseWriter, r *http.Request) {
	session, ok := p.require(w, r)
	if !ok || !p.checkCSRF(w, r, r.Header.Get("X-CSRF-Token")) {
		return
	}
	if _, err := p.projects.AcceptInvitation(r.Context(), session.Principal(), r.PathValue("invitation")); err != nil {
		projectError(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (p *handler) projectsPage(w http.ResponseWriter, r *http.Request) {
	session, ok := p.require(w, r)
	if !ok {
		return
	}
	actor := session.Principal()
	items, err := p.projects.List(r.Context(), actor)
	if err != nil {
		projectError(w, err)
		return
	}
	invitations, err := p.projects.ListInvitations(r.Context(), actor)
	if err != nil {
		projectError(w, err)
		return
	}
	page(w, http.StatusOK, "projects", projectsView{CSRF: p.browser(w, r), Projects: items, Invitations: invitations})
}

func (p *handler) projectPage(w http.ResponseWriter, r *http.Request) {
	session, ok := p.require(w, r)
	if !ok {
		return
	}
	actor := session.Principal()
	project, err := p.projects.Get(r.Context(), actor, r.PathValue("project"))
	if err != nil {
		projectError(w, err)
		return
	}
	page(w, http.StatusOK, "project", projectView{
		CSRF: p.browser(w, r), Project: project, Invited: r.URL.Query().Get("invited") == "1",
		CanInvite: acl.CanAccessProject(actor, project.OwnerID, "", acl.ManageProjectMembers),
	})
}

func (p *handler) createProjectForm(w http.ResponseWriter, r *http.Request) {
	session, ok := p.require(w, r)
	if !ok || !parseForm(w, r) || !p.checkCSRF(w, r, r.PostForm.Get("csrf")) {
		return
	}
	project, err := p.projects.Create(r.Context(), session.Principal(), r.PostForm.Get("name"))
	if err != nil {
		projectError(w, err)
		return
	}
	http.Redirect(w, r, "/projects/"+url.PathEscape(project.ID), http.StatusSeeOther)
}

func (p *handler) inviteForm(w http.ResponseWriter, r *http.Request) {
	session, ok := p.require(w, r)
	if !ok || !parseForm(w, r) || !p.checkCSRF(w, r, r.PostForm.Get("csrf")) {
		return
	}
	invitation, err := p.projects.Invite(r.Context(), session.Principal(), r.PathValue("project"), r.PostForm.Get("username"), "")
	if err != nil {
		projectError(w, err)
		return
	}
	http.Redirect(w, r, "/projects/"+url.PathEscape(invitation.ProjectID)+"?invited=1", http.StatusSeeOther)
}

func (p *handler) acceptInvitationForm(w http.ResponseWriter, r *http.Request) {
	session, ok := p.require(w, r)
	if !ok || !parseForm(w, r) || !p.checkCSRF(w, r, r.PostForm.Get("csrf")) {
		return
	}
	projectID, err := p.projects.AcceptInvitation(r.Context(), session.Principal(), r.PathValue("invitation"))
	if err != nil {
		projectError(w, err)
		return
	}
	http.Redirect(w, r, "/projects/"+url.PathEscape(projectID), http.StatusSeeOther)
}
