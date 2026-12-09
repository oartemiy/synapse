package portal

import (
	"errors"
	"net/http"

	"github.com/oartemiy/synapse/internal/identity"
	"github.com/oartemiy/synapse/internal/provider"
)

func (p *handler) startAuthorization(w http.ResponseWriter, r *http.Request) {
	p.oidc.Authorize(w, provider.WithBrowser(r, p.browser(w, r)))
}

func (p *handler) authorizationCallback(w http.ResponseWriter, r *http.Request) {
	p.oidc.ServeHTTP(w, provider.WithBrowser(r, p.cookie(r, "browser")))
}

func (p *handler) authorize(w http.ResponseWriter, r *http.Request) {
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
		p.continueOIDC(w, r, pending, session, token)
		return
	}
	if pending.Silent() {
		p.oidc.LoginRequired(w, r, pending)
		return
	}
	page(w, http.StatusOK, "login", loginView{CSRF: token, RequestID: id})
}

func (p *handler) continueOIDC(w http.ResponseWriter, r *http.Request, pending *provider.AuthRequest, session identity.Session, browser string) {
	if pending.Resource == "" {
		p.complete(w, r, pending.GetID(), session)
		return
	}
	if pending.Silent() {
		p.oidc.ConsentRequired(w, r, pending)
		return
	}
	renderConsent(w, pending, session, browser)
}

func (p *handler) complete(w http.ResponseWriter, r *http.Request, id string, session identity.Session) {
	location, err := p.oidc.Complete(r.Context(), id, session)
	if err != nil {
		http.Error(w, "Authorization request unavailable", http.StatusBadRequest)
		return
	}
	// #nosec G710 -- The OIDC library builds this URL from the fixed issuer and an encoded request ID.
	http.Redirect(w, r, location, http.StatusSeeOther)
}
