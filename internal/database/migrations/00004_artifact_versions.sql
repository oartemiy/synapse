-- +goose Up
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
    UNIQUE (project_id, artifact_id, version_number),
    UNIQUE (storage_id, object_key),
    UNIQUE (project_id, created_by, upload_key),
    FOREIGN KEY (project_id, artifact_id) REFERENCES artifacts(project_id, id) ON DELETE CASCADE,
    FOREIGN KEY (project_id, storage_id) REFERENCES project_storage_connections(project_id, id) ON DELETE RESTRICT
);

INSERT INTO artifact_versions (
    id, project_id, artifact_id, version_number, storage_id, object_key, filename,
    size_bytes, sha256, created_by, created_at, upload_key, request_fingerprint
)
SELECT id, project_id, id, 1, storage_id, object_key, filename,
    size_bytes, sha256, created_by, created_at, upload_key, request_fingerprint
FROM artifacts;

ALTER TABLE artifacts
    ADD CONSTRAINT artifacts_project_id_fkey FOREIGN KEY (project_id) REFERENCES projects(id) ON DELETE RESTRICT,
    DROP COLUMN storage_id,
    DROP COLUMN object_key,
    DROP COLUMN filename,
    DROP COLUMN size_bytes,
    DROP COLUMN sha256,
    DROP COLUMN created_by,
    DROP COLUMN upload_key,
    DROP COLUMN request_fingerprint;

-- +goose Down
-- +goose StatementBegin
DO $$
BEGIN
    IF EXISTS (SELECT 1 FROM artifact_versions WHERE version_number > 1) THEN
        RAISE EXCEPTION 'cannot downgrade while artifacts have multiple versions';
    END IF;
END;
$$;
-- +goose StatementEnd

ALTER TABLE artifacts
    DROP CONSTRAINT artifacts_project_id_fkey,
    ADD COLUMN storage_id uuid,
    ADD COLUMN object_key text,
    ADD COLUMN filename text CHECK (octet_length(filename) BETWEEN 1 AND 255),
    ADD COLUMN size_bytes bigint CHECK (size_bytes >= 0),
    ADD COLUMN sha256 bytea CHECK (length(sha256) = 32),
    ADD COLUMN created_by uuid REFERENCES users(id),
    ADD COLUMN upload_key uuid,
    ADD COLUMN request_fingerprint bytea CHECK (length(request_fingerprint) = 32);

UPDATE artifacts a
SET storage_id = v.storage_id, object_key = v.object_key, filename = v.filename,
    size_bytes = v.size_bytes, sha256 = v.sha256, created_by = v.created_by,
    upload_key = v.upload_key, request_fingerprint = v.request_fingerprint
FROM artifact_versions v
WHERE (v.project_id, v.artifact_id) = (a.project_id, a.id) AND v.version_number = 1;

ALTER TABLE artifacts
    ALTER COLUMN storage_id SET NOT NULL,
    ALTER COLUMN object_key SET NOT NULL,
    ALTER COLUMN filename SET NOT NULL,
    ALTER COLUMN size_bytes SET NOT NULL,
    ALTER COLUMN sha256 SET NOT NULL,
    ALTER COLUMN created_by SET NOT NULL,
    ALTER COLUMN upload_key SET NOT NULL,
    ALTER COLUMN request_fingerprint SET NOT NULL,
    ADD UNIQUE (storage_id, object_key),
    ADD UNIQUE (project_id, created_by, upload_key),
    ADD FOREIGN KEY (project_id, storage_id) REFERENCES project_storage_connections(project_id, id) ON DELETE RESTRICT;

DROP TABLE artifact_versions;
