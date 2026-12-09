package provider

import "net/http"

func (p *Provider) Register(mux *http.ServeMux) {
	mux.HandleFunc("GET /.well-known/openid-configuration", p.Discover)
	mux.Handle("GET /keys", p)
	mux.HandleFunc("POST /oauth/token", p.Exchange)
	mux.Handle("GET /userinfo", p)
	mux.Handle("POST /userinfo", p)
	mux.Handle("POST /revoke", p)
	mux.Handle("POST /oauth/introspect", p)
	mux.Handle("GET /ready", p)
}
