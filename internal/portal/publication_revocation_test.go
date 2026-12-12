package portal_test

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/oartemiy/synapse/internal/acl"
	"github.com/oartemiy/synapse/internal/identity"
	"github.com/oartemiy/synapse/internal/projects"
)

func TestRevokeProjectPublication(t *testing.T) {
	f := newArtifactFixture(t)
	ctx := t.Context()
	owner, ownerBrowser := f.account(t, "revoke_publication_owner", acl.Member)
	editor, editorBrowser := f.account(t, "revoke_publication_editor", acl.Member)
	viewer, viewerBrowser := f.account(t, "revoke_publication_viewer", acl.Member)
	_, admin := f.account(t, "revoke_publication_admin", acl.Admin)
	anonymous := newBrowser(f.handler)
	project, source := f.project(t, owner, "Research to publish", map[identity.User]acl.ProjectRole{editor: acl.Editor, viewer: acl.Viewer})
	other, _ := f.project(t, owner, "Another research project", nil)
	f.connect(t, project.ID, "local", "hot", true)
	projectPath := "/projects/" + project.ID
	upload := uploadRequest(t, ownerBrowser, "/api"+projectPath+"/artifacts", identity.RandomToken()[:32], "data.csv", "public bytes", "", false)
	status(t, upload, http.StatusCreated)
	file := decode[versionResponse](t, upload)
	if err := f.service.AttachArtifact(ctx, owner.Principal(), project.ID, source.ID, file.ID); err != nil {
		t.Fatal(err)
	}
	selection := []projects.PublicationSelection{{PageID: source.ID, Revision: source.Revision, VersionIDs: []string{file.VersionID}}}
	publish := func() projects.Publication {
		t.Helper()
		publication, err := f.service.PublishProject(ctx, owner.Principal(), project.ID, selection)
		if err != nil {
			t.Fatal(err)
		}
		return publication
	}
	publication := publish()
	snapshot, err := f.service.GetPublication(ctx, publication.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(snapshot.Pages) != 1 {
		t.Fatalf("expected one published page: %+v", snapshot)
	}
	publicPath := "/publications/" + publication.ID
	filePath := publicPath + "/pages/" + snapshot.Pages[0].ID + "/files/" + file.VersionID + "/download"
	list := projectPath + "/publications"
	revokePath := "/api" + list + "/" + publication.ID

	get := func(b *browser, path string, want int) *httptest.ResponseRecorder {
		t.Helper()
		res := b.request(http.MethodGet, path, "", "", nil)
		status(t, res, want)
		return res
	}
	revoke := func(b *browser, path string, want int) {
		t.Helper()
		var headers map[string]string
		if b != anonymous {
			headers = pageWriteHeaders(b, "")
		}
		status(t, b.request(http.MethodDelete, path, "", "", headers), want)
	}

	get(anonymous, list, http.StatusUnauthorized)
	get(editorBrowser, list, http.StatusForbidden)
	get(admin, list, http.StatusNotFound)
	get(anonymous, publicPath, http.StatusOK)
	if body := get(ownerBrowser, list, http.StatusOK).Body.String(); !strings.Contains(body, publicPath) {
		t.Fatalf("active snapshot is missing from owner history: %s", body)
	}
	revoke(anonymous, revokePath, http.StatusUnauthorized)
	revoke(editorBrowser, revokePath, http.StatusForbidden)
	revoke(viewerBrowser, revokePath, http.StatusForbidden)
	revoke(admin, revokePath, http.StatusNotFound)
	revoke(ownerBrowser, "/api/projects/"+other.ID+"/publications/"+publication.ID, http.StatusNotFound)
	status(t, ownerBrowser.request(http.MethodDelete, revokePath, "", "", nil), http.StatusForbidden)
	get(anonymous, filePath, http.StatusOK)

	_, admitted, err := f.service.OpenPublishedFile(ctx, publication.ID, snapshot.Pages[0].ID, file.VersionID)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = admitted.Close() }()
	revoke(ownerBrowser, revokePath, http.StatusNoContent)
	readHistory := func() projects.ManagedPublication {
		t.Helper()
		history, err := f.service.ProjectPublicationHistory(ctx, owner.Principal(), project.ID, "")
		if err != nil || len(history.Items) != 1 {
			t.Fatalf("expected one publication in owner history: %+v, %v", history, err)
		}
		return history.Items[0]
	}
	revokedAt := readHistory().RevokedAt
	if revokedAt == nil {
		t.Fatal("revocation timestamp was not recorded")
	}
	revoke(ownerBrowser, revokePath, http.StatusNoContent)
	if again := readHistory().RevokedAt; again == nil || !again.Equal(*revokedAt) {
		t.Fatalf("retry changed the revocation time: %v", again)
	}
	if data, err := io.ReadAll(admitted); err != nil || string(data) != "public bytes" {
		t.Fatalf("an admitted download did not complete: %q, %v", data, err)
	}

	get(anonymous, publicPath, http.StatusNotFound)
	get(ownerBrowser, publicPath, http.StatusNotFound)
	get(anonymous, filePath, http.StatusNotFound)
	status(t, anonymous.request(http.MethodHead, filePath, "", "", nil), http.StatusNotFound)
	get(viewerBrowser, projectPath+"/pages/"+source.ID, http.StatusOK)
	get(viewerBrowser, file.VersionDownloadURL, http.StatusOK)
	if body := get(ownerBrowser, list, http.StatusOK).Body.String(); !strings.Contains(body, "· Revoked") || strings.Contains(body, publicPath) {
		t.Fatalf("owner history did not show the revoked state: %s", body)
	}

	replacement := publish()
	if replacement.ID == publication.ID {
		t.Fatal("republication reused the revoked address")
	}
	newPath := "/publications/" + replacement.ID
	get(anonymous, newPath, http.StatusOK)
	get(anonymous, filePath, http.StatusNotFound)
	catalog := get(anonymous, "/publications", http.StatusOK).Body.String()
	if !strings.Contains(catalog, newPath) || strings.Contains(catalog, publicPath) {
		t.Fatalf("catalog returned the wrong snapshots: %s", catalog)
	}
}
