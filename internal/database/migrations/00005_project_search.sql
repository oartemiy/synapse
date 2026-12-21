-- +goose Up
-- Extension installation is database-wide, even for separate test schemas.
SELECT pg_advisory_xact_lock(705007) WHERE NOT EXISTS (SELECT FROM pg_extension WHERE extname = 'pg_trgm');
CREATE EXTENSION IF NOT EXISTS pg_trgm WITH SCHEMA public;

CREATE INDEX pages_title_search_idx ON pages USING gin (lower(title COLLATE pg_unicode_fast) public.gin_trgm_ops);
CREATE INDEX pages_content_search_idx ON pages USING gin (lower(content COLLATE pg_unicode_fast) public.gin_trgm_ops);
CREATE INDEX artifacts_name_search_idx ON artifacts USING gin (lower(display_name COLLATE pg_unicode_fast) public.gin_trgm_ops)
    WHERE deleted_at IS NULL;
CREATE INDEX versions_filename_search_idx ON artifact_versions USING gin (lower(filename COLLATE pg_unicode_fast) public.gin_trgm_ops);

-- +goose Down
-- Other schemas may still use pg_trgm.
DROP INDEX versions_filename_search_idx;
DROP INDEX artifacts_name_search_idx;
DROP INDEX pages_content_search_idx;
DROP INDEX pages_title_search_idx;
