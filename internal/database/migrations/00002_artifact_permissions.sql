-- +goose Up
ALTER TABLE artifacts
    ADD COLUMN display_name text NOT NULL DEFAULT '' CHECK (char_length(display_name) <= 255),
    ADD COLUMN description text NOT NULL DEFAULT '' CHECK (char_length(description) <= 4000);

CREATE TABLE artifact_permissions (
    project_id uuid NOT NULL,
    artifact_id uuid NOT NULL,
    user_id uuid NOT NULL,
    access text NOT NULL CHECK (access IN ('view', 'edit', 'deny')),
    PRIMARY KEY (project_id, artifact_id, user_id),
    FOREIGN KEY (project_id, artifact_id) REFERENCES artifacts(project_id, id) ON DELETE CASCADE,
    FOREIGN KEY (project_id, user_id) REFERENCES project_memberships(project_id, user_id) ON DELETE CASCADE
);
CREATE INDEX artifact_permissions_member_idx ON artifact_permissions (project_id, user_id);

-- +goose Down
DROP TABLE artifact_permissions;
ALTER TABLE artifacts DROP COLUMN display_name, DROP COLUMN description;
