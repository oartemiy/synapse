package portal_test

import (
	"context"
	"errors"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgconn"

	"github.com/oartemiy/synapse/internal/acl"
	"github.com/oartemiy/synapse/internal/identity"
	"github.com/oartemiy/synapse/internal/projects"
	projectpostgres "github.com/oartemiy/synapse/internal/projects/postgres"
)

type activityResult struct {
	Items []struct {
		Type       string
		RecordedAt time.Time `json:"recorded_at"`
		Actor      struct{ Username string }
		Object     struct {
			Type, ID, Label string
			Href            *string
			Deleted         bool
		}
		Version int64 `json:"version_number"`
	}
	Next *string `json:"next_cursor"`
}

func activityFor(t *testing.T, b *browser, path string, want ...string) activityResult {
	t.Helper()
	r := b.request("GET", path, "", "", nil)
	status(t, r, 200)
	result := decode[activityResult](t, r)
	if result.Items == nil || r.Header().Get("Cache-Control") != "no-store" {
		t.Fatal("invalid activity envelope")
	}
	var kinds []string
	for i := range result.Items {
		item := &result.Items[i]
		if item.RecordedAt.IsZero() || item.Actor.Username == "" || item.Object.ID == "" || item.Object.Label == "" {
			t.Fatalf("incomplete entry %+v", item)
		}
		kinds = append(kinds, item.Type)
	}
	if !slices.Equal(kinds, want) {
		t.Fatalf("activity %v, want %v", kinds, want)
	}
	return result
}

func mustActivityWrite(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func TestActivityVisibilityAndCursor(t *testing.T) {
	f := newArtifactFixture(t)
	ctx := t.Context()
	owner, o := f.account(t, "feed_owner")
	reader, r := f.account(t, "feed_viewer")
	editor, e := f.account(t, "feed_editor")
	project, pg := f.project(t, owner, "Activity", nil)
	other, _ := f.project(t, owner, "Other", nil)
	who := owner.Principal()
	f.connect(t, project.ID, "local", "hot", true)
	api := "/api/projects/" + project.ID
	feed := api + "/activity"
	html := strings.TrimPrefix(feed, "/api")
	status(t, newBrowser(f.handler).request("GET", feed, "", "", nil), 401)
	status(t, r.request("GET", feed, "", "", nil), 404)
	join := func(user identity.User, b *browser, role acl.ProjectRole) {
		inv, err := f.service.Invite(ctx, who, project.ID, user.Username, role)
		mustActivityWrite(t, err)
		status(t, b.request("GET", feed, "", "", nil), 404)
		_, err = f.service.AcceptInvitation(ctx, user.Principal(), inv.ID)
		mustActivityWrite(t, err)
	}
	join(reader, r, acl.Viewer)
	join(editor, e, acl.Editor)
	draft := projects.PageDraft{Title: "New title", Content: "private-markdown"}
	expected := &projects.PageVersion{PageID: pg.ID, Revision: 1}
	mustActivityWrite(t, f.service.UpdatePage(ctx, who, project.ID, pg.ID, draft, expected))
	expected.Revision = 2
	mustActivityWrite(t, f.service.UpdatePage(ctx, who, project.ID, pg.ID, draft, expected))
	firstKey := identity.RandomToken()[:32]
	files := api + "/artifacts"
	upload := uploadRequest(t, e, files, firstKey, "restricted.csv", "initial", "", false)
	status(t, upload, 201)
	file := decode[versionResponse](t, upload)
	base := files + "/" + file.ID
	key := identity.RandomToken()[:32]
	for _, code := range []int{201, 200} {
		status(t, uploadRequest(t, e, base+"/versions", key, "new.csv", "next", "", false), code)
		status(t, e.request("PATCH", base, "application/json", `{"display_name":"Secret file","description":"private-description"}`, pageWriteHeaders(e, "")), 200)
	}
	status(t, uploadRequest(t, e, base+"/versions", key, "new.csv", "different", "", false), 409)
	// Equal timestamps must not affect cursor order.
	_, err := f.pool.Exec(ctx, "UPDATE project_events SET recorded_at=statement_timestamp() WHERE project_id=$1", project.ID)
	mustActivityWrite(t, err)
	first := activityFor(t, r, feed+"?limit=1", "artifact.details_updated")
	if first.Next == nil || len(*first.Next) != 32 {
		t.Fatal("missing event cursor")
	}
	old := "?limit=1&cursor=" + *first.Next
	second := activityFor(t, r, feed+old, "artifact.version_added")
	if second.Items[0].Version != 2 || second.Items[0].Actor.Username != editor.Username || second.Items[0].Object.Label != "Secret file" {
		t.Fatalf("wrong version: %+v", second)
	}
	for _, q := range []string{"?limit=0", "?limit=101", "?limit=1&limit=1", "?cursor=", "?cursor=x", "?cursor=" + file.ID} {
		status(t, r.request("GET", feed+q, "", "", nil), 400)
	}
	status(t, o.request("GET", "/api/projects/"+other.ID+"/activity"+old, "", "", nil), 400)
	set := func(rule acl.FileAccess) {
		for range 2 {
			mustActivityWrite(t, f.service.SetArtifactPermission(ctx, who, project.ID, file.ID, reader.ID, rule))
		}
	}
	set(acl.Edit)
	set(acl.View)
	set(acl.Deny)
	for _, path := range []string{feed, html, feed + old, html + old} {
		res := r.request("GET", path, "", "", nil)
		status(t, res, 200)
		for _, private := range []string{file.ID, "Secret file", "private-markdown", "private-description", "permission.", "restricted.csv", "new.csv", reader.Username} {
			if strings.Contains(res.Body.String(), private) {
				t.Fatalf("leaked %s on %s", private, path)
			}
		}
	}
	page := activityFor(t, r, feed+old, "page.updated")
	if page.Next == nil {
		t.Fatal("hidden anchor lost remaining page")
	}
	last := activityFor(t, r, feed+"?limit=1&cursor="+*page.Next, "page.created")
	if last.Next != nil {
		t.Fatal("cursor past final visible row")
	}
	activityFor(t, e, feed, "artifact.details_updated", "artifact.version_added", "artifact.added", "page.updated", "page.created")
	activityFor(t, o, feed, "permission.revoked", "permission.changed", "permission.granted", "artifact.details_updated", "artifact.version_added", "artifact.added", "page.updated", "member.joined", "member.joined", "page.created")
	set(acl.Inherit)
	activityFor(t, r, feed+old, "artifact.version_added")
	for range 2 {
		mustActivityWrite(t, f.service.UpdateMemberRole(ctx, who, project.ID, reader.ID, acl.Editor))
	}
	set(acl.Deny)
	for range 2 {
		mustActivityWrite(t, f.service.RevokeMembership(ctx, who, project.ID, reader.ID))
	}
	status(t, r.request("GET", feed+old, "", "", nil), 404)
	join(reader, r, acl.Viewer)
	activityFor(t, r, feed+old, "artifact.version_added")
	activityFor(t, o, feed+"?limit=6", "member.joined", "member.revoked", "permission.revoked", "member.role_changed", "permission.reset", "permission.revoked")
}

func TestActivityDeletionAndSnapshot(t *testing.T) {
	f := newArtifactFixture(t)
	ctx := t.Context()
	owner, o := f.account(t, "delete_owner")
	editor, e := f.account(t, "delete_editor")
	p, pg := f.project(t, owner, "Deletion", map[identity.User]acl.ProjectRole{editor: acl.Editor})
	f.connect(t, p.ID, "local", "hot", true)
	api := "/api/projects/" + p.ID
	files := api + "/artifacts"
	key := identity.RandomToken()[:32]
	upload := func(want int) versionResponse {
		res := uploadRequest(t, e, files, key, "delete.csv", "original", "", false)
		status(t, res, want)
		if want != 201 {
			return versionResponse{}
		}
		return decode[versionResponse](t, res)
	}
	file := upload(201)
	base := files + "/" + file.ID
	who := owner.Principal()
	mustActivityWrite(t, f.service.AttachArtifact(ctx, who, p.ID, pg.ID, file.ID))
	selected := []projects.PublicationSelection{{PageID: pg.ID, Revision: pg.Revision, VersionIDs: []string{file.VersionID}}}
	pub, err := f.service.PublishProject(ctx, who, p.ID, selected)
	mustActivityWrite(t, err)
	snap, err := f.service.GetPublication(ctx, pub.ID)
	mustActivityWrite(t, err)
	public := "/publications/" + pub.ID + "/pages/" + snap.Pages[0].ID + "/files/" + file.VersionID + "/download"
	status(t, o.request("DELETE", base, "", "", nil), 403)
	status(t, o.request("DELETE", base, "", "", pageWriteHeaders(o, "")), 400)
	form := strings.TrimPrefix(base, "/api") + "/delete"
	status(t, o.form(form, url.Values{"confirm_delete": {"yes"}}), 403)
	status(t, o.form(form, url.Values{"csrf": {pageWriteHeaders(o, "")["X-CSRF-Token"]}}), 400)
	remove := func(b *browser, want int) {
		h := pageWriteHeaders(b, "")
		h["X-Confirm-Delete"] = "yes"
		status(t, b.request("DELETE", base, "", "", h), want)
	}
	remove(e, 403)
	remove(o, 204)
	remove(o, 404)
	upload(404)
	for _, path := range []string{file.DownloadURL, file.VersionDownloadURL, base + "/versions", base + "/permissions"} {
		for _, method := range []string{"GET", "HEAD"} {
			status(t, o.request(method, path, "", "", nil), 404)
		}
	}
	for _, path := range []string{files, api + "/pages/" + pg.ID + "/attachments", strings.TrimPrefix(api, "/api") + "/publications/new"} {
		res := o.request("GET", path, "", "", nil)
		status(t, res, 200)
		if strings.Contains(res.Body.String(), file.ID) || strings.Contains(res.Body.String(), "delete.csv") {
			t.Fatal("deleted file still selectable")
		}
	}
	if _, err := f.service.PublishProject(ctx, who, p.ID, selected); !errors.Is(err, projects.ErrNotFound) {
		t.Fatalf("published deleted file: %v", err)
	}
	guest := newBrowser(f.handler)
	res := guest.request("GET", public, "", "", nil)
	status(t, res, 200)
	if res.Body.String() != "original" {
		t.Fatal("snapshot changed")
	}
	for range 2 {
		mustActivityWrite(t, f.service.RevokePublication(ctx, who, p.ID, pub.ID))
	}
	status(t, guest.request("GET", public, "", "", nil), 404)
	keys, err := projectpostgres.ListStoredObjectKeys(ctx, f.pool, "local")
	if err != nil || len(keys) != 1 {
		t.Fatalf("lost stored version %v", err)
	}
	activityFor(t, e, api+"/activity", "publication.revoked", "publication.created", "page.created")
	feed := activityFor(t, o, api+"/activity", "publication.revoked", "artifact.deleted", "publication.created", "artifact.added", "page.created", "member.joined")
	for _, i := range []int{1, 3} {
		obj := feed.Items[i].Object
		if !obj.Deleted || obj.Href != nil || obj.Label != "delete.csv" {
			t.Fatalf("bad deleted object %+v", obj)
		}
	}
}

func TestActivityRollback(t *testing.T) {
	f := newArtifactFixture(t)
	ctx := t.Context()
	owner, o := f.account(t, "atomic_owner")
	reader, _ := f.account(t, "atomic_reader")
	pending, _ := f.account(t, "atomic_pending")
	p, pg := f.project(t, owner, "Atomic", map[identity.User]acl.ProjectRole{reader: acl.Viewer})
	f.connect(t, p.ID, "local", "hot", true)
	who := owner.Principal()
	draft := func() projects.ArtifactUpload {
		return projects.ArtifactUpload{Key: identity.RandomToken()[:32], Filename: "test.csv", Content: strings.NewReader("test")}
	}
	file, _, err := f.service.UploadArtifact(ctx, who, p.ID, draft())
	mustActivityWrite(t, err)
	inv, err := f.service.Invite(ctx, who, p.ID, pending.Username, acl.Editor)
	mustActivityWrite(t, err)
	mustActivityWrite(t, f.service.SetArtifactPermission(ctx, who, p.ID, file.ID, reader.ID, acl.Edit))
	pages := []projects.PublicationSelection{{PageID: pg.ID, Revision: pg.Revision}}
	pub, err := f.service.PublishProject(ctx, who, p.ID, pages)
	mustActivityWrite(t, err)
	_, err = f.pool.Exec(ctx, "ALTER TABLE project_events ADD CONSTRAINT reject_events CHECK (false) NOT VALID")
	mustActivityWrite(t, err)
	rejected := func(err error) {
		t.Helper()
		var failure *pgconn.PgError
		if !errors.As(err, &failure) || failure.ConstraintName != "reject_events" {
			t.Fatalf("expected event constraint failure, got %v", err)
		}
	}
	_, err = f.service.AcceptInvitation(ctx, pending.Principal(), inv.ID)
	rejected(err)
	rejected(f.service.UpdateMemberRole(ctx, who, p.ID, reader.ID, acl.Editor))
	rejected(f.service.RevokeMembership(ctx, who, p.ID, reader.ID))
	rejected(f.service.SetArtifactPermission(ctx, who, p.ID, file.ID, reader.ID, acl.Deny))
	rejected(f.service.UpdatePage(ctx, who, p.ID, pg.ID, projects.PageDraft{Title: "Rejected"}, &projects.PageVersion{PageID: pg.ID, Revision: pg.Revision}))
	_, err = f.service.CreatePage(ctx, who, p.ID, projects.PageDraft{Title: "Rejected"})
	rejected(err)
	_, err = f.service.PublishProject(ctx, who, p.ID, pages)
	rejected(err)
	rejected(f.service.RevokePublication(ctx, who, p.ID, pub.ID))
	name := "rejected"
	_, err = f.service.UpdateArtifact(ctx, who, p.ID, file.ID, projects.ArtifactPatch{DisplayName: &name})
	rejected(err)
	_, _, err = f.service.AppendArtifactVersion(ctx, who, p.ID, file.ID, draft())
	rejected(err)
	_, _, err = f.service.UploadArtifact(ctx, who, p.ID, draft())
	rejected(err)
	rejected(f.service.DeleteArtifact(ctx, who, p.ID, file.ID))
	entries, err := os.ReadDir(filepath.Join(f.root, p.ID))
	if err != nil || len(entries) != 1 {
		t.Fatalf("candidate leaked after rollback: %v, %d", err, len(entries))
	}
	var intact bool
	err = f.pool.QueryRow(ctx, `SELECT
   (SELECT count(*)=1 FROM project_invitations) AND
   (SELECT count(*)=1 AND bool_and(role='viewer') FROM project_memberships) AND
   (SELECT count(*)=1 AND bool_and(access='edit') FROM artifact_permissions) AND
   (SELECT count(*)=1 AND bool_and(revision=1) FROM pages) AND
   (SELECT count(*)=1 AND bool_and(revoked_at IS NULL) FROM project_publications) AND
   (SELECT count(*)=1 AND bool_and(display_name='' AND deleted_at IS NULL) FROM artifacts) AND
   (SELECT count(*)=1 FROM artifact_versions)`).Scan(&intact)
	if err != nil || !intact {
		t.Fatalf("partial mutation after rollback: %v", err)
	}
	activityFor(t, o, "/api/projects/"+p.ID+"/activity", "publication.created", "permission.granted", "artifact.added", "page.created", "member.joined")
}

func TestActivityConcurrentChanges(t *testing.T) {
	f := newArtifactFixture(t)
	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	defer cancel()
	owner, o := f.account(t, "parallel_admin")
	user, _ := f.account(t, "parallel_reader")
	p, pg := f.project(t, owner, "Concurrent activity", map[identity.User]acl.ProjectRole{user: acl.Viewer})
	f.connect(t, p.ID, "local", "hot", true)
	second := f.connect(t, p.ID, "second", "cold", false)
	who := owner.Principal()
	upload := func() projects.ArtifactUpload {
		return projects.ArtifactUpload{Filename: "sample", Content: strings.NewReader("bytes"), Key: identity.RandomToken()[:32]}
	}
	file, _, err := f.service.UploadArtifact(ctx, who, p.ID, upload())
	mustActivityWrite(t, err)
	mustActivityWrite(t, f.service.AttachArtifact(ctx, who, p.ID, pg.ID, file.ID))
	done := make(chan error, 2)
	for range 2 {
		go func() { done <- f.service.SetArtifactPermission(ctx, who, p.ID, file.ID, user.ID, acl.Edit) }()
	}
	for range 2 {
		mustActivityWrite(t, <-done)
	}
	for range 2 {
		go func() { _, _, err := f.service.AppendArtifactVersion(ctx, who, p.ID, file.ID, upload()); done <- err }()
	}
	for range 2 {
		mustActivityWrite(t, <-done)
	}
	feed := "/api/projects/" + p.ID + "/activity"
	before := activityFor(t, o, feed, "artifact.version_added", "artifact.version_added", "permission.granted", "artifact.added", "page.created", "member.joined")
	if before.Items[0].Version != 3 || before.Items[1].Version != 2 {
		t.Fatal("version order differs from journal order")
	}

	// Both transfers are durable but their metadata hasn't been published yet.
	store := blockedStore{BlobStore: f.other, saved: make(chan struct{}, 2), release: make(chan struct{})}
	service := projects.NewWithStorage(f.repo, map[string]projects.BlobStore{"local": f.local, "second": store})
	go func() {
		draft := upload()
		draft.StorageID = second.ID
		_, _, err := service.AppendArtifactVersion(ctx, who, p.ID, file.ID, draft)
		done <- err
	}()
	go func() { _, err := service.MoveArtifact(ctx, who, p.ID, file.ID, second.ID); done <- err }()
	for range 2 {
		select {
		case <-store.saved:
		case err := <-done:
			t.Fatalf("early transfer: %v", err)
		case <-ctx.Done():
			t.Fatal(ctx.Err())
		}
	}
	held := heldProjectTransaction{Repository: f.repo, ready: make(chan error, 1), release: make(chan struct{})}
	locked := projects.NewWithRepository(held)
	deleted := make(chan error, 1)
	go func() { deleted <- locked.DeleteArtifact(ctx, who, p.ID, file.ID) }()
	select {
	case err := <-held.ready:
		mustActivityWrite(t, err)
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	// A read neither blocks on nor sees the uncommitted deletion.
	stillVisible, err := f.service.ListActivity(ctx, user.Principal(), p.ID, "1", "")
	if err != nil || len(stillVisible.Items) != 1 || stillVisible.Items[0].Kind != acl.ArtifactVersionAdded {
		t.Fatalf("unexpected snapshot: %v", err)
	}
	close(store.release)
	published := make(chan error, 1)
	go func() {
		_, err := f.service.PublishProject(ctx, who, p.ID, []projects.PublicationSelection{{PageID: pg.ID, Revision: 1, VersionIDs: []string{file.VersionID}}})
		published <- err
	}()
	close(held.release)
	mustActivityWrite(t, <-deleted)
	for _, err := range []error{<-done, <-done, <-published} {
		if !errors.Is(err, projects.ErrNotFound) {
			t.Fatalf("write after deletion: %v", err)
		}
	}
	activityFor(t, o, feed, "artifact.deleted", "artifact.version_added", "artifact.version_added", "permission.granted", "artifact.added", "page.created", "member.joined")
}

func TestActivityConstraints(t *testing.T) {
	f := newArtifactFixture(t)
	ctx := t.Context()
	owner, o := f.account(t, "constraint_owner")
	who := owner.Principal()
	p, pg := f.project(t, owner, "Source", nil)
	other, err := f.service.Create(ctx, who, "Target")
	mustActivityWrite(t, err)
	f.connect(t, p.ID, "local", "hot", true)
	file, _, err := f.service.UploadArtifact(ctx, who, p.ID, projects.ArtifactUpload{Key: identity.RandomToken()[:32], Filename: "sample", Content: strings.NewReader("bytes")})
	mustActivityWrite(t, err)
	pub, err := f.service.PublishProject(ctx, who, p.ID, []projects.PublicationSelection{{PageID: pg.ID, Revision: 1}})
	mustActivityWrite(t, err)
	for _, tt := range []struct {
		project string
		event   projects.Event
		code    string
	}{
		{other.ID, projects.Event{Kind: acl.PageCreated, PageID: pg.ID, Revision: 1}, "23503"},
		{other.ID, projects.Event{Kind: acl.ArtifactAdded, ArtifactID: file.ID, VersionNumber: 1}, "23503"},
		{other.ID, projects.Event{Kind: acl.PublicationCreated, PublicationID: pub.ID}, "23503"},
		{p.ID, projects.Event{Kind: acl.ArtifactVersionAdded, ArtifactID: file.ID, VersionNumber: 2}, "23503"},
		{p.ID, projects.Event{Kind: acl.PermissionRevoked, ArtifactID: file.ID, RuleBefore: acl.View, RuleAfter: acl.Deny, RoleBefore: acl.Viewer}, "23514"},
		{p.ID, projects.Event{Kind: acl.PageUpdated, PageID: pg.ID, Revision: 2, ArtifactID: file.ID}, "23514"},
		{p.ID, projects.Event{Kind: "unexpected"}, "23514"},
	} {
		err := f.repo.WithLockedProject(ctx, tt.project, func(_ projects.LockedProject, tx projects.ProjectTransaction) error {
			event := tt.event
			event.ActorID = owner.ID
			return tx.AppendEvent(ctx, event)
		})
		var failure *pgconn.PgError
		if !errors.As(err, &failure) || failure.Code != tt.code {
			t.Fatalf("%s: %v", tt.event.Kind, err)
		}
	}
	activityFor(t, o, "/api/projects/"+other.ID+"/activity")
}
