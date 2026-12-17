package portal_test

import (
	"bytes"
	"context"
	"crypto/sha256"
	"errors"
	"io"
	"mime"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/oartemiy/synapse/internal/acl"
	"github.com/oartemiy/synapse/internal/app"
	"github.com/oartemiy/synapse/internal/config"
	"github.com/oartemiy/synapse/internal/identity"
	identitypostgres "github.com/oartemiy/synapse/internal/identity/postgres"
	"github.com/oartemiy/synapse/internal/projects"
	projectpostgres "github.com/oartemiy/synapse/internal/projects/postgres"
	"github.com/oartemiy/synapse/internal/provider"
	"github.com/oartemiy/synapse/internal/storage"
)

type artifactFixture struct {
	pool    *pgxpool.Pool
	repo    projects.Repository
	service *projects.Service
	ids     *identity.Service
	handler http.Handler
	root    string
	local   *storage.Local
	other   *storage.Local
}

func newArtifactFixture(t *testing.T) artifactFixture {
	t.Helper()
	return artifactFixtureForPool(t, testPool(t), t.TempDir())
}

func artifactFixtureForPool(t *testing.T, pool *pgxpool.Pool, root string) artifactFixture {
	t.Helper()
	f := artifactFixture{pool: pool, root: root}
	f.local = storage.NewLocal(f.root)
	f.other = storage.NewLocal(t.TempDir())
	f.repo = projectpostgres.NewRepository(f.pool)
	f.service = f.withStore(f.repo, f.local)
	cfg := config.Config{Issuer: issuer, SessionTTL: time.Hour, Clients: []config.Client{{ID: "public", RedirectURIs: []string{callback}}}}
	f.ids = identitypostgres.NewService(f.pool, cfg.SessionTTL)
	protocol, err := provider.New(t.Context(), f.pool, cfg)
	if err != nil {
		t.Fatal(err)
	}
	f.handler = app.NewHandler(cfg, f.ids, f.service, protocol)
	return f
}

func (f artifactFixture) withStore(repo projects.Repository, store projects.BlobStore) *projects.Service {
	return projects.NewWithStorage(repo, map[string]projects.BlobStore{"local": store, "second": f.other})
}

func (f artifactFixture) account(t *testing.T, name string) (identity.User, *browser) {
	t.Helper()
	user, err := f.ids.Register(t.Context(), name, password)
	if err != nil {
		t.Fatal(err)
	}
	b := newBrowser(f.handler)
	b.login(t, name)
	return user, b
}

func (f artifactFixture) project(t *testing.T, owner identity.User, name string, members map[identity.User]acl.ProjectRole) (projects.Project, projects.Page) {
	t.Helper()
	ctx := t.Context()
	created, err := f.service.Create(ctx, owner.Principal(), name)
	if err != nil {
		t.Fatal(err)
	}
	for member, role := range members {
		invite, err := f.service.Invite(ctx, owner.Principal(), created.ID, member.Username, role)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := f.service.AcceptInvitation(ctx, member.Principal(), invite.ID); err != nil {
			t.Fatal(err)
		}
	}
	page, err := f.service.CreatePage(ctx, owner.Principal(), created.ID, projects.PageDraft{Title: "Notebook"})
	if err != nil {
		t.Fatal(err)
	}
	return created, page
}

func (f artifactFixture) connect(t *testing.T, project, backend, class string, defaultStorage bool) projects.StorageConnection {
	t.Helper()
	connection, err := projectpostgres.AttachStorage(t.Context(), f.pool, project, projects.StorageConnection{
		BackendKey: backend, Label: backend, Class: class, IsDefault: defaultStorage,
	})
	if err != nil {
		t.Fatal(err)
	}
	return connection
}

func uploadRequest(t *testing.T, b *browser, path, key, filename, data, storageID string, trailing bool) *httptest.ResponseRecorder {
	t.Helper()
	var body bytes.Buffer
	writer := multipart.NewWriter(&body)
	if storageID != "" {
		if err := writer.WriteField("storage_id", storageID); err != nil {
			t.Fatal(err)
		}
	}
	part, err := writer.CreateFormFile("file", filename)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := io.WriteString(part, data); err != nil {
		t.Fatal(err)
	}
	if trailing {
		if err := writer.WriteField("unexpected", "trailing field"); err != nil {
			t.Fatal(err)
		}
	}
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}
	headers := pageWriteHeaders(b, "")
	headers["Idempotency-Key"] = key
	return b.request(http.MethodPost, path, writer.FormDataContentType(), body.String(), headers)
}

type artifactResponse struct {
	projects.Artifact
	DownloadURL string `json:"download_url"`
}

func TestArtifactHTTP(t *testing.T) {
	f := newArtifactFixture(t)
	owner, ownerBrowser := f.account(t, "blob_owner")
	editor, editorBrowser := f.account(t, "blob_editor")
	viewer, viewerBrowser := f.account(t, "blob_viewer")
	_, outsiderBrowser := f.account(t, "blob_outsider")
	anon := newBrowser(f.handler)
	project, page := f.project(t, owner, "Files", map[identity.User]acl.ProjectRole{editor: acl.Editor, viewer: acl.Viewer})
	other, otherPage := f.project(t, owner, "Other", nil)
	api := "/api/projects/" + project.ID
	collection := api + "/artifacts"
	attachments := api + "/pages/" + page.ID + "/attachments"
	const filename = "данные.csv"
	const payload = "x,y\n1,2\n"
	key := identity.RandomToken()[:32]

	get := func(b *browser, path string, want int) *httptest.ResponseRecorder {
		t.Helper()
		result := b.request(http.MethodGet, path, "", "", nil)
		status(t, result, want)
		return result
	}
	attach := func(b *browser, path string, want int) {
		t.Helper()
		status(t, b.request(http.MethodPut, path, "", "", pageWriteHeaders(b, "")), want)
	}

	get(anon, collection, 401)
	get(anon, attachments, 401)
	get(outsiderBrowser, collection, 404)
	get(viewerBrowser, api+"/storages", 403)
	if response := get(ownerBrowser, api+"/storages", 200); strings.TrimSpace(response.Body.String()) != "[]" {
		t.Fatalf("empty connections: %s", response.Body)
	}
	if result := decode[projects.ArtifactList](t, get(viewerBrowser, collection, 200)); result.Items == nil || len(result.Items) != 0 {
		t.Fatalf("empty list: %+v", result)
	}
	status(t, uploadRequest(t, editorBrowser, collection, key, filename, payload, "", false), 409)
	hot := f.connect(t, project.ID, "local", "hot", true)
	if again := f.connect(t, project.ID, "local", "hot", true); again.ID != hot.ID {
		t.Fatal("repeat provisioning changed connection")
	}
	cold := f.connect(t, project.ID, "second", "cold", false)
	foreign := f.connect(t, other.ID, "local", "hot", true)
	status(t, uploadRequest(t, editorBrowser, collection, key, filename, payload, foreign.ID, false), 404)
	status(t, uploadRequest(t, viewerBrowser, collection, key, filename, payload, "", false), 403)
	status(t, uploadRequest(t, outsiderBrowser, collection, key, filename, payload, "", false), 404)
	status(t, editorBrowser.request("POST", collection, "multipart/form-data; boundary=abc", "", nil), 403)
	status(t, uploadRequest(t, editorBrowser, collection, key, "../hidden", payload, "", false), 400)
	status(t, uploadRequest(t, editorBrowser, collection, key, filename, payload, "", true), 400)

	response := uploadRequest(t, editorBrowser, collection, key, filename, payload, "", false)
	status(t, response, 201)
	artifact := decode[artifactResponse](t, response)
	if artifact.Filename != filename || artifact.SizeBytes != int64(len(payload)) || artifact.StorageID != hot.ID ||
		response.Header().Get("Location") != artifact.DownloadURL {
		t.Fatalf("unexpected artifact %+v", artifact)
	}
	response = uploadRequest(t, editorBrowser, collection, key, filename, payload, "", false)
	status(t, response, 200)
	if reused := decode[artifactResponse](t, response); reused.ID != artifact.ID {
		t.Fatal("replay created a different artifact")
	}
	status(t, uploadRequest(t, editorBrowser, collection, key, filename, "different", "", false), 409)
	response = uploadRequest(t, ownerBrowser, collection, identity.RandomToken()[:32], "empty.txt", "", cold.ID, false)
	status(t, response, 201)
	if empty := decode[artifactResponse](t, response); empty.StorageID != cold.ID || empty.SizeBytes != 0 {
		t.Fatalf("explicit storage or empty file: %+v", empty)
	}
	first := decode[projects.ArtifactList](t, get(viewerBrowser, collection+"?limit=1", 200))
	if len(first.Items) != 1 || first.NextCursor == nil {
		t.Fatalf("first page: %+v", first)
	}
	if next := decode[projects.ArtifactList](t, get(viewerBrowser, collection+"?limit=1&cursor="+*first.NextCursor, 200)); len(next.Items) != 1 || next.Items[0].ID != artifact.ID || next.NextCursor != nil {
		t.Fatalf("second page: %+v", next)
	}
	get(viewerBrowser, collection+"?cursor=broken", 400)
	attach(viewerBrowser, attachments+"/"+artifact.ID, 403)
	attach(editorBrowser, attachments+"/"+artifact.ID, 204)
	attach(editorBrowser, attachments+"/"+artifact.ID, 204)
	attach(ownerBrowser, "/api/projects/"+other.ID+"/pages/"+otherPage.ID+"/attachments/"+artifact.ID, 404)
	attach(ownerBrowser, api+"/pages/"+otherPage.ID+"/attachments/"+artifact.ID, 404)
	if result := decode[projects.ArtifactList](t, get(viewerBrowser, attachments, 200)); len(result.Items) != 1 || result.Items[0].ID != artifact.ID {
		t.Fatalf("attachments: %+v", result)
	}
	get(anon, artifact.DownloadURL, 401)
	get(outsiderBrowser, artifact.DownloadURL, 404)
	get(ownerBrowser, "/api/projects/"+other.ID+"/artifacts/"+artifact.ID+"/download", 404)
	response = get(viewerBrowser, artifact.DownloadURL, 200)
	media, params, err := mime.ParseMediaType(response.Header().Get("Content-Disposition"))
	if err != nil || media != "attachment" || params["filename"] != filename ||
		response.Body.String() != payload || response.Header().Get("Cache-Control") != "no-store" ||
		response.Header().Get("X-Content-Type-Options") != "nosniff" || response.Header().Get("Content-Type") != "application/octet-stream" {
		t.Fatalf("download headers or body: %v %q", response.Header(), response.Body)
	}
	head := viewerBrowser.request(http.MethodHead, artifact.DownloadURL, "", "", nil)
	status(t, head, 200)
	if head.Body.Len() != 0 || head.Header().Get("Content-Length") != response.Header().Get("Content-Length") {
		t.Fatalf("HEAD body or length: %v, %s", head.Header(), head.Body)
	}

	// A stream already admitted keeps its open reader. New requests must fail.
	_, admitted, err := f.service.OpenArtifact(t.Context(), viewer.Principal(), project.ID, artifact.ID)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = admitted.Close() }()
	memberPath := "/api/projects/" + project.ID + "/members/" + viewer.ID
	status(t, ownerBrowser.request(http.MethodDelete, memberPath, "", "", pageWriteHeaders(ownerBrowser, "")), http.StatusNoContent)
	if content, err := io.ReadAll(admitted); err != nil || string(content) != payload {
		t.Fatalf("admitted download: %q, %v", content, err)
	}
	get(viewerBrowser, "/api/me", 200)
	get(viewerBrowser, attachments, 404)
	get(viewerBrowser, artifact.DownloadURL, 404)
	status(t, viewerBrowser.request(http.MethodHead, artifact.DownloadURL, "", "", nil), 404)

	// Deliberately remove bytes from the test's private temporary directory.
	row, err := f.repo.FindUpload(t.Context(), project.ID, editor.ID, key)
	if err != nil {
		t.Fatal(err)
	}
	if err := f.local.Delete(t.Context(), row.ObjectKey); err != nil {
		t.Fatal(err)
	}
	get(ownerBrowser, artifact.DownloadURL, 503)
	get(ownerBrowser, attachments, 200)

	foreignKey := func(query string, args ...any) {
		t.Helper()
		_, err := f.pool.Exec(t.Context(), query, args...)
		var pgErr *pgconn.PgError
		if !errors.As(err, &pgErr) || pgErr.Code != "23503" {
			t.Fatalf("expected foreign key violation, got %v", err)
		}
	}
	foreignKey("UPDATE artifact_versions SET storage_id = $1 WHERE id = $2", foreign.ID, artifact.VersionID)
	foreignKey("INSERT INTO page_artifacts(project_id, page_id, artifact_id) VALUES ($1, $2, $3)", other.ID, otherPage.ID, artifact.ID)
	foreignKey("INSERT INTO page_artifacts(project_id, page_id, artifact_id) VALUES ($1, $2, $3)", project.ID, otherPage.ID, artifact.ID)
}

type blockedStore struct {
	projects.BlobStore
	saved   chan struct{}
	release chan struct{}
}

func (s blockedStore) Put(ctx context.Context, key string, source io.Reader) error {
	if err := s.BlobStore.Put(ctx, key, source); err != nil {
		return err
	}
	s.saved <- struct{}{}
	// This store models a slow write after the final object has reached the disk.
	select {
	case <-s.release:
		return nil
	case <-ctx.Done():
		_ = s.Delete(context.WithoutCancel(ctx), key)
		return ctx.Err()
	}
}

type uncertainArtifactCommit struct {
	projects.Repository
}

func (r uncertainArtifactCommit) WithLockedProject(ctx context.Context, projectID string, run func(projects.LockedProject, projects.ProjectTransaction) error) error {
	if err := r.Repository.WithLockedProject(ctx, projectID, run); err != nil {
		return err
	}
	return errors.New("connection lost after commit")
}

type zeroReader struct{}

func (zeroReader) Read(p []byte) (int, error) {
	clear(p)
	return len(p), nil
}

func TestArtifactStreamingLimits(t *testing.T) {
	f := newArtifactFixture(t)
	owner, b := f.account(t, "stream_owner")
	project, _ := f.project(t, owner, "Large files", nil)
	f.connect(t, project.ID, "local", "hot", true)
	var wire bytes.Buffer
	multiparts := multipart.NewWriter(&wire)
	if _, err := multiparts.CreateFormFile("file", "data.bin"); err != nil {
		t.Fatal(err)
	}
	header := bytes.Clone(wire.Bytes())
	wire.Reset()
	if err := multiparts.Close(); err != nil {
		t.Fatal(err)
	}
	for _, test := range []struct {
		name string
		size int64
		want int
	}{
		{"at the limit", projects.MaxArtifactBytes, 201},
		{"file byte over the limit", projects.MaxArtifactBytes + 1, 413},
	} {
		t.Run(test.name, func(t *testing.T) {
			input := io.MultiReader(bytes.NewReader(header), io.LimitReader(zeroReader{}, test.size), bytes.NewReader(wire.Bytes()))
			r := httptest.NewRequestWithContext(t.Context(), "POST", issuer+"/api/projects/"+project.ID+"/artifacts", input)
			r.ContentLength = -1
			r.Header.Set("Content-Type", multiparts.FormDataContentType())
			r.Header.Set("X-CSRF-Token", b.cookies["__Host-synapse_browser"].Value)
			r.Header.Set("Idempotency-Key", identity.RandomToken()[:32])
			for _, cookie := range b.cookies {
				r.AddCookie(cookie)
			}
			response := httptest.NewRecorder()
			f.handler.ServeHTTP(response, r)
			status(t, response, test.want)
			if test.want == 201 && decode[artifactResponse](t, response).SizeBytes != test.size {
				t.Fatal("incorrect size for streamed body")
			}
		})
	}
	entries, err := os.ReadDir(filepath.Join(f.root, project.ID))
	if err != nil || len(entries) != 1 {
		t.Fatalf("expected only the complete object: %v, %v", entries, err)
	}
}

func TestConcurrentArtifactRetry(t *testing.T) {
	f := newArtifactFixture(t)
	owner, _ := f.account(t, "retry_owner")
	project, _ := f.project(t, owner, "Parallel retry", nil)
	f.connect(t, project.ID, "local", "hot", true)
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	store := blockedStore{BlobStore: f.local, saved: make(chan struct{}, 2), release: make(chan struct{})}
	t.Cleanup(func() { close(store.release) })
	service := f.withStore(f.repo, store)
	key := identity.RandomToken()[:32]
	type result struct {
		artifact projects.Artifact
		replay   bool
		err      error
	}
	results := make(chan result, 2)
	for range 2 {
		go func() {
			a, replay, err := service.UploadArtifact(ctx, owner.Principal(), project.ID, projects.ArtifactUpload{
				Filename: "retry.txt", Key: key, Content: strings.NewReader("same payload"),
			})
			results <- result{a, replay, err}
		}()
	}
	for range 2 {
		select {
		case <-store.saved:
		case r := <-results:
			t.Fatalf("request ended before both reached storage: %+v", r)
		case <-ctx.Done():
			t.Fatal(ctx.Err())
		}
	}
	store.release <- struct{}{}
	store.release <- struct{}{}
	first, second := <-results, <-results
	if first.err != nil || second.err != nil || first.replay == second.replay || first.artifact.ID != second.artifact.ID {
		t.Fatalf("expected one creation and one replay: %+v, %+v", first, second)
	}
	entries, err := os.ReadDir(filepath.Join(f.root, project.ID))
	if err != nil || len(entries) != 1 {
		t.Fatalf("expected only the winning object: %v, %v", entries, err)
	}
	assertSingleUploadEvent(t, f, project.ID)
}

func TestArtifactPublication(t *testing.T) {
	f := newArtifactFixture(t)
	owner, _ := f.account(t, "race_owner")
	editor, _ := f.account(t, "race_editor")

	for _, test := range []struct {
		name   string
		change func(context.Context, string) error
		want   error
	}{
		{"revoke before publication", func(ctx context.Context, id string) error {
			return f.service.RevokeMembership(ctx, owner.Principal(), id, editor.ID)
		}, projects.ErrNotFound},
		{"downgrade before publication", func(ctx context.Context, id string) error {
			return f.service.UpdateMemberRole(ctx, owner.Principal(), id, editor.ID, acl.Viewer)
		}, projects.ErrForbidden},
	} {
		t.Run(test.name, func(t *testing.T) {
			project, _ := f.project(t, owner, "Concurrent upload", map[identity.User]acl.ProjectRole{editor: acl.Editor})
			f.connect(t, project.ID, "local", "hot", true)
			store := blockedStore{BlobStore: f.local, saved: make(chan struct{}, 1), release: make(chan struct{})}
			t.Cleanup(func() { close(store.release) })
			ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
			defer cancel()
			finished := make(chan error, 1)
			uploadKey := identity.RandomToken()[:32]
			go func() {
				_, _, err := f.withStore(f.repo, store).UploadArtifact(ctx, editor.Principal(), project.ID, projects.ArtifactUpload{
					Filename: "notes.txt", Key: uploadKey, Content: strings.NewReader("notes"),
				})
				finished <- err
			}()
			select {
			case <-store.saved:
			case err := <-finished:
				t.Fatalf("upload finished before change: %v", err)
			case <-ctx.Done():
				t.Fatal(ctx.Err())
			}
			if err := test.change(ctx, project.ID); err != nil {
				t.Fatal(err)
			}
			store.release <- struct{}{}
			if err := <-finished; !errors.Is(err, test.want) {
				t.Fatalf("unexpected publication result: %v", err)
			}
			entries, err := os.ReadDir(filepath.Join(f.root, project.ID))
			if err != nil || len(entries) != 0 {
				t.Fatalf("candidate should be removed: %v, %v", entries, err)
			}
		})
	}

	project, _ := f.project(t, owner, "Retry after commit", nil)
	f.connect(t, project.ID, "local", "hot", true)
	key := identity.RandomToken()[:32]
	upload := func(service *projects.Service) (projects.Artifact, bool, error) {
		return service.UploadArtifact(t.Context(), owner.Principal(), project.ID, projects.ArtifactUpload{
			Filename: "notes.txt", Key: key, Content: strings.NewReader("notes"),
		})
	}
	if _, _, err := upload(f.withStore(uncertainArtifactCommit{f.repo}, f.local)); err == nil {
		t.Fatal("ambiguous commit should surface a failure")
	}
	artifact, replay, err := upload(f.service)
	if err != nil || !replay {
		t.Fatalf("replay after uncertain commit: %v, %v", replay, err)
	}
	_, content, err := f.service.OpenArtifact(t.Context(), owner.Principal(), project.ID, artifact.ID)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = content.Close() }()
	expected := sha256.Sum256([]byte("notes"))
	digest := sha256.New()
	if _, err := io.Copy(digest, content); err != nil || !bytes.Equal(expected[:], digest.Sum(nil)) {
		t.Fatalf("committed upload lost its content: %v", err)
	}
	assertSingleUploadEvent(t, f, project.ID)
}

func assertSingleUploadEvent(t *testing.T, f artifactFixture, projectID string) {
	t.Helper()
	var count int
	if err := f.pool.QueryRow(t.Context(), "SELECT count(*) FROM project_events WHERE project_id=$1 AND artifact_id IS NOT NULL", projectID).Scan(&count); err != nil || count != 1 {
		t.Fatalf("expected one upload event, got %d: %v", count, err)
	}
}
