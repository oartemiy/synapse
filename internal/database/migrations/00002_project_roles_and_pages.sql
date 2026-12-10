-- +goose Up
ALTER TABLE project_memberships DROP CONSTRAINT project_memberships_permission_check;
ALTER TABLE project_memberships RENAME COLUMN permission TO role;
UPDATE project_memberships SET role = 'viewer' WHERE role = 'read';
ALTER TABLE project_memberships
    ADD CONSTRAINT project_memberships_role_check CHECK (role IN ('viewer', 'editor'));

ALTER TABLE project_invitations
    ADD COLUMN role text NOT NULL DEFAULT 'viewer' CHECK (role IN ('viewer', 'editor'));

CREATE TABLE pages (
    id uuid PRIMARY KEY DEFAULT uuidv7(),
    project_id uuid NOT NULL REFERENCES projects(id) ON DELETE CASCADE,
    title text NOT NULL,
    content text NOT NULL
);

CREATE INDEX pages_project_idx ON pages(project_id);

-- +goose Down
DROP TABLE pages;
ALTER TABLE project_invitations DROP COLUMN role;
ALTER TABLE project_memberships DROP CONSTRAINT project_memberships_role_check;
UPDATE project_memberships SET role = 'read';
ALTER TABLE project_memberships RENAME COLUMN role TO permission;
ALTER TABLE project_memberships
    ADD CONSTRAINT project_memberships_permission_check CHECK (permission IN ('read'));
