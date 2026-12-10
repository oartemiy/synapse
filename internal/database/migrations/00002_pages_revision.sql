-- +goose Up
ALTER TABLE pages ADD COLUMN revision bigint NOT NULL DEFAULT 1 CHECK (revision > 0);

-- +goose Down
ALTER TABLE pages DROP COLUMN revision;
