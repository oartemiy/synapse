-- One-time upgrade for installations using the old Goose history.
BEGIN;
LOCK TABLE goose_db_version IN ACCESS EXCLUSIVE MODE;

DO $$
DECLARE
    version bigint;
BEGIN
    SELECT max(version_id) INTO version FROM goose_db_version WHERE is_applied;
    IF version IS NULL OR version NOT IN (7, 8)
        OR to_regclass('active_publications') IS NULL
        OR to_regclass('artifact_versions') IS NULL THEN
        RAISE EXCEPTION 'Expected Synapse schema version 7 or 8';
    END IF;
    IF version = 7 THEN
        DROP TABLE user_roles;
    END IF;
END;
$$;

-- Version 1 now includes all changes previously numbered 2 through 8.
DELETE FROM goose_db_version WHERE version_id BETWEEN 2 AND 8;
COMMIT;
