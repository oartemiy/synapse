-- +goose Up
ALTER TABLE project_publications ADD COLUMN revoked_at timestamptz;

CREATE INDEX project_publications_history_idx ON project_publications(project_id, id DESC);
CREATE INDEX project_publications_active_idx ON project_publications(id DESC) WHERE revoked_at IS NULL;

-- +goose Down
-- +goose StatementBegin
DO $$
BEGIN
    LOCK TABLE project_publications IN ACCESS EXCLUSIVE MODE;
    IF EXISTS (SELECT 1 FROM project_publications WHERE revoked_at IS NOT NULL) THEN
        RAISE EXCEPTION 'cannot downgrade with revoked publications';
    END IF;
END;
$$;
-- +goose StatementEnd

DROP INDEX project_publications_active_idx;
DROP INDEX project_publications_history_idx;
ALTER TABLE project_publications DROP COLUMN revoked_at;
