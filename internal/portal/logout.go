package portal

import (
	"fmt"
	"html/template"
	"net/http"
	"sync"
	"time"

	"github.com/oartemiy/synapse/internal/identity"
)

type logoutTickets struct{ pending sync.Map }

func (p *handler) startLogout(w http.ResponseWriter, name string, seconds int) {
	ticket := identity.RandomToken()
	key := name + ticket
	p.tickets.pending.Store(key, true)
	time.AfterFunc(time.Duration(seconds)*time.Second, func() { p.tickets.pending.Delete(key) })
	p.setCookie(w, name, ticket, seconds)
}

func (p *handler) consumeLogout(w http.ResponseWriter, r *http.Request, name string) bool {
	_, ok := p.tickets.pending.LoadAndDelete(name + p.cookie(r, name))
	p.setCookie(w, name, "", -1)
	if !ok || p.cookie(r, "session") != "" {
		http.Redirect(w, r, "/login", http.StatusSeeOther)
		return false
	}
	return true
}

func (p *handler) continueLogout(w http.ResponseWriter, r *http.Request) {
	if !p.consumeLogout(w, r, "logout") {
		return
	}
	if p.cfg.OverleafURL != "" {
		if p.gitlab != nil {
			p.startLogout(w, "logout_gitlab", 120)
		}
		postLogout(w, p.cfg.OverleafURL, "/auth/synapse/end")
		return
	}
	postLogout(w, p.cfg.GitLabURL, "/-/synapse-logout")
}

func (p *handler) finishGitLabLogout(w http.ResponseWriter, r *http.Request) {
	if p.consumeLogout(w, r, "logout_gitlab") {
		postLogout(w, p.cfg.GitLabURL, "/-/synapse-logout")
	}
}

func postLogout(w http.ResponseWriter, origin, path string) {
	nonce := identity.RandomToken()
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Referrer-Policy", "strict-origin")
	w.Header().Set("Content-Security-Policy", "default-src 'none'; frame-ancestors 'none'; base-uri 'none'; form-action "+origin+"; script-src 'nonce-"+nonce+"'")
	_, _ = fmt.Fprintf(w, `<!doctype html><title>Sign out</title><form method="post" action="%s"><button>Continue sign out</button></form><script nonce="%s">document.forms[0].submit()</script>`, template.HTMLEscapeString(origin+path), nonce)
}
