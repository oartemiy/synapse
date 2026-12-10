package app

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"strings"
	"time"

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
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("Referrer-Policy", "same-origin")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("Content-Security-Policy", csp)
		if !strings.EqualFold(r.Host, host) {
			http.Error(w, "Unrecognized host", http.StatusMisdirectedRequest)
			return
		}
		limit := int64(16 * 1024)
		_, pattern := mux.Handler(r)
		switch {
		case portal.IsPageWriteRoute(pattern):
			limit = 512 * 1024
		case portal.IsUploadRoute(pattern):
			limit = portal.UploadBodyLimit
			if !setTransferDeadlines(w, true) {
				return
			}
			ctx, cancel := context.WithTimeout(r.Context(), 5*time.Minute)
			defer cancel()
			r = r.WithContext(ctx)
		case portal.IsDownloadRoute(pattern):
			if !setTransferDeadlines(w, false) {
				return
			}
		}
		r.Body = http.MaxBytesReader(w, r.Body, limit)
		mux.ServeHTTP(w, r)
	})
}

// Apply bounded transfer deadlines without extending authentication and page requests.
func setTransferDeadlines(w http.ResponseWriter, upload bool) bool {
	controller := http.NewResponseController(w)
	deadline := time.Now().Add(5 * time.Minute)
	if upload {
		if err := controller.SetReadDeadline(deadline); err != nil && !errors.Is(err, http.ErrNotSupported) {
			http.Error(w, "Service unavailable", http.StatusServiceUnavailable)
			return false
		}
		deadline = deadline.Add(10 * time.Second)
	}
	if err := controller.SetWriteDeadline(deadline); err != nil && !errors.Is(err, http.ErrNotSupported) {
		http.Error(w, "Service unavailable", http.StatusServiceUnavailable)
		return false
	}
	return true
}
