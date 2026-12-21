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

//go:embed page-links.js
var pageLinkScript []byte

var views = template.Must(template.New("portal").Funcs(template.FuncMap{
	"pagePath":     projectPagePath,
	"commentLines": commentLines,
}).Parse(pages))

func servePageLinkScript(w http.ResponseWriter, _ *http.Request) {
	w.Header().Set("Content-Type", "text/javascript; charset=utf-8")
	_, _ = w.Write(pageLinkScript)
}

type loginView struct {
	CSRF      string
	RequestID string
	Error     string
}

type profileView struct {
	User   identity.User
	CSRF   string
	HubURL string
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
