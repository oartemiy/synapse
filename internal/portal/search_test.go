package portal_test

import (
	"net/url"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/oartemiy/synapse/internal/acl"
	"github.com/oartemiy/synapse/internal/identity"
	"github.com/oartemiy/synapse/internal/projects"
)

type searchResponse struct {
	Items []struct {
		Type, ID, Title, Snippet, Filename, Href string
	}
	Cursor string `json:"next_cursor"`
}

func TestProjectSearch(t *testing.T) {
	f := newArtifactFixture(t)
	ctx := t.Context()
	owner, o := f.account(t, "search_owner")
	editor, e := f.account(t, "search_editor")
	viewer, v := f.account(t, "search_viewer")
	p, _ := f.project(t, owner, "Search", map[identity.User]acl.ProjectRole{editor: acl.Editor})
	other, _ := f.project(t, owner, "Other", nil)
	f.connect(t, p.ID, "local", "hot", true)
	api := "/api/projects/" + p.ID
	html := "/projects/" + p.ID + "/search"
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	draft := projects.PageDraft{Title: "Методика опыта", Content: strings.Repeat("я", 280) + " Порог срабатывания <script>test</script> 90%_x\\y Ёж " + strings.Repeat("б", 300)}
	pg, err := f.service.CreatePage(ctx, editor.Principal(), p.ID, draft)
	must(err)
	_, err = f.service.CreatePage(ctx, owner.Principal(), other.ID, projects.PageDraft{Title: "Методика чужого проекта"})
	must(err)
	key := func() string { return identity.RandomToken()[:32] }
	_, _, err = f.service.CreateComment(ctx, editor.Principal(), projects.CommentTarget{ProjectID: p.ID, PageID: pg.ID}, key(), projects.CommentDraft{Revision: 1, Text: "comment-only"})
	must(err)
	upload := func(path, name string) string {
		t.Helper()
		res := uploadRequest(t, e, path, key(), name, "bytes-only", "", false)
		status(t, res, 201)
		return decode[versionResponse](t, res).ID
	}
	files := api + "/artifacts"
	visible := upload(files, "опыт-открытый.csv")
	private := upload(files, "Замеры_июнь.csv")
	file := files + "/" + private
	status(t, e.request("PATCH", file, "application/json", `{"display_name":"Данные опыта — Замеры","description":"description-only"}`, pageWriteHeaders(e, "")), 200)
	must(f.service.AttachArtifact(ctx, owner.Principal(), p.ID, pg.ID, private))
	request := func(b *browser, path string, want int) string {
		t.Helper()
		res := b.request("GET", path, "", "", nil)
		status(t, res, want)
		return res.Body.String()
	}
	search := func(b *browser, q, suffix string, want ...string) searchResponse {
		t.Helper()
		res := b.request("GET", api+"/search?q="+url.QueryEscape(q)+suffix, "", "", nil)
		status(t, res, 200)
		if res.Header().Get("Cache-Control") != "no-store" || res.Header().Get("Referrer-Policy") != "no-referrer" {
			t.Fatal("search cache or referrer policy")
		}
		result := decode[searchResponse](t, res)
		if result.Items == nil || len(result.Items) != len(want) {
			t.Fatalf("query %q: got %d, want %d", q, len(result.Items), len(want))
		}
		for i, id := range want {
			item := result.Items[i]
			if item.ID != id || item.Title == "" || item.Href == "" || (item.Type != "page" && item.Type != "artifact") {
				t.Fatalf("query %q: unexpected hit %+v", q, item)
			}
			request(b, item.Href, 200)
		}
		return result
	}
	for _, prefix := range []string{api + "/search", html} {
		request(newBrowser(f.handler), prefix+"?q=test", 401)
		request(v, prefix+"?q=test", 404)
	}
	invitation, err := f.service.Invite(ctx, owner.Principal(), p.ID, viewer.Username, acl.Viewer)
	must(err)
	request(v, api+"/search?q=test", 404)
	_, err = f.service.AcceptInvitation(ctx, viewer.Principal(), invitation.ID)
	must(err)
	request(v, html, 200)
	for _, q := range []string{"", "?q=", "?q=+", "?q=%00", "?q=%ff", "?q=x&q=y", "?q=x&limit=0", "?q=x&limit=51", "?q=x&cursor=bad", "?q=x&cursor=artifact.xyz", "?q=" + strings.Repeat("a", 121)} {
		request(v, api+"/search"+q, 400)
	}
	for _, q := range []string{" МЕТОДИК ", "орог сраБАТ", "%", "_x\\y", "ёж"} {
		match := search(v, q, "", pg.ID).Items[0]
		if !strings.Contains(match.Snippet, "Порог") && strings.Contains(q, "орог") {
			t.Fatal("snippet lost the match")
		}
		if utf8.RuneCountInString(match.Snippet) > 200 {
			t.Fatal("oversized snippet")
		}
	}
	for _, q := range []string{"comment-only", "description-only", "bytes-only", "чужого", "%xx", "90%Ax"} {
		search(v, q, "")
	}
	body := request(e, html+"?q="+url.QueryEscape("Порог"), 200)
	if !strings.Contains(body, "&lt;script&gt;") || strings.Contains(body, "<script>") {
		t.Fatal("unsafe search snippet")
	}
	hit := search(v, "июНЬ.CSV", "", private).Items[0]
	if hit.Title != "Данные опыта — Замеры" || hit.Filename != "Замеры_июнь.csv" {
		t.Fatal("filename lost behind display name")
	}
	search(o, "ДАННЫЕ", "", private)
	search(e, "замеры", "", private)
	search(v, "опыт", "", pg.ID, private, visible)
	first := search(v, "опыт", "&limit=1", pg.ID)
	second := search(v, "опыт", "&limit=1&cursor="+first.Cursor, private)
	if first.Cursor == "" || second.Cursor == "" {
		t.Fatal("missing continuation")
	}
	rule := func(access acl.FileAccess) {
		must(f.service.SetArtifactPermission(ctx, owner.Principal(), p.ID, private, viewer.ID, access))
	}
	rule(acl.Deny)
	if search(v, "опыт", "&limit=1&cursor="+first.Cursor, visible).Cursor != "" {
		t.Fatal("hidden result affected continuation")
	}
	search(v, "опыт", "&cursor="+second.Cursor, visible)
	search(v, "МЕТОДИК", "", pg.ID)
	search(v, "порог сра", "", pg.ID)
	search(v, "июнь", "")
	search(v, "данные", "")
	for _, path := range []string{api + "/search", html} {
		text := request(v, path+"?q="+url.QueryEscape("опыт")+"&cursor="+first.Cursor, 200)
		for _, secret := range []string{private, hit.Title, hit.Filename, "next_cursor", "More results"} {
			if strings.Contains(text, secret) {
				t.Fatalf("hidden information leaked: %s", secret)
			}
		}
	}
	request(v, hit.Href, 404)
	search(o, "июнь", "", private)
	for _, access := range []acl.FileAccess{acl.View, acl.Edit, acl.Inherit} {
		rule(access)
		search(v, "июнь", "", private)
	}
	upload(file+"/versions", "Июль.csv")
	search(v, "июнь", "")
	search(v, "июль", "", private)
	status(t, o.request("PATCH", file, "application/json", `{"display_name":"Новый заголовок"}`, pageWriteHeaders(o, "")), 200)
	search(v, "данные", "")
	search(v, "новый", "", private)
	must(f.service.DeleteArtifact(ctx, owner.Principal(), p.ID, private))
	search(o, "июль", "")
	search(v, "новый", "")
	must(f.service.RevokeMembership(ctx, owner.Principal(), p.ID, viewer.ID))
	for _, q := range []string{"методик", "порог", "июнь", "опыт"} {
		request(v, api+"/search?q="+url.QueryEscape(q)+"&cursor="+first.Cursor, 404)
		request(v, html+"?q="+url.QueryEscape(q), 404)
	}
	request(v, "/api/me", 200)
}
