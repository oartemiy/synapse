package portal_test

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5/pgconn"

	"github.com/oartemiy/synapse/internal/acl"
	"github.com/oartemiy/synapse/internal/identity"
	"github.com/oartemiy/synapse/internal/projects"
)

func TestProjectPublication(t *testing.T) {
	f := newArtifactFixture(t)
	ctx := t.Context()
	owner, ownerBrowser := f.account(t, "publication_owner")
	editor, editorBrowser := f.account(t, "publication_editor")
	viewer, viewerBrowser := f.account(t, "publication_viewer")
	_, outsider := f.account(t, "publication_outsider")
	anonymous := newBrowser(f.handler)
	project, source := f.project(t, owner, "Published research", map[identity.User]acl.ProjectRole{editor: acl.Editor, viewer: acl.Viewer})
	privateProject, foreignPage := f.project(t, owner, "Private project title", nil)
	f.connect(t, project.ID, "local", "hot", true)
	f.connect(t, privateProject.ID, "local", "hot", true)
	secondStorage := f.connect(t, project.ID, "second", "hot", false)
	api := "/api/projects/" + project.ID
	path := api + "/publications"
	form := "/projects/" + project.ID + "/publications/new"

	get := func(b *browser, path string, want int) *httptest.ResponseRecorder {
		t.Helper()
		r := b.request(http.MethodGet, path, "", "", nil)
		status(t, r, want)
		return r
	}
	publish := func(b *browser, want int, pages ...projects.PublicationSelection) *httptest.ResponseRecorder {
		t.Helper()
		body, err := json.Marshal(map[string]any{"pages": pages})
		if err != nil {
			t.Fatal(err)
		}
		var headers map[string]string
		if b != anonymous {
			headers = pageWriteHeaders(b, "")
		}
		r := b.request(http.MethodPost, path, "application/json", string(body), headers)
		status(t, r, want)
		return r
	}
	upload := func(path, name, bytes string) versionResponse {
		t.Helper()
		r := uploadRequest(t, ownerBrowser, path, identity.RandomToken()[:32], name, bytes, "", false)
		status(t, r, http.StatusCreated)
		return decode[versionResponse](t, r)
	}

	publish(anonymous, http.StatusUnauthorized)
	publish(outsider, http.StatusNotFound)
	publish(editorBrowser, http.StatusForbidden)
	publish(viewerBrowser, http.StatusForbidden)
	publish(ownerBrowser, http.StatusBadRequest)
	status(t, ownerBrowser.request(http.MethodPost, path, "application/json", "{}", nil), http.StatusForbidden)
	get(anonymous, form, http.StatusUnauthorized)
	get(outsider, form, http.StatusNotFound)
	get(editorBrowser, form, http.StatusForbidden)

	hidden, err := f.service.CreatePage(ctx, owner.Principal(), project.ID, projects.PageDraft{Title: "Unselected notes", Content: "Internal notes"})
	if err != nil {
		t.Fatal(err)
	}
	first := upload(api+"/artifacts", "data.csv", "v1 bytes")
	versionPath := api + "/artifacts/" + first.ID + "/versions"
	second := upload(versionPath, "results.csv", "v2 bytes")
	unattached := upload(api+"/artifacts", "unattached.txt", "unattached bytes")
	foreign := upload("/api/projects/"+privateProject.ID+"/artifacts", "foreign.csv", "foreign bytes")
	if err := f.service.AttachArtifact(ctx, owner.Principal(), project.ID, source.ID, first.ID); err != nil {
		t.Fatal(err)
	}

	selection := projects.PublicationSelection{PageID: source.ID, Revision: source.Revision, VersionIDs: []string{second.VersionID}}
	if body := get(ownerBrowser, form, http.StatusOK).Body.String(); !strings.Contains(body, second.VersionID) || strings.Contains(body, unattached.VersionID) || strings.Contains(body, foreign.VersionID) {
		t.Fatalf("publication picker returned the wrong versions: %s", body)
	}
	edit := func(expected int64, title, content string) {
		t.Helper()
		err := f.service.UpdatePage(ctx, owner.Principal(), project.ID, source.ID, projects.PageDraft{Title: title, Content: content},
			&projects.PageVersion{PageID: source.ID, Revision: expected})
		if err != nil {
			t.Fatal(err)
		}
	}
	edit(selection.Revision, "Published title", "<script>published text</script>")
	publish(ownerBrowser, http.StatusConflict, selection)
	selection.Revision++
	publish(ownerBrowser, http.StatusBadRequest, selection, selection)
	publish(ownerBrowser, http.StatusNotFound, selection, projects.PublicationSelection{PageID: foreignPage.ID, Revision: foreignPage.Revision})
	for _, invalid := range []string{unattached.VersionID, foreign.VersionID} {
		publish(ownerBrowser, http.StatusNotFound, selection, projects.PublicationSelection{
			PageID: hidden.ID, Revision: hidden.Revision, VersionIDs: []string{invalid},
		})
	}
	if body := get(anonymous, "/publications", http.StatusOK).Body.String(); !strings.Contains(body, "No published snapshots.") {
		t.Fatalf("failed publication left visible data: %s", body)
	}

	r := publish(ownerBrowser, http.StatusCreated, selection)
	publication := decode[projects.Publication](t, r)
	publicPath := "/publications/" + publication.ID
	if r.Header().Get("Location") != publicPath || publication.Title != project.Name || publication.PublishedAt.IsZero() {
		t.Fatalf("invalid publication response: %+v", publication)
	}
	snapshot, err := f.service.GetPublication(ctx, publication.ID)
	if err != nil || len(snapshot.Pages) != 1 || len(snapshot.Pages[0].Files) != 1 {
		t.Fatalf("expected one selected page and version: %+v, %v", snapshot, err)
	}
	publishedPage := snapshot.Pages[0]
	filePrefix := publicPath + "/pages/" + publishedPage.ID + "/files/"
	fileURL := filePrefix + second.VersionID + "/download"
	download := func(b *browser) {
		t.Helper()
		res := get(b, fileURL, http.StatusOK)
		if res.Body.String() != "v2 bytes" || res.Header().Get("Content-Disposition") != "attachment; filename=results.csv" ||
			res.Header().Get("Content-Type") != "application/octet-stream" {
			t.Fatalf("incorrect pinned response: %q, %v", res.Body.String(), res.Header())
		}
	}
	download(anonymous)

	if err := f.service.SetArtifactPermission(ctx, owner.Principal(), project.ID, first.ID, viewer.ID, acl.Deny); err != nil {
		t.Fatal(err)
	}
	get(viewerBrowser, second.VersionDownloadURL, http.StatusNotFound)
	download(viewerBrowser)
	privateLabel := "Private file label"
	if _, err := f.service.UpdateArtifact(ctx, owner.Principal(), project.ID, first.ID, projects.ArtifactPatch{DisplayName: &privateLabel}); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(get(anonymous, publicPath, http.StatusOK).Body.String(), privateLabel) {
		t.Fatal("snapshot exposed updated metadata")
	}

	// Reject a cross-project version even if a caller bypasses the service.
	_, err = f.pool.Exec(ctx, `INSERT INTO publication_files (project_id, publication_id, page_id, version_id)
		VALUES ($1, $2, $3, $4)`, project.ID, publication.ID, publishedPage.ID, foreign.VersionID)
	var pgErr *pgconn.PgError
	if !errors.As(err, &pgErr) || pgErr.Code != "23503" {
		t.Fatalf("invalid cross-project foreign key: %v", err)
	}
	_, err = f.pool.Exec(ctx, `DELETE FROM artifact_versions WHERE id = $1`, second.VersionID)
	if !errors.As(err, &pgErr) || pgErr.Code != "23001" || pgErr.ConstraintName != "publication_files_project_id_version_id_fkey" {
		t.Fatalf("published version should be protected from deletion: %v", err)
	}
	beforeMove, err := f.repo.ArtifactRelationship(ctx, project.ID, first.ID, second.VersionID, owner.ID)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.service.MoveArtifact(ctx, owner.Principal(), project.ID, first.ID, secondStorage.ID); err != nil {
		t.Fatal(err)
	}
	if err := f.local.Delete(ctx, beforeMove.ObjectKey); err != nil {
		t.Fatal(err)
	}
	download(anonymous)
	third := upload(versionPath, "latest.csv", "v3 bytes")
	edit(selection.Revision, "New private title", "New private text")
	if err := f.service.RevokeMembership(ctx, owner.Principal(), project.ID, viewer.ID); err != nil {
		t.Fatal(err)
	}
	download(anonymous)
	download(viewerBrowser)
	get(viewerBrowser, second.VersionDownloadURL, http.StatusNotFound)
	get(anonymous, second.VersionDownloadURL, http.StatusUnauthorized)
	for _, id := range []string{first.VersionID, third.VersionID, foreign.VersionID} {
		get(anonymous, filePrefix+id+"/download", http.StatusNotFound)
	}
	get(anonymous, publicPath+"/pages/"+source.ID+"/files/"+second.VersionID+"/download", http.StatusNotFound)
	get(anonymous, "/publications/"+project.ID, http.StatusNotFound)

	body := get(anonymous, publicPath, http.StatusOK).Body.String()
	for _, visible := range []string{"Published title", "&lt;script&gt;published text&lt;/script&gt;", fileURL, "results.csv · v2"} {
		if !strings.Contains(body, visible) {
			t.Errorf("snapshot is missing %q", visible)
		}
	}
	for _, private := range []string{"<script>", "Unselected notes", "Internal notes", "New private title", "New private text", "latest.csv", first.VersionID, third.VersionID} {
		if strings.Contains(body, private) {
			t.Errorf("snapshot exposed %q", private)
		}
	}
	body = get(anonymous, "/publications", http.StatusOK).Body.String()
	if !strings.Contains(body, publicPath) || strings.Contains(body, privateProject.Name) || strings.Contains(body, project.ID) {
		t.Fatalf("catalog exposed the wrong project data: %s", body)
	}

	if err := f.service.AttachArtifact(ctx, owner.Principal(), project.ID, hidden.ID, first.ID); err != nil {
		t.Fatal(err)
	}
	response := publish(ownerBrowser, http.StatusCreated,
		projects.PublicationSelection{PageID: source.ID, Revision: selection.Revision + 1, VersionIDs: []string{first.VersionID, second.VersionID}},
		projects.PublicationSelection{PageID: hidden.ID, Revision: hidden.Revision, VersionIDs: []string{first.VersionID}},
	)
	created := decode[projects.Publication](t, response)
	multiplePagesPath := "/publications/" + created.ID
	multiplePages, err := f.service.GetPublication(ctx, created.ID)
	if err != nil || len(multiplePages.Pages) != 2 || len(multiplePages.Pages[0].Files) != 2 || len(multiplePages.Pages[1].Files) != 1 {
		t.Fatalf("expected two pages with different sets of files: %+v, %v", multiplePages, err)
	}
	secondPageFiles := multiplePagesPath + "/pages/" + multiplePages.Pages[1].ID + "/files/"
	get(anonymous, secondPageFiles+first.VersionID+"/download", http.StatusOK)
	get(anonymous, secondPageFiles+second.VersionID+"/download", http.StatusNotFound)
}
