-- +goose Up
CREATE TABLE project_invitations (
    id text PRIMARY KEY,
    project_id text NOT NULL REFERENCES projects(id) ON DELETE CASCADE,
    invitee_id text NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    created_at timestamptz NOT NULL DEFAULT now(),
    UNIQUE (project_id, invitee_id)
);

CREATE INDEX project_invitations_invitee_idx ON project_invitations(invitee_id);

-- +goose Down
DROP TABLE project_invitations;
