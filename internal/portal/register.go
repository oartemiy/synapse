package portal

import (
	"errors"
	"net/http"

	"github.com/oartemiy/synapse/internal/identity"
)

type newUser struct {
	Username string `json:"username"`
	Password string `json:"password"`
}

func (p *handler) registrationPage(w http.ResponseWriter, r *http.Request) {
	page(w, http.StatusOK, "register", registrationView{CSRF: p.browser(w, r)})
}

func (p *handler) registerForm(w http.ResponseWriter, r *http.Request) {
	if !parseForm(w, r) || !p.checkCSRF(w, r, r.PostForm.Get("csrf")) {
		return
	}
	if _, err := p.ids.Register(r.Context(), r.PostForm.Get("username"), r.PostForm.Get("password")); err != nil {
		status, message := registrationError(err)
		page(w, status, "register", registrationView{CSRF: p.cookie(r, "browser"), Error: message})
		return
	}
	http.Redirect(w, r, "/login", http.StatusSeeOther)
}

func (p *handler) registerAPI(w http.ResponseWriter, r *http.Request) {
	if !p.checkCSRF(w, r, r.Header.Get("X-CSRF-Token")) {
		return
	}
	var input newUser
	if !readJSON(w, r, &input) {
		return
	}
	user, err := p.ids.Register(r.Context(), input.Username, input.Password)
	if err != nil {
		status, message := registrationError(err)
		http.Error(w, message, status)
		return
	}
	writeJSON(w, http.StatusCreated, user)
}

func registrationError(err error) (status int, message string) {
	switch {
	case errors.Is(err, identity.ErrInput):
		return http.StatusBadRequest, identity.ErrInput.Error()
	case errors.Is(err, identity.ErrDuplicate):
		return http.StatusConflict, identity.ErrDuplicate.Error()
	default:
		return http.StatusServiceUnavailable, "Service unavailable"
	}
}
