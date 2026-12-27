package database

import (
	"context"
	"crypto/rand"
	"io/fs"
	"os"
	"regexp"
	"testing"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/stdlib"
	"github.com/pressly/goose/v3"
)

func TestSchemaMigrations(t *testing.T) {
	dsn := os.Getenv("SYNAPSE_TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("set SYNAPSE_TEST_DATABASE_URL to run PostgreSQL integration tests")
	}
	ctx := t.Context()
	cfg, err := pgx.ParseConfig(dsn)
	if err != nil {
		t.Fatal(err)
	}
	base := stdlib.OpenDB(*cfg)
	t.Cleanup(func() { _ = base.Close() })
	schema := "synapse_user_identity_" + rand.Text()
	quoted := pgx.Identifier{schema}.Sanitize()
	if _, err := base.ExecContext(ctx, "CREATE SCHEMA "+quoted); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if _, err := base.ExecContext(context.Background(), "DROP SCHEMA "+quoted+" CASCADE"); err != nil {
			t.Error(err)
		}
	})

	cfg.RuntimeParams["search_path"] = quoted
	conn := stdlib.OpenDB(*cfg)
	t.Cleanup(func() { _ = conn.Close() })
	files, err := fs.Sub(migrations, "migrations")
	if err != nil {
		t.Fatal(err)
	}
	provider, err := goose.NewProvider(goose.DialectPostgres, conn, files)
	if err != nil {
		t.Fatal(err)
	}

	assertGeneratedIdentity := func() {
		t.Helper()
		var id string
		var version int
		if err := conn.QueryRowContext(ctx, `INSERT INTO users (username, password_hash)
			VALUES ('new_member', 'hash') RETURNING id::text, uuid_extract_version(id)`).Scan(&id, &version); err != nil {
			t.Fatal(err)
		}
		if version != 7 || !regexp.MustCompile(`^[0-9a-f]{8}-[0-9a-f]{4}-7[0-9a-f]{3}-[89ab][0-9a-f]{3}-[0-9a-f]{12}$`).MatchString(id) {
			t.Fatalf("invalid generated identity: %q (UUID version %d)", id, version)
		}
	}

	applied, err := provider.Up(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(applied) != 7 || applied[6].Source.Version != 9 || applied[0].Source.Version != 1 || applied[1].Source.Version != 2 || applied[2].Source.Version != 3 || applied[3].Source.Version != 4 || applied[4].Source.Version != 5 || applied[5].Source.Version != 6 {
		t.Fatalf("expected baseline, permissions, activity, comments, search guest link and GitLab migrations, applied %v", applied)
	}
	assertGeneratedIdentity()

	var rolesAbsent bool
	if err := conn.QueryRowContext(ctx, "SELECT to_regclass('user_roles') IS NULL").Scan(&rolesAbsent); err != nil || !rolesAbsent {
		t.Fatalf("unexpected portal roles table: %v", err)
	}
	var revision int64
	if err := conn.QueryRowContext(ctx, `WITH project AS (
		INSERT INTO projects (name, owner_id)
		SELECT 'Research', id FROM users WHERE username = 'new_member'
		RETURNING id
	)
	INSERT INTO pages (project_id, title, content)
	SELECT id, 'Notes', 'Text' FROM project RETURNING revision`).Scan(&revision); err != nil || revision != 1 {
		t.Fatalf("initial page revision = %d: %v", revision, err)
	}

	var publicationID string
	if err := conn.QueryRowContext(ctx, `INSERT INTO project_publications (project_id, title, published_by)
		SELECT p.id, p.name, p.owner_id FROM projects p
		RETURNING id::text`).Scan(&publicationID); err != nil {
		t.Fatal(err)
	}
	var active bool
	const visible = "SELECT EXISTS (SELECT 1 FROM active_publications WHERE id = $1)"
	if err := conn.QueryRowContext(ctx, visible, publicationID).Scan(&active); err != nil || !active {
		t.Fatalf("new publication missing from active view: %v", err)
	}
	if _, err := conn.ExecContext(ctx, "UPDATE project_publications SET revoked_at = now() WHERE id = $1", publicationID); err != nil {
		t.Fatal(err)
	}
	if err := conn.QueryRowContext(ctx, visible, publicationID).Scan(&active); err != nil || active {
		t.Fatalf("active view exposed revoked publication: %v", err)
	}

	// Exercise the real 2 -> 3 transition with data, without using newer application queries.
	if _, err := provider.DownTo(ctx, 2); err != nil {
		t.Fatal(err)
	}
	if _, err := conn.ExecContext(ctx, `
        INSERT INTO users(username,password_hash) VALUES ('existing_reader','hash');
        INSERT INTO project_memberships SELECT p.id,u.id,'viewer' FROM projects p,users u WHERE u.username='existing_reader';
        INSERT INTO artifacts(project_id, display_name,description) SELECT id,'Existing','Notes' FROM projects;
        INSERT INTO artifact_permissions SELECT a.project_id,a.id,m.user_id,'deny'
            FROM artifacts a JOIN project_memberships m ON m.project_id=a.project_id;
    `); err != nil {
		t.Fatal(err)
	}
	if applied, err := provider.UpTo(ctx, 3); err != nil || len(applied) != 1 || applied[0].Source.Version != 3 {
		t.Fatalf("upgrade from 2: %v, %v", applied, err)
	}
	if applied, err := provider.UpTo(ctx, 3); err != nil || len(applied) != 0 {
		t.Fatalf("repeated migration: %v, %v", applied, err)
	}
	var intact bool
	if err := conn.QueryRowContext(ctx, `SELECT NOT EXISTS (SELECT FROM project_events) AND EXISTS (
        SELECT FROM artifacts a JOIN artifact_permissions ap ON ap.artifact_id=a.id
        WHERE a.deleted_at IS NULL AND display_name='Existing' AND description='Notes' AND ap.access='deny')`).Scan(&intact); err != nil || !intact {
		t.Fatalf("version 2 data changed: %v", err)
	}
	if _, err := conn.ExecContext(ctx, `INSERT INTO project_events(project_id,actor_id,kind,artifact_id)
        SELECT a.project_id,p.owner_id,'artifact.details_updated',a.id FROM artifacts a JOIN projects p ON a.project_id=p.id; UPDATE artifacts SET deleted_at=now()`); err != nil {
		t.Fatal(err)
	}
	if applied, err := provider.UpTo(ctx, 4); err != nil || len(applied) != 1 || applied[0].Source.Version != 4 {
		t.Fatalf("upgrade from 3: %v %v", applied, err)
	}
	if _, err := conn.ExecContext(ctx, `INSERT INTO comments (project_id,page_id,revision,author_id,body,request_id)
        SELECT p.id,pg.id,pg.revision,p.owner_id,'note',gen_random_uuid() FROM projects p JOIN pages pg ON pg.project_id=p.id`); err != nil {
		t.Fatal(err)
	}
	if applied, err := provider.UpTo(ctx, 5); err != nil || len(applied) != 1 || applied[0].Source.Version != 5 {
		t.Fatalf("upgrade from 4: %v %v", applied, err)
	}
	if err := conn.QueryRowContext(ctx, `SELECT to_regclass('pages_title_search_idx') IS NOT NULL
        AND to_regclass('pages_content_search_idx') IS NOT NULL AND to_regclass('artifacts_name_search_idx') IS NOT NULL
        AND to_regclass('versions_filename_search_idx') IS NOT NULL AND EXISTS (SELECT FROM comments WHERE body='note')`).Scan(&intact); err != nil || !intact {
		t.Fatalf("missing search indexes or existing comment: %v", err)
	}
	if applied, err := provider.Up(ctx); err != nil || len(applied) != 2 || applied[0].Source.Version != 6 || applied[1].Source.Version != 9 {
		t.Fatalf("upgrade from 5: %v %v", applied, err)
	}
	if _, err := conn.ExecContext(ctx, `INSERT INTO guest_links (project_id,page_id,source_revision,title,content,created_by,request_id,secret_hash,expires_at)
        SELECT p.project_id,p.id,p.revision,p.title,p.content,pr.owner_id,uuidv7(),repeat('a',64),statement_timestamp()+interval '1 hour'
        FROM pages p JOIN projects pr ON pr.id=p.project_id`); err != nil {
		t.Fatal(err)
	}
	if _, err := provider.DownTo(ctx, 5); err == nil {
		t.Fatal("down migration discarded guest links")
	}
	if _, err := conn.ExecContext(ctx, "DELETE FROM guest_links"); err != nil {
		t.Fatal(err)
	}
	if applied, err := provider.Up(ctx); err != nil || len(applied) != 1 || applied[0].Source.Version != 9 {
		t.Fatalf("repeat 6: %v %v", applied, err)
	}
	if _, err := provider.DownTo(ctx, 4); err != nil {
		t.Fatal(err)
	}
	if _, err := provider.DownTo(ctx, 3); err == nil {
		t.Fatal("down migration discarded comments")
	}
	if err := conn.QueryRowContext(ctx, "SELECT EXISTS (SELECT FROM comments WHERE body='note') AND EXISTS (SELECT FROM project_events) AND EXISTS (SELECT FROM artifacts WHERE deleted_at IS NOT NULL)").Scan(&intact); err != nil || !intact {
		t.Fatalf("history missing: %v", err)
	}
	if _, err := conn.ExecContext(ctx, "DELETE FROM comments; UPDATE artifacts SET deleted_at=NULL"); err != nil {
		t.Fatal(err)
	}
	if _, err := provider.DownTo(ctx, 3); err != nil {
		t.Fatal(err)
	}
	if _, err := provider.DownTo(ctx, 2); err == nil {
		t.Fatal("down migration discarded history")
	}
	if _, err := conn.ExecContext(ctx, "DELETE FROM project_events"); err != nil {
		t.Fatal(err)
	}
	if _, err := provider.DownTo(ctx, 0); err != nil {
		t.Fatal(err)
	}
	if _, err := provider.Up(ctx); err != nil {
		t.Fatal(err)
	}
	assertGeneratedIdentity()
}
