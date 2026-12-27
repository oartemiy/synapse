package config

import (
	"strings"
	"testing"
)

func TestOverleafConfiguration(t *testing.T) {
	t.Setenv("SYNAPSE_ISSUER", "http://portal.localhost:8080")
	t.Setenv("DATABASE_URL", "unused")
	t.Setenv("SYNAPSE_GITLAB_URL", "")
	t.Setenv("SYNAPSE_HUB_URL", "http://hub.localhost:8000/hub/home")
	t.Setenv("SYNAPSE_HUB_LOGOUT_URL", "http://hub.localhost:8000/hub/logout")
	t.Setenv("SYNAPSE_OVERLEAF_URL", "http://overleaf.localhost:8081")
	t.Setenv("OVERLEAF_CLIENT_SECRET", strings.Repeat("a", 32))
	const registration = `[{"id":"overleaf","secret_env":"OVERLEAF_CLIENT_SECRET","redirect_uris":["http://overleaf.localhost:8081/auth/synapse/callback"]}]`
	t.Setenv("SYNAPSE_OIDC_CLIENTS", registration)
	if _, err := Load(); err != nil {
		t.Fatal(err)
	}
	for _, bad := range []string{
		strings.Replace(registration, "callback", "callback/", 1),
		strings.Replace(registration, "overleaf.localhost", "other.localhost", 1),
		strings.Replace(registration, "OVERLEAF_CLIENT_SECRET", "", 1),
		strings.Replace(registration, `"id":`, `"mcp":true,"id":`, 1),
	} {
		t.Setenv("SYNAPSE_OIDC_CLIENTS", bad)
		if _, err := Load(); err == nil {
			t.Fatal("invalid registration accepted")
		}
	}
}
