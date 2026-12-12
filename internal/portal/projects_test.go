package portal_test

import (
	"net/http"
	"testing"
	"time"

	"github.com/oartemiy/synapse/internal/acl"
	"github.com/oartemiy/synapse/internal/app"
	"github.com/oartemiy/synapse/internal/config"
	"github.com/oartemiy/synapse/internal/database"
	"github.com/oartemiy/synapse/internal/identity"
	identitypostgres "github.com/oartemiy/synapse/internal/identity/postgres"
	"github.com/oartemiy/synapse/internal/projects"
	projectpostgres "github.com/oartemiy/synapse/internal/projects/postgres"
	"github.com/oartemiy/synapse/internal/provider"
)

func TestProjectAccess(t *testing.T) {
	pool := testPool(t)
	cfg := config.Config{
		Issuer: issuer, SessionTTL: time.Hour,
		Clients: []config.Client{{ID: "public", RedirectURIs: []string{callback}}},
	}
	ids := identitypostgres.NewService(pool, cfg.SessionTTL)
	createUser := func(name string) identity.User {
		t.Helper()
		user, err := ids.Register(t.Context(), name, password)
		if err != nil {
			t.Fatal(err)
		}
		return user
	}
	ownerAccount := createUser("owner")
	readerAccount := createUser("reader")
	outsiderAccount := createUser("outsider")
	protocol, err := provider.New(t.Context(), pool, cfg)
	if err != nil {
		t.Fatal(err)
	}
	service := projects.NewWithRepository(projectpostgres.NewRepository(pool))
	handler := app.NewHandler(cfg, ids, service, protocol)
	anonymous, owner, reader, outsider := newBrowser(handler), newBrowser(handler), newBrowser(handler), newBrowser(handler)
	owner.login(t, ownerAccount.Username)
	reader.login(t, readerAccount.Username)
	outsider.login(t, outsiderAccount.Username)

	const collection = "/api/projects"
	const editorRole = `{"role":"editor"}`
	const viewerRole = `{"role":"viewer"}`
	mutate := func(actor *browser, method, path, body string, want int) *projects.Project {
		t.Helper()
		headers := map[string]string{"X-CSRF-Token": actor.cookies["__Host-synapse_browser"].Value}
		response := actor.request(method, path, "application/json", body, headers)
		status(t, response, want)
		if want == http.StatusCreated {
			project := decode[projects.Project](t, response)
			if project.ID == "" || project.CreatedAt.IsZero() || response.Header().Get("Location") != collection+"/"+project.ID {
				t.Fatalf("creation response is incomplete: %+v", project)
			}
			return &project
		}
		return nil
	}
	get := func(actor *browser, path string, want int) {
		t.Helper()
		status(t, actor.request(http.MethodGet, path, "", "", nil), want)
	}
	assertList := func(actor *browser, ids ...string) {
		t.Helper()
		response := actor.request(http.MethodGet, collection, "", "", nil)
		status(t, response, http.StatusOK)
		items := decode[[]projects.Project](t, response)
		if items == nil || len(items) != len(ids) {
			t.Fatalf("expected projects %v, got %+v", ids, items)
		}
		want := make(map[string]bool, len(ids))
		for _, id := range ids {
			want[id] = true
		}
		for _, project := range items {
			if !want[project.ID] {
				t.Fatalf("unexpected project %s in %+v", project.ID, items)
			}
			delete(want, project.ID)
		}
	}

	get(anonymous, collection, http.StatusUnauthorized)
	status(t, anonymous.request(http.MethodPost, collection, "application/json", `{"name":"private"}`, nil), http.StatusUnauthorized)
	status(t, owner.request(http.MethodPost, collection, "application/json", `{"name":"private"}`, nil), http.StatusForbidden)
	mutate(owner, http.MethodPost, collection, `{"name":"  "}`, http.StatusBadRequest)
	project := mutate(owner, http.MethodPost, collection, `{"name":"  Исследование  "}`, http.StatusCreated)
	if project.OwnerID != ownerAccount.ID || project.Name != "Исследование" {
		t.Fatalf("unexpected project: %+v", project)
	}
	outsiderProject := mutate(outsider, http.MethodPost, collection, `{"name":"Личный проект другого пользователя"}`, http.StatusCreated)
	assertList(owner, project.ID)
	assertList(outsider, outsiderProject.ID)
	assertList(reader)

	path := collection + "/" + project.ID
	memberPath := path + "/members/" + readerAccount.ID
	get(owner, path, http.StatusOK)
	get(outsider, collection+"/"+outsiderProject.ID, http.StatusOK)
	get(outsider, path, http.StatusNotFound)
	get(reader, path, http.StatusNotFound)
	// Missing projects keep the same mutation statuses as inaccessible projects.
	missingPath := collection + "/00000000000000000000000000000000"
	missingMember := missingPath + "/members/" + readerAccount.ID
	mutate(owner, http.MethodPost, missingPath+"/invitations", `{"username":"reader"}`, http.StatusNotFound)
	mutate(owner, http.MethodPut, missingMember, editorRole, http.StatusForbidden)
	mutate(owner, http.MethodDelete, missingMember, "", http.StatusForbidden)
	mutate(outsider, http.MethodDelete, missingMember, "", http.StatusForbidden)

	mutate(owner, http.MethodPut, memberPath, `{"permission":"read"}`, http.StatusBadRequest)
	mutate(owner, http.MethodPut, memberPath, `{"permission":"read","role":"editor"}`, http.StatusBadRequest)
	status(t, owner.request(http.MethodPut, memberPath, "application/json", editorRole, nil), http.StatusForbidden)
	mutate(outsider, http.MethodPut, memberPath, editorRole, http.StatusForbidden)
	invitation, err := service.Invite(t.Context(), ownerAccount.Principal(), project.ID, readerAccount.Username, "")
	if err != nil {
		t.Fatal(err)
	}
	mutate(owner, http.MethodPut, memberPath, editorRole, http.StatusNotFound)
	if _, err := service.AcceptInvitation(t.Context(), readerAccount.Principal(), invitation.ID); err != nil {
		t.Fatal(err)
	}
	mutate(outsider, http.MethodPut, memberPath, editorRole, http.StatusForbidden)
	mutate(owner, http.MethodPut, memberPath, `{"role":"owner"}`, http.StatusBadRequest)

	second := mutate(owner, http.MethodPost, collection, `{"name":"Second research project"}`, http.StatusCreated)
	secondPath := collection + "/" + second.ID
	secondMemberPath := secondPath + "/members/" + readerAccount.ID
	invitePath := secondPath + "/invitations"
	inviteEditor := `{"username":"reader","role":"editor"}`
	mutate(owner, http.MethodPut, secondMemberPath, editorRole, http.StatusNotFound)
	mutate(outsider, http.MethodPost, invitePath, inviteEditor, http.StatusNotFound)
	mutate(owner, http.MethodPost, invitePath, `{"username":"reader","role":"unknown"}`, http.StatusBadRequest)
	offered := owner.request(http.MethodPost, invitePath, "application/json", inviteEditor,
		map[string]string{"X-CSRF-Token": owner.cookies["__Host-synapse_browser"].Value})
	status(t, offered, http.StatusCreated)
	editorInvitation := decode[projects.Invitation](t, offered)
	if editorInvitation.Role != acl.Editor {
		t.Fatalf("invitation has role %q", editorInvitation.Role)
	}
	mutate(reader, http.MethodPost, "/api/project-invitations/"+editorInvitation.ID+"/accept", "", http.StatusNoContent)
	assertList(reader, project.ID, second.ID)

	assertRole := func(projectID string, want acl.ProjectRole) {
		t.Helper()
		var role acl.ProjectRole
		if err := pool.QueryRow(t.Context(), "SELECT role FROM project_memberships WHERE project_id = $1 AND user_id = $2",
			database.ParseID(projectID), database.ParseID(readerAccount.ID)).Scan(&role); err != nil {
			t.Fatal(err)
		}
		if role != want {
			t.Fatalf("project %s: got role %q, want %q", projectID, role, want)
		}
	}
	assertRole(project.ID, acl.Viewer)
	assertRole(second.ID, acl.Editor)
	mutate(reader, http.MethodPost, invitePath, `{"username":"outsider","role":"editor"}`, http.StatusNotFound)
	mutate(reader, http.MethodPut, secondMemberPath, viewerRole, http.StatusForbidden)
	mutate(reader, http.MethodDelete, secondMemberPath, "", http.StatusForbidden)
	mutate(outsider, http.MethodPut, secondMemberPath, viewerRole, http.StatusForbidden)
	mutate(outsider, http.MethodDelete, secondMemberPath, "", http.StatusForbidden)

	outsiderInvitation, err := service.Invite(t.Context(), ownerAccount.Principal(), second.ID, outsiderAccount.Username, acl.Viewer)
	if err != nil {
		t.Fatal(err)
	}
	mutate(outsider, http.MethodPost, "/api/project-invitations/"+outsiderInvitation.ID+"/accept", "", http.StatusNoContent)
	outsiderMembership := secondPath + "/members/" + outsiderAccount.ID
	mutate(reader, http.MethodPut, outsiderMembership, editorRole, http.StatusForbidden)
	mutate(reader, http.MethodDelete, outsiderMembership, "", http.StatusForbidden)
	get(outsider, secondPath, http.StatusOK)

	mutate(owner, http.MethodPut, secondMemberPath, viewerRole, http.StatusNoContent)
	assertRole(second.ID, acl.Viewer)
	mutate(owner, http.MethodPut, secondMemberPath, editorRole, http.StatusNoContent)
	assertRole(second.ID, acl.Editor)
	mutate(owner, http.MethodDelete, secondMemberPath, "", http.StatusNoContent)
	get(reader, secondPath, http.StatusNotFound)

	get(outsider, path, http.StatusNotFound)
	get(reader, path, http.StatusOK)
	assertList(reader, project.ID)
	mutate(reader, http.MethodDelete, memberPath, "", http.StatusForbidden)
	status(t, owner.request(http.MethodDelete, memberPath, "", "", nil), http.StatusForbidden)
	mutate(outsider, http.MethodDelete, memberPath, "", http.StatusForbidden)
	mutate(owner, http.MethodDelete, memberPath, "", http.StatusNoContent)
	mutate(owner, http.MethodDelete, memberPath, "", http.StatusNoContent)
	get(reader, path, http.StatusNotFound)
	assertList(reader)

	mutate(outsider, http.MethodDelete, path+"/members/"+ownerAccount.ID, "", http.StatusForbidden)
	get(owner, path, http.StatusOK)
	assertList(owner, project.ID, second.ID)
}
