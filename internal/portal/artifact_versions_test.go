package portal_test

import (
	"net/http"
	"net/http/httptest"
	"slices"
	"testing"

	"github.com/oartemiy/synapse/internal/acl"
	"github.com/oartemiy/synapse/internal/identity"
	projectpostgres "github.com/oartemiy/synapse/internal/projects/postgres"
)

type versionResponse struct {
	artifactResponse
	VersionDownloadURL string `json:"version_download_url"`
}

func TestArtifactVersioning(t *testing.T) {
	f := newArtifactFixture(t)
	owner, ownerBrowser := f.account(t, "version_owner", acl.Member)
	editor, editorBrowser := f.account(t, "version_editor", acl.Member)
	viewer, viewerBrowser := f.account(t, "version_viewer", acl.Member)
	project, page := f.project(t, owner, "Version history", map[identity.User]acl.ProjectRole{editor: acl.Editor, viewer: acl.Viewer})
	f.connect(t, project.ID, "local", "hot", true)
	second := f.connect(t, project.ID, "second", "hot", false)
	api := "/api/projects/" + project.ID
	initialKey := identity.RandomToken()[:32]
	upload := func(b *browser, path, key, payload, storage string, want int) *httptest.ResponseRecorder {
		t.Helper()
		res := uploadRequest(t, b, path, key, "data.csv", payload, storage, false)
		status(t, res, want)
		return res
	}

	first := decode[versionResponse](t, upload(ownerBrowser, api+"/artifacts", initialKey, "first version", "", http.StatusCreated))
	if first.VersionNumber != 1 || first.VersionID == "" || first.VersionDownloadURL == "" {
		t.Fatalf("invalid first version: %+v", first)
	}
	historyPath := api + "/artifacts/" + first.ID + "/versions"
	attachments := api + "/pages/" + page.ID + "/attachments"
	status(t, ownerBrowser.request(http.MethodPut, attachments+"/"+first.ID, "", "", pageWriteHeaders(ownerBrowser, "")), http.StatusNoContent)

	newKey := identity.RandomToken()[:32]
	upload(viewerBrowser, historyPath, newKey, "second version", second.ID, http.StatusForbidden)
	upload(ownerBrowser, historyPath, initialKey, "first version", "", http.StatusConflict)
	added := upload(editorBrowser, historyPath, newKey, "second version", second.ID, http.StatusCreated)
	latest := decode[versionResponse](t, added)
	if latest.VersionNumber != 2 || latest.VersionID == first.VersionID || latest.ID != first.ID ||
		latest.StorageID != second.ID || latest.DownloadURL != first.DownloadURL || added.Header().Get("Location") != latest.VersionDownloadURL {
		t.Fatalf("incorrect new version: %+v", latest)
	}
	replay := decode[versionResponse](t, upload(editorBrowser, historyPath, newKey, "second version", second.ID, http.StatusOK))
	if replay.VersionID != latest.VersionID {
		t.Fatalf("retry appended another version: %+v", replay)
	}
	upload(editorBrowser, historyPath, newKey, "other bytes", second.ID, http.StatusConflict)
	firstReplay := decode[versionResponse](t, upload(ownerBrowser, api+"/artifacts", initialKey, "first version", "", http.StatusOK))
	if firstReplay.VersionID != first.VersionID {
		t.Fatalf("initial upload retry returned the wrong version: %+v", firstReplay)
	}

	type versionList struct {
		Items      []versionResponse `json:"items"`
		NextBefore string            `json:"next_before"`
	}
	get := func(path string, want int) *httptest.ResponseRecorder {
		t.Helper()
		res := viewerBrowser.request(http.MethodGet, path, "", "", nil)
		status(t, res, want)
		return res
	}
	newer := decode[versionList](t, get(historyPath+"?limit=1", http.StatusOK))
	older := decode[versionList](t, get(historyPath+"?limit=1&before="+newer.NextBefore, http.StatusOK))
	if len(newer.Items) != 1 || newer.Items[0].VersionID != latest.VersionID ||
		len(older.Items) != 1 || older.Items[0].VersionID != first.VersionID || older.NextBefore != "" {
		t.Fatalf("invalid history pages: newest=%+v older=%+v", newer, older)
	}
	items := decode[versionList](t, get(attachments, http.StatusOK)).Items
	if len(items) != 1 || items[0].ID != first.ID || items[0].VersionID != latest.VersionID {
		t.Fatalf("attachment does not resolve to the latest version: %+v", items)
	}
	if body := get(first.DownloadURL, http.StatusOK).Body.String(); body != "second version" {
		t.Fatalf("current download served %q", body)
	}
	if body := get(first.VersionDownloadURL, http.StatusOK).Body.String(); body != "first version" {
		t.Fatalf("historical download served %q", body)
	}
	other := decode[versionResponse](t, upload(ownerBrowser, api+"/artifacts", identity.RandomToken()[:32], "different artifact", "", http.StatusCreated))
	get(api+"/artifacts/"+other.ID+"/versions/"+first.VersionID+"/download", http.StatusNotFound)
	upload(editorBrowser, api+"/artifacts/"+other.ID+"/versions", newKey, "second version", second.ID, http.StatusConflict)

	row, err := f.repo.FindUpload(t.Context(), project.ID, owner.ID, initialKey)
	if err != nil {
		t.Fatal(err)
	}
	keys, err := projectpostgres.ListStoredObjectKeys(t.Context(), f.pool, "local")
	if err != nil || !slices.Contains(keys, row.ObjectKey) {
		t.Fatalf("storage maintenance would remove the old version: %v, %v", keys, err)
	}

	if err := f.service.RevokeMembership(t.Context(), owner.Principal(), project.ID, viewer.ID); err != nil {
		t.Fatal(err)
	}
	get(historyPath, http.StatusNotFound)
	get(first.VersionDownloadURL, http.StatusNotFound)
}
