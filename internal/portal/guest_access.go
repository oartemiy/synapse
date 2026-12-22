package portal

import (
	"html/template"
	"net/http"

	"github.com/oartemiy/synapse/internal/projects"
)

func ProtectGuestResponse(w http.ResponseWriter) {
	w.Header().Set("Referrer-Policy", "no-referrer")
	w.Header().Set("X-Robots-Tag", "noindex, nofollow, noarchive")
}

func (p *handler) guestPage(w http.ResponseWriter, r *http.Request) {
	secret := r.PathValue("secret")
	snapshot, err := p.projects.GuestPage(r.Context(), secret)
	if err != nil {
		projectError(w, err)
		return
	}
	rendered, err := renderMarkdown(guestMarkdown, snapshot.Content)
	if err != nil {
		projectError(w, err)
		return
	}
	page(w, http.StatusOK, "guestPage", struct {
		Title        string
		Rendered     template.HTML
		Files        []projects.PublishedFile
		DownloadBase string
	}{snapshot.Title, rendered, snapshot.Files, "/g/" + secret + "/files/"})
}

func (p *handler) downloadGuestFile(w http.ResponseWriter, r *http.Request) {
	file, body, err := p.projects.OpenGuestFile(r.Context(), r.PathValue("secret"), r.PathValue("version"))
	if err != nil {
		artifactError(w, r, err)
		return
	}
	writeArtifactDownload(w, r, file.Filename, file.SizeBytes, file.VersionID, body)
}
