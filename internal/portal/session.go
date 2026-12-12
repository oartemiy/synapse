package portal

import (
	"crypto/subtle"
	"encoding/hex"
	"errors"
	"net/http"

	"github.com/oartemiy/synapse/internal/identity"
)

func (p *handler) cookieName(name string) string {
	if p.secure {
		return "__Host-synapse_" + name
	}
	return "synapse_" + name
}

func (p *handler) cookie(r *http.Request, name string) string {
	c, err := r.Cookie(p.cookieName(name))
	if err != nil || len(c.Value) != 64 {
		return ""
	}
	if _, err := hex.DecodeString(c.Value); err != nil {
		return ""
	}
	return c.Value
}

func (p *handler) setCookie(w http.ResponseWriter, name, value string, maxAge int) {
	// #nosec G124 -- HTTPS is required except on the configured loopback demo.
	http.SetCookie(w, &http.Cookie{
		Name: p.cookieName(name), Value: value, Path: "/", MaxAge: maxAge,
		HttpOnly: true, Secure: p.secure, SameSite: http.SameSiteLaxMode,
	})
}

func (p *handler) browser(w http.ResponseWriter, r *http.Request) string {
	token := p.cookie(r, "browser")
	if token == "" {
		token = identity.RandomToken()
		p.setCookie(w, "browser", token, 0)
	}
	return token
}

func (p *handler) checkCSRF(w http.ResponseWriter, r *http.Request, token string) bool {
	cookie := p.cookie(r, "browser")
	origin := r.Header.Get("Origin")
	if cookie == "" || subtle.ConstantTimeCompare([]byte(cookie), []byte(token)) != 1 ||
		(origin != "" && origin != p.cfg.Issuer) || r.Header.Get("Sec-Fetch-Site") == "cross-site" {
		http.Error(w, "CSRF verification failed", http.StatusForbidden)
		return false
	}
	return true
}

func (p *handler) current(r *http.Request) (identity.Session, error) {
	return p.ids.Session(r.Context(), p.cookie(r, "session"))
}

func (p *handler) require(w http.ResponseWriter, r *http.Request) (identity.Session, bool) {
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

func (p *handler) requireAPIWrite(w http.ResponseWriter, r *http.Request) (identity.Session, bool) {
	session, ok := p.require(w, r)
	return session, ok && p.checkCSRF(w, r, r.Header.Get("X-CSRF-Token"))
}

func (p *handler) requireFormWrite(w http.ResponseWriter, r *http.Request) (identity.Session, bool) {
	session, ok := p.require(w, r)
	return session, ok && parseForm(w, r) && p.checkCSRF(w, r, r.PostForm.Get("csrf"))
}
