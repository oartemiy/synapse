-- +goose Up
CREATE TABLE comments (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    seq bigint NOT NULL GENERATED ALWAYS AS IDENTITY (CACHE 1) CHECK (seq > 0),
    project_id uuid NOT NULL,
    page_id uuid,
    artifact_id uuid,
    revision bigint,
    version_number bigint,
    author_id uuid NOT NULL REFERENCES users(id) ON DELETE RESTRICT,
    body text NOT NULL CHECK (char_length(body) BETWEEN 1 AND 4000 AND btrim(body) <> ''),
    created_at timestamptz NOT NULL DEFAULT statement_timestamp(),
    request_id uuid NOT NULL,
    UNIQUE (project_id, author_id, request_id),
    CHECK (
        (page_id IS NOT NULL AND artifact_id IS NULL AND revision IS NOT NULL AND revision > 0 AND version_number IS NULL)
        OR (artifact_id IS NOT NULL AND page_id IS NULL AND version_number IS NOT NULL AND version_number > 0 AND revision IS NULL)
    ),
    FOREIGN KEY (project_id, page_id) REFERENCES pages(project_id, id) ON DELETE RESTRICT,
    FOREIGN KEY (project_id, artifact_id) REFERENCES artifacts(project_id, id) ON DELETE RESTRICT,
    FOREIGN KEY (project_id, artifact_id, version_number)
        REFERENCES artifact_versions(project_id, artifact_id, version_number) ON DELETE RESTRICT
);
CREATE UNIQUE INDEX comments_page_idx ON comments (project_id, page_id, seq DESC) WHERE page_id IS NOT NULL;
CREATE UNIQUE INDEX comments_file_idx ON comments (project_id, artifact_id, seq DESC) WHERE artifact_id IS NOT NULL;

-- +goose Down
LOCK TABLE comments IN ACCESS EXCLUSIVE MODE;
-- +goose StatementBegin
DO $$
BEGIN
    IF EXISTS (SELECT FROM comments) THEN
        RAISE EXCEPTION 'Cannot discard comments. Keep schema 4 or restore a consistent backup.';
    END IF;
END;
$$;
-- +goose StatementEnd
DROP TABLE comments;
