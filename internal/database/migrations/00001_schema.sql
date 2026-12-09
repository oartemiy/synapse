-- +goose Up

-- Accounts, portal roles and sessions.
CREATE TABLE users (
    id integer GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    -- Use UUIDv7 for public IDs. The OIDC subject is encoded without hyphens.
    subject text NOT NULL UNIQUE DEFAULT replace(uuidv7()::text, '-', ''),
    username text NOT NULL UNIQUE,
    password_hash text NOT NULL
);

CREATE TABLE user_roles (
    user_id integer PRIMARY KEY REFERENCES users(id) ON DELETE CASCADE,
    role text NOT NULL CHECK (role IN ('admin', 'member'))
);

CREATE TABLE sessions (
    id text PRIMARY KEY,
    user_id integer NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    authenticated_at timestamptz NOT NULL DEFAULT now(),
    expires_at timestamptz NOT NULL
);

-- OIDC requests, access tokens and persistent provider keys.
CREATE TABLE oidc_requests (
    id text PRIMARY KEY,
    browser_id text NOT NULL,
    request jsonb NOT NULL,
    expires_at timestamptz NOT NULL,
    session_id text REFERENCES sessions(id) ON DELETE CASCADE,
    code_hash text UNIQUE,
    code_expires_at timestamptz,
    consumed boolean NOT NULL DEFAULT false
);

CREATE INDEX oidc_requests_session_idx ON oidc_requests(session_id);

CREATE TABLE oidc_access_tokens (
    id text PRIMARY KEY,
    session_id text NOT NULL REFERENCES sessions(id) ON DELETE CASCADE,
    client_id text NOT NULL,
    scopes text[] NOT NULL,
    expires_at timestamptz NOT NULL,
    resource text NOT NULL DEFAULT ''
);

CREATE INDEX oidc_access_tokens_session_idx ON oidc_access_tokens(session_id);

CREATE TABLE oidc_keys (
    singleton boolean PRIMARY KEY CHECK (singleton),
    signing_key bytea NOT NULL,
    token_key bytea NOT NULL CHECK (length(token_key) = 32)
);

-- Projects, membership and pending invitations.
CREATE TABLE projects (
    id text PRIMARY KEY,
    name text NOT NULL CHECK (char_length(name) BETWEEN 1 AND 120),
    owner_id integer NOT NULL REFERENCES users(id),
    created_at timestamptz NOT NULL DEFAULT now()
);

CREATE INDEX projects_owner_idx ON projects(owner_id);

CREATE TABLE project_memberships (
    project_id text NOT NULL REFERENCES projects(id) ON DELETE CASCADE,
    user_id integer NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    permission text NOT NULL CHECK (permission IN ('read')),
    PRIMARY KEY (project_id, user_id)
);

CREATE INDEX project_memberships_user_idx ON project_memberships(user_id, project_id);

CREATE TABLE project_invitations (
    id text PRIMARY KEY,
    project_id text NOT NULL REFERENCES projects(id) ON DELETE CASCADE,
    invitee_id integer NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    created_at timestamptz NOT NULL DEFAULT now(),
    UNIQUE (project_id, invitee_id)
);

CREATE INDEX project_invitations_invitee_idx ON project_invitations(invitee_id);

-- +goose Down
DROP TABLE project_invitations;
DROP TABLE project_memberships;
DROP TABLE projects;
DROP TABLE oidc_keys;
DROP TABLE oidc_access_tokens;
DROP TABLE oidc_requests;
DROP TABLE sessions;
DROP TABLE user_roles;
DROP TABLE users;
