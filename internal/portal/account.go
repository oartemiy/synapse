package portal

import (
	"errors"
	"log/slog"
	"net/http"
	"net/url"

	"github.com/oartemiy/synapse/internal/acl"
	"github.com/oartemiy/synapse/internal/identity"
	"github.com/oartemiy/synapse/internal/members"
	"github.com/oartemiy/synapse/internal/provider"
)

func (p *handler) profile(w http.ResponseWriter, r *http.Request, session identity.Session, status int, message string) {
	if !acl.CanReadProfile(session.Principal(), session.User.ID) {
		http.Error(w, "Forbidden", http.StatusForbidden)
		return
	}
	page(w, status, "profile", profileView{
		User: session.User, Admin: members.CanCreate(session.Principal()),
		CSRF: p.browser(w, r), HubURL: p.cfg.HubURL, Error: message, Created: r.URL.Query().Get("created"),
	})
}

func (p *handler) home(w http.ResponseWriter, r *http.Request) {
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

func (p *handler) loginPage(w http.ResponseWriter, r *http.Request) {
	page(w, http.StatusOK, "login", loginView{CSRF: p.browser(w, r)})
}

func (p *handler) login(w http.ResponseWriter, r *http.Request) {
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
		page(w, http.StatusUnauthorized, "login", loginView{CSRF: browser, RequestID: id, Error: "Invalid username or password"})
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
		p.continueOIDC(w, r, pending, session, browser)
		return
	}
	http.Redirect(w, r, "/", http.StatusSeeOther)
}

func (p *handler) logout(w http.ResponseWriter, r *http.Request) {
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

func (p *handler) me(w http.ResponseWriter, r *http.Request) {
	session, ok := p.require(w, r)
	if !ok {
		return
	}
	if !acl.CanReadProfile(session.Principal(), session.User.ID) {
		http.Error(w, "Forbidden", http.StatusForbidden)
		return
	}
	writeJSON(w, http.StatusOK, session.User)
}

func (p *handler) requireMemberCreator(w http.ResponseWriter, r *http.Request) (identity.Session, bool) {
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

func (p *handler) createUserAPI(w http.ResponseWriter, r *http.Request) {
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

func (p *handler) createUserForm(w http.ResponseWriter, r *http.Request) {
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
