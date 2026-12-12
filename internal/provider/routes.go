package provider

import "net/http"

func (p *Provider) Register(mount func(string, http.Handler)) {
	mount("GET /.well-known/openid-configuration", http.HandlerFunc(p.Discover))
	mount("GET /keys", p)
	mount("POST /oauth/token", http.HandlerFunc(p.Exchange))
	mount("GET /userinfo", p)
	mount("POST /userinfo", p)
	mount("POST /revoke", p)
	mount("POST /oauth/introspect", p)
	mount("GET /ready", p)
}
