-- +goose Up
CREATE TABLE guest_links (
    id uuid PRIMARY KEY DEFAULT uuidv7(),
    project_id uuid NOT NULL,
    page_id uuid NOT NULL,
    source_revision bigint NOT NULL CHECK (source_revision > 0),
    title text NOT NULL,
    content text NOT NULL,
    created_by uuid NOT NULL REFERENCES users(id) ON DELETE RESTRICT,
    request_id uuid NOT NULL,
    secret_hash text NOT NULL UNIQUE CHECK (secret_hash ~ '^[0-9a-f]{64}$'),
    created_at timestamptz NOT NULL DEFAULT statement_timestamp(),
    expires_at timestamptz NOT NULL,
    revoked_at timestamptz,
    CHECK (created_at < expires_at AND expires_at <= created_at + interval '720 hours'),
    CHECK (revoked_at IS NULL OR revoked_at >= created_at),
    UNIQUE (project_id, created_by, request_id),
    UNIQUE (project_id, id, page_id),
    FOREIGN KEY (project_id, page_id) REFERENCES pages(project_id, id) ON DELETE RESTRICT
);
CREATE INDEX guest_links_history_idx ON guest_links(project_id, id DESC);

CREATE TABLE guest_link_files (
    project_id uuid NOT NULL,
    link_id uuid NOT NULL,
    page_id uuid NOT NULL,
    artifact_id uuid NOT NULL,
    version_number bigint NOT NULL CHECK (version_number > 0),
    PRIMARY KEY (link_id, artifact_id),
    FOREIGN KEY (project_id, link_id, page_id) REFERENCES guest_links(project_id, id, page_id) ON DELETE CASCADE,
    FOREIGN KEY (project_id, page_id, artifact_id) REFERENCES page_artifacts(project_id, page_id, artifact_id) ON DELETE CASCADE,
    FOREIGN KEY (project_id, artifact_id, version_number)
        REFERENCES artifact_versions(project_id, artifact_id, version_number) ON DELETE RESTRICT
);
CREATE INDEX guest_link_files_attachment_idx ON guest_link_files(project_id, page_id, artifact_id);

-- +goose Down
LOCK TABLE guest_links IN ACCESS EXCLUSIVE MODE;
-- +goose StatementBegin
DO $$
BEGIN
    IF EXISTS (SELECT FROM guest_links) THEN
        RAISE EXCEPTION 'Cannot discard guest grants and revocations. Keep schema 6 or restore a consistent backup.';
    END IF;
END;
$$;
-- +goose StatementEnd
DROP TABLE guest_link_files;
DROP TABLE guest_links;
