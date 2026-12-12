package database

import (
	"context"
	"crypto/rand"
	"io/fs"
	"os"
	"regexp"
	"strings"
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

	applied, err := provider.UpTo(ctx, 1)
	if err != nil {
		t.Fatal(err)
	}
	if len(applied) != 1 || applied[0].Source.Version != 1 {
		t.Fatalf("expected only the initial schema migration, applied %v", applied)
	}
	assertGeneratedIdentity()

	var pageID string
	if err := conn.QueryRowContext(ctx, `WITH project AS (
		INSERT INTO projects (name, owner_id)
		SELECT 'Research', id FROM users WHERE username = 'new_member'
		RETURNING id
	)
	INSERT INTO pages (project_id, title, content)
	SELECT id, 'Existing notes', 'Text before migration' FROM project
	RETURNING id::text`).Scan(&pageID); err != nil {
		t.Fatal(err)
	}
	applied, err = provider.UpTo(ctx, 2)
	if err != nil {
		t.Fatal(err)
	}
	if len(applied) != 1 || applied[0].Source.Version != 2 {
		t.Fatalf("expected the page revision migration, applied %v", applied)
	}
	var revision int64
	var title, content string
	if err := conn.QueryRowContext(ctx, "SELECT revision, title, content FROM pages WHERE id = $1", pageID).
		Scan(&revision, &title, &content); err != nil {
		t.Fatal(err)
	}
	if revision != 1 || title != "Existing notes" || content != "Text before migration" {
		t.Fatalf("migration changed the existing page: revision=%d title=%q content=%q", revision, title, content)
	}

	if _, err := conn.ExecContext(ctx, "UPDATE pages SET revision = 5 WHERE id = $1", pageID); err != nil {
		t.Fatal(err)
	}
	applied, err = provider.UpTo(ctx, 3)
	if err != nil {
		t.Fatal(err)
	}
	if len(applied) != 1 || applied[0].Source.Version != 3 {
		t.Fatalf("expected the artifacts migration, applied %v", applied)
	}
	if err := conn.QueryRowContext(ctx, "SELECT revision, title, content FROM pages WHERE id = $1", pageID).
		Scan(&revision, &title, &content); err != nil {
		t.Fatal(err)
	}
	if revision != 5 || title != "Existing notes" || content != "Text before migration" {
		t.Fatalf("artifact migration changed the existing page: revision=%d title=%q content=%q", revision, title, content)
	}

	var artifactID string
	if err := conn.QueryRowContext(ctx, `WITH connection AS (
		INSERT INTO project_storage_connections (project_id, backend_key, label, class)
		SELECT project_id, 'local', 'Local', 'hot' FROM pages WHERE id = $1
		RETURNING project_id, id
	), artifact AS (
		INSERT INTO artifacts (project_id, storage_id, object_key, filename, size_bytes, sha256, created_by, upload_key, request_fingerprint)
		SELECT c.project_id, c.id, 'existing/object', 'old.csv', 10, decode(repeat('aa', 32), 'hex'),
			p.owner_id, uuidv7(), decode(repeat('bb', 32), 'hex')
		FROM connection c JOIN projects p ON p.id = c.project_id
		RETURNING id, project_id
	)
	INSERT INTO page_artifacts(project_id, page_id, artifact_id)
	SELECT project_id, $1, id FROM artifact RETURNING artifact_id::text`, pageID).Scan(&artifactID); err != nil {
		t.Fatal(err)
	}
	applied, err = provider.UpTo(ctx, 4)
	if err != nil || len(applied) != 1 || applied[0].Source.Version != 4 {
		t.Fatalf("expected the artifact versions migration, applied %v: %v", applied, err)
	}
	var versionID, objectKey, digest, fingerprint string
	var size, version int64
	if err := conn.QueryRowContext(ctx, `SELECT v.id::text, v.version_number, v.object_key, v.size_bytes,
		encode(v.sha256, 'hex'), encode(v.request_fingerprint, 'hex')
		FROM artifact_versions v JOIN page_artifacts pa ON (pa.project_id, pa.artifact_id) = (v.project_id, v.artifact_id)
		WHERE pa.page_id = $1 AND pa.artifact_id = $2`, pageID, artifactID).
		Scan(&versionID, &version, &objectKey, &size, &digest, &fingerprint); err != nil {
		t.Fatal(err)
	}
	if versionID != artifactID || version != 1 || objectKey != "existing/object" || size != 10 ||
		digest != strings.Repeat("aa", 32) || fingerprint != strings.Repeat("bb", 32) {
		t.Fatal("version migration did not preserve the original attachment and upload metadata")
	}

	applied, err = provider.UpTo(ctx, 5)
	if err != nil || len(applied) != 1 || applied[0].Source.Version != 5 {
		t.Fatalf("expected the publications migration, applied %v: %v", applied, err)
	}
	var existing bool
	if err := conn.QueryRowContext(ctx, `SELECT EXISTS (
		SELECT 1 FROM page_artifacts a JOIN artifact_versions v USING (project_id, artifact_id)
		WHERE a.page_id = $1 AND v.id = $2
	)`, pageID, versionID).Scan(&existing); err != nil || !existing {
		t.Fatalf("publications migration did not preserve the existing version and attachment: %v", err)
	}

	var publicationID string
	if err := conn.QueryRowContext(ctx, `INSERT INTO project_publications (project_id, title, published_by)
		SELECT p.id, p.name, p.owner_id FROM projects p JOIN pages ON pages.project_id = p.id WHERE pages.id = $1
		RETURNING id::text`, pageID).Scan(&publicationID); err != nil {
		t.Fatal(err)
	}
	applied, err = provider.UpTo(ctx, 6)
	if err != nil || len(applied) != 1 || applied[0].Source.Version != 6 {
		t.Fatalf("expected the publication revocation migration, applied %v: %v", applied, err)
	}
	var active bool
	if err := conn.QueryRowContext(ctx, `SELECT revoked_at IS NULL FROM project_publications WHERE id = $1`, publicationID).Scan(&active); err != nil || !active {
		t.Fatalf("revocation migration did not preserve an existing active publication: %v", err)
	}
	if _, err := conn.ExecContext(ctx, "UPDATE project_publications SET revoked_at = now() WHERE id = $1", publicationID); err != nil {
		t.Fatal(err)
	}
	if _, err := provider.DownTo(ctx, 5); err == nil || !strings.Contains(err.Error(), "cannot downgrade with revoked publications") {
		t.Fatalf("expected downgrade to preserve revoked publications: %v", err)
	}
	applied, err = provider.Up(ctx)
	if err != nil || len(applied) != 2 || applied[0].Source.Version != 7 || applied[1].Source.Version != 8 {
		t.Fatalf("expected the active publications and account migrations, applied %v: %v", applied, err)
	}
	if err := conn.QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM active_publications WHERE id = $1)`, publicationID).Scan(&active); err != nil || active {
		t.Fatalf("active view exposed a publication revoked before its creation: %v", err)
	}
	if _, err := conn.ExecContext(ctx, "DELETE FROM project_publications WHERE id = $1", publicationID); err != nil {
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
