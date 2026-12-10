package portal

import (
	"errors"
	"fmt"
	"io"
	"log/slog"
	"mime"
	"net/http"
	"net/url"
	"strconv"
	"strings"

	"github.com/oartemiy/synapse/internal/projects"
)

type artifactLink struct {
	projects.Artifact
	DownloadURL string `json:"download_url"`
}

func linkToArtifact(artifact projects.Artifact) artifactLink {
	return artifactLink{
		Artifact:    artifact,
		DownloadURL: "/api/projects/" + artifact.ProjectID + "/artifacts/" + artifact.ID + "/download",
	}
}

func artifactLinks(items []projects.Artifact) []artifactLink {
	links := make([]artifactLink, 0, len(items))
	for _, item := range items {
		links = append(links, linkToArtifact(item))
	}
	return links
}

func (p *handler) listArtifacts(w http.ResponseWriter, r *http.Request) {
	session, ok := p.require(w, r)
	if !ok {
		return
	}
	query := r.URL.Query()
	result, err := p.projects.ListArtifacts(r.Context(), session.Principal(), r.PathValue("project"), r.PathValue("page"),
		query.Get("limit"), query.Get("cursor"))
	if err != nil {
		artifactError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, struct {
		Items      []artifactLink `json:"items"`
		NextCursor *string        `json:"next_cursor"`
	}{Items: artifactLinks(result.Items), NextCursor: result.NextCursor})
}

func (p *handler) listStorages(w http.ResponseWriter, r *http.Request) {
	session, ok := p.require(w, r)
	if !ok {
		return
	}
	result, err := p.projects.ListStorages(r.Context(), session.Principal(), r.PathValue("project"))
	if err != nil {
		artifactError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, result)
}

func (p *handler) attachArtifactAPI(w http.ResponseWriter, r *http.Request) {
	session, ok := p.require(w, r)
	if !ok || !p.checkCSRF(w, r, r.Header.Get("X-CSRF-Token")) {
		return
	}
	var one [1]byte
	if n, err := io.ReadFull(r.Body, one[:]); n != 0 || !errors.Is(err, io.EOF) {
		artifactError(w, r, projects.ErrInvalidArtifact)
		return
	}
	err := p.projects.AttachArtifact(r.Context(), session.Principal(), r.PathValue("project"), r.PathValue("page"), r.PathValue("artifact"))
	if err != nil {
		artifactError(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (p *handler) downloadArtifact(w http.ResponseWriter, r *http.Request) {
	session, ok := p.require(w, r)
	if !ok {
		return
	}
	artifact, content, err := p.projects.OpenArtifact(r.Context(), session.Principal(), r.PathValue("project"), r.PathValue("artifact"))
	if err != nil {
		artifactError(w, r, err)
		return
	}
	defer func() { _ = content.Close() }()
	disposition := mime.FormatMediaType("attachment", map[string]string{"filename": artifact.Filename})
	if strings.Contains(disposition, "; filename*=") {
		disposition = strings.Replace(disposition, "attachment;", `attachment; filename="download";`, 1)
	}
	w.Header().Set("Content-Type", "application/octet-stream")
	w.Header().Set("Content-Length", strconv.FormatInt(artifact.SizeBytes, 10))
	w.Header().Set("Content-Disposition", disposition)
	w.WriteHeader(http.StatusOK)
	if r.Method == http.MethodHead {
		return
	}
	if _, err := io.CopyN(w, content, artifact.SizeBytes); err != nil {
		slog.WarnContext(r.Context(), "artifact download interrupted", "artifact_id", artifact.ID)
		panic(http.ErrAbortHandler)
	}
}

func artifactError(w http.ResponseWriter, r *http.Request, err error) {
	var tooLarge *http.MaxBytesError
	switch {
	case errors.Is(err, projects.ErrArtifactSize), errors.As(err, &tooLarge):
		http.Error(w, "Upload too large", http.StatusRequestEntityTooLarge)
	case errors.Is(err, projects.ErrInvalidArtifact):
		http.Error(w, projects.ErrInvalidArtifact.Error(), http.StatusBadRequest)
	case errors.Is(err, projects.ErrStorageSelection), errors.Is(err, projects.ErrUploadConflict):
		http.Error(w, err.Error(), http.StatusConflict)
	case errors.Is(err, projects.ErrStorageOffline):
		slog.WarnContext(r.Context(), "artifact storage unavailable", "project_id", r.PathValue("project"), "artifact_id", r.PathValue("artifact"))
		http.Error(w, projects.ErrStorageOffline.Error(), http.StatusServiceUnavailable)
	default:
		projectError(w, err)
	}
}

func artifactPageURL(path, param string, cursor *string) string {
	if cursor == nil {
		return ""
	}
	return fmt.Sprintf("%s?%s=%s", path, param, url.QueryEscape(*cursor))
}
