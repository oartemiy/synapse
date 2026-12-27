-- +goose Up
CREATE TABLE gitlab_users (
    user_id uuid PRIMARY KEY REFERENCES users(id),
    instance text NOT NULL,
    issuer text NOT NULL,
    remote_id bigint NOT NULL CHECK (remote_id > 0),
    UNIQUE (instance, remote_id)
);
CREATE TABLE gitlab_repositories (
    project_id uuid PRIMARY KEY REFERENCES projects(id),
    binding uuid UNIQUE NOT NULL DEFAULT gen_random_uuid(),
    instance text NOT NULL,
    issuer text NOT NULL,
    namespace_id bigint NOT NULL,
    remote_id bigint CHECK (remote_id > 0),
    attempted boolean NOT NULL DEFAULT false,
    hook_id bigint,
    desired bigint NOT NULL DEFAULT 1,
    applied bigint NOT NULL DEFAULT 0,
    next_attempt timestamptz NOT NULL DEFAULT now(),
    checked_at timestamptz,
    problem text NOT NULL DEFAULT '',
    failures integer NOT NULL DEFAULT 0,
    UNIQUE (instance,remote_id),
    UNIQUE (project_id,remote_id)
);
CREATE TABLE gitlab_pending_revocations (
    project_id uuid REFERENCES gitlab_repositories(project_id),
    user_id uuid REFERENCES users(id),
    PRIMARY KEY(project_id,user_id)
);
-- Project writers already hold the project lock. Queue changes in the same commit.
-- +goose StatementBegin
CREATE FUNCTION notify_gitlab_membership() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    UPDATE gitlab_repositories SET desired=desired+1,next_attempt=now(),failures=0
    WHERE project_id=COALESCE(NEW.project_id,OLD.project_id);
    IF FOUND AND TG_OP='DELETE' THEN
        INSERT INTO gitlab_pending_revocations VALUES (OLD.project_id,OLD.user_id) ON CONFLICT DO NOTHING;
    ELSIF TG_OP<>'DELETE' THEN
        DELETE FROM gitlab_pending_revocations WHERE project_id=NEW.project_id AND user_id=NEW.user_id;
    END IF;
    RETURN NULL;
END;
$$;
-- +goose StatementEnd
CREATE TRIGGER queue_gitlab AFTER INSERT OR UPDATE OR DELETE ON project_memberships
FOR EACH ROW EXECUTE FUNCTION notify_gitlab_membership();

ALTER TABLE project_events
    ALTER COLUMN actor_id DROP NOT NULL,
    ADD COLUMN gitlab_id bigint,
    ADD COLUMN gitlab_actor bigint,
    ADD COLUMN gitlab_ref text,
    ADD COLUMN delivery text,
    ADD UNIQUE (project_id,delivery),
    ADD FOREIGN KEY (project_id,gitlab_id) REFERENCES gitlab_repositories(project_id,remote_id),
    ADD CHECK (actor_id IS NOT NULL OR kind='gitlab.push'),
    ADD CHECK ((kind='gitlab.push') = (gitlab_id IS NOT NULL)),
    ADD CHECK ((kind='gitlab.push') = (gitlab_actor IS NOT NULL)),
    ADD CHECK ((kind='gitlab.push') = (gitlab_ref IS NOT NULL)),
    ADD CHECK ((kind='gitlab.push') = (delivery IS NOT NULL)),
    DROP CONSTRAINT valid_event_transition;
ALTER TABLE project_events ADD CONSTRAINT valid_event_transition CHECK (CASE kind
        WHEN 'gitlab.push' THEN gitlab_actor > 0 AND gitlab_ref <> '' AND delivery <> ''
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
    END);
-- +goose Down
-- +goose StatementBegin
DO $$ BEGIN
    IF EXISTS (SELECT FROM gitlab_repositories) OR EXISTS (SELECT FROM gitlab_users) THEN
        RAISE EXCEPTION 'Restore a consistent backup instead of losing repository access';
    END IF;
END; $$;
-- +goose StatementEnd
DROP TRIGGER queue_gitlab ON project_memberships;
DROP FUNCTION notify_gitlab_membership();
ALTER TABLE project_events DROP CONSTRAINT valid_event_transition,
    DROP COLUMN gitlab_id, DROP COLUMN gitlab_actor, DROP COLUMN gitlab_ref, DROP COLUMN delivery,
    ALTER COLUMN actor_id SET NOT NULL;
ALTER TABLE project_events ADD CONSTRAINT valid_event_transition CHECK (CASE kind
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
    END);
DROP TABLE gitlab_pending_revocations,gitlab_repositories,gitlab_users;
