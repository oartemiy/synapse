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
	applied, err = provider.Up(ctx)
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

	if _, err := provider.DownTo(ctx, 0); err != nil {
		t.Fatal(err)
	}
	if _, err := provider.Up(ctx); err != nil {
		t.Fatal(err)
	}
	assertGeneratedIdentity()
}
