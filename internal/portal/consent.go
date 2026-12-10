package portal

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"net/http"
	"slices"

	"github.com/oartemiy/synapse/internal/config"
	"github.com/oartemiy/synapse/internal/identity"
	"github.com/oartemiy/synapse/internal/provider"
)

func consentProof(browser, requestID, sessionID string) string {
	mac := hmac.New(sha256.New, []byte(browser))
	_, _ = mac.Write([]byte(requestID + ":" + sessionID))
	return hex.EncodeToString(mac.Sum(nil))
}

func renderConsent(w http.ResponseWriter, pending *provider.AuthRequest, session identity.Session, browser string) {
	page(w, http.StatusOK, "consent", consentView{
		User: session.User, ClientID: pending.GetClientID(), RequestID: pending.GetID(), CSRF: browser,
		ConsentProof: consentProof(browser, pending.GetID(), session.ID),
		ReadProjects: slices.Contains(pending.GetScopes(), config.ProjectsReadScope),
		ReadPages:    slices.Contains(pending.GetScopes(), config.PagesReadScope),
	})
}

func (p *handler) consent(w http.ResponseWriter, r *http.Request) {
	session, ok := p.require(w, r)
	if !ok || !parseForm(w, r) || !p.checkCSRF(w, r, r.PostForm.Get("csrf")) {
		return
	}
	browser := p.cookie(r, "browser")
	r = provider.WithBrowser(r, browser)
	id := r.PostForm.Get("request_id")
	pending, err := p.oidc.Pending(r.Context(), id)
	if err != nil || pending.Done() || pending.Resource == "" || pending.Silent() {
		http.Error(w, "Authorization request unavailable", http.StatusBadRequest)
		return
	}
	if !hmac.Equal([]byte(r.PostForm.Get("proof")), []byte(consentProof(browser, id, session.ID))) {
		http.Error(w, "Invalid consent form", http.StatusForbidden)
		return
	}
	switch r.PostForm.Get("decision") {
	case "allow":
		p.complete(w, r, id, session)
	case "deny":
		p.oidc.Deny(w, r, pending)
	default:
		http.Error(w, "Invalid consent decision", http.StatusBadRequest)
	}
}
