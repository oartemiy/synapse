-- +goose Up
ALTER TABLE artifact_versions ADD CONSTRAINT artifact_versions_project_id_id_key UNIQUE (project_id, id);

CREATE TABLE project_publications (
    id uuid PRIMARY KEY DEFAULT uuidv7(),
    project_id uuid NOT NULL REFERENCES projects(id) ON DELETE RESTRICT,
    title text NOT NULL,
    published_by uuid NOT NULL REFERENCES users(id),
    published_at timestamptz NOT NULL DEFAULT now(),
    UNIQUE (project_id, id)
);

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

-- +goose Down
DROP TABLE publication_files;
DROP TABLE publication_pages;
DROP TABLE project_publications;
ALTER TABLE artifact_versions DROP CONSTRAINT artifact_versions_project_id_id_key;
