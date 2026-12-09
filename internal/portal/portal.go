package portal

import (
	"crypto/subtle"
	_ "embed"
	"encoding/hex"
	"encoding/json"
	"errors"
	"html/template"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"strings"

	"github.com/oartemiy/synapse/internal/acl"
	"github.com/oartemiy/synapse/internal/config"
	"github.com/oartemiy/synapse/internal/identity"
	"github.com/oartemiy/synapse/internal/members"
	"github.com/oartemiy/synapse/internal/projectmcp"
	"github.com/oartemiy/synapse/internal/projects"
	"github.com/oartemiy/synapse/internal/provider"
)

//go:embed pages.html
var pages string

var views = template.Must(template.New("portal").Parse(pages))

type Portal struct {
	cfg      config.Config
	ids      *identity.Service
	members  members.Creator
	projects *projects.Service
	oidc     *provider.Provider
	secure   bool
}

func New(cfg config.Config, ids *identity.Service, memberCreator members.Creator, projectService *projects.Service, oidc *provider.Provider) http.Handler {
	p := &Portal{cfg: cfg, ids: ids, members: memberCreator, projects: projectService, oidc: oidc, secure: strings.HasPrefix(cfg.Issuer, "https://")}
	m := http.NewServeMux()
	m.HandleFunc("GET /{$}", p.home)
	m.HandleFunc("GET /login", p.loginPage)
	m.HandleFunc("POST /login", p.login)
	m.HandleFunc("GET /register", p.registrationPage)
	m.HandleFunc("POST /register", p.registerForm)
	m.HandleFunc("POST /api/register", p.registerAPI)
	m.HandleFunc("POST /logout", p.logout)
	m.HandleFunc("POST /users", p.createUserForm)
	m.HandleFunc("GET /projects", p.projectsPage)
	m.HandleFunc("POST /projects", p.createProjectForm)
	m.HandleFunc("GET /projects/{project}", p.projectPage)
	m.HandleFunc("POST /projects/{project}/invitations", p.inviteForm)
	m.HandleFunc("POST /project-invitations/{invitation}/accept", p.acceptInvitationForm)
	m.HandleFunc("GET /api/me", p.me)
	m.HandleFunc("POST /api/users", p.createUserAPI)
	m.HandleFunc("GET /api/projects", p.listProjects)
	m.HandleFunc("POST /api/projects", p.createProject)
	m.HandleFunc("GET /api/projects/{project}", p.getProject)
	m.HandleFunc("POST /api/projects/{project}/invitations", p.inviteAPI)
	m.HandleFunc("GET /api/project-invitations", p.listInvitationsAPI)
	m.HandleFunc("POST /api/project-invitations/{invitation}/accept", p.acceptInvitationAPI)
	m.HandleFunc("PUT /api/projects/{project}/members/{user}", p.assignProjectPermission)
	m.HandleFunc("DELETE /api/projects/{project}/members/{user}", p.revokeProjectPermission)
	m.HandleFunc("GET "+provider.LoginPath, p.authorize)
	m.HandleFunc("POST /oidc/consent", p.consent)
	m.HandleFunc("GET /authorize", p.protocolBrowser)
	m.HandleFunc("GET "+provider.CallbackPath, p.protocolBrowser)
	m.HandleFunc("GET /.well-known/openid-configuration", oidc.Discover)
	m.Handle("GET /keys", oidc)
	m.HandleFunc("POST /oauth/token", oidc.Exchange)
	m.Handle("GET /userinfo", oidc)
	m.Handle("POST /userinfo", oidc)
	m.Handle("POST /revoke", oidc)
	m.Handle("POST /oauth/introspect", oidc)
	m.Handle("GET /ready", oidc)
	projectmcp.Register(m, cfg, oidc, projectService)
	_, host, _ := strings.Cut(cfg.Issuer, "://")
	csp := "default-src 'none'; base-uri 'none'; frame-ancestors 'none'; form-action 'self'"
	// Browsers also apply form-action to redirects after a form submission.
	origins := map[string]bool{cfg.Issuer: true}
	addOrigin := func(raw string) {
		if u, err := url.Parse(raw); err == nil && u.Host != "" {
			origin := u.Scheme + "://" + u.Host
			if !origins[origin] {
				origins[origin] = true
				csp += " " + origin
			}
		}
	}
	addOrigin(cfg.HubLogout)
	for _, client := range cfg.Clients {
		for _, redirect := range client.RedirectURIs {
			addOrigin(redirect)
		}
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("Referrer-Policy", "same-origin")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("Content-Security-Policy", csp)
		r.Body = http.MaxBytesReader(w, r.Body, 16*1024)
		if !strings.EqualFold(r.Host, host) {
			http.Error(w, "Unrecognized host", http.StatusMisdirectedRequest)
			return
		}
		m.ServeHTTP(w, r)
	})
}

func (p *Portal) cookieName(name string) string {
	if p.secure {
		return "__Host-synapse_" + name
	}
	return "synapse_" + name
}

func (p *Portal) cookie(r *http.Request, name string) string {
	c, err := r.Cookie(p.cookieName(name))
	if err != nil || len(c.Value) != 64 {
		return ""
	}
	if _, err := hex.DecodeString(c.Value); err != nil {
		return ""
	}
	return c.Value
}

func (p *Portal) setCookie(w http.ResponseWriter, name, value string, maxAge int) {
	// #nosec G124 -- HTTPS is required except on the configured loopback demo.
	http.SetCookie(w, &http.Cookie{
		Name: p.cookieName(name), Value: value, Path: "/", MaxAge: maxAge,
		HttpOnly: true, Secure: p.secure, SameSite: http.SameSiteLaxMode,
	})
}

func (p *Portal) browser(w http.ResponseWriter, r *http.Request) string {
	token := p.cookie(r, "browser")
	if token == "" {
		token = identity.RandomToken()
		p.setCookie(w, "browser", token, 0)
	}
	return token
}

func (p *Portal) checkCSRF(w http.ResponseWriter, r *http.Request, token string) bool {
	cookie := p.cookie(r, "browser")
	origin := r.Header.Get("Origin")
	if cookie == "" || subtle.ConstantTimeCompare([]byte(cookie), []byte(token)) != 1 ||
		(origin != "" && origin != p.cfg.Issuer) || r.Header.Get("Sec-Fetch-Site") == "cross-site" {
		http.Error(w, "CSRF verification failed", http.StatusForbidden)
		return false
	}
	return true
}

func (p *Portal) current(r *http.Request) (identity.Session, error) {
	return p.ids.Session(r.Context(), p.cookie(r, "session"))
}

func (p *Portal) require(w http.ResponseWriter, r *http.Request) (identity.Session, bool) {
	session, err := p.current(r)
	if errors.Is(err, identity.ErrSessionNotFound) {
		http.Error(w, "Authentication required", http.StatusUnauthorized)
		return identity.Session{}, false
	}
	if err != nil {
		http.Error(w, "Service unavailable", http.StatusServiceUnavailable)
		return identity.Session{}, false
	}
	return session, true
}

type pageData struct {
	User         identity.User
	Admin        bool
	CSRF         string
	RequestID    string
	HubURL       string
	Error        string
	Created      string
	ClientID     string
	ConsentProof string
	Projects     []projects.Project
	Project      projects.Project
	Invitations  []projects.Invitation
	CanInvite    bool
	Invited      bool
}

func page(w http.ResponseWriter, status int, name string, data pageData) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.WriteHeader(status)
	if err := views.ExecuteTemplate(w, name, data); err != nil {
		slog.Error("render portal page", "template", name)
	}
}

func (p *Portal) profile(w http.ResponseWriter, r *http.Request, session identity.Session, status int, message string) {
	if !acl.Allowed(session.Principal(), acl.ReadProfile, session.User.ID) {
		http.Error(w, "Forbidden", http.StatusForbidden)
		return
	}
	page(w, status, "profile", pageData{
		User: session.User, Admin: members.CanCreate(session.Principal()),
		CSRF: p.browser(w, r), HubURL: p.cfg.HubURL, Error: message, Created: r.URL.Query().Get("created"),
	})
}

func (p *Portal) home(w http.ResponseWriter, r *http.Request) {
	session, err := p.current(r)
	if errors.Is(err, identity.ErrSessionNotFound) {
		http.Redirect(w, r, "/login", http.StatusSeeOther)
		return
	}
	if err != nil {
		http.Error(w, "Service unavailable", http.StatusServiceUnavailable)
		return
	}
	p.profile(w, r, session, http.StatusOK, "")
}

func (p *Portal) loginPage(w http.ResponseWriter, r *http.Request) {
	page(w, http.StatusOK, "login", pageData{CSRF: p.browser(w, r)})
}

func (p *Portal) protocolBrowser(w http.ResponseWriter, r *http.Request) {
	if r.URL.Path == "/authorize" {
		p.oidc.Authorize(w, provider.WithBrowser(r, p.browser(w, r)))
		return
	}
	p.oidc.ServeHTTP(w, provider.WithBrowser(r, p.cookie(r, "browser")))
}

func (p *Portal) authorize(w http.ResponseWriter, r *http.Request) {
	token := p.cookie(r, "browser")
	r = provider.WithBrowser(r, token)
	id := r.URL.Query().Get("id")
	pending, err := p.oidc.Pending(r.Context(), id)
	if err != nil || pending.Done() || token == "" {
		http.Error(w, "Authorization request unavailable", http.StatusBadRequest)
		return
	}
	session, err := p.current(r)
	if err != nil && !errors.Is(err, identity.ErrSessionNotFound) {
		http.Error(w, "Service unavailable", http.StatusServiceUnavailable)
		return
	}
	if pending.AcceptsSession(session) {
		if pending.Resource != "" {
			if pending.Silent() {
				p.oidc.ConsentRequired(w, r, pending)
				return
			}
			renderConsent(w, pending, session, token)
			return
		}
		p.complete(w, r, id, session)
		return
	}
	if pending.Silent() {
		p.oidc.LoginRequired(w, r, pending)
		return
	}
	page(w, http.StatusOK, "login", pageData{CSRF: token, RequestID: id})
}

func (p *Portal) complete(w http.ResponseWriter, r *http.Request, id string, session identity.Session) {
	location, err := p.oidc.Complete(r.Context(), id, session)
	if err != nil {
		http.Error(w, "Authorization request unavailable", http.StatusBadRequest)
		return
	}
	// #nosec G710 -- The OIDC library builds this URL from the fixed issuer and an encoded request ID.
	http.Redirect(w, r, location, http.StatusSeeOther)
}

func parseForm(w http.ResponseWriter, r *http.Request) bool {
	if err := r.ParseForm(); err != nil {
		http.Error(w, "Invalid form", http.StatusBadRequest)
		return false
	}
	return true
}

func (p *Portal) login(w http.ResponseWriter, r *http.Request) {
	if !parseForm(w, r) || !p.checkCSRF(w, r, r.PostForm.Get("csrf")) {
		slog.Info("portal login", "result", "invalid_request")
		return
	}
	browser := p.cookie(r, "browser")
	r = provider.WithBrowser(r, browser)
	id := r.PostForm.Get("request_id")
	var pending *provider.AuthRequest
	if id != "" {
		var err error
		pending, err = p.oidc.Pending(r.Context(), id)
		if err != nil || pending.Done() || pending.Silent() {
			slog.Info("portal login", "result", "invalid_request")
			http.Error(w, "Authorization request unavailable", http.StatusBadRequest)
			return
		}
	}
	token, err := p.ids.Login(r.Context(), r.PostForm.Get("username"), r.PostForm.Get("password"), p.cookie(r, "session"))
	if errors.Is(err, identity.ErrCredentials) {
		slog.Info("portal login", "result", "invalid_credentials")
		page(w, http.StatusUnauthorized, "login", pageData{CSRF: browser, RequestID: id, Error: "Invalid username or password"})
		return
	}
	if err != nil {
		slog.Error("portal login", "result", "service_error")
		http.Error(w, "Service unavailable", http.StatusServiceUnavailable)
		return
	}
	slog.Info("portal login", "result", "success")
	p.setCookie(w, "session", token, int(p.cfg.SessionTTL.Seconds()))
	if pending != nil {
		session, err := p.ids.Session(r.Context(), token)
		if err != nil {
			http.Error(w, "Service unavailable", http.StatusServiceUnavailable)
			return
		}
		if pending.Resource != "" {
			renderConsent(w, pending, session, browser)
			return
		}
		p.complete(w, r, id, session)
		return
	}
	http.Redirect(w, r, "/", http.StatusSeeOther)
}

func (p *Portal) logout(w http.ResponseWriter, r *http.Request) {
	if !parseForm(w, r) || !p.checkCSRF(w, r, r.PostForm.Get("csrf")) {
		return
	}
	if err := p.ids.Logout(r.Context(), p.cookie(r, "session")); err != nil {
		http.Error(w, "Service unavailable", http.StatusServiceUnavailable)
		return
	}
	p.setCookie(w, "session", "", -1)
	p.setCookie(w, "browser", "", -1)
	target := "/login"
	if p.cfg.HubLogout != "" {
		target = p.cfg.HubLogout
	}
	http.Redirect(w, r, target, http.StatusSeeOther)
}

func (p *Portal) me(w http.ResponseWriter, r *http.Request) {
	session, ok := p.require(w, r)
	if !ok {
		return
	}
	if !acl.Allowed(session.Principal(), acl.ReadProfile, session.User.ID) {
		http.Error(w, "Forbidden", http.StatusForbidden)
		return
	}
	writeJSON(w, http.StatusOK, session.User)
}

func (p *Portal) requireMemberCreator(w http.ResponseWriter, r *http.Request) (identity.Session, bool) {
	// Reject unauthorized requests before parsing credentials; the use case also enforces authorization.
	session, ok := p.require(w, r)
	if ok && !members.CanCreate(session.Principal()) {
		http.Error(w, "Forbidden", http.StatusForbidden)
		return identity.Session{}, false
	}
	return session, ok
}

type newUser struct {
	Username string `json:"username"`
	Password string `json:"password"`
}

func (p *Portal) createUserAPI(w http.ResponseWriter, r *http.Request) {
	session, ok := p.requireMemberCreator(w, r)
	if !ok || !p.checkCSRF(w, r, r.Header.Get("X-CSRF-Token")) {
		return
	}
	var input newUser
	if !readJSON(w, r, &input) {
		return
	}
	user, err := p.members.Create(r.Context(), session.Principal(), input.Username, input.Password)
	if err != nil {
		status, message := creationError(err)
		http.Error(w, message, status)
		return
	}
	writeJSON(w, http.StatusCreated, user)
}

func (p *Portal) createUserForm(w http.ResponseWriter, r *http.Request) {
	session, ok := p.requireMemberCreator(w, r)
	if !ok || !parseForm(w, r) || !p.checkCSRF(w, r, r.PostForm.Get("csrf")) {
		return
	}
	user, err := p.members.Create(r.Context(), session.Principal(), r.PostForm.Get("username"), r.PostForm.Get("password"))
	if err != nil {
		status, message := creationError(err)
		p.profile(w, r, session, status, message)
		return
	}
	http.Redirect(w, r, "/?"+url.Values{"created": {user.Username}}.Encode(), http.StatusSeeOther)
}

func creationError(err error) (status int, message string) {
	switch {
	case errors.Is(err, members.ErrForbidden):
		return http.StatusForbidden, "Forbidden"
	case errors.Is(err, identity.ErrInput):
		return http.StatusBadRequest, identity.ErrInput.Error()
	case errors.Is(err, identity.ErrDuplicate):
		return http.StatusConflict, identity.ErrDuplicate.Error()
	default:
		return http.StatusServiceUnavailable, "Service unavailable"
	}
}

func readJSON(w http.ResponseWriter, r *http.Request, input any) bool {
	decoder := json.NewDecoder(r.Body)
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(input); err != nil || !errors.Is(decoder.Decode(new(any)), io.EOF) {
		http.Error(w, "Invalid request", http.StatusBadRequest)
		return false
	}
	return true
}

func writeJSON(w http.ResponseWriter, status int, data any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	if err := json.NewEncoder(w).Encode(data); err != nil {
		slog.Error("write portal response")
	}
}
