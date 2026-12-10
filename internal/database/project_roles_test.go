package database

import (
	"database/sql"
	"os"
	"testing"

	"github.com/pressly/goose/v3"
)

func TestProjectRolesMigration(t *testing.T) {
	conn, provider := migrationTestDatabase(t)
	ctx := t.Context()
	legacy := legacyMigrationProvider(t, conn)
	if _, err := legacy.UpTo(ctx, 1); err != nil {
		t.Fatal(err)
	}
	if _, err := conn.ExecContext(ctx, `
		INSERT INTO users (username, password_hash) VALUES ('owner', 'hash'), ('reader', 'hash'), ('invitee', 'hash');
		INSERT INTO projects (name, owner_id) SELECT 'Legacy project', id FROM users WHERE username = 'owner';
		INSERT INTO project_memberships (project_id, user_id, permission)
		    SELECT projects.id, users.id, 'read' FROM projects CROSS JOIN users WHERE username = 'reader';
		INSERT INTO project_invitations (project_id, invitee_id)
		    SELECT projects.id, users.id FROM projects CROSS JOIN users WHERE username = 'invitee'
	`); err != nil {
		t.Fatal(err)
	}
	applied, err := provider.Up(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(applied) != 1 || applied[0].Source.Version != 2 {
		t.Fatalf("expected only the combined migration, applied %v", applied)
	}
	var memberRole, invitationRole string
	if err := conn.QueryRowContext(ctx, `
		SELECT m.role, i.role
		FROM projects p
		JOIN project_memberships m ON m.project_id = p.id
		JOIN users reader ON m.user_id = reader.id
		JOIN project_invitations i ON i.project_id = p.id
		JOIN users invitee ON i.invitee_id = invitee.id
		WHERE p.name = 'Legacy project' AND reader.username = 'reader' AND invitee.username = 'invitee'
	`).Scan(&memberRole, &invitationRole); err != nil {
		t.Fatal(err)
	}
	if memberRole != "viewer" || invitationRole != "viewer" {
		t.Fatalf("migration assigned membership %q and invitation %q, want viewer for both", memberRole, invitationRole)
	}

	if _, err := provider.DownTo(ctx, 1); err != nil {
		t.Fatal(err)
	}
	var permission string
	if err := conn.QueryRowContext(ctx, "SELECT permission FROM project_memberships").Scan(&permission); err != nil {
		t.Fatal(err)
	}
	if permission != "read" {
		t.Fatalf("rollback restored permission %q, want read", permission)
	}
}

func TestCombinedSchemaKeepsAppliedVersion(t *testing.T) {
	conn, provider := migrationTestDatabase(t)
	ctx := t.Context()
	if _, err := legacyMigrationProvider(t, conn).Up(ctx); err != nil {
		t.Fatal(err)
	}

	var pageID string
	if err := conn.QueryRowContext(ctx, `
		WITH owner AS (
		    INSERT INTO users (username, password_hash) VALUES ('owner', 'hash') RETURNING id
		), project AS (
		    INSERT INTO projects (name, owner_id) SELECT 'Existing project', id FROM owner RETURNING id
		)
		INSERT INTO pages (project_id, title, content)
		    SELECT id, 'Notes', 'Existing content' FROM project RETURNING id::text
	`).Scan(&pageID); err != nil {
		t.Fatal(err)
	}

	applied, err := provider.Up(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(applied) != 0 {
		t.Fatalf("already applied version 2 should be skipped, applied %v", applied)
	}
	var content string
	if err := conn.QueryRowContext(ctx, "SELECT content FROM pages WHERE id = $1::text::uuid", pageID).Scan(&content); err != nil {
		t.Fatal(err)
	}
	if content != "Existing content" {
		t.Fatalf("existing page content changed to %q", content)
	}
}

func legacyMigrationProvider(t *testing.T, conn *sql.DB) *goose.Provider {
	t.Helper()
	provider, err := goose.NewProvider(goose.DialectPostgres, conn, os.DirFS("testdata/legacy"))
	if err != nil {
		t.Fatal(err)
	}
	return provider
}
