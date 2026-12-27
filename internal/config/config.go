package config

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"os"
	"strings"
	"time"
)

const (
	MCPPath           = "/mcp"
	MCPMetadataPath   = "/.well-known/oauth-protected-resource/mcp"
	ProjectsReadScope = "projects:read"
	PagesReadScope    = "pages:read"
)

func MCPScopes() []string {
	return []string{ProjectsReadScope, PagesReadScope}
}

type Client struct {
	ID           string   `json:"id"`
	SecretEnv    string   `json:"secret_env"`
	RedirectURIs []string `json:"redirect_uris"`
	Secret       string   `json:"-"`
	MCP          bool     `json:"mcp,omitempty"`
}

type Config struct {
	OverleafURL string
	GitLabURL   string
	Issuer      string
	Listen      string
	HubURL      string
	HubLogout   string
	SessionTTL  time.Duration
	Clients     []Client
}

func (c Config) MCPResource() string {
	for _, client := range c.Clients {
		if client.MCP {
			return c.Issuer + MCPPath
		}
	}
	return ""
}

func Load() (Config, error) {
	c := Config{
		OverleafURL: os.Getenv("SYNAPSE_OVERLEAF_URL"),
		GitLabURL:   os.Getenv("SYNAPSE_GITLAB_URL"), Issuer: os.Getenv("SYNAPSE_ISSUER"), Listen: env("SYNAPSE_LISTEN", ":8080"),
		HubURL:    os.Getenv("SYNAPSE_HUB_URL"),
		HubLogout: os.Getenv("SYNAPSE_HUB_LOGOUT_URL"),
	}
	if os.Getenv("DATABASE_URL") == "" || !validURL(c.Issuer, true) || !validURL(c.HubURL, false) ||
		(c.HubLogout != "" && !validURL(c.HubLogout, false)) {
		return c, errors.New("set DATABASE_URL and valid SYNAPSE_ISSUER, SYNAPSE_HUB_URL and optional SYNAPSE_HUB_LOGOUT_URL")
	}
	ttl, err := time.ParseDuration(env("SYNAPSE_SESSION_TTL", "8h"))
	if err != nil || ttl < time.Minute || ttl > 7*24*time.Hour {
		return c, errors.New("SYNAPSE_SESSION_TTL must be between 1m and 168h")
	}
	c.SessionTTL = ttl
	if err := json.Unmarshal([]byte(os.Getenv("SYNAPSE_OIDC_CLIENTS")), &c.Clients); err != nil || len(c.Clients) == 0 {
		return c, errors.New("set SYNAPSE_OIDC_CLIENTS to a non-empty JSON array")
	}
	seen := make(map[string]bool, len(c.Clients))
	for i := range c.Clients {
		client := &c.Clients[i]
		if client.ID == "" || seen[client.ID] || len(client.RedirectURIs) == 0 {
			return c, errors.New("OIDC client IDs must be unique and each client needs redirect URIs")
		}
		seen[client.ID] = true
		for _, uri := range client.RedirectURIs {
			if !validURL(uri, false) || strings.Contains(uri, "*") ||
				(strings.HasPrefix(c.Issuer, "https:") && !strings.HasPrefix(uri, "https:")) {
				return c, fmt.Errorf("invalid redirect URI for client %q", client.ID)
			}
		}
		if client.SecretEnv != "" {
			client.Secret = os.Getenv(client.SecretEnv)
			if len(client.Secret) < 32 {
				return c, fmt.Errorf("set %s to a client secret of at least 32 bytes", client.SecretEnv)
			}
		}
	}
	if c.OverleafURL != "" || seen["overleaf"] {
		if !validURL(c.OverleafURL, true) || !seen["overleaf"] || c.HubLogout == "" {
			return c, errors.New("invalid Overleaf configuration")
		}
		for _, cl := range c.Clients {
			if cl.ID == "overleaf" && (cl.Secret == "" || cl.MCP || len(cl.RedirectURIs) != 1 || cl.RedirectURIs[0] != c.OverleafURL+"/auth/synapse/callback") {
				return c, errors.New("invalid Overleaf registration")
			}
		}
	}
	if c.GitLabURL != "" {
		if !validURL(c.GitLabURL, true) || !seen["gitlab"] || c.HubLogout == "" {
			return c, errors.New("invalid GitLab configuration")
		}
		for _, cl := range c.Clients {
			if cl.ID == "gitlab" && (cl.Secret == "" || cl.MCP || len(cl.RedirectURIs) != 1 || cl.RedirectURIs[0] != c.GitLabURL+"/users/auth/openid_connect/callback") {
				return c, errors.New("invalid GitLab registration")
			}
		}
	}
	return c, nil
}

func validURL(raw string, origin bool) bool {
	u, err := url.Parse(raw)
	if err != nil || u.Hostname() == "" || u.User != nil || strings.Contains(raw, "#") {
		return false
	}
	if u.Scheme != "https" && (u.Scheme != "http" ||
		(u.Hostname() != "localhost" && !strings.HasSuffix(u.Hostname(), ".localhost") &&
			u.Hostname() != "127.0.0.1" && u.Hostname() != "::1")) {
		return false
	}
	return !origin || (u.Path == "" && u.RawQuery == "" && !u.ForceQuery)
}

func env(name, fallback string) string {
	if value := os.Getenv(name); value != "" {
		return value
	}
	return fallback
}
