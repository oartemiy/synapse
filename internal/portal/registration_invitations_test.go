package portal_test

import (
	"fmt"
	"maps"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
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

func TestRegistrationAndInvitations(t *testing.T) {
	pool := testPool(t)
	cfg := config.Config{Issuer: issuer, SessionTTL: time.Hour}
	ids := identitypostgres.NewService(pool, cfg.SessionTTL)
	protocol, err := provider.New(t.Context(), pool, cfg)
	if err != nil {
		t.Fatal(err)
	}
	handler := app.NewHandler(cfg, ids, projects.NewWithRepository(projectpostgres.NewRepository(pool)), protocol)
	owner, recipient, other := newBrowser(handler), newBrowser(handler), newBrowser(handler)
	csrf := func(b *browser) string { return b.cookies["__Host-synapse_browser"].Value }
	form := func(b *browser, path string, values url.Values) *httptest.ResponseRecorder {
		values.Set("csrf", csrf(b))
		return b.form(path, values)
	}
	api := func(b *browser, method, path, body string, want int) string {
		t.Helper()
		response := b.request(method, path, "application/json", body, map[string]string{"X-CSRF-Token": csrf(b)})
		status(t, response, want)
		return response.Body.String()
	}
	get := func(b *browser, path string, want int) string {
		t.Helper()
		response := b.request(http.MethodGet, path, "", "", nil)
		status(t, response, want)
		return response.Body.String()
	}

	for _, b := range []*browser{owner, recipient, other} {
		get(b, "/register", http.StatusOK)
	}
	ownerCredentials := url.Values{"username": {"owner"}, "password": {password}, "role": {"admin"}}
	status(t, owner.form("/register", ownerCredentials), http.StatusForbidden)
	if response := form(owner, "/register", ownerCredentials); response.Code != http.StatusSeeOther || response.Header().Get("Location") != "/login" {
		t.Fatalf("unexpected registration response: %+v", response)
	}
	if response := form(owner, "/register", ownerCredentials); response.Code != http.StatusConflict {
		t.Fatalf("duplicate registration returned %d", response.Code)
	}
	status(t, owner.request(http.MethodGet, "/api/me", "", "", nil), http.StatusUnauthorized)

	api(recipient, http.MethodPost, "/api/register", `{"username":"recipient","password":"short"}`, http.StatusBadRequest)
	credentials := fmt.Sprintf(`{"username":"recipient","password":%q}`, password)
	status(t, recipient.request(http.MethodPost, "/api/register", "application/json", credentials, nil), http.StatusForbidden)
	api(recipient, http.MethodPost, "/api/register", strings.TrimSuffix(credentials, "}")+`,"role":"admin"}`, http.StatusBadRequest)
	api(recipient, http.MethodPost, "/api/register", credentials, http.StatusCreated)
	api(other, http.MethodPost, "/api/register", fmt.Sprintf(`{"username":"other","password":%q}`, password), http.StatusCreated)

	owner.login(t, "owner")
	recipient.login(t, "recipient")
	other.login(t, "other")
	for name, b := range map[string]*browser{"owner": owner, "recipient": recipient, "other": other} {
		response := b.request(http.MethodGet, "/api/me", "", "", nil)
		status(t, response, http.StatusOK)
		profile := decode[map[string]string](t, response)
		if len(profile) != 2 || profile["id"] == "" || profile["username"] != name {
			t.Fatalf("unexpected profile: %v", profile)
		}
	}

	created := form(owner, "/projects", url.Values{"name": {"Private project"}})
	if created.Code != http.StatusSeeOther || !strings.HasPrefix(created.Header().Get("Location"), "/projects/") {
		t.Fatalf("unexpected project creation response: %+v", created)
	}
	projectPage := created.Header().Get("Location")
	projectAPI := "/api" + projectPage
	createInvite := projectAPI + "/invitations"
	const invitations = "/api/project-invitations"
	const payload = `{"username":"recipient"}`

	get(recipient, projectPage, http.StatusNotFound)
	get(recipient, projectAPI, http.StatusNotFound)
	get(owner, "/api/projects/unknown", http.StatusNotFound)
	api(other, http.MethodPost, createInvite, payload, http.StatusNotFound)
	api(owner, http.MethodPost, createInvite, `{"username":"missing_user"}`, http.StatusNotFound)
	status(t, owner.request(http.MethodPost, createInvite, "application/json", payload, nil), http.StatusForbidden)
	invited := form(owner, projectPage+"/invitations", url.Values{"username": {"recipient"}, "role": {"editor"}})
	if invited.Code != http.StatusSeeOther || invited.Header().Get("Location") != projectPage+"?invited=1" {
		t.Fatalf("unexpected invitation response: %+v", invited)
	}
	api(owner, http.MethodPost, createInvite, payload, http.StatusConflict)
	pending := recipient.request(http.MethodGet, invitations, "", "", nil)
	status(t, pending, http.StatusOK)
	items := decode[[]projects.Invitation](t, pending)
	if len(items) != 1 || items[0].ProjectName != "Private project" || items[0].ProjectID != strings.TrimPrefix(projectPage, "/projects/") || items[0].Role != acl.Editor {
		t.Fatalf("unexpected pending invitations: %+v", items)
	}
	var projectVersion, invitationVersion int
	if err := pool.QueryRow(t.Context(), `
		SELECT uuid_extract_version(project_id), uuid_extract_version(id)
		FROM project_invitations WHERE id = $1::text::uuid`, items[0].ID).Scan(&projectVersion, &invitationVersion); err != nil {
		t.Fatal(err)
	}
	if projectVersion != 7 || invitationVersion != 7 {
		t.Fatalf("expected UUIDv7 for project and invitation, got versions %d and %d", projectVersion, invitationVersion)
	}
	api(recipient, http.MethodPost, invitations+"/unknown/accept", "", http.StatusNotFound)

	acceptPath := "/project-invitations/" + items[0].ID + "/accept"
	if !strings.Contains(get(recipient, "/projects", http.StatusOK), `action="`+acceptPath+`"`) {
		t.Fatal("recipient cannot accept their invitation in the browser")
	}
	if list := strings.TrimSpace(get(other, invitations, http.StatusOK)); list != "[]" {
		t.Fatalf("another user can see the recipient's invitation: %s", list)
	}
	api(other, http.MethodPost, "/api"+acceptPath, "", http.StatusNotFound)
	status(t, newBrowser(handler).request(http.MethodPost, "/api"+acceptPath, "", "", nil), http.StatusUnauthorized)
	status(t, recipient.request(http.MethodPost, "/api"+acceptPath, "", "", nil), http.StatusForbidden)
	get(recipient, projectAPI, http.StatusNotFound)
	if list := strings.TrimSpace(get(recipient, "/api/projects", http.StatusOK)); list != "[]" {
		t.Fatalf("pending invitation granted access: %s", list)
	}
	accepted := form(recipient, acceptPath, url.Values{})
	if accepted.Code != http.StatusSeeOther || accepted.Header().Get("Location") != projectPage {
		t.Fatalf("unexpected acceptance response: %+v", accepted)
	}
	get(recipient, projectPage, http.StatusOK)
	get(recipient, projectAPI, http.StatusOK)
	if body := get(recipient, "/projects", http.StatusOK); !strings.Contains(body, `href="`+projectPage+`"`) {
		t.Fatal("accepted project is missing from the browser project list")
	}
	api(recipient, http.MethodPost, "/api"+acceptPath, "", http.StatusNotFound)
	api(owner, http.MethodPost, createInvite, payload, http.StatusConflict)

	profile := decode[identity.User](t, recipient.request(http.MethodGet, "/api/me", "", "", nil))
	membership := projectAPI + "/members/" + profile.ID
	api(other, http.MethodDelete, membership, "", http.StatusForbidden)
	api(recipient, http.MethodDelete, membership, "", http.StatusForbidden)
	api(owner, http.MethodDelete, membership, "", http.StatusNoContent)
	get(recipient, projectAPI, http.StatusNotFound)
	api(recipient, http.MethodPost, "/api"+acceptPath, "", http.StatusNotFound)

	// Revocation during an outstanding invitation prevents the old ID from granting access later.
	pendingAgain := func() projects.Invitation {
		t.Helper()
		response := owner.request(http.MethodPost, createInvite, "application/json", payload, map[string]string{"X-CSRF-Token": csrf(owner)})
		status(t, response, http.StatusCreated)
		return decode[projects.Invitation](t, response)
	}
	canceled := pendingAgain()
	api(owner, http.MethodDelete, membership, "", http.StatusNoContent)
	api(recipient, http.MethodPost, invitations+"/"+canceled.ID+"/accept", "", http.StatusNotFound)
	get(recipient, projectAPI, http.StatusNotFound)

	fresh := pendingAgain()
	if fresh.ID == items[0].ID || fresh.ID == canceled.ID {
		t.Fatal("an old invitation ID was reused")
	}
	newPath := invitations + "/" + fresh.ID + "/accept"
	results := make(chan int, 2)
	for range 2 {
		b := &browser{handler: handler, cookies: maps.Clone(recipient.cookies)}
		go func() {
			response := b.request(http.MethodPost, newPath, "", "", map[string]string{"X-CSRF-Token": csrf(b)})
			results <- response.Code
		}()
	}
	counts := map[int]int{<-results: 1}
	counts[<-results]++
	if counts[http.StatusNoContent] != 1 || counts[http.StatusNotFound] != 1 {
		t.Fatalf("concurrent acceptances returned unexpected results: %v", counts)
	}
	get(recipient, projectAPI, http.StatusOK)
	if list := strings.TrimSpace(get(recipient, invitations, http.StatusOK)); list != "[]" {
		t.Fatalf("consumed invitation still appears in the inbox: %s", list)
	}

	// Race acceptance with revocation of the same invitation. Whichever
	// transaction wins, neither the invitation nor membership may survive.
	for range 8 {
		api(owner, http.MethodDelete, membership, "", http.StatusNoContent)
		racing := pendingAgain()
		racePath := invitations + "/" + racing.ID + "/accept"
		start := make(chan struct{})
		accepted, revoked := make(chan int, 1), make(chan int, 1)
		go func() {
			<-start
			accepted <- recipient.request(http.MethodPost, racePath, "", "", map[string]string{"X-CSRF-Token": csrf(recipient)}).Code
		}()
		go func() {
			<-start
			revoked <- owner.request(http.MethodDelete, membership, "", "", map[string]string{"X-CSRF-Token": csrf(owner)}).Code
		}()
		close(start)
		if acceptStatus, revokeStatus := <-accepted, <-revoked; revokeStatus != http.StatusNoContent ||
			(acceptStatus != http.StatusNoContent && acceptStatus != http.StatusNotFound) {
			t.Fatalf("concurrent acceptance and revocation returned %d, %d", acceptStatus, revokeStatus)
		}
		get(recipient, projectAPI, http.StatusNotFound)
		api(recipient, http.MethodPost, racePath, "", http.StatusNotFound)
	}

}
