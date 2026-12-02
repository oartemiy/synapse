-- +goose Up
ALTER TABLE oidc_access_tokens ADD COLUMN resource text NOT NULL DEFAULT '';

-- +goose Down
DELETE FROM oidc_access_tokens WHERE resource <> '';
ALTER TABLE oidc_access_tokens DROP COLUMN resource;
