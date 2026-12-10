-- +goose Up
ALTER TABLE pages ADD CONSTRAINT pages_project_id_id_key UNIQUE (project_id, id);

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
    project_id uuid NOT NULL,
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
    UNIQUE (storage_id, object_key),
    UNIQUE (project_id, created_by, upload_key),
    FOREIGN KEY (project_id, storage_id) REFERENCES project_storage_connections(project_id, id) ON DELETE RESTRICT
);

CREATE INDEX artifacts_project_list_idx ON artifacts(project_id, created_at DESC, id DESC);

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

-- +goose Down
DROP TABLE page_artifacts;
DROP TABLE artifacts;
DROP TABLE project_storage_connections;
ALTER TABLE pages DROP CONSTRAINT pages_project_id_id_key;
