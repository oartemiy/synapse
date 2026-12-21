-- +goose Up

-- Complete schema for PostgreSQL 18.

-- Accounts and sessions.
CREATE TABLE users (
    id uuid PRIMARY KEY DEFAULT uuidv7(),
    username text NOT NULL UNIQUE,
    password_hash text NOT NULL
);

CREATE TABLE sessions (
    id text PRIMARY KEY,
    user_id uuid NOT NULL REFERENCES users(id) ON DELETE CASCADE,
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
    id uuid PRIMARY KEY DEFAULT uuidv7(),
    name text NOT NULL CHECK (char_length(name) BETWEEN 1 AND 120),
    owner_id uuid NOT NULL REFERENCES users(id),
    created_at timestamptz NOT NULL DEFAULT now()
);

CREATE INDEX projects_owner_idx ON projects(owner_id);

CREATE TABLE project_memberships (
    project_id uuid NOT NULL REFERENCES projects(id) ON DELETE CASCADE,
    user_id uuid NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    role text NOT NULL CHECK (role IN ('viewer', 'editor')),
    PRIMARY KEY (project_id, user_id)
);

CREATE INDEX project_memberships_user_idx ON project_memberships(user_id, project_id);

CREATE TABLE project_invitations (
    id uuid PRIMARY KEY DEFAULT uuidv7(),
    project_id uuid NOT NULL REFERENCES projects(id) ON DELETE CASCADE,
    invitee_id uuid NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    created_at timestamptz NOT NULL DEFAULT now(),
    role text NOT NULL DEFAULT 'viewer' CHECK (role IN ('viewer', 'editor')),
    UNIQUE (project_id, invitee_id)
);

CREATE INDEX project_invitations_invitee_idx ON project_invitations(invitee_id);

-- Private pages inherit access from their project.
CREATE TABLE pages (
    id uuid PRIMARY KEY DEFAULT uuidv7(),
    project_id uuid NOT NULL REFERENCES projects(id) ON DELETE CASCADE,
    title text NOT NULL,
    content text NOT NULL,
    revision bigint NOT NULL DEFAULT 1 CHECK (revision > 0),
    UNIQUE (project_id, id)
);

CREATE INDEX pages_project_idx ON pages(project_id);

-- Project storage, artifacts and page attachments.
CREATE TABLE project_storage_connections (
    id uuid PRIMARY KEY DEFAULT uuidv7(),
    project_id uuid NOT NULL REFERENCES projects(id) ON DELETE CASCADE,
    backend_key text NOT NULL,
    label text NOT NULL CHECK (char_length(label) BETWEEN 1 AND 120),
    class text NOT NULL CHECK (class IN ('hot', 'cold')),
    is_default boolean NOT NULL DEFAULT false CHECK (NOT is_default OR class = 'hot'),
    UNIQUE (project_id, id),
    UNIQUE (project_id, backend_key)
);

CREATE UNIQUE INDEX project_storage_default_idx ON project_storage_connections(project_id) WHERE is_default;

CREATE TABLE artifacts (
    id uuid PRIMARY KEY DEFAULT uuidv7(),
    project_id uuid NOT NULL REFERENCES projects(id) ON DELETE RESTRICT,
    created_at timestamptz NOT NULL DEFAULT now(),
    UNIQUE (project_id, id)
);

CREATE INDEX artifacts_project_list_idx ON artifacts(project_id, created_at DESC, id DESC);

CREATE TABLE artifact_versions (
    id uuid PRIMARY KEY DEFAULT uuidv7(),
    project_id uuid NOT NULL,
    artifact_id uuid NOT NULL,
    version_number bigint NOT NULL CHECK (version_number > 0),
    storage_id uuid NOT NULL,
    object_key text NOT NULL,
    filename text NOT NULL CHECK (octet_length(filename) BETWEEN 1 AND 255),
    size_bytes bigint NOT NULL CHECK (size_bytes >= 0),
    sha256 bytea NOT NULL CHECK (length(sha256) = 32),
    created_by uuid NOT NULL REFERENCES users(id),
    created_at timestamptz NOT NULL DEFAULT now(),
    upload_key uuid NOT NULL,
    request_fingerprint bytea NOT NULL CHECK (length(request_fingerprint) = 32),
    UNIQUE (project_id, id),
    UNIQUE (project_id, artifact_id, version_number),
    UNIQUE (storage_id, object_key),
    UNIQUE (project_id, created_by, upload_key),
    FOREIGN KEY (project_id, artifact_id) REFERENCES artifacts(project_id, id) ON DELETE CASCADE,
    FOREIGN KEY (project_id, storage_id) REFERENCES project_storage_connections(project_id, id) ON DELETE RESTRICT
);

CREATE TABLE page_artifacts (
    project_id uuid NOT NULL,
    page_id uuid NOT NULL,
    artifact_id uuid NOT NULL,
    attached_at timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (project_id, page_id, artifact_id),
    FOREIGN KEY (project_id, page_id) REFERENCES pages(project_id, id) ON DELETE CASCADE,
    FOREIGN KEY (project_id, artifact_id) REFERENCES artifacts(project_id, id) ON DELETE RESTRICT
);

CREATE INDEX page_artifacts_list_idx ON page_artifacts(project_id, page_id, attached_at DESC, artifact_id DESC);
CREATE INDEX page_artifacts_artifact_idx ON page_artifacts(project_id, artifact_id);

-- Published snapshots.
CREATE TABLE project_publications (
    id uuid PRIMARY KEY DEFAULT uuidv7(),
    project_id uuid NOT NULL REFERENCES projects(id) ON DELETE RESTRICT,
    title text NOT NULL,
    published_by uuid NOT NULL REFERENCES users(id),
    published_at timestamptz NOT NULL DEFAULT now(),
    revoked_at timestamptz,
    UNIQUE (project_id, id)
);

CREATE INDEX project_publications_history_idx ON project_publications(project_id, id DESC);
CREATE INDEX project_publications_active_idx ON project_publications(id DESC) WHERE revoked_at IS NULL;

CREATE TABLE publication_pages (
    id uuid PRIMARY KEY DEFAULT uuidv7(),
    project_id uuid NOT NULL,
    publication_id uuid NOT NULL,
    source_page_id uuid NOT NULL,
    source_revision bigint NOT NULL CHECK (source_revision > 0),
    title text NOT NULL,
    content text NOT NULL,
    UNIQUE (project_id, publication_id, id),
    UNIQUE (publication_id, source_page_id),
    FOREIGN KEY (project_id, publication_id) REFERENCES project_publications(project_id, id) ON DELETE CASCADE
);

CREATE TABLE publication_files (
    project_id uuid NOT NULL,
    publication_id uuid NOT NULL,
    page_id uuid NOT NULL,
    version_id uuid NOT NULL,
    PRIMARY KEY (publication_id, page_id, version_id),
    FOREIGN KEY (project_id, publication_id, page_id) REFERENCES publication_pages(project_id, publication_id, id) ON DELETE CASCADE,
    FOREIGN KEY (project_id, version_id) REFERENCES artifact_versions(project_id, id) ON DELETE RESTRICT
);

CREATE INDEX publication_files_version_idx ON publication_files(project_id, version_id);

CREATE VIEW active_publications AS
SELECT id, project_id, title, published_at
FROM project_publications
WHERE revoked_at IS NULL;

-- +goose Down
DROP VIEW active_publications;
DROP TABLE publication_files;
DROP TABLE publication_pages;
DROP TABLE project_publications;
DROP TABLE page_artifacts;
DROP TABLE artifact_versions;
DROP TABLE artifacts;
DROP TABLE project_storage_connections;
DROP TABLE pages;
DROP TABLE project_invitations;
DROP TABLE project_memberships;
DROP TABLE projects;
DROP TABLE oidc_keys;
DROP TABLE oidc_access_tokens;
DROP TABLE oidc_requests;
DROP TABLE sessions;
DROP TABLE users;
