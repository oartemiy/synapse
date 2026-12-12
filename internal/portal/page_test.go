package portal_test

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/oartemiy/synapse/internal/acl"
	"github.com/oartemiy/synapse/internal/app"
	"github.com/oartemiy/synapse/internal/config"
	"github.com/oartemiy/synapse/internal/identity"
	identitypostgres "github.com/oartemiy/synapse/internal/identity/postgres"
	"github.com/oartemiy/synapse/internal/projects"
	projectpostgres "github.com/oartemiy/synapse/internal/projects/postgres"
	"github.com/oartemiy/synapse/internal/provider"
)

func pageWriteHeaders(b *browser, etag string) map[string]string {
	headers := map[string]string{"X-CSRF-Token": b.cookies["__Host-synapse_browser"].Value}
	if etag != "" {
		headers["If-Match"] = etag
	}
	return headers
}

func TestProjectPages(t *testing.T) {
	ctx := t.Context()
	pool := testPool(t)
	cfg := config.Config{Issuer: issuer, SessionTTL: time.Hour, Clients: []config.Client{{ID: "public", RedirectURIs: []string{callback}}}}
	ids := identitypostgres.NewService(pool, cfg.SessionTTL)
	repo := projectpostgres.NewRepository(pool)
	service := projects.NewWithRepository(repo)
	oidc, err := provider.New(ctx, pool, cfg)
	if err != nil {
		t.Fatal(err)
	}
	handler := app.NewHandler(cfg, ids, service, oidc)
	signIn := func(name string) (*browser, identity.User) {
		t.Helper()
		user, err := ids.Register(ctx, name, password)
		if err != nil {
			t.Fatal(err)
		}
		b := newBrowser(handler)
		b.login(t, name)
		return b, user
	}
	owner, ownerAccount := signIn("page_owner")
	editor, editorAccount := signIn("page_editor")
	viewer, viewerAccount := signIn("page_viewer")
	outsider, outsiderAccount := signIn("page_outsider")
	anonymous := newBrowser(handler)
	createProject := func(name string) projects.Project {
		t.Helper()
		project, err := service.Create(ctx, ownerAccount.Principal(), name)
		if err != nil {
			t.Fatal(err)
		}
		return project
	}
	project := createProject("Research")
	other := createProject("Another project")
	otherPage, err := service.CreatePage(ctx, ownerAccount.Principal(), other.ID, projects.PageDraft{Title: "Other project page"})
	if err != nil {
		t.Fatal(err)
	}
	for _, member := range []struct {
		account identity.User
		role    acl.ProjectRole
	}{{editorAccount, acl.Editor}, {viewerAccount, acl.Viewer}} {
		invitation, err := service.Invite(ctx, ownerAccount.Principal(), project.ID, member.account.Username, member.role)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := service.AcceptInvitation(ctx, member.account.Principal(), invitation.ID); err != nil {
			t.Fatal(err)
		}
	}

	portalProject := "/projects/" + project.ID
	collection := "/api" + portalProject + "/pages"
	get := func(b *browser, path string, want int) *httptest.ResponseRecorder {
		t.Helper()
		response := b.request(http.MethodGet, path, "", "", nil)
		status(t, response, want)
		return response
	}
	write := func(b *browser, method, path, input, tag string, want int) *httptest.ResponseRecorder {
		t.Helper()
		response := b.request(method, path, "application/json", input, pageWriteHeaders(b, tag))
		status(t, response, want)
		return response
	}
	const draft = `{"title":"  Zeta notes  ","content":"\r\n<script>document.body.remove()</script>\n\n## Finding\n\nPlain **text**"}`
	const replacement = `{"title":"Updated notes","content":"Changed by an editor"}`
	get(anonymous, collection, http.StatusUnauthorized)
	get(anonymous, portalProject+"/pages/new", http.StatusUnauthorized)
	for _, route := range []string{collection, portalProject, portalProject + "/pages/new"} {
		get(outsider, route, http.StatusNotFound)
	}
	status(t, anonymous.request(http.MethodPost, collection, "application/json", draft, nil), http.StatusUnauthorized)
	status(t, owner.request(http.MethodPost, collection, "application/json", draft, nil), http.StatusForbidden)
	write(viewer, http.MethodPost, collection, draft, "", http.StatusForbidden)
	get(viewer, portalProject+"/pages/new", http.StatusForbidden)
	empty := decode[[]projects.PageSummary](t, get(viewer, collection, http.StatusOK))
	if empty == nil || len(empty) != 0 {
		t.Fatalf("expected an empty array, got %v", empty)
	}

	created := write(owner, http.MethodPost, collection, draft, "", http.StatusCreated)
	first := decode[projects.Page](t, created)
	if _, err := repo.ListProjectPages(ctx, project.ID, outsiderAccount.ID); !errors.Is(err, projects.ErrNotFound) {
		t.Fatalf("repository loaded page summaries for an unrelated account: %v", err)
	}
	if _, err := repo.GetPageRelationship(ctx, first.ID, other.ID, ownerAccount.ID); !errors.Is(err, projects.ErrNotFound) {
		t.Fatalf("repository loaded content under the wrong project: %v", err)
	}
	if _, err := repo.GetPageRelationship(ctx, first.ID, "", outsiderAccount.ID); !errors.Is(err, projects.ErrNotFound) {
		t.Fatalf("repository loaded content for an unrelated account: %v", err)
	}
	detail := collection + "/" + first.ID
	view := portalProject + "/pages/" + first.ID
	if first.Title != "Zeta notes" || first.ProjectID != project.ID || !strings.HasPrefix(first.Content, "\n<script>") ||
		first.ID == "" || created.Header().Get("Location") != detail || strings.Contains(created.Body.String(), "revision") {
		t.Fatalf("unexpected created page: %s", created.Body)
	}
	// A form request larger than the ordinary HTTP limit can still create a page.
	longContent := strings.Repeat("a", 32*1024)
	form := url.Values{"csrf": {pageWriteHeaders(editor, "")["X-CSRF-Token"]}, "title": {"Alpha notes"}, "content": {longContent}}
	createdForm := editor.form(portalProject+"/pages", form)
	status(t, createdForm, http.StatusSeeOther)
	second := decode[projects.Page](t, get(viewer, "/api"+createdForm.Header().Get("Location"), http.StatusOK))
	expected := []projects.PageSummary{{ID: second.ID, Title: second.Title}, {ID: first.ID, Title: first.Title}}
	list := get(viewer, collection, http.StatusOK)
	if second.Content != longContent || !slices.Equal(decode[[]projects.PageSummary](t, list), expected) || strings.Contains(list.Body.String(), "content") {
		t.Fatal("page listing must contain ordered summaries")
	}
	pageList := get(viewer, portalProject, http.StatusOK).Body.String()
	if !strings.Contains(pageList, view) || strings.Contains(pageList, "Create page") {
		t.Fatal("viewer did not get read-only navigation")
	}
	rendered := get(viewer, view, http.StatusOK).Body.String()
	if strings.Contains(rendered, "<script>") || strings.Contains(rendered, "document.body.remove()") ||
		!strings.Contains(rendered, "<h2>Finding</h2>") || !strings.Contains(rendered, "<p>Plain <strong>text</strong></p>") ||
		strings.Contains(rendered, "Edit page") {
		t.Fatal("viewer did not receive rendered Markdown with raw HTML omitted")
	}
	if plain := get(viewer, createdForm.Header().Get("Location"), http.StatusOK).Body.String(); !strings.Contains(plain, "<p>"+longContent+"</p>") {
		t.Fatal("plain text page no longer reads as a paragraph")
	}
	edit := get(editor, view+"/edit", http.StatusOK).Body.String()
	if !strings.Contains(edit, `name="revision" value="1"`) ||
		!strings.Contains(edit, `<option value="`+createdForm.Header().Get("Location")+`">Alpha notes</option>`) ||
		strings.Contains(edit, `<option value="`+view+`">`) || !strings.Contains(edit, "## Finding") {
		t.Fatal("edit form did not expose the current revision, raw Markdown and other project page")
	}
	ownerForm := get(owner, view+"/edit", http.StatusOK).Body.String()
	if strings.Contains(ownerForm, otherPage.ID) {
		t.Fatal("link picker included a page from another project")
	}
	current := get(viewer, detail, http.StatusOK)
	tag := current.Header().Get("ETag")
	if tag == "" || current.Header().Get("Cache-Control") != "no-store" {
		t.Fatal("missing ETag or cache policy")
	}
	wrongProject := "/api/projects/" + other.ID + "/pages/" + first.ID
	get(owner, wrongProject, http.StatusNotFound)
	get(owner, "/api/projects/invalid-id/pages/"+first.ID, http.StatusNotFound)
	write(owner, http.MethodPut, wrongProject, replacement, tag, http.StatusNotFound)
	write(viewer, http.MethodPut, detail, replacement, tag, http.StatusForbidden)
	get(viewer, view+"/edit", http.StatusForbidden)
	editForm := url.Values{"csrf": {pageWriteHeaders(viewer, "")["X-CSRF-Token"]}, "title": {"Draft title"}, "content": {"Unsaved draft"}, "revision": {"1"}}
	status(t, viewer.form(view+"/edit", editForm), http.StatusForbidden)

	write(editor, http.MethodPut, detail, replacement, "", http.StatusPreconditionRequired)
	for _, invalid := range []string{"*", "W/" + tag, tag + "," + tag} {
		write(editor, http.MethodPut, detail, replacement, invalid, http.StatusBadRequest)
	}
	otherTag := get(owner, "/api"+createdForm.Header().Get("Location"), http.StatusOK).Header().Get("ETag")
	write(editor, http.MethodPut, detail, replacement, otherTag, http.StatusPreconditionFailed)
	write(editor, http.MethodPut, detail, replacement, tag, http.StatusNoContent)
	write(owner, http.MethodPut, detail, draft, tag, http.StatusPreconditionFailed)
	editForm.Set("csrf", pageWriteHeaders(editor, "")["X-CSRF-Token"])
	conflict := editor.form(view+"/edit", editForm)
	status(t, conflict, http.StatusConflict)
	if !strings.Contains(conflict.Body.String(), "Changed by an editor") || !strings.Contains(conflict.Body.String(), "Unsaved draft") {
		t.Fatal("conflict did not preserve the draft alongside the current page")
	}
	latest := get(viewer, detail, http.StatusOK)
	newTag := latest.Header().Get("ETag")
	if decoded := decode[projects.Page](t, latest); newTag == tag || decoded.Title != "Updated notes" || decoded.Content != "Changed by an editor" {
		t.Fatal("stale update changed the saved revision")
	}
	editForm.Set("revision", "2")
	saved := editor.form(view+"/edit", editForm)
	status(t, saved, http.StatusSeeOther)
	if saved.Header().Get("Location") != view {
		t.Fatal("successful edit did not redirect to the saved page")
	}
	if got := decode[projects.Page](t, get(viewer, detail, http.StatusOK)); got.Title != "Draft title" || got.Content != "Unsaved draft" {
		t.Fatal("browser edit was not saved")
	}

	for _, invalid := range []string{`{"title":"missing content"}`, `{"title":"Spaced","content":null}`,
		`{"title":" ","content":""}`, `{"title":"line\nbreak","content":""}`, `{"title":"Notes","content":"\u0000"}`} {
		write(editor, http.MethodPost, collection, invalid, "", http.StatusBadRequest)
	}
	invalidUTF8 := `{"title":"Notes","content":"` + "\xff" + `"}`
	write(editor, http.MethodPost, collection, invalidUTF8, "", http.StatusBadRequest)
	write(editor, http.MethodPost, collection, `{"title":"Notes","content":"`+strings.Repeat("a", 65*1024)+`"}`, "", http.StatusBadRequest)
	write(editor, http.MethodPost, collection, `{"title":"Notes","content":"`+strings.Repeat("a", 512*1024)+`"}`, "", http.StatusRequestEntityTooLarge)
	form.Set("title", " ")
	invalid := editor.form(portalProject+"/pages", form)
	status(t, invalid, http.StatusBadRequest)
	if !strings.Contains(invalid.Body.String(), longContent) || !strings.Contains(invalid.Body.String(), `<option value="`+view+`">`) {
		t.Fatal("invalid form did not preserve the draft and link choices")
	}
	form.Set("content", strings.Repeat("a", 512*1024))
	status(t, editor.form(portalProject+"/pages", form), http.StatusRequestEntityTooLarge)

	memberPath := "/api" + portalProject + "/members/" + editorAccount.ID
	write(owner, http.MethodPut, memberPath, `{"role":"viewer"}`, "", http.StatusNoContent)
	current = get(editor, detail, http.StatusOK)
	write(editor, http.MethodPut, detail, replacement, current.Header().Get("ETag"), http.StatusForbidden)
	write(owner, http.MethodDelete, memberPath, "", "", http.StatusNoContent)
	for _, route := range []string{collection, detail, portalProject, view, view + "/edit"} {
		get(editor, route, http.StatusNotFound)
	}
	write(editor, http.MethodPut, detail, replacement, current.Header().Get("ETag"), http.StatusNotFound)
	write(editor, http.MethodPost, collection, draft, "", http.StatusNotFound)
	status(t, editor.form(view+"/edit", editForm), http.StatusNotFound)
}
