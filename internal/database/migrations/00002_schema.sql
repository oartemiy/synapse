-- +goose Up

-- Complete schema for PostgreSQL 18.

-- Accounts, portal roles and sessions.
CREATE TABLE IF NOT EXISTS users (
    id uuid PRIMARY KEY DEFAULT uuidv7(),
    username text NOT NULL UNIQUE,
    password_hash text NOT NULL
);

CREATE TABLE IF NOT EXISTS user_roles (
    user_id uuid PRIMARY KEY REFERENCES users(id) ON DELETE CASCADE,
    role text NOT NULL CHECK (role IN ('admin', 'member'))
);

CREATE TABLE IF NOT EXISTS sessions (
    id text PRIMARY KEY,
    user_id uuid NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    authenticated_at timestamptz NOT NULL DEFAULT now(),
    expires_at timestamptz NOT NULL
);

-- OIDC requests, access tokens and persistent provider keys.
CREATE TABLE IF NOT EXISTS oidc_requests (
    id text PRIMARY KEY,
    browser_id text NOT NULL,
    request jsonb NOT NULL,
    expires_at timestamptz NOT NULL,
    session_id text REFERENCES sessions(id) ON DELETE CASCADE,
    code_hash text UNIQUE,
    code_expires_at timestamptz,
    consumed boolean NOT NULL DEFAULT false
);

CREATE INDEX IF NOT EXISTS oidc_requests_session_idx ON oidc_requests(session_id);

CREATE TABLE IF NOT EXISTS oidc_access_tokens (
    id text PRIMARY KEY,
    session_id text NOT NULL REFERENCES sessions(id) ON DELETE CASCADE,
    client_id text NOT NULL,
    scopes text[] NOT NULL,
    expires_at timestamptz NOT NULL,
    resource text NOT NULL DEFAULT ''
);

CREATE INDEX IF NOT EXISTS oidc_access_tokens_session_idx ON oidc_access_tokens(session_id);

CREATE TABLE IF NOT EXISTS oidc_keys (
    singleton boolean PRIMARY KEY CHECK (singleton),
    signing_key bytea NOT NULL,
    token_key bytea NOT NULL CHECK (length(token_key) = 32)
);

-- Projects, membership and pending invitations.
CREATE TABLE IF NOT EXISTS projects (
    id uuid PRIMARY KEY DEFAULT uuidv7(),
    name text NOT NULL CHECK (char_length(name) BETWEEN 1 AND 120),
    owner_id uuid NOT NULL REFERENCES users(id),
    created_at timestamptz NOT NULL DEFAULT now()
);

CREATE INDEX IF NOT EXISTS projects_owner_idx ON projects(owner_id);

CREATE TABLE IF NOT EXISTS project_memberships (
    project_id uuid NOT NULL REFERENCES projects(id) ON DELETE CASCADE,
    user_id uuid NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    role text NOT NULL CHECK (role IN ('viewer', 'editor')),
    PRIMARY KEY (project_id, user_id)
);

CREATE INDEX IF NOT EXISTS project_memberships_user_idx ON project_memberships(user_id, project_id);

CREATE TABLE IF NOT EXISTS project_invitations (
    id uuid PRIMARY KEY DEFAULT uuidv7(),
    project_id uuid NOT NULL REFERENCES projects(id) ON DELETE CASCADE,
    invitee_id uuid NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    created_at timestamptz NOT NULL DEFAULT now(),
    role text NOT NULL DEFAULT 'viewer' CHECK (role IN ('viewer', 'editor')),
    UNIQUE (project_id, invitee_id)
);

CREATE INDEX IF NOT EXISTS project_invitations_invitee_idx ON project_invitations(invitee_id);

-- Private pages inherit access from their project.
CREATE TABLE pages (
    id uuid PRIMARY KEY DEFAULT uuidv7(),
    project_id uuid NOT NULL REFERENCES projects(id) ON DELETE CASCADE,
    title text NOT NULL,
    content text NOT NULL
);

CREATE INDEX pages_project_idx ON pages(project_id);

-- Upgrade installations initialized with the previous version 1.
-- +goose StatementBegin
DO $$
BEGIN
    IF EXISTS (
        SELECT 1
        FROM information_schema.columns
        WHERE table_schema = current_schema()
            AND table_name = 'project_memberships'
            AND column_name = 'permission'
    ) THEN
        ALTER TABLE project_memberships DROP CONSTRAINT project_memberships_permission_check;
        ALTER TABLE project_memberships RENAME COLUMN permission TO role;
        UPDATE project_memberships SET role = 'viewer' WHERE role = 'read';
        ALTER TABLE project_memberships
            ADD CONSTRAINT project_memberships_role_check CHECK (role IN ('viewer', 'editor'));

        ALTER TABLE project_invitations
            ADD COLUMN role text NOT NULL DEFAULT 'viewer' CHECK (role IN ('viewer', 'editor'));
    END IF;
END;
$$;
-- +goose StatementEnd

-- +goose Down
DROP TABLE pages;

-- On a database upgraded from version 1, restore that schema.
-- +goose StatementBegin
DO $$
BEGIN
    IF EXISTS (SELECT 1 FROM goose_db_version WHERE version_id = 1 AND is_applied) THEN
        ALTER TABLE project_invitations DROP COLUMN role;
        ALTER TABLE project_memberships DROP CONSTRAINT project_memberships_role_check;
        UPDATE project_memberships SET role = 'read';
        ALTER TABLE project_memberships RENAME COLUMN role TO permission;
        ALTER TABLE project_memberships
            ADD CONSTRAINT project_memberships_permission_check CHECK (permission IN ('read'));
    ELSE
        DROP TABLE project_invitations;
        DROP TABLE project_memberships;
        DROP TABLE projects;
        DROP TABLE oidc_keys;
        DROP TABLE oidc_access_tokens;
        DROP TABLE oidc_requests;
        DROP TABLE sessions;
        DROP TABLE user_roles;
        DROP TABLE users;
    END IF;
END;
$$;
-- +goose StatementEnd
