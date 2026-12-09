package portal_test

import (
	"net/http"
	"testing"
	"time"

	"github.com/oartemiy/synapse/internal/acl"
	"github.com/oartemiy/synapse/internal/app"
	"github.com/oartemiy/synapse/internal/config"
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
	createUser := func(name string, role acl.Role) identity.User {
		t.Helper()
		user, err := ids.Create(t.Context(), name, password, role)
		if err != nil {
			t.Fatal(err)
		}
		return user
	}
	ownerAccount := createUser("owner", acl.Member)
	readerAccount := createUser("reader", acl.Member)
	adminAccount := createUser("admin", acl.Admin)
	protocol, err := provider.New(t.Context(), pool, cfg)
	if err != nil {
		t.Fatal(err)
	}
	service := projects.NewWithRepository(projectpostgres.NewRepository(pool))
	handler := app.NewHandler(cfg, ids, service, protocol)
	anonymous, owner, reader, admin := newBrowser(handler), newBrowser(handler), newBrowser(handler), newBrowser(handler)
	owner.login(t, ownerAccount.Username)
	reader.login(t, readerAccount.Username)
	admin.login(t, adminAccount.Username)

	const collection = "/api/projects"
	const read = `{"permission":"read"}`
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
	adminProject := mutate(admin, http.MethodPost, collection, `{"name":"Личный проект администратора"}`, http.StatusCreated)
	assertList(owner, project.ID)
	assertList(admin, adminProject.ID)
	assertList(reader)

	path := collection + "/" + project.ID
	memberPath := path + "/members/" + readerAccount.ID
	get(owner, path, http.StatusOK)
	get(admin, collection+"/"+adminProject.ID, http.StatusOK)
	get(admin, path, http.StatusNotFound)
	get(reader, path, http.StatusNotFound)
	mutate(owner, http.MethodPut, memberPath, read, http.StatusForbidden)
	mutate(admin, http.MethodPut, path+"/members/"+adminAccount.ID, read, http.StatusForbidden)
	mutate(admin, http.MethodPut, path+"/members/unknown", read, http.StatusNotFound)
	mutate(admin, http.MethodPut, memberPath, `{"permission":"admin"}`, http.StatusBadRequest)
	status(t, admin.request(http.MethodPut, memberPath, "application/json", read, nil), http.StatusForbidden)

	mutate(admin, http.MethodPut, memberPath, read, http.StatusNotFound)
	invitation, err := service.Invite(t.Context(), ownerAccount.Principal(), project.ID, readerAccount.Username)
	if err != nil {
		t.Fatal(err)
	}
	mutate(admin, http.MethodPut, memberPath, read, http.StatusNotFound)
	if _, err := service.AcceptInvitation(t.Context(), readerAccount.Principal(), invitation.ID); err != nil {
		t.Fatal(err)
	}
	mutate(admin, http.MethodPut, memberPath, read, http.StatusNoContent)
	get(admin, path, http.StatusNotFound)
	get(reader, path, http.StatusOK)
	assertList(reader, project.ID)
	mutate(reader, http.MethodDelete, memberPath, "", http.StatusForbidden)
	status(t, admin.request(http.MethodDelete, memberPath, "", "", nil), http.StatusForbidden)
	mutate(admin, http.MethodDelete, memberPath, "", http.StatusNoContent)
	mutate(admin, http.MethodDelete, memberPath, "", http.StatusNoContent)
	get(reader, path, http.StatusNotFound)
	assertList(reader)

	mutate(admin, http.MethodDelete, path+"/members/"+ownerAccount.ID, "", http.StatusNoContent)
	get(owner, path, http.StatusOK)
	assertList(owner, project.ID)
}
