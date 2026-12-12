package app

import (
	"net/http"
	"net/url"
	"strings"

	"github.com/oartemiy/synapse/internal/config"
	"github.com/oartemiy/synapse/internal/portal"
)

func applyHTTPPolicy(cfg config.Config, mux *http.ServeMux) http.Handler {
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
	pageFormCSP := csp + "; script-src " + cfg.Issuer + portal.PageLinkScriptPath
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("Referrer-Policy", "same-origin")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("Content-Security-Policy", csp)
		if !strings.EqualFold(r.Host, host) {
			http.Error(w, "Unrecognized host", http.StatusMisdirectedRequest)
			return
		}
		_, pattern := mux.Handler(r)
		if portal.IsPageFormRoute(pattern) {
			w.Header().Set("Content-Security-Policy", pageFormCSP)
		}
		mux.ServeHTTP(w, r)
	})
}
