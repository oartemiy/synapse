package database

import "testing"

func TestProjectRolesMigration(t *testing.T) {
	conn, provider := migrationTestDatabase(t)
	ctx := t.Context()
	if _, err := provider.UpTo(ctx, 1); err != nil {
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
	if _, err := provider.UpTo(ctx, 2); err != nil {
		t.Fatal(err)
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
}
