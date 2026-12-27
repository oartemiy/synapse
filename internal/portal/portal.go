package portal

import (
	"context"
	"net/http"

	"github.com/oartemiy/synapse/internal/config"
	"github.com/oartemiy/synapse/internal/gitlab"
	"github.com/oartemiy/synapse/internal/identity"
	"github.com/oartemiy/synapse/internal/projects"
	"github.com/oartemiy/synapse/internal/provider"
)

type browserAuthorization interface {
	Authorize(http.ResponseWriter, *http.Request)
	ServeHTTP(http.ResponseWriter, *http.Request)
	Pending(context.Context, string) (*provider.AuthRequest, error)
	Complete(context.Context, string, identity.Session) (string, error)
	LoginRequired(http.ResponseWriter, *http.Request, *provider.AuthRequest)
	ConsentRequired(http.ResponseWriter, *http.Request, *provider.AuthRequest)
	Deny(http.ResponseWriter, *http.Request, *provider.AuthRequest)
}

type handler struct {
	tickets        logoutTickets
	gitlab         *gitlab.Service
	cfg            config.Config
	ids            *identity.Service
	projects       *projects.Service
	oidc           browserAuthorization
	secure         bool
	artifactWrites chan struct{}
}
