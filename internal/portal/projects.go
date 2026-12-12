package portal

import (
	"errors"
	"net/http"

	"github.com/oartemiy/synapse/internal/acl"
	"github.com/oartemiy/synapse/internal/projects"
)

func (p *handler) listProjects(w http.ResponseWriter, r *http.Request) {
	session, ok := p.require(w, r)
	if !ok {
		return
	}
	result, err := p.projects.List(r.Context(), session.Principal())
	if err != nil {
		projectError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, result)
}

func (p *handler) getProject(w http.ResponseWriter, r *http.Request) {
	session, ok := p.require(w, r)
	if !ok {
		return
	}
	result, err := p.projects.Get(r.Context(), session.Principal(), r.PathValue("project"))
	if err != nil {
		projectError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, result)
}

func (p *handler) projectPage(w http.ResponseWriter, r *http.Request) {
	session, ok := p.require(w, r)
	if !ok {
		return
	}
	actor := session.Principal()
	listing, err := p.projects.ListPages(r.Context(), actor, r.PathValue("project"))
	if err != nil {
		projectError(w, err)
		return
	}
	page(w, http.StatusOK, "project", projectView{
		CSRF: p.browser(w, r), Project: listing.Project, Pages: listing.Pages,
		CanEdit: listing.CanEdit, Invited: r.URL.Query().Get("invited") == "1",
		CanInvite:            acl.CanAccessProject(actor, listing.OwnerID, "", acl.ManageProjectMembers),
		CanPublish:           acl.CanAccessProject(actor, listing.OwnerID, "", acl.PublishProject),
		CanRevokePublication: acl.CanAccessProject(actor, listing.OwnerID, "", acl.RevokePublication),
	})
}

func (p *handler) createProject(w http.ResponseWriter, r *http.Request) {
	session, ok := p.requireAPIWrite(w, r)
	if !ok {
		return
	}
	var input struct {
		Name string `json:"name"`
	}
	if !readJSON(w, r, &input) {
		return
	}
	result, err := p.projects.Create(r.Context(), session.Principal(), input.Name)
	if err != nil {
		projectError(w, err)
		return
	}
	w.Header().Set("Location", "/api/projects/"+result.ID)
	writeJSON(w, http.StatusCreated, result)
}

func (p *handler) updateProjectMember(w http.ResponseWriter, r *http.Request) {
	session, ok := p.requireAPIWrite(w, r)
	if !ok {
		return
	}
	var input struct {
		Permission *string          `json:"permission"`
		Role       *acl.ProjectRole `json:"role"`
	}
	if !readJSON(w, r, &input) {
		return
	}
	ctx, actor := r.Context(), session.Principal()
	projectID, userID := r.PathValue("project"), r.PathValue("user")
	var err error
	switch {
	case input.Permission != nil && input.Role == nil:
		err = p.projects.ConfirmLegacyMemberRead(ctx, actor, projectID, userID, *input.Permission)
	case input.Role != nil && input.Permission == nil:
		err = p.projects.UpdateMemberRole(ctx, actor, projectID, userID, *input.Role)
	default:
		err = projects.ErrInvalid
	}
	if err != nil {
		projectError(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (p *handler) revokeProjectMembership(w http.ResponseWriter, r *http.Request) {
	session, ok := p.requireAPIWrite(w, r)
	if !ok {
		return
	}
	err := p.projects.RevokeMembership(r.Context(), session.Principal(), r.PathValue("project"), r.PathValue("user"))
	if err != nil {
		projectError(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func projectError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, projects.ErrForbidden):
		http.Error(w, "Forbidden", http.StatusForbidden)
	case errors.Is(err, projects.ErrInvalid):
		http.Error(w, err.Error(), http.StatusBadRequest)
	case errors.Is(err, projects.ErrNotFound):
		http.Error(w, "Not found", http.StatusNotFound)
	case errors.Is(err, projects.ErrInvitationConflict):
		http.Error(w, err.Error(), http.StatusConflict)
	default:
		http.Error(w, "Service unavailable", http.StatusServiceUnavailable)
	}
}
