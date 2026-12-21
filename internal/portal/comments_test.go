package portal_test

import (
	"errors"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5/pgconn"

	"github.com/oartemiy/synapse/internal/acl"
	"github.com/oartemiy/synapse/internal/identity"
	"github.com/oartemiy/synapse/internal/projects"
)

func TestCommentsIntegration(t *testing.T) {
	f := newArtifactFixture(t)
	ctx := t.Context()
	owner, o := f.account(t, "comment_owner")
	editor, e := f.account(t, "comment_editor")
	viewer, v := f.account(t, "comment_reader")
	p, pg := f.project(t, owner, "Comments", map[identity.User]acl.ProjectRole{editor: acl.Editor})
	other, _ := f.project(t, owner, "Other", nil)
	f.connect(t, p.ID, "local", "hot", true)
	base := "/api/projects/" + p.ID
	pages := base + "/pages/" + pg.ID
	pc := pages + "/comments"
	key := func() string { return identity.RandomToken()[:32] }
	uploaded := uploadRequest(t, e, base+"/artifacts", key(), "data.csv", "v1", "", false)
	status(t, uploaded, 201)
	file := decode[versionResponse](t, uploaded)
	files := base + "/artifacts/" + file.ID
	fc := files + "/comments"
	history := strings.TrimPrefix(files, "/api") + "/versions"
	view := strings.TrimPrefix(pages, "/api")
	get := func(b *browser, path string, want int) *httptest.ResponseRecorder {
		t.Helper()
		res := b.request("GET", path, "", "", nil)
		status(t, res, want)
		return res
	}
	post := func(b *browser, path, k, body string, want int) *httptest.ResponseRecorder {
		t.Helper()
		headers := pageWriteHeaders(b, "")
		headers["Idempotency-Key"] = k
		res := b.request("POST", path, "application/json", body, headers)
		status(t, res, want)
		return res
	}
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	const note = `{"revision":1,"text":" <script>alert(1)</script>\r\nданные "}`
	const data = `{"version_number":1,"text":"secret-file-comment"}`
	anon := newBrowser(f.handler)
	for path, body := range map[string]string{pc: note, fc: data} {
		get(anon, path, 401)
		status(t, anon.request("POST", path, "application/json", body, nil), 401)
		get(v, path, 404)
		post(v, path, key(), body, 404)
		bad := strings.Replace(path, p.ID, other.ID, 1)
		get(o, bad, 404)
		post(o, bad, key(), body, 404)
		status(t, o.request("POST", path, "application/json", body, nil), 403)
		empty := decode[projects.Discussion](t, get(o, path, 200))
		if !empty.CanComment || empty.Items == nil || len(empty.Items) != 0 {
			t.Fatal("invalid empty discussion")
		}
	}
	inv, err := f.service.Invite(ctx, owner.Principal(), p.ID, viewer.Username, acl.Viewer)
	must(err)
	get(v, pc, 404)
	post(v, fc, key(), data, 404)
	_, err = f.service.AcceptInvitation(ctx, viewer.Principal(), inv.ID)
	must(err)
	post(v, pc, key(), note, 403)
	for _, invalid := range []string{`{"revision":1,"text":" "}`, `{"revision":1,"text":"x","author":"owner"}`, data, `{"text":"x"}`, `{"revision":1,"text":"\u0000"}`} {
		post(e, pc, key(), invalid, 400)
	}
	post(e, pc, key(), strings.Repeat("x", 65537), 413)
	post(e, pc, "bad", note, 400)
	countEvents := func() int {
		var n int
		must(f.pool.QueryRow(ctx, "SELECT count(*) FROM project_events").Scan(&n))
		return n
	}
	before := countEvents()
	etag := get(e, pages, 200).Header().Get("ETag")
	k := key()
	first := decode[projects.Comment](t, post(e, pc, k, note, 201))
	if first.Author.Username != editor.Username || first.CreatedAt.IsZero() || first.Revision != 1 || first.Text != "<script>alert(1)</script>\nданные" {
		t.Fatal("invalid comment")
	}
	if got := decode[projects.Comment](t, post(e, pc, k, note, 200)); got != first {
		t.Fatal("replay changed")
	}
	post(e, fc, k, data, 409)
	post(e, pc, k, strings.Replace(note, "alert", "other", 1), 409)
	second := decode[projects.Comment](t, post(e, pc, key(), note, 201))
	if second.ID == first.ID || countEvents() != before {
		t.Fatal("incorrect deduplication or extra event")
	}
	plain := get(e, pages, 200)
	if plain.Header().Get("ETag") != etag || strings.Contains(plain.Body.String(), "alert") {
		t.Fatal("page changed")
	}
	html := get(v, view, 200).Body.String()
	if strings.Contains(html, "<script>") || !strings.Contains(html, "&lt;script&gt;") || strings.Contains(html, "Post comment") {
		t.Fatal("unsafe comment or reader form")
	}
	list := decode[projects.Discussion](t, get(v, pc+"?limit=1", 200))
	if len(list.Items) != 1 || list.NextBefore != second.ID || list.CanComment {
		t.Fatal("bad first page")
	}
	post(o, pc, key(), note, 201)
	list = decode[projects.Discussion](t, get(v, pc+"?before="+list.NextBefore, 200))
	if len(list.Items) != 1 || list.Items[0].ID != first.ID || list.NextBefore != "" {
		t.Fatal("bad second page")
	}
	for _, q := range []string{"?limit=0", "?limit=51", "?limit=1&limit=2", "?before=", "?at=bad", "?before=" + first.ID + "&at=" + second.ID} {
		get(e, pc+q, 400)
	}
	get(e, fc+"?before="+second.ID, 400)
	// Force an old link beyond the HTML window with equal wall-clock timestamps.
	_, err = f.pool.Exec(ctx, `INSERT INTO comments(project_id,page_id,revision,author_id,body,request_id)
 SELECT $1,$2,1,$3,'later',gen_random_uuid() FROM generate_series(1,51)`, p.ID, pg.ID, editor.ID)
	must(err)
	current := get(v, view, 200).Body.String()
	if strings.Contains(current, first.ID) || !strings.Contains(current, "Older comments") {
		t.Fatal("unbounded first page")
	}
	deep := get(v, view+"?comment_at="+first.ID, 200).Body.String()
	if !strings.Contains(deep, "comment-"+first.ID) || !strings.Contains(deep, "Latest comments") {
		t.Fatal("missing deep link")
	}
	large := decode[projects.Discussion](t, get(e, pc+"?limit=50", 200))
	if len(large.Items) != 50 || large.NextBefore == "" {
		t.Fatal("bad cursor at maximum limit")
	}
	for i, c := range large.Items {
		if i > 0 && c.ID == large.Items[i-1].ID {
			t.Fatal("duplicate comment")
		}
	}
	post(e, pc, key(), `{"revision":2,"text":"stale"}`, 409)
	formPage := url.Values{"csrf": {pageWriteHeaders(e, "")["X-CSRF-Token"]}, "request_id": {key()}, "text": {strings.Repeat("🙂", 4000)}, "revision": {"1"}}
	status(t, e.form(view+"/comments", formPage), 303)
	formPage.Set("text", strings.Repeat("🙂", 4001))
	status(t, e.form(view+"/comments", formPage), 400)
	for _, rule := range []acl.FileAccess{acl.Inherit, acl.View, acl.Edit, acl.Deny} {
		for user, b := range map[identity.User]*browser{editor: e, viewer: v} {
			must(f.service.SetArtifactPermission(ctx, owner.Principal(), p.ID, file.ID, user.ID, rule))
			read, write := 200, 201
			if user == viewer {
				write = 403
			}
			if rule == acl.Deny {
				read, write = 404, 404
			}
			get(b, fc, read)
			post(b, fc, key(), data, write)
			page := get(b, history, read)
			if strings.Contains(page.Body.String(), "Post comment") != (write == 201) {
				t.Fatalf("wrong form for %s %s", user.Username, rule)
			}
		}
	}
	must(f.service.SetArtifactPermission(ctx, owner.Principal(), p.ID, file.ID, editor.ID, acl.View))
	fileKey := key()
	comment := decode[projects.Comment](t, post(e, fc, fileKey, data, 201))
	cursor := fc + "?before=" + comment.ID
	direct := history + "?comment_at=" + comment.ID
	get(e, direct, 200)
	get(e, cursor, 200)
	must(f.service.SetArtifactPermission(ctx, owner.Principal(), p.ID, file.ID, editor.ID, acl.Deny))
	get(e, direct, 404)
	get(e, cursor, 404)
	post(e, fc, fileKey, data, 404)
	get(e, pc, 200)
	must(f.service.SetArtifactPermission(ctx, owner.Principal(), p.ID, file.ID, editor.ID, acl.View))
	get(e, cursor, 200)
	status(t, uploadRequest(t, o, files+"/versions", key(), "data.csv", "v2", "", false), 201)
	post(e, fc, fileKey, data, 200)
	post(e, fc, key(), data, 409)
	form := url.Values{"csrf": {pageWriteHeaders(e, "")["X-CSRF-Token"]}, "request_id": {key()}, "text": {"</textarea><script>test</script>"}, "version_number": {"1"}}
	formPath := strings.TrimPrefix(fc, "/api")
	conflict := e.form(formPath, form)
	status(t, conflict, 409)
	if !strings.Contains(conflict.Body.String(), "Draft for v1") || !strings.Contains(conflict.Body.String(), "&lt;/textarea&gt;") || !strings.Contains(conflict.Body.String(), "Comment on v2") {
		t.Fatal("unsafe or missing draft")
	}
	form.Set("version_number", "2")
	sent := e.form(formPath, form)
	status(t, sent, 303)
	if !strings.HasPrefix(sent.Header().Get("Location"), history+"?comment_at=") {
		t.Fatal("bad redirect")
	}
	must(f.service.RevokeMembership(ctx, owner.Principal(), p.ID, editor.ID))
	get(e, direct, 404)
	get(e, pc, 404)
	get(e, "/api/me", 200)
	denied := e.form(formPath, form)
	status(t, denied, 404)
	if strings.Contains(denied.Body.String(), "textarea") {
		t.Fatal("reflected forbidden draft")
	}
	inv, err = f.service.Invite(ctx, owner.Principal(), p.ID, editor.Username, acl.Viewer)
	must(err)
	_, err = f.service.AcceptInvitation(ctx, editor.Principal(), inv.ID)
	must(err)
	if !strings.Contains(get(e, direct, 200).Body.String(), editor.Username) {
		t.Fatal("lost author")
	}
	post(e, fc, fileKey, data, 403)
	must(f.service.DeleteArtifact(ctx, owner.Principal(), p.ID, file.ID))
	get(o, direct, 404)
	get(o, fc, 404)
	post(o, fc, key(), data, 404)
	var kept bool
	must(f.pool.QueryRow(ctx, "SELECT EXISTS(SELECT FROM comments WHERE id=$1 AND version_number=1 AND author_id=$2)", comment.ID, editor.ID).Scan(&kept))
	if !kept {
		t.Fatal("lost comment on deletion")
	}

	for _, tc := range []struct {
		project                       string
		page, file, revision, version any
		code                          string
	}{
		{p.ID, nil, nil, nil, nil, "23514"}, {p.ID, pg.ID, file.ID, 1, 1, "23514"},
		{other.ID, pg.ID, nil, 1, nil, "23503"}, {other.ID, nil, file.ID, nil, 1, "23503"},
		{p.ID, nil, file.ID, nil, 9, "23503"}, {p.ID, pg.ID, nil, nil, nil, "23514"},
	} {
		_, err := f.pool.Exec(ctx, `INSERT INTO comments(project_id,page_id,artifact_id,revision,version_number,author_id,body,request_id)
 VALUES($1,$2,$3,$4,$5,$6,'bad',gen_random_uuid())`, tc.project, tc.page, tc.file, tc.revision, tc.version, owner.ID)
		var failure *pgconn.PgError
		if !errors.As(err, &failure) || failure.Code != tc.code {
			t.Fatalf("expected %s: %v", tc.code, err)
		}
	}
}
