package portal_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"strings"
	"testing"
	"time"

	jose "github.com/go-jose/go-jose/v4"
	"github.com/go-jose/go-jose/v4/jwt"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/zitadel/oidc/v3/pkg/oidc"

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

const (
	issuer   = "https://portal.example.test"
	callback = "https://hub.example.test/hub/oauth_callback"
	password = "only-a-test-password"
)

func testPool(t *testing.T) *pgxpool.Pool {
	t.Helper()
	dsn := os.Getenv("SYNAPSE_TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("set SYNAPSE_TEST_DATABASE_URL to run PostgreSQL integration tests")
	}
	base, err := pgxpool.New(t.Context(), dsn)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(base.Close)
	schema := "synapse_test_" + identity.RandomToken()[:16]
	quoted := pgx.Identifier{schema}.Sanitize()
	if _, err := base.Exec(t.Context(), "CREATE SCHEMA "+quoted); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		if _, err := base.Exec(ctx, "DROP SCHEMA "+quoted+" CASCADE"); err != nil {
			t.Error(err)
		}
	})
	cfg, err := pgxpool.ParseConfig(dsn)
	if err != nil {
		t.Fatal(err)
	}
	cfg.ConnConfig.RuntimeParams["search_path"] = schema
	pool, err := pgxpool.NewWithConfig(t.Context(), cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	if err := database.Migrate(t.Context(), pool); err != nil {
		t.Fatal(err)
	}
	return pool
}

type browser struct {
	handler http.Handler
	cookies map[string]*http.Cookie
}

func newBrowser(handler http.Handler) *browser {
	return &browser{handler, make(map[string]*http.Cookie)}
}

func (b *browser) request(method, path, contentType, payload string, headers map[string]string) *httptest.ResponseRecorder {
	if strings.HasPrefix(path, "/") {
		path = issuer + path
	}
	r := httptest.NewRequestWithContext(context.Background(), method, path, strings.NewReader(payload))
	r.Header.Set("Content-Type", contentType)
	for name, value := range headers {
		r.Header.Set(name, value)
	}
	for _, cookie := range b.cookies {
		r.AddCookie(cookie)
	}
	w := httptest.NewRecorder()
	b.handler.ServeHTTP(w, r)
	response := w.Result()
	defer func() { _ = response.Body.Close() }()
	for _, cookie := range response.Cookies() {
		if cookie.MaxAge < 0 {
			delete(b.cookies, cookie.Name)
		} else {
			b.cookies[cookie.Name] = cookie
		}
	}
	return w
}

func status(t *testing.T, w *httptest.ResponseRecorder, want int) {
	t.Helper()
	if w.Code != want {
		t.Fatalf("HTTP status %d, expected %d", w.Code, want)
	}
}

func decode[T any](t *testing.T, w *httptest.ResponseRecorder) T {
	t.Helper()
	var value T
	if err := json.Unmarshal(w.Body.Bytes(), &value); err != nil {
		t.Fatal(err)
	}
	return value
}

func (b *browser) form(path string, values url.Values) *httptest.ResponseRecorder {
	return b.request(http.MethodPost, path, "application/x-www-form-urlencoded", values.Encode(), nil)
}

func (b *browser) login(t *testing.T, name string) {
	t.Helper()
	status(t, b.request(http.MethodGet, "/login", "", "", nil), http.StatusOK)
	browserCookie := b.cookies["__Host-synapse_browser"]
	status(t, b.form("/login", url.Values{
		"csrf": {browserCookie.Value}, "username": {name}, "password": {password},
	}), http.StatusSeeOther)
	session := b.cookies["__Host-synapse_session"]
	if session == nil || !session.Secure || !session.HttpOnly || session.SameSite != http.SameSiteLaxMode {
		t.Fatal("session cookie attributes")
	}
}

func TestPortalOIDC(t *testing.T) {
	pool := testPool(t)
	cfg := config.Config{Issuer: issuer, HubURL: "https://hub.example.test/hub/home", SessionTTL: time.Hour,
		Clients: []config.Client{{ID: "public", RedirectURIs: []string{callback}}},
	}
	ids := identitypostgres.NewService(pool, cfg.SessionTTL)
	if _, err := ids.Create(t.Context(), "admin", password, acl.Admin); err != nil {
		t.Fatal(err)
	}
	makeHandler := func() http.Handler {
		t.Helper()
		p, err := provider.New(t.Context(), pool, cfg)
		if err != nil {
			t.Fatal(err)
		}
		identities := identitypostgres.NewService(pool, cfg.SessionTTL)
		return app.NewHandler(cfg, identities, projects.NewWithRepository(projectpostgres.NewRepository(pool)), p)
	}
	handler := makeHandler()
	anonymous, admin, member := newBrowser(handler), newBrowser(handler), newBrowser(handler)
	creation := `{"username":"member", "password":"` + password + `"}`

	t.Run("ACL and session rotation", func(t *testing.T) {
		status(t, anonymous.request(http.MethodGet, "/api/me", "", "", nil), http.StatusUnauthorized)
		status(t, anonymous.request(http.MethodPost, "/api/users", "application/json", creation, nil), http.StatusUnauthorized)
		admin.login(t, "admin")
		status(t, admin.request(http.MethodPost, "/api/users", "application/json", creation, nil), http.StatusForbidden)
		status(t, admin.request(http.MethodPost, "/api/users", "application/json", creation,
			map[string]string{"X-CSRF-Token": admin.cookies["__Host-synapse_browser"].Value}), http.StatusCreated)
		member.login(t, "member")
		status(t, member.request(http.MethodPost, "/api/users", "application/json", creation,
			map[string]string{"X-CSRF-Token": member.cookies["__Host-synapse_browser"].Value}), http.StatusForbidden)
		form := url.Values{"username": {"form_member"}, "password": {password}}
		status(t, anonymous.form("/users", form), http.StatusUnauthorized)
		form.Set("csrf", member.cookies["__Host-synapse_browser"].Value)
		status(t, member.form("/users", form), http.StatusForbidden)
		form.Set("csrf", admin.cookies["__Host-synapse_browser"].Value)
		created := admin.form("/users", form)
		status(t, created, http.StatusSeeOther)
		if created.Header().Get("Location") != "/?created=form_member" {
			t.Fatal("form did not redirect to the creation confirmation")
		}
		status(t, admin.form("/users", form), http.StatusConflict)
		old := member.cookies["__Host-synapse_session"]
		member.login(t, "member")
		if member.cookies[old.Name].Value == old.Value {
			t.Fatal("login reused session identifier")
		}
		anonymous.cookies[old.Name] = old
		status(t, anonymous.request(http.MethodGet, "/api/me", "", "", nil), http.StatusUnauthorized)
	})
	profile := decode[identity.User](t, member.request(http.MethodGet, "/api/me", "", "", nil))
	if profile.Username != "member" || profile.Role != acl.Member || profile.ID == "" {
		t.Fatal("member profile missing")
	}

	keyResponse := anonymous.request(http.MethodGet, "/keys", "", "", nil)
	status(t, keyResponse, http.StatusOK)
	keys := decode[jose.JSONWebKeySet](t, keyResponse)
	if len(keys.Keys) != 1 || !keys.Keys[0].IsPublic() {
		t.Fatal("JWKS should contain one public key")
	}
	discovery := decode[oidc.DiscoveryConfiguration](t, anonymous.request(http.MethodGet,
		"/.well-known/openid-configuration", "", "", nil))
	if discovery.Issuer != issuer || discovery.JwksURI != issuer+"/keys" || len(discovery.GrantTypesSupported) != 1 {
		t.Fatal("unexpected OIDC metadata")
	}

	verifier := identity.RandomToken()
	params := url.Values{
		"client_id": {"public"}, "redirect_uri": {callback}, "scope": {"openid profile"},
		"response_type": {"code"}, "code_challenge_method": {"S256"}, "code_challenge": {oidc.NewSHACodeChallenge(verifier)},
		"nonce": {identity.RandomToken()}, "state": {identity.RandomToken()},
	}
	t.Run("exact redirect and S256", func(t *testing.T) {
		params.Set("redirect_uri", callback+"/")
		w := member.request(http.MethodGet, "/authorize?"+params.Encode(), "", "", nil)
		status(t, w, http.StatusBadRequest)
		if w.Header().Get("Location") != "" {
			t.Fatal("redirected to an unregistered URI")
		}
		params.Set("redirect_uri", callback)
		params.Del("code_challenge")
		w = member.request(http.MethodGet, "/authorize?"+params.Encode(), "", "", nil)
		status(t, w, http.StatusFound)
		rejected, err := url.Parse(w.Header().Get("Location"))
		if err != nil || rejected.Query().Get("error") != "invalid_request" {
			t.Fatal("authorization accepted without a challenge")
		}
		params.Set("code_challenge", oidc.NewSHACodeChallenge(verifier))
	})

	code := func() string {
		t.Helper()
		start := member.request(http.MethodGet, "/authorize?"+params.Encode(), "", "", nil)
		status(t, start, http.StatusFound)
		status(t, anonymous.request(http.MethodGet, start.Header().Get("Location"), "", "", nil), http.StatusBadRequest)
		complete := member.request(http.MethodGet, start.Header().Get("Location"), "", "", nil)
		status(t, complete, http.StatusSeeOther)
		redirect := member.request(http.MethodGet, complete.Header().Get("Location"), "", "", nil)
		status(t, redirect, http.StatusFound)
		result, err := url.Parse(redirect.Header().Get("Location"))
		if err != nil || result.Query().Get("state") != params.Get("state") || result.Query().Get("code") == "" {
			t.Fatal("authorization did not return a code and matching state")
		}
		return result.Query().Get("code")
	}

	exchange := func(value, proof string) *httptest.ResponseRecorder {
		return newBrowser(handler).form("/oauth/token", url.Values{
			"client_id": {"public"}, "redirect_uri": {callback}, "grant_type": {"authorization_code"},
			"code": {value}, "code_verifier": {proof},
		})
	}
	var accessToken string
	t.Run("one-time code, ID token and userinfo", func(t *testing.T) {
		value := code()
		status(t, exchange(value, identity.RandomToken()), http.StatusBadRequest)
		results := make(chan *httptest.ResponseRecorder, 2)
		for range 2 {
			go func() { results <- exchange(value, verifier) }()
		}
		a, b := <-results, <-results
		if a.Code != http.StatusOK {
			a, b = b, a
		}
		status(t, a, http.StatusOK)
		status(t, b, http.StatusBadRequest)
		if decode[map[string]string](t, b)["error"] != "invalid_grant" {
			t.Fatal("replay did not return invalid_grant")
		}
		tokens := decode[oidc.AccessTokenResponse](t, a)
		accessToken = tokens.AccessToken
		idToken, err := jwt.ParseSigned(tokens.IDToken, []jose.SignatureAlgorithm{jose.RS256})
		if err != nil {
			t.Fatal(err)
		}
		var claims jwt.Claims
		var extra struct {
			Nonce string `json:"nonce"`
		}
		if err := idToken.Claims(keys.Keys[0].Key, &claims, &extra); err != nil {
			t.Fatal(err)
		}
		if err := claims.Validate(jwt.Expected{Issuer: issuer, AnyAudience: jwt.Audience{"public"}, Subject: profile.ID}); err != nil {
			t.Fatal(err)
		}
		if extra.Nonce != params.Get("nonce") {
			t.Fatal("incorrect nonce")
		}
		userinfo := decode[oidc.UserInfo](t, anonymous.request(http.MethodGet, "/userinfo", "", "",
			map[string]string{"Authorization": "Bearer " + accessToken}))
		if userinfo.Subject != profile.ID || userinfo.PreferredUsername != profile.Username {
			t.Fatal("userinfo did not identify member")
		}
	})
	t.Run("expiry", func(t *testing.T) {
		value := code()
		if _, err := pool.Exec(t.Context(), "UPDATE oidc_requests SET code_expires_at = now() - interval '1 second' WHERE code_hash = $1",
			identity.Digest(value)); err != nil {
			t.Fatal(err)
		}
		status(t, exchange(value, verifier), http.StatusBadRequest)
	})
	t.Run("restart and logout", func(t *testing.T) {
		member.handler = makeHandler()
		after := member.request(http.MethodGet, "/keys", "", "", nil)
		status(t, after, http.StatusOK)
		if after.Body.String() != keyResponse.Body.String() {
			t.Fatal("JWKS changed when provider restarted")
		}
		if got := decode[identity.User](t, member.request(http.MethodGet, "/api/me", "", "", nil)); got != profile {
			t.Fatal("profile changed when provider restarted")
		}
		saved := member.cookies["__Host-synapse_session"]
		status(t, member.form("/logout", url.Values{"csrf": {"wrong"}}), http.StatusForbidden)
		status(t, member.form("/logout", url.Values{"csrf": {member.cookies["__Host-synapse_browser"].Value}}), http.StatusSeeOther)
		member.cookies[saved.Name] = saved
		status(t, member.request(http.MethodGet, "/api/me", "", "", nil), http.StatusUnauthorized)
		status(t, member.request(http.MethodGet, "/userinfo", "", "",
			map[string]string{"Authorization": "Bearer " + accessToken}), http.StatusForbidden)
	})
}
