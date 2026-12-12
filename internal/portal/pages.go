package portal

import (
	_ "embed"
	"html/template"
	"log/slog"
	"net/http"

	"github.com/oartemiy/synapse/internal/identity"
	"github.com/oartemiy/synapse/internal/projects"
)

//go:embed pages.html
var pages string

var views = template.Must(template.New("portal").Parse(pages))

type loginView struct {
	CSRF      string
	RequestID string
	Error     string
}

type profileView struct {
	User    identity.User
	Admin   bool
	CSRF    string
	HubURL  string
	Error   string
	Created string
}

type consentView struct {
	User         identity.User
	CSRF         string
	RequestID    string
	ClientID     string
	ConsentProof string
	ReadProjects bool
	ReadPages    bool
}

type registrationView struct {
	CSRF  string
	Error string
}

type projectsView struct {
	CSRF        string
	Projects    []projects.Project
	Invitations []projects.Invitation
}

type projectView struct {
	CSRF                 string
	Project              projects.Project
	Pages                []projects.PageSummary
	CanEdit              bool
	CanInvite            bool
	CanPublish           bool
	CanRevokePublication bool
	Invited              bool
}

func page(w http.ResponseWriter, status int, name string, data any) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.WriteHeader(status)
	if err := views.ExecuteTemplate(w, name, data); err != nil {
		slog.Error("render portal page", "template", name)
	}
}
