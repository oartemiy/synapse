package database

import (
	"context"
	"crypto/rand"
	"database/sql"
	"io/fs"
	"os"
	"regexp"
	"testing"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/stdlib"
	"github.com/pressly/goose/v3"
)

func migrationTestDatabase(t *testing.T) (*sql.DB, *goose.Provider) {
	t.Helper()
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
	return conn, provider
}

func TestUserIdentitySchema(t *testing.T) {
	conn, provider := migrationTestDatabase(t)
	ctx := t.Context()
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

	if _, err := provider.Up(ctx); err != nil {
		t.Fatal(err)
	}
	assertGeneratedIdentity()

	if _, err := provider.DownTo(ctx, 0); err != nil {
		t.Fatal(err)
	}
	if _, err := provider.Up(ctx); err != nil {
		t.Fatal(err)
	}
	assertGeneratedIdentity()
}
