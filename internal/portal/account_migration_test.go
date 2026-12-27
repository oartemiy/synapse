package portal_test

import (
	"fmt"
	"net/http"
	"net/url"
	"os"
	"testing"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/jackc/pgx/v5/stdlib"
	"github.com/pressly/goose/v3"
	"github.com/zitadel/oidc/v3/pkg/oidc"

	"github.com/oartemiy/synapse/internal/acl"
	"github.com/oartemiy/synapse/internal/database"
	"github.com/oartemiy/synapse/internal/identity"
	"github.com/oartemiy/synapse/internal/projects"
)

func TestAccountMigration(t *testing.T) {
	t.Run("schema-6", func(t *testing.T) { testAccountMigration(t, 6) })
	t.Run("schema-5", func(t *testing.T) { testAccountMigration(t, 5) })
	for _, version := range []int{7, 8} {
		t.Run(fmt.Sprintf("legacy-%d", version), func(t *testing.T) { testAccountMigration(t, version) })
	}
}

func testAccountMigration(t *testing.T, version int) {
	ctx := t.Context()
	pool := isolatedTestPool(t)
	{
		conn := stdlib.OpenDB(*pool.Config().ConnConfig)
		provider, err := goose.NewProvider(goose.DialectPostgres, conn, os.DirFS("../database/migrations"))
		if err != nil {
			t.Fatal(err)
		}
		if _, err := provider.UpTo(ctx, int64(min(version, 6))); err != nil {
			t.Fatal(err)
		}
		if err := conn.Close(); err != nil {
			t.Fatal(err)
		}
	}
	if version > 6 {
		if _, err := pool.Exec(ctx, `INSERT INTO goose_db_version (version_id,is_applied) SELECT generate_series(7,$1::int),true`, version); err != nil {
			t.Fatal(err)
		}
	}
	if version == 7 {
		if _, err := pool.Exec(ctx, `
		CREATE TABLE user_roles (
			user_id uuid PRIMARY KEY REFERENCES users(id) ON DELETE CASCADE,
			role text NOT NULL CHECK (role IN ('admin', 'member'))
		);`); err != nil {
			t.Fatal(err)
		}
	}
	root := t.TempDir()
	before := artifactFixtureForPool(t, pool, root)
	formerAdmin, adminBrowser := before.account(t, "legacy_admin")
	formerMember, memberBrowser := before.account(t, "legacy_member")
	if version == 7 {
		if _, err := pool.Exec(ctx, "INSERT INTO user_roles (user_id, role) VALUES ($1, 'admin'), ($2, 'member')",
			database.ParseID(formerAdmin.ID), database.ParseID(formerMember.ID)); err != nil {
			t.Fatal(err)
		}
	}
	project, projectPage := before.project(t, formerMember, "Existing project", map[identity.User]acl.ProjectRole{formerAdmin: acl.Editor})
	other, _ := before.project(t, formerAdmin, "Admin's own project", nil)
	pending, err := before.service.Invite(ctx, formerAdmin.Principal(), other.ID, formerMember.Username, acl.Viewer)
	if err != nil {
		t.Fatal(err)
	}
	before.connect(t, project.ID, "local", "hot", true)
	projectAPI := "/api/projects/" + project.ID
	pageAPI := projectAPI + "/pages/" + projectPage.ID
	const payload = "existing file content"
	uploaded := uploadRequest(t, adminBrowser, projectAPI+"/artifacts", identity.RandomToken()[:32], "data.txt", payload, "", false)
	status(t, uploaded, http.StatusCreated)
	artifact := decode[versionResponse](t, uploaded)
	status(t, adminBrowser.request(http.MethodPut, pageAPI+"/attachments/"+artifact.ID, "", "", pageWriteHeaders(adminBrowser, "")), http.StatusNoContent)

	publication, err := before.service.PublishProject(ctx, formerMember.Principal(), project.ID, []projects.PublicationSelection{{
		PageID: projectPage.ID, Revision: projectPage.Revision, VersionIDs: []string{artifact.VersionID},
	}})
	if err != nil {
		t.Fatal(err)
	}
	jwks := adminBrowser.request(http.MethodGet, "/keys", "", "", nil)
	status(t, jwks, http.StatusOK)
	adminToken := issueAccountToken(t, adminBrowser)
	memberToken := issueAccountToken(t, memberBrowser)
	assertSubject := func(b *browser, token string, account identity.User) {
		t.Helper()
		response := b.request(http.MethodGet, "/userinfo", "", "", map[string]string{"Authorization": "Bearer " + token})
		status(t, response, http.StatusOK)
		info := decode[oidc.UserInfo](t, response)
		if info.Subject != account.ID || info.PreferredUsername != account.Username {
			t.Fatalf("unexpected userinfo for %s", account.Username)
		}
	}
	assertSubject(adminBrowser, adminToken, formerAdmin)
	assertSubject(memberBrowser, memberToken, formerMember)

	if version <= 6 {
		if err := before.service.SetArtifactPermission(ctx, formerMember.Principal(), project.ID, artifact.ID, formerAdmin.ID, acl.View); err != nil {
			t.Fatal(err)
		}
		if _, _, err := before.service.CreateComment(ctx, formerMember.Principal(), projects.CommentTarget{ProjectID: project.ID, PageID: projectPage.ID}, identity.RandomToken()[:32], projects.CommentDraft{Revision: projectPage.Revision, Text: "before upgrade"}); err != nil {
			t.Fatal(err)
		}
	} else {
		// Fixtures use current service queries. Remove the new, empty fields and rules
		// to reproduce the actual legacy schema before exercising the upgrade.
		if _, err := pool.Exec(ctx, `DROP TABLE guest_link_files; DROP TABLE guest_links;
 DROP INDEX pages_title_search_idx, pages_content_search_idx, artifacts_name_search_idx, versions_filename_search_idx;
 DROP TABLE comments; DROP TABLE project_events;
 ALTER TABLE artifacts DROP COLUMN deleted_at;
 DROP TABLE artifact_permissions;
		ALTER TABLE artifacts DROP COLUMN display_name, DROP COLUMN description`); err != nil {
			t.Fatal(err)
		}
	}
	// Compare every persisted row, including password hashes and key material,
	// without printing their values if the migration changes anything.
	tables := []string{"users", "sessions", "oidc_keys", "oidc_requests", "oidc_access_tokens", "projects",
		"project_memberships", "project_invitations", "pages", "project_storage_connections", "artifacts", "artifact_versions", "page_artifacts",
		"project_publications", "publication_pages", "publication_files"}
	if version <= 6 {
		tables = append(tables, "comments", "project_events", "artifact_permissions")
	}
	digest := func(pool *pgxpool.Pool, table string) string {
		t.Helper()
		query := "SELECT md5(COALESCE(jsonb_agg(to_jsonb(r) ORDER BY to_jsonb(r))::text, '[]')) FROM " + pgx.Identifier{table}.Sanitize() + " r"
		if table == "project_events" {
			query = "SELECT md5(jsonb_agg(to_jsonb(r) - ARRAY['gitlab_id','gitlab_actor','gitlab_ref','delivery'] ORDER BY seq)::text) FROM project_events r"
		}
		if table == "artifacts" && version > 6 {
			query = "SELECT md5(jsonb_agg(to_jsonb(r) ORDER BY id)::text) FROM (SELECT id, project_id, created_at FROM artifacts) r"
		}
		var result string
		if err := pool.QueryRow(ctx, query).Scan(&result); err != nil {
			t.Fatalf("snapshot %s: %v", table, err)
		}
		return result
	}
	snapshots := make(map[string]string, len(tables))
	for _, table := range tables {
		snapshots[table] = digest(pool, table)
	}

	if version > 6 {
		upgrade, err := os.ReadFile("../../scripts/upgrade-schema.sql")
		if err != nil {
			t.Fatal(err)
		}
		if _, err := pool.Exec(ctx, string(upgrade)); err != nil {
			t.Fatal(err)
		}
	}
	cfg := pool.Config()
	pool.Close()
	restarted, err := pgxpool.NewWithConfig(ctx, cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(restarted.Close)
	if err := database.Migrate(ctx, restarted); err != nil {
		t.Fatal(err)
	}
	var upgraded bool
	if err := restarted.QueryRow(ctx, `SELECT to_regclass('user_roles') IS NULL AND max(version_id) = 9 AND to_regclass('gitlab_repositories') IS NOT NULL
        AND to_regclass('pages_content_search_idx') IS NOT NULL
        AND NOT EXISTS (SELECT FROM guest_links)
        AND EXISTS (SELECT FROM comments) = $1 AND EXISTS (SELECT FROM project_events) = $1
        FROM goose_db_version`, version <= 6).Scan(&upgraded); err != nil || !upgraded {
		t.Fatalf("expected schema version 9 without user_roles: %v", err)
	}
	for _, table := range tables {
		if digest(restarted, table) != snapshots[table] {
			t.Errorf("migration changed data in %s", table)
		}
	}

	after := artifactFixtureForPool(t, restarted, root)
	adminBrowser.handler, memberBrowser.handler = after.handler, after.handler
	response := adminBrowser.request(http.MethodGet, "/keys", "", "", nil)
	status(t, response, http.StatusOK)
	if response.Body.String() != jwks.Body.String() {
		t.Fatal("JWKS changed after migration and restart")
	}
	assertSubject(adminBrowser, adminToken, formerAdmin)
	assertSubject(memberBrowser, memberToken, formerMember)

	for _, account := range []identity.User{formerAdmin, formerMember} {
		b := newBrowser(after.handler)
		b.login(t, account.Username)
		response := b.request(http.MethodGet, "/api/me", "", "", nil)
		status(t, response, http.StatusOK)
		if got := decode[identity.User](t, response); got != account {
			t.Fatalf("account changed for %s", account.Username)
		}
		assertSubject(b, issueAccountToken(t, b), account)
	}

	status(t, adminBrowser.request(http.MethodGet, "/api/projects/"+other.ID, "", "", nil), http.StatusOK)
	status(t, memberBrowser.request(http.MethodGet, "/api/projects/"+other.ID, "", "", nil), http.StatusNotFound)
	offered := memberBrowser.request(http.MethodGet, "/api/project-invitations", "", "", nil)
	status(t, offered, http.StatusOK)
	if invitations := decode[[]projects.Invitation](t, offered); len(invitations) != 1 || invitations[0] != pending {
		t.Fatal("pending invitation changed")
	}
	response = adminBrowser.request(http.MethodGet, artifact.DownloadURL, "", "", nil)
	status(t, response, http.StatusOK)
	if response.Body.String() != payload {
		t.Fatal("file content changed after restart")
	}
	status(t, adminBrowser.request(http.MethodGet, artifact.VersionDownloadURL, "", "", nil), http.StatusOK)
	status(t, newBrowser(after.handler).request(http.MethodGet, "/publications/"+publication.ID, "", "", nil), http.StatusOK)
	response = adminBrowser.request(http.MethodGet, pageAPI, "", "", nil)
	status(t, response, http.StatusOK)
	status(t, adminBrowser.request(http.MethodPut, pageAPI, "application/json", `{"title":"Edited after migration","content":"Notes"}`,
		pageWriteHeaders(adminBrowser, response.Header().Get("ETag"))), http.StatusNoContent)
	status(t, adminBrowser.request(http.MethodDelete, projectAPI+"/members/"+formerAdmin.ID, "", "",
		pageWriteHeaders(adminBrowser, "")), http.StatusForbidden)
}

func issueAccountToken(t *testing.T, b *browser) string {
	t.Helper()
	verifier := identity.RandomToken()
	params := url.Values{
		"client_id": {"public"}, "redirect_uri": {callback}, "response_type": {"code"}, "scope": {"openid profile"},
		"code_challenge_method": {"S256"}, "code_challenge": {oidc.NewSHACodeChallenge(verifier)},
	}
	start := b.request(http.MethodGet, "/authorize?"+params.Encode(), "", "", nil)
	status(t, start, http.StatusFound)
	approved := b.request(http.MethodGet, start.Header().Get("Location"), "", "", nil)
	status(t, approved, http.StatusSeeOther)
	redirected := b.request(http.MethodGet, approved.Header().Get("Location"), "", "", nil)
	status(t, redirected, http.StatusFound)
	target, err := url.Parse(redirected.Header().Get("Location"))
	if err != nil {
		t.Fatal(err)
	}
	exchange := b.form("/oauth/token", url.Values{
		"client_id": {"public"}, "redirect_uri": {callback}, "grant_type": {"authorization_code"},
		"code": {target.Query().Get("code")}, "code_verifier": {verifier},
	})
	status(t, exchange, http.StatusOK)
	return decode[oidc.AccessTokenResponse](t, exchange).AccessToken
}
