-- +goose Up
CREATE VIEW active_publications AS
SELECT id, project_id, title, published_at
FROM project_publications
WHERE revoked_at IS NULL;

-- +goose Down
DROP VIEW active_publications;
