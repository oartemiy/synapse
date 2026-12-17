package portal_test

import (
	"context"
	"errors"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/oartemiy/synapse/internal/acl"
	"github.com/oartemiy/synapse/internal/identity"
	"github.com/oartemiy/synapse/internal/projects"
)

func TestArtifactPermissions(t *testing.T) {
	f := newArtifactFixture(t)
	ctx := t.Context()
	owner, o := f.account(t, "file_owner")
	editor, e := f.account(t, "file_editor")
	viewer, v := f.account(t, "file_viewer")
	stranger, x := f.account(t, "file_outsider")
	project, page := f.project(t, owner, "Files", map[identity.User]acl.ProjectRole{editor: acl.Editor, viewer: acl.Viewer})
	other, _ := f.project(t, owner, "Other", nil)
	f.connect(t, project.ID, "local", "hot", true)
	second := f.connect(t, project.ID, "second", "cold", false)
	api := "/api/projects/" + project.ID
	files := api + "/artifacts"
	attachments := api + "/pages/" + page.ID + "/attachments"
	send := func(b *browser, method, path, body string, want int) *httptest.ResponseRecorder {
		t.Helper()
		r := b.request(method, path, "application/json", body, pageWriteHeaders(b, ""))
		status(t, r, want)
		return r
	}
	key := func() string { return identity.RandomToken()[:32] }
	upload := func(b *browser, path, k, name, storage string, want int) *httptest.ResponseRecorder {
		t.Helper()
		r := uploadRequest(t, b, path, k, name, "data", storage, false)
		status(t, r, want)
		return r
	}
	visible := decode[versionResponse](t, upload(o, files, key(), "visible.csv", "", 201))
	otherFile := files + "/" + visible.ID
	upload(o, otherFile+"/versions", key(), "visible.csv", "", 201)
	k := key()
	file := decode[versionResponse](t, upload(e, files, k, "restricted.csv", "", 201))
	base := files + "/" + file.ID
	permissions := base + "/permissions"
	versions := base + "/versions"
	for _, id := range []string{visible.ID, file.ID} {
		send(o, "PUT", attachments+"/"+id, "", 204)
	}
	set := func(user, rule string) {
		t.Helper()
		send(o, "PUT", permissions+"/"+user, `{"access":"`+rule+`"}`, 204)
	}
	patch := `{"display_name":"Данные","description":"<script>example</script>"}`
	status(t, newBrowser(f.handler).request("GET", permissions, "", "", nil), 401)
	status(t, o.request("PUT", permissions+"/"+viewer.ID, "application/json", `{"access":"edit"}`, nil), 403)
	status(t, o.request("PATCH", base, "application/json", patch, nil), 403)
	send(x, "GET", permissions, "", 404)
	send(e, "GET", permissions, "", 403)
	send(e, "PUT", permissions+"/"+viewer.ID, `{"access":"edit"}`, 403)
	send(v, "DELETE", permissions+"/"+viewer.ID, "", 403)
	send(o, "PUT", permissions+"/"+stranger.ID, `{"access":"edit"}`, 404)
	send(o, "PUT", permissions+"/"+owner.ID, `{"access":"deny"}`, 400)
	send(o, "PUT", permissions+"/"+editor.ID, `{"access":"inherit"}`, 400)
	send(o, "PUT", strings.Replace(permissions, project.ID, other.ID, 1)+"/"+editor.ID, `{"access":"view"}`, 404)
	send(v, "PATCH", base, patch, 403)
	set(viewer.ID, "edit")
	rules := decode[[]projects.ArtifactPermission](t, send(o, "GET", permissions, "", 200))
	if len(rules) != 2 || rules[0].Access != acl.Inherit || rules[0].Effective != acl.Edit || rules[1].Access != acl.Edit || rules[1].Effective != acl.Edit {
		t.Fatalf("rules %+v", rules)
	}
	send(v, "PATCH", base, patch, 200)
	updated := decode[versionResponse](t, send(v, "PATCH", base, `{"description":"замеры"}`, 200))
	if updated.DisplayName != "Данные" || updated.Description != "замеры" || updated.Filename != "restricted.csv" || updated.VersionID != file.VersionID {
		t.Fatalf("metadata %+v", updated)
	}
	send(v, "PATCH", otherFile, patch, 403)
	send(v, "POST", api+"/pages", `{"title":"Test","content":"Text"}`, 403)
	send(v, "PUT", base+"/storage", `{"storage_id":"`+second.ID+`"}`, 403)
	send(v, "GET", api+"/storages", "", 403)
	upload(v, files, key(), "new.csv", "", 403)
	upload(v, otherFile+"/versions", key(), "new.csv", "", 403)
	upload(v, versions, key(), "new.csv", second.ID, 403)
	versionKey := key()
	newVersion := decode[versionResponse](t, upload(v, versions, versionKey, "new.csv", "", 201))
	if newVersion.VersionNumber != 2 || newVersion.StorageID != file.StorageID || newVersion.DisplayName != "Данные" {
		t.Fatal("wrong version, storage or title")
	}
	set(viewer.ID, "deny")
	upload(v, versions, versionKey, "new.csv", "", 404)
	send(v, "GET", file.VersionDownloadURL, "", 404)
	send(o, "DELETE", permissions+"/"+viewer.ID, "", 204)
	send(o, "DELETE", permissions+"/"+viewer.ID, "", 204)
	send(v, "PATCH", base, patch, 403)
	set(editor.ID, "view")
	send(e, "GET", versions, "", 200)
	send(e, "PATCH", base, patch, 403)
	send(e, "PUT", base+"/storage", `{"storage_id":"`+second.ID+`"}`, 403)
	upload(e, versions, key(), "new.csv", "", 403)
	set(editor.ID, "deny")
	upload(e, files, k, "restricted.csv", "", 404)
	send(e, "PUT", attachments+"/"+file.ID, "", 404)
	send(e, "PATCH", base, patch, 404)
	send(e, "GET", versions, "", 404)
	send(e, "GET", strings.TrimPrefix(versions, "/api"), "", 404)
	for _, url := range []string{file.DownloadURL, file.VersionDownloadURL, newVersion.VersionDownloadURL} {
		for _, method := range []string{"GET", "HEAD"} {
			send(e, method, url, "", 404)
		}
	}
	for _, url := range []string{files, attachments} {
		r := send(e, "GET", url+"?limit=1", "", 200)
		list := decode[projects.ArtifactList](t, r)
		if len(list.Items) != 1 || list.Items[0].ID != visible.ID || list.NextCursor != nil {
			t.Fatalf("unfiltered page: %+v", list)
		}
	}
	for _, url := range []string{files, api + "/pages/" + page.ID} {
		body := send(e, "GET", strings.TrimPrefix(url, "/api"), "", 200).Body.String()
		if strings.Contains(body, file.ID) || strings.Contains(body, "Данные") || !strings.Contains(body, "visible.csv") {
			t.Fatal("incorrect choices or links")
		}
	}
	if err := f.service.UpdateMemberRole(ctx, owner.Principal(), project.ID, editor.ID, acl.Viewer); err != nil {
		t.Fatal(err)
	}
	send(e, "GET", file.DownloadURL, "", 404)
	send(o, "DELETE", permissions+"/"+editor.ID, "", 204)
	send(e, "GET", file.DownloadURL, "", 200)
	send(e, "PATCH", base, patch, 403)
	set(editor.ID, "edit")
	if err := f.service.RevokeMembership(ctx, owner.Principal(), project.ID, editor.ID); err != nil {
		t.Fatal(err)
	}
	send(e, "GET", file.DownloadURL, "", 404)
	invite, err := f.service.Invite(ctx, owner.Principal(), project.ID, editor.Username, acl.Viewer)
	if err != nil {
		t.Fatal(err)
	}
	send(o, "PUT", permissions+"/"+editor.ID, `{"access":"edit"}`, 404)
	if _, err = f.service.AcceptInvitation(ctx, editor.Principal(), invite.ID); err != nil {
		t.Fatal(err)
	}
	send(e, "GET", file.DownloadURL, "", 200)
	send(e, "PATCH", base, patch, 403)
}

func TestDenyDuringVersionWrite(t *testing.T) {
	f := newArtifactFixture(t)
	owner, _ := f.account(t, "race_owner")
	editor, _ := f.account(t, "race_editor")
	project, _ := f.project(t, owner, "Transfers", map[identity.User]acl.ProjectRole{editor: acl.Editor})
	f.connect(t, project.ID, "local", "hot", true)
	target := f.connect(t, project.ID, "second", "cold", false)
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	upload := func() projects.ArtifactUpload {
		return projects.ArtifactUpload{Key: identity.RandomToken()[:32], Filename: "notes.txt", Content: strings.NewReader("one")}
	}
	file, _, err := f.service.UploadArtifact(ctx, owner.Principal(), project.ID, upload())
	if err != nil {
		t.Fatal(err)
	}
	store := blockedStore{BlobStore: f.other, saved: make(chan struct{}, 2), release: make(chan struct{})}
	svc := projects.NewWithStorage(f.repo, map[string]projects.BlobStore{"local": f.local, "second": store})
	done := make(chan error, 2)
	go func() {
		draft := upload()
		draft.StorageID = target.ID
		_, _, err := svc.AppendArtifactVersion(ctx, editor.Principal(), project.ID, file.ID, draft)
		done <- err
	}()
	go func() {
		_, err := svc.MoveArtifact(ctx, editor.Principal(), project.ID, file.ID, target.ID)
		done <- err
	}()
	for range 2 {
		select {
		case <-store.saved:
		case err := <-done:
			t.Fatalf("early return %v", err)
		case <-ctx.Done():
			t.Fatal(ctx.Err())
		}
	}
	if err := f.service.SetArtifactPermission(ctx, owner.Principal(), project.ID, file.ID, editor.ID, acl.Deny); err != nil {
		t.Fatal(err)
	}
	close(store.release)
	for range 2 {
		if err := <-done; !errors.Is(err, projects.ErrNotFound) {
			t.Fatalf("expected denial, got %v", err)
		}
	}
	h, err := f.service.ListArtifactVersions(ctx, owner.Principal(), project.ID, file.ID, "", "")
	if err != nil || len(h.Items) != 1 || h.Current.StorageID != file.StorageID {
		t.Fatalf("file changed %+v %v", h, err)
	}
}

func TestPermissionAndRevocation(t *testing.T) {
	f := newArtifactFixture(t)
	owner, _ := f.account(t, "grant_owner")
	member, _ := f.account(t, "grant_reader")
	for _, first := range []string{"grant", "revoke"} {
		t.Run(first, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
			defer cancel()
			project, _ := f.project(t, owner, "Concurrent access", map[identity.User]acl.ProjectRole{member: acl.Viewer})
			f.connect(t, project.ID, "local", "hot", true)
			file, _, err := f.service.UploadArtifact(ctx, owner.Principal(), project.ID, projects.ArtifactUpload{
				Key: identity.RandomToken()[:32], Filename: "check.txt", Content: strings.NewReader("text"),
			})
			if err != nil {
				t.Fatal(err)
			}
			held := heldProjectTransaction{Repository: f.repo, ready: make(chan error, 1), release: make(chan struct{})}
			grant := func(s *projects.Service) error {
				return s.SetArtifactPermission(ctx, owner.Principal(), project.ID, file.ID, member.ID, acl.Edit)
			}
			revoke := func(s *projects.Service) error {
				return s.RevokeMembership(ctx, owner.Principal(), project.ID, member.ID)
			}
			a, b := grant, revoke
			var expected error
			if first == "revoke" {
				a, b = revoke, grant
				expected = projects.ErrNotFound
			}
			one, two := make(chan error, 1), make(chan error, 1)
			go func() { one <- a(projects.NewWithRepository(held)) }()
			select {
			case err := <-held.ready:
				if err != nil {
					t.Fatal(err)
				}
			case <-ctx.Done():
				t.Fatal(ctx.Err())
			}
			go func() { two <- b(f.service) }()
			close(held.release)
			if err := <-one; err != nil {
				t.Fatal(err)
			}
			if err := <-two; !errors.Is(err, expected) {
				t.Fatalf("got %v, want %v", err, expected)
			}
			var count int
			if err := f.pool.QueryRow(ctx, "SELECT count(*) FROM artifact_permissions WHERE project_id=$1", project.ID).Scan(&count); err != nil || count != 0 {
				t.Fatalf("orphan file rules: %d, %v", count, err)
			}
		})
	}
}

func TestArtifactListMatchesACL(t *testing.T) {
	f := newArtifactFixture(t)
	owner, _ := f.account(t, "list_owner")
	member, _ := f.account(t, "list_reader")
	ctx := t.Context()
	project, page := f.project(t, owner, "List permissions", map[identity.User]acl.ProjectRole{member: acl.Viewer})
	f.connect(t, project.ID, "local", "hot", true)
	file, _, err := f.service.UploadArtifact(ctx, owner.Principal(), project.ID, projects.ArtifactUpload{
		Key: identity.RandomToken()[:32], Filename: "check.txt", Content: strings.NewReader("text"),
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := f.service.AttachArtifact(ctx, owner.Principal(), project.ID, page.ID, file.ID); err != nil {
		t.Fatal(err)
	}
	// An owner opening the permissions panel must not wait for unrelated writes.
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	if err := f.repo.WithLockedProject(ctx, project.ID, func(_ projects.LockedProject, _ projects.ProjectTransaction) error {
		_, err := f.service.ArtifactPermissions(ctx, owner.Principal(), project.ID, file.ID)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	for _, role := range []acl.ProjectRole{acl.Editor, acl.Viewer} {
		if err := f.service.UpdateMemberRole(ctx, owner.Principal(), project.ID, member.ID, role); err != nil {
			t.Fatal(err)
		}
		for _, rule := range []acl.FileAccess{acl.View, acl.Edit, acl.Deny, acl.Inherit} {
			if err := f.service.SetArtifactPermission(ctx, owner.Principal(), project.ID, file.ID, member.ID, rule); err != nil {
				t.Fatal(err)
			}
			want := acl.ArtifactRights(member.Principal(), owner.ID, role, rule)
			feed, err := f.service.ListActivity(ctx, member.Principal(), project.ID, "", "")
			if err != nil {
				t.Fatal(err)
			}
			seen := false
			for _, event := range feed.Items {
				if event.Kind == acl.ArtifactAdded {
					seen = true
				} else if event.Kind != acl.PageCreated {
					t.Fatalf("unexpected event %s", event.Kind)
				}
			}
			if seen != want.Read {
				t.Fatalf("feed and ACL differ for %s/%s", role, rule)
			}
			for _, id := range []string{"", page.ID} {
				_, items, err := f.repo.ListArtifactRecords(ctx, project.ID, id, member.ID, projects.Cursor{}, 1)
				if err != nil || (len(items) > 0) != want.Read || (len(items) > 0 && items[0].Rule != rule) {
					t.Fatalf("SQL visibility for %s/%s: %+v, %v", role, rule, items, err)
				}
			}
		}
	}
}
