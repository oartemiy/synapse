package portal

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"io"
	"mime"
	"mime/multipart"
	"net/http"

	"github.com/oartemiy/synapse/internal/projects"
)

const (
	maxUploadFieldBytes = 256
	uploadBodyLimit     = projects.MaxArtifactBytes + 64*1024
)

func newUploadKey() string {
	var token [16]byte
	rand.Read(token[:])
	return hex.EncodeToString(token[:])
}

func (p *handler) uploadArtifactAPI(w http.ResponseWriter, r *http.Request) {
	p.uploadArtifact(w, r, false)
}

func (p *handler) uploadArtifactForm(w http.ResponseWriter, r *http.Request) {
	p.uploadArtifact(w, r, true)
}

func (p *handler) uploadArtifact(w http.ResponseWriter, r *http.Request, form bool) {
	session, ok := p.require(w, r)
	if !ok {
		return
	}
	if !form && !p.checkCSRF(w, r, r.Header.Get("X-CSRF-Token")) {
		return
	}
	if !p.acquireArtifactWrite(w) {
		return
	}
	defer func() { <-p.artifactWrites }()
	if r.ContentLength > uploadBodyLimit {
		http.Error(w, "Upload too large", http.StatusRequestEntityTooLarge)
		return
	}
	media, _, _ := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if media != "multipart/form-data" {
		http.Error(w, "Expected multipart/form-data", http.StatusUnsupportedMediaType)
		return
	}
	body, err := r.MultipartReader()
	if err != nil {
		artifactError(w, r, projects.ErrInvalidArtifact)
		return
	}
	upload, ok := p.readArtifactUpload(w, r, body, form)
	if !ok {
		return
	}
	projectID, artifactID := r.PathValue("project"), r.PathValue("artifact")
	var artifact projects.Artifact
	var replay bool
	if artifactID == "" {
		artifact, replay, err = p.projects.UploadArtifact(r.Context(), session.Principal(), projectID, upload)
	} else {
		artifact, replay, err = p.projects.AppendArtifactVersion(r.Context(), session.Principal(), projectID, artifactID, upload)
	}
	if err != nil {
		artifactError(w, r, err)
		return
	}
	result := linkToArtifact(artifact)
	if form {
		location := "/projects/" + artifact.ProjectID + "/artifacts"
		if artifactID != "" {
			location = result.HistoryURL
		}
		http.Redirect(w, r, location, http.StatusSeeOther)
		return
	}
	location := result.DownloadURL
	if artifactID != "" {
		location = result.VersionDownloadURL
	}
	w.Header().Set("Location", location)
	status := http.StatusCreated
	if replay {
		status = http.StatusOK
	}
	writeJSON(w, status, result)
}

func (p *handler) readArtifactUpload(w http.ResponseWriter, r *http.Request, body *multipart.Reader, form bool) (projects.ArtifactUpload, bool) {
	var upload projects.ArtifactUpload
	seen := make(map[string]bool, 3)
	if !form {
		keys := r.Header.Values("Idempotency-Key")
		if len(keys) != 1 {
			artifactError(w, r, projects.ErrInvalidArtifact)
			return upload, false
		}
		upload.Key = keys[0]
	}
	for {
		part, err := body.NextRawPart()
		if err != nil {
			artifactError(w, r, uploadBodyError(err))
			return upload, false
		}
		disposition, params, err := mime.ParseMediaType(part.Header.Get("Content-Disposition"))
		field := params["name"]
		filename, hasFilename := params["filename"]
		if err != nil || disposition != "form-data" || part.Header.Get("Content-Transfer-Encoding") != "" ||
			(field == "file") != hasFilename || seen[field] {
			artifactError(w, r, projects.ErrInvalidArtifact)
			return upload, false
		}
		if field == "file" {
			if form && !seen["csrf"] {
				http.Error(w, "CSRF verification failed", http.StatusForbidden)
				return upload, false
			}
			upload.Filename = filename
			upload.Content = &uploadFile{file: part, multipart: body, body: r.Body}
			return upload, true
		}
		if field != "storage_id" && (!form || (field != "csrf" && field != "upload_key")) {
			artifactError(w, r, projects.ErrInvalidArtifact)
			return upload, false
		}
		value, err := io.ReadAll(io.LimitReader(part, maxUploadFieldBytes+1))
		if err != nil || len(value) > maxUploadFieldBytes {
			artifactError(w, r, uploadBodyError(err))
			return upload, false
		}
		seen[field] = true
		switch field {
		case "csrf":
			if !p.checkCSRF(w, r, string(value)) {
				return upload, false
			}
		case "upload_key":
			upload.Key = string(value)
		case "storage_id":
			upload.StorageID = string(value)
		}
	}
}

// Expose EOF only after validating the closing delimiter and the body limit.
// This keeps malformed multipart input from committing an otherwise complete file.
type uploadFile struct {
	file      io.Reader
	multipart *multipart.Reader
	body      io.Reader
	finished  bool
}

func (f *uploadFile) Read(data []byte) (int, error) {
	if f.finished {
		return 0, io.EOF
	}
	n, err := f.file.Read(data)
	if err == nil {
		return n, nil
	}
	if err != io.EOF {
		return n, uploadBodyError(err)
	}
	if _, err := f.multipart.NextRawPart(); err != io.EOF {
		return n, uploadBodyError(err)
	}
	if _, err := io.Copy(io.Discard, f.body); err != nil {
		return n, uploadBodyError(err)
	}
	f.finished = true
	return n, io.EOF
}

func uploadBodyError(err error) error {
	var tooLarge *http.MaxBytesError
	if errors.As(err, &tooLarge) {
		return err
	}
	return projects.ErrInvalidArtifact
}
