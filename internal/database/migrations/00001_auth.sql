-- +goose Up
CREATE TABLE users (
    id text PRIMARY KEY,
    username text NOT NULL UNIQUE,
    password_hash text NOT NULL
);

CREATE TABLE user_roles (
    user_id text PRIMARY KEY REFERENCES users(id) ON DELETE CASCADE,
    role text NOT NULL CHECK (role IN ('admin', 'member'))
);

CREATE TABLE sessions (
    id text PRIMARY KEY,
    user_id text NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    authenticated_at timestamptz NOT NULL DEFAULT now(),
    expires_at timestamptz NOT NULL
);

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

CREATE TABLE oidc_access_tokens (
    id text PRIMARY KEY,
    session_id text NOT NULL REFERENCES sessions(id) ON DELETE CASCADE,
    client_id text NOT NULL,
    scopes text[] NOT NULL,
    expires_at timestamptz NOT NULL
);

CREATE INDEX oidc_requests_session_idx ON oidc_requests(session_id);
CREATE INDEX oidc_access_tokens_session_idx ON oidc_access_tokens(session_id);

CREATE TABLE oidc_keys (
    singleton boolean PRIMARY KEY CHECK (singleton),
    signing_key bytea NOT NULL,
    token_key bytea NOT NULL CHECK (length(token_key) = 32)
);

-- +goose Down
DROP TABLE oidc_keys, oidc_access_tokens, oidc_requests, sessions, user_roles, users;
