-- +goose Up
ALTER TABLE artifacts ADD COLUMN deleted_at timestamptz;
CREATE INDEX artifacts_deleted_idx ON artifacts (project_id, id) WHERE deleted_at IS NOT NULL;

-- Writers allocate seq only while holding the project row lock.
CREATE TABLE project_events (
    project_id uuid NOT NULL REFERENCES projects(id) ON DELETE RESTRICT,
    seq bigint GENERATED ALWAYS AS IDENTITY (CACHE 1) CHECK (seq > 0),
    event_id uuid NOT NULL UNIQUE DEFAULT gen_random_uuid(),
    recorded_at timestamptz NOT NULL DEFAULT statement_timestamp(),
    kind text NOT NULL,
    actor_id uuid NOT NULL REFERENCES users(id) ON DELETE RESTRICT,
    page_id uuid,
    revision bigint,
    artifact_id uuid,
    version_number bigint,
    publication_id uuid,
    subject_user_id uuid REFERENCES users(id) ON DELETE RESTRICT,
    rule_before text CHECK (rule_before IN ('inherit','view','edit','deny')),
    rule_after text CHECK (rule_after IN ('inherit','view','edit','deny')),
    role_before text CHECK (role_before IN ('viewer','editor')),
    role_after text CHECK (role_after IN ('viewer','editor')),
    PRIMARY KEY (project_id, seq),
    FOREIGN KEY (project_id, page_id) REFERENCES pages(project_id, id) ON DELETE RESTRICT,
    FOREIGN KEY (project_id, artifact_id) REFERENCES artifacts(project_id, id) ON DELETE RESTRICT,
    FOREIGN KEY (project_id, artifact_id, version_number)
        REFERENCES artifact_versions(project_id, artifact_id, version_number) ON DELETE RESTRICT,
    FOREIGN KEY (project_id, publication_id) REFERENCES project_publications(project_id, id) ON DELETE RESTRICT,

    -- Each optional field is present exactly for the kinds that need it.
    CHECK ((page_id IS NOT NULL) = (kind IN ('page.created','page.updated'))),
    CHECK ((revision IS NOT NULL) = (page_id IS NOT NULL)),
    CHECK ((artifact_id IS NOT NULL) = (kind IN (
        'artifact.added','artifact.version_added','artifact.details_updated','artifact.deleted',
        'permission.granted','permission.changed','permission.revoked','permission.reset'))),
    CHECK ((version_number IS NOT NULL) = (kind IN ('artifact.added','artifact.version_added'))),
    CHECK ((publication_id IS NOT NULL) = (kind IN ('publication.created','publication.revoked'))),
    CHECK ((rule_before IS NOT NULL) = (kind IN (
        'permission.granted','permission.changed','permission.revoked','permission.reset'))),
    CHECK ((rule_after IS NOT NULL) = (rule_before IS NOT NULL)),
    CHECK ((subject_user_id IS NOT NULL) = (rule_before IS NOT NULL OR kind IN (
        'member.joined','member.role_changed','member.revoked'))),
    CHECK ((role_before IS NOT NULL) = (rule_before IS NOT NULL OR kind IN ('member.role_changed','member.revoked'))),
    CHECK ((role_after IS NOT NULL) = (kind IN ('member.joined','member.role_changed'))),
    CONSTRAINT valid_event_transition CHECK (CASE kind
        WHEN 'page.created' THEN revision = 1
        WHEN 'page.updated' THEN revision > 1
        WHEN 'artifact.added' THEN version_number = 1
        WHEN 'artifact.version_added' THEN version_number > 1
        WHEN 'permission.granted' THEN rule_before IN ('inherit','deny') AND rule_after IN ('view','edit')
        WHEN 'permission.changed' THEN rule_before IN ('view','edit') AND rule_after IN ('view','edit') AND rule_before <> rule_after
        WHEN 'permission.revoked' THEN rule_before <> 'deny' AND rule_after = 'deny'
        WHEN 'permission.reset' THEN rule_before <> 'inherit' AND rule_after = 'inherit'
        WHEN 'member.joined' THEN actor_id = subject_user_id
        WHEN 'member.role_changed' THEN role_before <> role_after
        ELSE kind IN ('member.revoked','artifact.details_updated','artifact.deleted','publication.created','publication.revoked')
    END)
);

-- +goose Down
-- +goose StatementBegin
DO $$
BEGIN
    IF EXISTS (SELECT 1 FROM project_events) OR EXISTS (SELECT 1 FROM artifacts WHERE deleted_at IS NOT NULL) THEN
        RAISE EXCEPTION 'Cannot discard activity or restore deleted files. Restore a consistent backup instead.';
    END IF;
END;
$$;
-- +goose StatementEnd
DROP TABLE project_events;
ALTER TABLE artifacts DROP COLUMN deleted_at;
