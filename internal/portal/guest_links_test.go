package portal_test

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgconn"

	"github.com/oartemiy/synapse/internal/acl"
	"github.com/oartemiy/synapse/internal/identity"
	"github.com/oartemiy/synapse/internal/projects"
)

func guestKey() string { return identity.RandomToken()[:32] }

func guestStatus(t *testing.T, w *httptest.ResponseRecorder, want int) {
	t.Helper()
	status(t, w, want)
	h := w.Header()
	if h.Get("Cache-Control") != "no-store" || h.Get("Referrer-Policy") != "no-referrer" || h.Get("Location") != "" || h.Get("Set-Cookie") != "" || h.Get("X-Robots-Tag") == "" {
		t.Fatal("unsafe response headers")
	}
	if want == 404 && (w.Body.String() != "Not found\n" || h.Get("Content-Disposition") != "") {
		t.Fatal("guest error disclosed metadata")
	}
}

func TestGuestLinks(t *testing.T) {
	ctx := t.Context()
	f := newArtifactFixture(t)
	owner, b := f.account(t, "guest_owner")
	viewer, v := f.account(t, "guest_viewer")
	editor, e := f.account(t, "guest_editor")
	pending, x := f.account(t, "guest_pending")
	anon := newBrowser(f.handler)
	actor := owner.Principal()
	p, m := f.project(t, owner, "Secret project", map[identity.User]acl.ProjectRole{viewer: acl.Viewer, editor: acl.Editor})
	other, foreign := f.project(t, owner, "Other", nil)
	if _, err := f.service.Invite(ctx, actor, p.ID, pending.Username, acl.Viewer); err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{p.ID, other.ID} {
		f.connect(t, id, "local", "hot", true)
	}
	web := "/projects/" + p.ID + "/guest-links"
	path := "/api" + web
	get := func(who *browser, path string) *httptest.ResponseRecorder {
		return who.request("GET", path, "", "", nil)
	}
	upload := func(projectID, pageID, name string) projects.Artifact {
		file, _, err := f.service.UploadArtifact(ctx, actor, projectID, projects.ArtifactUpload{Key: guestKey(), Filename: name, Content: strings.NewReader(name + " bytes")})
		if err != nil {
			t.Fatal(err)
		}
		if err := f.service.AttachArtifact(ctx, actor, projectID, pageID, file.ID); err != nil {
			t.Fatal(err)
		}
		return file
	}
	csv := upload(p.ID, m.ID, "data.csv")
	pdf := upload(p.ID, m.ID, "private.pdf")
	cross := upload(other.ID, foreign.ID, "foreign.pdf")
	input := map[string]any{"page_id": m.ID, "revision": 1, "version_ids": []string{csv.VersionID}}
	post := func(who *browser, key string) *httptest.ResponseRecorder {
		headers := map[string]string{}
		if who != anon {
			headers = pageWriteHeaders(who, "")
		}
		headers["Idempotency-Key"] = key
		data, err := json.Marshal(input)
		if err != nil {
			t.Fatal(err)
		}
		return who.request("POST", path, "application/json", string(data), headers)
	}
	checkRole := func(who *browser, want int) {
		var h map[string]string
		if who != anon {
			h = pageWriteHeaders(who, "")
		}
		for _, u := range []string{web, web + "/new?page=" + m.ID, path} {
			status(t, get(who, u), want)
		}
		status(t, post(who, guestKey()), want)
		status(t, who.request("DELETE", path+"/"+guestKey(), "", "", h), want)
	}
	checkRole(anon, 401)
	checkRole(x, 404)
	checkRole(v, 403)
	checkRole(e, 403)
	status(t, b.request("POST", path, "application/json", "{}", nil), 403)
	headers := pageWriteHeaders(b, "")
	headers["Origin"] = "https://other.example.test"
	status(t, b.request("POST", path, "application/json", "{}", headers), 403)
	headers = pageWriteHeaders(b, "")
	headers["Idempotency-Key"] = guestKey()
	status(t, b.request("POST", path, "application/json", strings.Repeat("x", 16385), headers), 413)
	status(t, b.request("POST", path, "application/json", `{"bad":1}`, headers), 400)
	for _, query := range []string{"?before=bad", "?before=", "?before=" + guestKey() + "&before=" + guestKey(), "?unknown=x"} {
		status(t, get(b, path+query), 400)
	}
	for _, query := range []string{"", "?page=", "?other=" + m.ID, "?page=" + m.ID + "&page=" + m.ID} {
		status(t, get(b, web+"/new"+query), 400)
	}
	status(t, get(b, web+"/new?page="+foreign.ID), 404)
	status(t, get(b, web+"/new?page="+m.ID), 200)
	for _, days := range []any{0, -1, 31, nil, 1.5} {
		input["ttl_days"] = days
		status(t, post(b, guestKey()), 400)
	}
	delete(input, "ttl_days")
	input["page_id"] = foreign.ID
	status(t, post(b, guestKey()), 404)
	input["page_id"] = m.ID
	input["revision"] = 2
	status(t, post(b, guestKey()), 409)
	input["revision"] = 1
	input["version_ids"] = []string{csv.VersionID, csv.VersionID}
	status(t, post(b, guestKey()), 400)
	delete(input, "version_ids")
	status(t, post(b, guestKey()), 400)
	otherPage, err := f.service.CreatePage(ctx, actor, p.ID, projects.PageDraft{Title: "Elsewhere"})
	if err != nil {
		t.Fatal(err)
	}
	unattached := upload(p.ID, otherPage.ID, "another.txt")
	input["version_ids"] = []string{unattached.VersionID}
	status(t, post(b, guestKey()), 404)
	input["version_ids"] = []string{csv.VersionID, cross.VersionID}
	status(t, post(b, guestKey()), 404)
	if got := decode[projects.GuestHistory](t, get(b, path)); len(got.Items) != 0 {
		t.Fatal("partial issue")
	}
	input["version_ids"] = []string{csv.VersionID}
	key := guestKey()
	res := post(b, key)
	guestStatus(t, res, 201)
	issued := decode[struct {
		ID, URL   string
		ExpiresAt time.Time `json:"expires_at"`
	}](t, res)
	secret := strings.TrimPrefix(issued.URL, issuer+"/g/")
	if len(secret) != 64 || len(issued.ID) != 32 || issued.ExpiresAt.IsZero() {
		t.Fatal("invalid issue response")
	}
	repeat := post(b, key)
	status(t, repeat, 409)
	if !strings.Contains(repeat.Body.String(), issued.ID) || strings.Contains(repeat.Body.String(), secret) {
		t.Fatal("bad retry")
	}
	var hash string
	var ttl bool
	if err := f.pool.QueryRow(ctx, "SELECT secret_hash, expires_at-created_at=interval '168 hours' FROM guest_links WHERE id=$1", issued.ID).Scan(&hash, &ttl); err != nil || hash != identity.Digest(secret) || !ttl {
		t.Fatal("invalid stored grant")
	}
	for _, u := range []string{web, path, "/publications", "/api/projects/" + p.ID + "/pages/" + m.ID} {
		r := get(b, u)
		status(t, r, 200)
		if strings.Contains(r.Body.String(), secret) || strings.Contains(r.Body.String(), hash) {
			t.Fatal("secret exposed")
		}
	}
	_, err = f.pool.Exec(ctx, `INSERT INTO guest_link_files(project_id,link_id,page_id,artifact_id,version_number)
    VALUES ($1,$2,$3,$4,1)`, other.ID, issued.ID, foreign.ID, cross.ID)
	var pgErr *pgconn.PgError
	if !errors.As(err, &pgErr) || pgErr.Code != "23503" {
		t.Fatal("cross-project association accepted")
	}
	root := issued.URL
	file := root + "/files/" + csv.VersionID + "/download"
	if err := f.service.SetArtifactPermission(ctx, actor, p.ID, csv.ID, viewer.ID, acl.Deny); err != nil {
		t.Fatal(err)
	}
	status(t, get(v, "/api/projects/"+p.ID+"/artifacts/"+csv.ID+"/download"), 404)
	for _, who := range []*browser{anon, v, x, b} {
		r := get(who, file)
		guestStatus(t, r, 200)
		if r.Body.String() != "data.csv bytes" {
			t.Fatal("wrong bytes")
		}
		r = get(who, root)
		guestStatus(t, r, 200)
		for _, bad := range []string{pdf.VersionID, "private.pdf", "Secret project", p.ID, m.ID, "Comments", "/api/"} {
			if strings.Contains(r.Body.String(), bad) {
				t.Fatal("private data in guest page")
			}
		}
	}
	for _, u := range []string{"/g/", "/g/" + hash, "/g/" + issued.ID, "/g/" + identity.RandomToken(), root + "?extra=1", root + "/../", root + "%2f", root + "/files/" + pdf.VersionID + "/download", root + "/files/" + cross.VersionID + "/download"} {
		guestStatus(t, get(b, u), 404)
	}
	status(t, b.request("DELETE", "/api/projects/"+other.ID+"/guest-links/"+issued.ID, "", "", headers), 404)
	input["version_ids"] = []string{}
	empty := post(b, guestKey())
	status(t, empty, 201)
	only := decode[struct{ URL string }](t, empty).URL
	guestStatus(t, get(anon, only), 200)
	guestStatus(t, get(anon, only+"/files/"+csv.VersionID+"/download"), 404)
	if err := f.service.RevokeMembership(ctx, actor, p.ID, viewer.ID); err != nil {
		t.Fatal(err)
	}
	checkRole(v, 404)
	guestStatus(t, get(v, file), 200)
	revoke := path + "/" + issued.ID
	status(t, b.request("DELETE", revoke, "", "", nil), 403)
	var first time.Time
	for i := range 2 {
		status(t, b.request("DELETE", revoke, "", "", headers), 204)
		history := decode[projects.GuestHistory](t, get(b, path))
		if len(history.Items) != 2 || history.Items[1].RevokedAt == nil || history.Items[1].Status != "revoked" {
			t.Fatal("missing revocation")
		}
		if i == 0 {
			first = *history.Items[1].RevokedAt
		} else if !first.Equal(*history.Items[1].RevokedAt) {
			t.Fatal("revocation overwritten")
		}
	}
	for _, u := range []string{root, file} {
		guestStatus(t, get(b, u), 404)
		status(t, anon.request("HEAD", u, "", "", nil), 404)
	}
	guestStatus(t, get(anon, only), 200)
	form := url.Values{"csrf": {headers["X-CSRF-Token"]}, "page_id": {m.ID}, "revision": {"1"}, "ttl_days": {"1"}, "request_id": {guestKey()}}
	status(t, b.form(web, form), 201)
	status(t, b.form(web, form), 409)
	form.Add("revision", "2")
	status(t, b.form(web, form), 400)
}

type guestStore struct {
	projects.BlobStore
	opens     int
	offline   bool
	wrongSize bool
}

func (s *guestStore) Open(ctx context.Context, key string) (io.ReadCloser, int64, error) {
	s.opens++
	if s.offline {
		return nil, 0, errors.New("offline")
	}
	body, size, err := s.BlobStore.Open(ctx, key)
	if s.wrongSize {
		size++
	}
	return body, size, err
}

func TestGuestDownloadAdmission(t *testing.T) {
	f := newArtifactFixture(t)
	ctx := t.Context()
	owner, b := f.account(t, "link_admission")
	p, m := f.project(t, owner, "Admission", nil)
	f.connect(t, p.ID, "local", "hot", true)
	actor := owner.Principal()
	file, _, err := f.service.UploadArtifact(ctx, actor, p.ID, projects.ArtifactUpload{Key: guestKey(), Filename: "measurements", Content: strings.NewReader("original")})
	if err != nil {
		t.Fatal(err)
	}
	if err := f.service.AttachArtifact(ctx, actor, p.ID, m.ID, file.ID); err != nil {
		t.Fatal(err)
	}
	store := &guestStore{BlobStore: f.local}
	svc := f.withStore(f.repo, store)
	issue := func() projects.IssuedGuestLink {
		g, err := svc.IssueGuestLink(ctx, actor, p.ID, guestKey(), projects.GuestSelection{PageID: m.ID, Revision: 1, VersionIDs: []string{file.VersionID}, TTLDays: 30})
		if err != nil {
			t.Fatal(err)
		}
		return g
	}
	first, expired, live := issue(), issue(), issue()
	denied := func(secret, version string) {
		t.Helper()
		before := store.opens
		_, body, err := svc.OpenGuestFile(ctx, secret, version)
		if !errors.Is(err, projects.ErrNotFound) || body != nil || before != store.opens {
			t.Fatal("denied request reached storage")
		}
	}
	denied(identity.RandomToken(), file.VersionID)
	denied(first.Secret, guestKey())
	if _, err := f.pool.Exec(ctx, `UPDATE guest_links SET created_at=created_at-interval '31 days',expires_at=expires_at-interval '31 days' WHERE id=$1`, expired.ID); err != nil {
		t.Fatal(err)
	}
	denied(expired.Secret, file.VersionID)
	for _, suffix := range []string{"", "/files/" + file.VersionID + "/download"} {
		for _, method := range []string{"GET", "HEAD"} {
			status(t, b.request(method, "/g/"+expired.Secret+suffix, "", "", nil), 404)
		}
	}
	// A missing backend must report 503 only for an admitted download.
	if _, err := f.pool.Exec(ctx, "UPDATE project_storage_connections SET backend_key='unconfigured' WHERE project_id=$1", p.ID); err != nil {
		t.Fatal(err)
	}
	for _, req := range []struct {
		secret string
		want   int
	}{{first.Secret, 503}, {expired.Secret, 404}} {
		r := b.request("GET", "/g/"+req.secret+"/files/"+file.VersionID+"/download", "", "", nil)
		guestStatus(t, r, req.want)
	}
	if _, err := f.pool.Exec(ctx, "UPDATE project_storage_connections SET backend_key='local' WHERE project_id=$1", p.ID); err != nil {
		t.Fatal(err)
	}
	store.offline = true
	for range 2 {
		if _, _, err := svc.OpenGuestFile(ctx, first.Secret, file.VersionID); !errors.Is(err, projects.ErrStorageOffline) {
			t.Fatal("expected storage failure")
		}
		store.offline = false
		store.wrongSize = true
	}
	store.wrongSize = false
	_, body, err := svc.OpenGuestFile(ctx, first.Secret, file.VersionID)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = body.Close() }()
	if err := svc.RevokeGuestLink(ctx, actor, p.ID, first.ID); err != nil {
		t.Fatal(err)
	}
	denied(first.Secret, file.VersionID)
	if err := svc.DeleteArtifact(ctx, actor, p.ID, file.ID); err != nil {
		t.Fatal(err)
	}
	denied(live.Secret, file.VersionID)
	snapshot, err := svc.GuestPage(ctx, live.Secret)
	if err != nil || len(snapshot.Files) != 0 || snapshot.Title != m.Title {
		t.Fatal("deleted file still visible or page lost")
	}
	history, err := svc.GuestLinks(ctx, actor, p.ID, "")
	if err != nil || len(history.Items) != 3 {
		t.Fatal("missing guest link history")
	}
	for _, link := range history.Items {
		if len(link.Files) != 1 || !link.Files[0].Deleted || link.Files[0].Filename != file.Filename {
			t.Fatal("owner lost deleted file history")
		}
	}
	data, err := io.ReadAll(body)
	if err != nil || string(data) != "original" {
		t.Fatal("in-flight transfer interrupted")
	}
}
