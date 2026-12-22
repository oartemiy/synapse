package portal_test

import (
	"context"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/oauthex"
	"github.com/zitadel/oidc/v3/pkg/oidc"

	"github.com/oartemiy/synapse/internal/acl"
	"github.com/oartemiy/synapse/internal/app"
	"github.com/oartemiy/synapse/internal/config"
	"github.com/oartemiy/synapse/internal/identity"
	identitypostgres "github.com/oartemiy/synapse/internal/identity/postgres"
	"github.com/oartemiy/synapse/internal/projects"
	projectpostgres "github.com/oartemiy/synapse/internal/projects/postgres"
	"github.com/oartemiy/synapse/internal/provider"
	"github.com/oartemiy/synapse/internal/storage"
)

const (
	mcpResource = issuer + "/mcp"
	mcpCallback = "https://client.example.test/callback"
	hubSecret   = "test-only-confidential-client-secret"
)

var consentProofField = regexp.MustCompile(`name="proof" value="([0-9a-f]{64})"`)

func redirectURL(t *testing.T, w *httptest.ResponseRecorder, want int) *url.URL {
	t.Helper()
	status(t, w, want)
	loc, err := url.Parse(w.Header().Get("Location"))
	if err != nil || loc.String() == "" {
		t.Fatal("missing or invalid redirect")
	}
	return loc
}

func mcpConsentForm(t *testing.T, b *browser, id string, w *httptest.ResponseRecorder) url.Values {
	t.Helper()
	status(t, w, http.StatusOK)
	proof := consentProofField.FindStringSubmatch(w.Body.String())
	if len(proof) != 2 || !strings.Contains(w.Body.String(), "Authorize mcp-client") {
		t.Fatal("expected a consent form with the client ID and a session-bound proof")
	}
	return url.Values{
		"request_id": {id}, "proof": {proof[1]}, "decision": {"allow"},
		"csrf": {b.cookies["__Host-synapse_browser"].Value},
	}
}

func mcpPost(b *browser, token, version, tool, body string) *httptest.ResponseRecorder {
	headers := map[string]string{
		"Accept": "application/json, text/event-stream", "MCP-Protocol-Version": version,
	}
	if version == "2026-07-28" {
		headers["Mcp-Method"] = "tools/call"
		headers["Mcp-Name"] = tool
	}
	if token != "" {
		headers["Authorization"] = "Bearer " + token
	}
	return b.request(http.MethodPost, "/mcp", "application/json", body, headers)
}

func TestMCPProjects(t *testing.T) {
	pool := testPool(t)
	cfg := config.Config{
		Issuer: issuer, SessionTTL: time.Hour,
		Clients: []config.Client{
			{ID: "mcp-client", MCP: true, RedirectURIs: []string{mcpCallback}},
			{ID: "hub", Secret: hubSecret, RedirectURIs: []string{callback}},
		},
	}
	ids := identitypostgres.NewService(pool, cfg.SessionTTL)
	account := func(name string) identity.User {
		t.Helper()
		user, err := ids.Register(t.Context(), name, password)
		if err != nil {
			t.Fatal(err)
		}
		return user
	}
	ownerAccount := account("owner")
	readerAccount := account("reader")
	outsiderAccount := account("outsider")
	service := projects.NewWithStorage(projectpostgres.NewRepository(pool), map[string]projects.BlobStore{"local": storage.NewLocal(t.TempDir())})
	shared, err := service.Create(t.Context(), ownerAccount.Principal(), "Shared research")
	if err != nil {
		t.Fatal(err)
	}
	private, err := service.Create(t.Context(), ownerAccount.Principal(), "Private research")
	if err != nil {
		t.Fatal(err)
	}
	invitation, err := service.Invite(t.Context(), ownerAccount.Principal(), shared.ID, readerAccount.Username, "")
	if err != nil {
		t.Fatal(err)
	}
	protocol, err := provider.New(t.Context(), pool, cfg)
	if err != nil {
		t.Fatal(err)
	}
	synapseHandler := app.NewHandler(cfg, ids, service, protocol)
	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// A local reverse proxy preserves the canonical Host while connecting over loopback.
		addr := &net.TCPAddr{IP: net.IPv4(127, 0, 0, 1), Port: 8080}
		synapseHandler.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), http.LocalAddrContextKey, addr)))
	})
	owner, reader, client, outsider := newBrowser(handler), newBrowser(handler), newBrowser(handler), newBrowser(handler)
	owner.login(t, ownerAccount.Username)
	outsider.login(t, outsiderAccount.Username)

	const legacy = "2025-11-25"
	const current = "2026-07-28"
	const initialize = `{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-11-25","capabilities":{},"clientInfo":{"name":"test","version":"1"}}}`
	const listProjects = `{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"list_projects","arguments":{},"_meta":{"io.modelcontextprotocol/protocolVersion":"2026-07-28","io.modelcontextprotocol/clientCapabilities":{}}}}`
	challenge := mcpPost(owner, "", legacy, "", initialize)
	status(t, challenge, http.StatusUnauthorized)
	if header := challenge.Header().Get("WWW-Authenticate"); !strings.Contains(header, issuer+config.MCPMetadataPath) {
		t.Fatal("bearer challenge does not advertise resource metadata")
	}
	metadata := decode[oauthex.ProtectedResourceMetadata](t, client.request(http.MethodGet, config.MCPMetadataPath, "", "", nil))
	if metadata.Resource != mcpResource || !slices.Equal(metadata.AuthorizationServers, []string{issuer}) ||
		!slices.Equal(metadata.ScopesSupported, config.MCPScopes()) {
		t.Fatal("incorrect MCP resource metadata")
	}

	discovery := client.request(http.MethodGet, "/.well-known/oauth-authorization-server", "", "", nil)
	status(t, discovery, http.StatusOK)
	if auth := decode[oidc.DiscoveryConfiguration](t, discovery); auth.Issuer != issuer ||
		!slices.Contains(auth.ScopesSupported, config.ProjectsReadScope) || !slices.Contains(auth.ScopesSupported, config.PagesReadScope) {
		t.Fatal("authorization server metadata does not advertise the MCP scope")
	}

	verifier := identity.RandomToken()
	options := func(clientID, redirect, scope, resource string) url.Values {
		values := url.Values{
			"client_id": {clientID}, "redirect_uri": {redirect}, "scope": {scope},
			"response_type": {"code"}, "state": {identity.RandomToken()},
			"code_challenge": {oidc.NewSHACodeChallenge(verifier)}, "code_challenge_method": {"S256"},
		}
		if resource != "" {
			values.Set("resource", resource)
		}
		return values
	}
	start := func(b *browser, params url.Values) *url.URL {
		return redirectURL(t, b.request(http.MethodGet, "/authorize?"+params.Encode(), "", "", nil), http.StatusFound)
	}
	finish := func(b *browser, complete *url.URL, state string) string {
		t.Helper()
		location := redirectURL(t, b.request(http.MethodGet, complete.String(), "", "", nil), http.StatusFound)
		if location.Query().Get("state") != state || location.Query().Get("code") == "" {
			t.Fatal("callback missing state or authorization code")
		}
		return location.Query().Get("code")
	}
	exchange := func(clientID, redirect, code, resource, secret string) *httptest.ResponseRecorder {
		params := url.Values{
			"grant_type": {"authorization_code"}, "client_id": {clientID}, "redirect_uri": {redirect},
			"code": {code}, "code_verifier": {verifier},
		}
		if resource != "" {
			params.Set("resource", resource)
		}
		if secret != "" {
			params.Set("client_secret", secret)
		}
		return client.form("/oauth/token", params)
	}

	request := options("mcp-client", mcpCallback, config.ProjectsReadScope, mcpResource)
	withoutResource := options("mcp-client", mcpCallback, config.ProjectsReadScope, "")
	unknownScope := options("mcp-client", mcpCallback, "pages:write", mcpResource)
	if failure := start(owner, unknownScope).Query().Get("error"); failure != "invalid_scope" {
		t.Fatal("MCP authorization accepted a request without a supported scope")
	}
	if failure := start(owner, withoutResource).Query().Get("error"); failure != "invalid_target" {
		t.Fatal("MCP authorization accepted without resource")
	}
	hubWithResource := options("hub", callback, "openid profile", mcpResource)
	if failure := start(owner, hubWithResource).Query().Get("error"); failure != "invalid_target" {
		t.Fatal("SSO client accepted for the MCP resource")
	}
	denied := start(owner, request)
	form := mcpConsentForm(t, owner, denied.Query().Get("id"), owner.request(http.MethodGet, denied.String(), "", "", nil))
	form.Set("decision", "deny")
	location := redirectURL(t, owner.form("/oidc/consent", form), http.StatusFound)
	if location.Query().Get("error") != "access_denied" || location.Query().Get("state") != request.Get("state") {
		t.Fatal("declined request did not return the OAuth error")
	}
	status(t, owner.request(http.MethodGet, denied.String(), "", "", nil), http.StatusBadRequest)

	grant := func(b *browser, account identity.User, signIn bool, scopes ...string) string {
		t.Helper()
		params := options("mcp-client", mcpCallback, strings.Join(scopes, " "), mcpResource)
		pending := start(b, params)
		id := pending.Query().Get("id")
		page := b.request(http.MethodGet, pending.String(), "", "", nil)
		if signIn {
			status(t, page, http.StatusOK)
			page = b.form("/login", url.Values{
				"request_id": {id}, "csrf": {b.cookies["__Host-synapse_browser"].Value},
				"username": {account.Username}, "password": {password},
			})
		}
		consent := mcpConsentForm(t, b, id, page)
		for scope, label := range map[string]string{
			config.ProjectsReadScope: "List projects you can access.",
			config.PagesReadScope:    "Read pages in projects you can access.",
		} {
			if strings.Contains(page.Body.String(), label) != slices.Contains(scopes, scope) {
				t.Fatalf("consent for scope %q is inaccurate", scope)
			}
		}
		validCSRF := consent.Get("csrf")
		consent.Set("csrf", "wrong")
		status(t, b.form("/oidc/consent", consent), http.StatusForbidden)
		consent.Set("csrf", validCSRF)
		validProof := consent.Get("proof")
		consent.Set("proof", "wrong")
		status(t, b.form("/oidc/consent", consent), http.StatusForbidden)
		consent.Set("proof", validProof)
		complete := redirectURL(t, b.form("/oidc/consent", consent), http.StatusSeeOther)
		code := finish(b, complete, params.Get("state"))
		status(t, exchange("mcp-client", mcpCallback, code, "", ""), http.StatusBadRequest)
		status(t, exchange("mcp-client", mcpCallback, code, issuer+"/other", ""), http.StatusBadRequest)
		result := exchange("mcp-client", mcpCallback, code, mcpResource, "")
		status(t, result, http.StatusOK)
		tokens := decode[oidc.AccessTokenResponse](t, result)
		if tokens.AccessToken == "" || tokens.IDToken != "" || !slices.Equal(tokens.Scope, scopes) {
			t.Fatal("unexpected MCP OAuth token response")
		}
		status(t, exchange("mcp-client", mcpCallback, code, mcpResource, ""), http.StatusBadRequest)
		return tokens.AccessToken
	}
	ownerToken := grant(owner, ownerAccount, false, config.ProjectsReadScope)
	readerToken := grant(reader, readerAccount, true, config.ProjectsReadScope, config.PagesReadScope)
	projectsOnly := grant(reader, readerAccount, false, config.ProjectsReadScope)
	pagesOnly := grant(reader, readerAccount, false, config.PagesReadScope)
	outsiderToken := grant(outsider, outsiderAccount, false, config.PagesReadScope)
	status(t, client.request(http.MethodGet, "/userinfo", "", "", map[string]string{"Authorization": "Bearer " + readerToken}), http.StatusForbidden)

	hub := options("hub", callback, "openid profile", "")
	hubPending := start(owner, hub)
	hubComplete := redirectURL(t, owner.request(http.MethodGet, hubPending.String(), "", "", nil), http.StatusSeeOther)
	hubResponse := exchange("hub", callback, finish(owner, hubComplete, hub.Get("state")), "", hubSecret)
	status(t, hubResponse, http.StatusOK)
	hubToken := decode[oidc.AccessTokenResponse](t, hubResponse)
	if hubToken.IDToken == "" {
		t.Fatal("JupyterHub did not receive an ID token")
	}
	status(t, mcpPost(client, hubToken.AccessToken, legacy, "", initialize), http.StatusUnauthorized)
	status(t, client.request(http.MethodPost, "/mcp", "application/json", initialize,
		map[string]string{"Authorization": "Bearer " + ownerToken, "Origin": "https://other.example.test"}), http.StatusForbidden)
	status(t, client.request(http.MethodPost, "https://other.example.test/mcp", "application/json", initialize,
		map[string]string{"Authorization": "Bearer " + ownerToken}), http.StatusMisdirectedRequest)

	initialized := mcpPost(client, ownerToken, legacy, "", initialize)
	status(t, initialized, http.StatusOK)
	if initialized.Header().Get("Mcp-Session-Id") != "" {
		t.Fatal("MCP should be stateless")
	}
	tools := mcpPost(client, ownerToken, legacy, "", `{"jsonrpc":"2.0","id":2,"method":"tools/list"}`)
	status(t, tools, http.StatusOK)
	if !strings.Contains(tools.Body.String(), `"list_projects"`) || !strings.Contains(tools.Body.String(), `"get_page"`) {
		t.Fatal("MCP tool list is missing a project tool")
	}

	assertList := func(b *browser, token string, wantIDs ...string) {
		t.Helper()
		rest := b.request(http.MethodGet, "/api/projects", "", "", nil)
		status(t, rest, http.StatusOK)
		restProjects := decode[[]projects.Project](t, rest)
		response := mcpPost(client, token, current, "list_projects", listProjects)
		if response.Code != http.StatusOK {
			t.Fatalf("MCP call returned %d: %s", response.Code, response.Body.String())
		}
		result := decode[struct {
			Error  json.RawMessage `json:"error"`
			Result struct {
				IsError    bool `json:"isError"`
				Structured struct {
					Projects []projects.Project `json:"projects"`
				} `json:"structuredContent"`
			} `json:"result"`
		}](t, response)
		if result.Error != nil || result.Result.IsError || result.Result.Structured.Projects == nil ||
			!slices.Equal(restProjects, result.Result.Structured.Projects) {
			t.Fatal("REST and MCP returned different projects")
		}
		ids := make([]string, 0, len(restProjects))
		for _, project := range restProjects {
			ids = append(ids, project.ID)
		}
		slices.Sort(ids)
		slices.Sort(wantIDs)
		if !slices.Equal(ids, wantIDs) {
			t.Fatal("returned projects do not match memberships")
		}
	}
	pageCollection := func(projectID string) string {
		return "/api/projects/" + projectID + "/pages"
	}
	pagePath := func(projectID, pageID string) string {
		return pageCollection(projectID) + "/" + pageID
	}
	createPage := func(project projects.Project, text string) projects.Page {
		t.Helper()
		response := owner.request(http.MethodPost, pageCollection(project.ID), "application/json",
			fmt.Sprintf(`{"title":"Notes","content":%q}`, text), pageWriteHeaders(owner, ""))
		status(t, response, http.StatusCreated)
		return decode[projects.Page](t, response)
	}
	sharedPage := createPage(shared, "Accessible research notes")
	privatePage := createPage(private, "Private research notes")
	callPage := func(token, pageID string) *httptest.ResponseRecorder {
		body := fmt.Sprintf(`{"jsonrpc":"2.0","id":3,"method":"tools/call","params":{"name":"get_page","arguments":{"page_id":%q},"_meta":{"io.modelcontextprotocol/protocolVersion":"2026-07-28","io.modelcontextprotocol/clientCapabilities":{}}}}`, pageID)
		return mcpPost(client, token, current, "get_page", body)
	}
	type pageResponse struct {
		Error  json.RawMessage `json:"error"`
		Result struct {
			IsError    bool           `json:"isError"`
			Structured *projects.Page `json:"structuredContent"`
		} `json:"result"`
	}
	assertToolError := func(response *httptest.ResponseRecorder, message string) {
		t.Helper()
		status(t, response, http.StatusOK)
		result := decode[pageResponse](t, response)
		if result.Error != nil || !result.Result.IsError ||
			result.Result.Structured != nil || !strings.Contains(response.Body.String(), message) {
			t.Fatal("expected an MCP tool error with no structured content")
		}
		if strings.Contains(response.Body.String(), sharedPage.Content) || strings.Contains(response.Body.String(), privatePage.Content) {
			t.Fatal("MCP error revealed page content")
		}
	}
	restPage := func(b *browser, projectID, pageID string, wantStatus int) *httptest.ResponseRecorder {
		t.Helper()
		response := b.request(http.MethodGet, pagePath(projectID, pageID), "", "", nil)
		status(t, response, wantStatus)
		if wantStatus != http.StatusOK && (strings.Contains(response.Body.String(), sharedPage.Content) ||
			strings.Contains(response.Body.String(), privatePage.Content)) {
			t.Fatal("REST error revealed page content")
		}
		return response
	}

	assertList(owner, ownerToken, private.ID, shared.ID)
	assertList(reader, readerToken)
	restPage(client, shared.ID, sharedPage.ID, http.StatusUnauthorized)
	restPage(reader, shared.ID, sharedPage.ID, http.StatusNotFound)
	assertToolError(callPage(readerToken, sharedPage.ID), "page not found")
	if _, err := service.AcceptInvitation(t.Context(), readerAccount.Principal(), invitation.ID); err != nil {
		t.Fatal(err)
	}
	assertList(reader, readerToken, shared.ID)
	assertList(reader, projectsOnly, shared.ID)
	artifactFixture{pool: pool}.connect(t, shared.ID, "local", "hot", true)
	hidden, _, err := service.UploadArtifact(t.Context(), ownerAccount.Principal(), shared.ID, projects.ArtifactUpload{
		Key: identity.RandomToken()[:32], Filename: "confidential.csv", Content: strings.NewReader("confidential"),
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := service.AttachArtifact(t.Context(), ownerAccount.Principal(), shared.ID, sharedPage.ID, hidden.ID); err != nil {
		t.Fatal(err)
	}
	if err := service.SetArtifactPermission(t.Context(), ownerAccount.Principal(), shared.ID, hidden.ID, readerAccount.ID, acl.Deny); err != nil {
		t.Fatal(err)
	}
	target := projects.CommentTarget{ProjectID: shared.ID, PageID: sharedPage.ID}
	discussion, err := service.ListComments(t.Context(), ownerAccount.Principal(), target, projects.CommentWindow{Limit: 1})
	if err != nil {
		t.Fatal(err)
	}
	_, _, err = service.CreateComment(t.Context(), ownerAccount.Principal(), target, identity.RandomToken()[:32], projects.CommentDraft{Revision: discussion.Revision, Text: "private-discussion-marker"})
	if err != nil {
		t.Fatal(err)
	}
	beforeGrant := restPage(reader, shared.ID, sharedPage.ID, http.StatusOK)
	grantLink, err := service.IssueGuestLink(t.Context(), ownerAccount.Principal(), shared.ID, identity.RandomToken()[:32], projects.GuestSelection{
		PageID: sharedPage.ID, Revision: discussion.Revision, VersionIDs: []string{hidden.VersionID}, TTLDays: 7,
	})
	if err != nil {
		t.Fatal(err)
	}
	guestResponse := reader.request(http.MethodGet, "/g/"+grantLink.Secret, "", "", nil)
	status(t, guestResponse, http.StatusOK)
	if strings.Contains(guestResponse.Body.String(), "private-discussion-marker") || !strings.Contains(guestResponse.Body.String(), hidden.Filename) {
		t.Fatal("incorrect guest scope")
	}
	afterGrant := restPage(reader, shared.ID, sharedPage.ID, http.StatusOK)
	if beforeGrant.Header().Get("ETag") != afterGrant.Header().Get("ETag") || beforeGrant.Body.String() != afterGrant.Body.String() {
		t.Fatal("guest grant changed the private page")
	}
	rest := decode[projects.Page](t, afterGrant)
	for _, token := range []string{readerToken, pagesOnly} {
		response := callPage(token, sharedPage.ID)
		status(t, response, http.StatusOK)
		if strings.Contains(response.Body.String(), grantLink.Secret) || strings.Contains(response.Body.String(), grantLink.ID) {
			t.Fatal("MCP exposed a guest link")
		}
		if strings.Contains(response.Body.String(), "private-discussion-marker") {
			t.Fatal("MCP exposed a page comment")
		}
		if strings.Contains(response.Body.String(), hidden.ID) || strings.Contains(response.Body.String(), hidden.Filename) {
			t.Fatal("MCP exposed a hidden attachment")
		}
		mcp := decode[pageResponse](t, response)
		if mcp.Error != nil || mcp.Result.IsError || mcp.Result.Structured == nil ||
			rest != sharedPage || *mcp.Result.Structured != rest {
			t.Fatal("REST and MCP returned different pages")
		}
	}
	ownerPage := restPage(owner, shared.ID, sharedPage.ID, http.StatusOK)
	const markdown = "## Results\n\n[GitLab](https://gitlab.com/gitlab-org/gitlab) and **lab notes**."
	update, err := json.Marshal(map[string]string{"title": "Updated notes", "content": markdown})
	if err != nil {
		t.Fatal(err)
	}
	status(t, owner.request(http.MethodPut, pagePath(shared.ID, sharedPage.ID), "application/json",
		string(update),
		pageWriteHeaders(owner, ownerPage.Header().Get("ETag"))), http.StatusNoContent)
	sharedPage = decode[projects.Page](t, restPage(reader, shared.ID, sharedPage.ID, http.StatusOK))
	updatedMCP := callPage(pagesOnly, sharedPage.ID)
	status(t, updatedMCP, http.StatusOK)
	updated := decode[pageResponse](t, updatedMCP)
	if updated.Result.Structured == nil || *updated.Result.Structured != sharedPage ||
		sharedPage.Title != "Updated notes" || sharedPage.Content != markdown {
		t.Fatal("REST and MCP did not return the saved Markdown source")
	}
	restPage(reader, private.ID, privatePage.ID, http.StatusNotFound)
	restPage(reader, shared.ID, privatePage.ID, http.StatusNotFound)
	restPage(owner, private.ID, sharedPage.ID, http.StatusNotFound)
	restPage(outsider, shared.ID, sharedPage.ID, http.StatusNotFound)
	assertToolError(callPage(outsiderToken, sharedPage.ID), "page not found")
	assertToolError(callPage(readerToken, privatePage.ID), "page not found")
	assertToolError(callPage(readerToken, "unknown"), "page not found")
	assertToolError(callPage(projectsOnly, sharedPage.ID), "insufficient scope: pages:read")
	assertToolError(mcpPost(client, pagesOnly, current, "list_projects", listProjects), "insufficient scope: projects:read")
	membership := "/api/projects/" + shared.ID + "/members/" + readerAccount.ID
	status(t, outsider.request(http.MethodDelete, membership, "", "", pageWriteHeaders(outsider, "")), http.StatusForbidden)
	status(t, owner.request(http.MethodDelete, membership, "", "", pageWriteHeaders(owner, "")), http.StatusNoContent)
	status(t, reader.request(http.MethodGet, "/projects/"+shared.ID+"/pages/"+sharedPage.ID, "", "", nil), http.StatusNotFound)
	status(t, reader.request(http.MethodGet, "/api/me", "", "", nil), http.StatusOK)
	assertList(reader, readerToken)
	restPage(reader, shared.ID, sharedPage.ID, http.StatusNotFound)
	assertToolError(callPage(readerToken, sharedPage.ID), "page not found")
	if _, err := pool.Exec(t.Context(), `
		UPDATE oidc_access_tokens t SET scopes = '{}'
		FROM sessions s
		WHERE t.session_id = s.id AND s.user_id = $1::text::uuid AND t.resource = $2`,
		readerAccount.ID, mcpResource); err != nil {
		t.Fatal(err)
	}
	status(t, mcpPost(client, readerToken, current, "list_projects", listProjects), http.StatusForbidden)
	status(t, reader.form("/logout", url.Values{"csrf": {reader.cookies["__Host-synapse_browser"].Value}}), http.StatusSeeOther)
	status(t, mcpPost(client, readerToken, current, "list_projects", listProjects), http.StatusUnauthorized)
}
