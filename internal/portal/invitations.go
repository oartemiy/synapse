package portal

import (
	"net/http"
	"net/url"

	"github.com/oartemiy/synapse/internal/acl"
)

func (p *Portal) inviteAPI(w http.ResponseWriter, r *http.Request) {
	session, ok := p.require(w, r)
	if !ok || !p.checkCSRF(w, r, r.Header.Get("X-CSRF-Token")) {
		return
	}
	var input struct {
		Username string `json:"username"`
	}
	if !readJSON(w, r, &input) {
		return
	}
	invitation, err := p.projects.Invite(r.Context(), session.Principal(), r.PathValue("project"), input.Username)
	if err != nil {
		projectError(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, invitation)
}

func (p *Portal) listInvitationsAPI(w http.ResponseWriter, r *http.Request) {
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

func (p *Portal) acceptInvitationAPI(w http.ResponseWriter, r *http.Request) {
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

func (p *Portal) projectsPage(w http.ResponseWriter, r *http.Request) {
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
	page(w, http.StatusOK, "projects", pageData{CSRF: p.browser(w, r), Projects: items, Invitations: invitations})
}

func (p *Portal) projectPage(w http.ResponseWriter, r *http.Request) {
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
	page(w, http.StatusOK, "project", pageData{
		CSRF: p.browser(w, r), Project: project, Invited: r.URL.Query().Get("invited") == "1",
		CanInvite: acl.AllowedProject(actor, acl.InviteProjectMember, acl.ProjectAccess{OwnerID: project.OwnerID}),
	})
}

func (p *Portal) createProjectForm(w http.ResponseWriter, r *http.Request) {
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

func (p *Portal) inviteForm(w http.ResponseWriter, r *http.Request) {
	session, ok := p.require(w, r)
	if !ok || !parseForm(w, r) || !p.checkCSRF(w, r, r.PostForm.Get("csrf")) {
		return
	}
	invitation, err := p.projects.Invite(r.Context(), session.Principal(), r.PathValue("project"), r.PostForm.Get("username"))
	if err != nil {
		projectError(w, err)
		return
	}
	http.Redirect(w, r, "/projects/"+url.PathEscape(invitation.ProjectID)+"?invited=1", http.StatusSeeOther)
}

func (p *Portal) acceptInvitationForm(w http.ResponseWriter, r *http.Request) {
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
