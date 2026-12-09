package portal_test

import (
	"context"
	"encoding/json"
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

func mcpPost(b *browser, token, version, body string) *httptest.ResponseRecorder {
	headers := map[string]string{
		"Accept": "application/json, text/event-stream", "MCP-Protocol-Version": version,
	}
	if version == "2026-07-28" {
		headers["Mcp-Method"] = "tools/call"
		headers["Mcp-Name"] = "list_projects"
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
	account := func(name string, role acl.Role) identity.User {
		t.Helper()
		user, err := ids.Create(t.Context(), name, password, role)
		if err != nil {
			t.Fatal(err)
		}
		return user
	}
	ownerAccount := account("owner", acl.Member)
	readerAccount := account("reader", acl.Member)
	adminAccount := account("admin", acl.Admin)
	service := projects.NewWithRepository(projectpostgres.NewRepository(pool))
	shared, err := service.Create(t.Context(), ownerAccount.Principal(), "Shared research")
	if err != nil {
		t.Fatal(err)
	}
	private, err := service.Create(t.Context(), ownerAccount.Principal(), "Private research")
	if err != nil {
		t.Fatal(err)
	}
	invitation, err := service.Invite(t.Context(), ownerAccount.Principal(), shared.ID, readerAccount.Username)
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
	owner, reader, client := newBrowser(handler), newBrowser(handler), newBrowser(handler)
	owner.login(t, ownerAccount.Username)

	const legacy = "2025-11-25"
	const current = "2026-07-28"
	const initialize = `{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-11-25","capabilities":{},"clientInfo":{"name":"test","version":"1"}}}`
	const listProjects = `{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"list_projects","arguments":{},"_meta":{"io.modelcontextprotocol/protocolVersion":"2026-07-28","io.modelcontextprotocol/clientCapabilities":{}}}}`
	challenge := mcpPost(owner, "", legacy, initialize)
	status(t, challenge, http.StatusUnauthorized)
	if header := challenge.Header().Get("WWW-Authenticate"); !strings.Contains(header, issuer+config.MCPMetadataPath) ||
		!strings.Contains(header, config.ProjectsReadScope) {
		t.Fatal("bearer challenge does not advertise resource metadata and scope")
	}
	metadata := decode[oauthex.ProtectedResourceMetadata](t, client.request(http.MethodGet, config.MCPMetadataPath, "", "", nil))
	if metadata.Resource != mcpResource || !slices.Equal(metadata.AuthorizationServers, []string{issuer}) ||
		!slices.Equal(metadata.ScopesSupported, []string{config.ProjectsReadScope}) {
		t.Fatal("incorrect MCP resource metadata")
	}

	discovery := client.request(http.MethodGet, "/.well-known/oauth-authorization-server", "", "", nil)
	status(t, discovery, http.StatusOK)
	if auth := decode[oidc.DiscoveryConfiguration](t, discovery); auth.Issuer != issuer ||
		!slices.Contains(auth.ScopesSupported, config.ProjectsReadScope) {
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

	grant := func(b *browser, account identity.User, signIn bool) string {
		t.Helper()
		params := options("mcp-client", mcpCallback, config.ProjectsReadScope, mcpResource)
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
		if tokens.AccessToken == "" || tokens.IDToken != "" || !slices.Equal(tokens.Scope, []string{config.ProjectsReadScope}) {
			t.Fatal("unexpected MCP OAuth token response")
		}
		status(t, exchange("mcp-client", mcpCallback, code, mcpResource, ""), http.StatusBadRequest)
		return tokens.AccessToken
	}
	ownerToken := grant(owner, ownerAccount, false)
	readerToken := grant(reader, readerAccount, true)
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
	status(t, mcpPost(client, hubToken.AccessToken, legacy, initialize), http.StatusUnauthorized)
	status(t, client.request(http.MethodPost, "/mcp", "application/json", initialize,
		map[string]string{"Authorization": "Bearer " + ownerToken, "Origin": "https://other.example.test"}), http.StatusForbidden)
	status(t, client.request(http.MethodPost, "https://other.example.test/mcp", "application/json", initialize,
		map[string]string{"Authorization": "Bearer " + ownerToken}), http.StatusMisdirectedRequest)

	initialized := mcpPost(client, ownerToken, legacy, initialize)
	status(t, initialized, http.StatusOK)
	if initialized.Header().Get("Mcp-Session-Id") != "" {
		t.Fatal("MCP should be stateless")
	}
	tools := mcpPost(client, ownerToken, legacy, `{"jsonrpc":"2.0","id":2,"method":"tools/list"}`)
	status(t, tools, http.StatusOK)
	if !strings.Contains(tools.Body.String(), `"list_projects"`) {
		t.Fatal("MCP tool list is missing list_projects")
	}

	assertList := func(b *browser, token string, wantIDs ...string) {
		t.Helper()
		rest := b.request(http.MethodGet, "/api/projects", "", "", nil)
		status(t, rest, http.StatusOK)
		restProjects := decode[[]projects.Project](t, rest)
		response := mcpPost(client, token, current, listProjects)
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
	assertList(owner, ownerToken, private.ID, shared.ID)
	assertList(reader, readerToken)
	if _, err := service.AcceptInvitation(t.Context(), readerAccount.Principal(), invitation.ID); err != nil {
		t.Fatal(err)
	}
	assertList(reader, readerToken, shared.ID)
	if err := service.RevokePermission(t.Context(), adminAccount.Principal(), shared.ID, readerAccount.ID); err != nil {
		t.Fatal(err)
	}
	assertList(reader, readerToken)
	if _, err := pool.Exec(t.Context(), `
		UPDATE oidc_access_tokens t SET scopes = '{}'
		FROM sessions s
		WHERE t.session_id = s.id AND s.user_id = $1::text::uuid AND t.resource = $2`,
		readerAccount.ID, mcpResource); err != nil {
		t.Fatal(err)
	}
	status(t, mcpPost(client, readerToken, current, listProjects), http.StatusForbidden)
	status(t, reader.form("/logout", url.Values{"csrf": {reader.cookies["__Host-synapse_browser"].Value}}), http.StatusSeeOther)
	status(t, mcpPost(client, readerToken, current, listProjects), http.StatusUnauthorized)
}
